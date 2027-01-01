// Package sourcemaps maps the minified stacks a browser reports to the source
// files, lines and columns they come from (Kubernetes readiness design KR30).
//
// The maps are embedded in the binary for this alone: they are in no
// directory an HTTP handler serves. apps/host/frontend/source-maps.ts packs
// them, and describes the layout: an index of blocks, each a few kilobytes,
// so a frame costs a binary search and one small block however large its map
// is. Nothing is kept between frames, so what a hostile report can ask for is
// the work of its frames, which Stack bounds.
package sourcemaps

import (
	"bytes"
	"compress/flate"
	"embed"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// distFS holds one .smap per script of the frontend build. dist/PLACEHOLDER
// is committed so the package builds without one;
// scripts/spa-embed-overlay.sh replaces the directory before release builds
// and scripts/restore-embed-overlay.sh puts the placeholder back.
//
//go:embed all:dist
var distFS embed.FS

// The bounds on one stack and one map.
const (
	// maxFrames is how many frames of a stack are mapped; the rest stay
	// minified. Chrome and Safari report far fewer.
	maxFrames = 50
	// maxBlockBytes caps an inflated block: 512 segments of five varints,
	// at most five bytes each, are 12 800.
	maxBlockBytes = 16 << 10
	// maxBlockLength and maxPathLength cap what one index entry may have
	// read, so a broken map cannot ask for a large buffer.
	maxBlockLength = 16 << 10
	maxPathLength  = 256
)

// Maps are the source maps of one frontend build.
type Maps struct{ files fs.FS }

// Embedded is the maps compiled into this binary: none in a build without the
// frontend.
func Embedded() *Maps {
	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		panic("sourcemaps: the embedded dist directory is missing: " + err.Error())
	}
	return New(sub)
}

// New is the maps in files, one "<script>.smap" for each script.
func New(files fs.FS) *Maps { return &Maps{files: files} }

// frame is a stack line as browsertelemetry admits one.
var frame = regexp.MustCompile(`^(at .+ \()/assets/([A-Za-z0-9_.-]{1,128}\.js):([0-9]{1,7}):([0-9]{1,7})\)$`)

// Stack is stack with each frame that lies in a mapped script rewritten to
// its source, "at name (apps/…/file.tsx:line:column)". Every other line, and
// every frame whose map is missing, broken or silent about it, stays as it
// is.
func (m *Maps) Stack(stack string) string {
	lines := strings.Split(stack, "\n")
	open := map[string]*file{}
	for i, line := range lines {
		if i == maxFrames {
			break
		}
		f := frame.FindStringSubmatch(line)
		if f == nil {
			continue
		}
		src, ok := open[f[2]]
		if !ok {
			src = m.open(f[2])
			open[f[2]] = src
		}
		if src == nil {
			continue
		}
		// Seven digits at most: both fit.
		row, _ := strconv.Atoi(f[3])
		col, _ := strconv.Atoi(f[4])
		if row == 0 || col == 0 {
			continue
		}
		pos, err := src.lookup(uint32(row-1), uint32(col-1))
		if err != nil || pos.path == "" {
			continue
		}
		lines[i] = f[1] + pos.path + ":" + strconv.FormatInt(pos.line+1, 10) + ":" + strconv.FormatInt(pos.column+1, 10) + ")"
	}
	for _, src := range open {
		if src != nil {
			_ = src.close()
		}
	}
	return strings.Join(lines, "\n")
}

// file is one opened map.
type file struct {
	io.ReaderAt
	close           func() error
	blocks, sources int
	// inflater is reused from block to block: it is most of what one costs.
	inflater io.Reader
}

// open answers nil when script has no map, or one that is not a map.
func (m *Maps) open(script string) *file {
	opened, err := m.files.Open(script + ".smap")
	if err != nil {
		return nil
	}
	r, ok := opened.(io.ReaderAt)
	var head [headerBytes]byte
	if ok {
		_, err = r.ReadAt(head[:], 0)
	}
	if !ok || err != nil || string(head[:4]) != "VSM1" {
		_ = opened.Close()
		return nil
	}
	return &file{ReaderAt: r, close: opened.Close,
		blocks: int(binary.LittleEndian.Uint32(head[4:])), sources: int(binary.LittleEndian.Uint32(head[8:]))}
}

const (
	headerBytes = 12
	blockEntry  = 16
	sourceEntry = 8
)

// position is a place in a source, counted from zero. An empty path is a
// place the map has no source for.
type position struct {
	path         string
	line, column int64
}

var errBroken = errors.New("sourcemaps: broken map")

// lookup finds the last segment at or before column on line.
func (f *file) lookup(line, column uint32) (position, error) {
	var failed error
	entry := func(i int) (e [blockEntry]byte) {
		if _, err := f.ReadAt(e[:], headerBytes+int64(i)*blockEntry); err != nil {
			failed = err
		}
		return e
	}
	after := sort.Search(f.blocks, func(i int) bool {
		e := entry(i)
		l, c := binary.LittleEndian.Uint32(e[:]), binary.LittleEndian.Uint32(e[4:])
		return l > line || (l == line && c > column)
	})
	if failed != nil || after == 0 {
		return position{}, failed
	}
	e := entry(after - 1)
	if failed != nil {
		return position{}, failed
	}
	data, err := f.read(e[8:], maxBlockLength)
	if err != nil {
		return position{}, err
	}
	source, pos, err := f.search(data, int64(line), int64(column))
	if err != nil || source == 0 {
		return position{}, err
	}
	if source < 0 || source > int64(f.sources) {
		return position{}, errBroken
	}
	var s [sourceEntry]byte
	if _, err := f.ReadAt(s[:], headerBytes+int64(f.blocks)*blockEntry+(source-1)*sourceEntry); err != nil {
		return position{}, err
	}
	path, err := f.read(s[:], maxPathLength)
	pos.path = string(path)
	return pos, err
}

// read is the bytes an index entry's offset and length name.
func (f *file) read(at []byte, limit uint32) ([]byte, error) {
	offset, length := binary.LittleEndian.Uint32(at), binary.LittleEndian.Uint32(at[4:])
	if length > limit {
		return nil, errBroken
	}
	b := make([]byte, length)
	if _, err := f.ReadAt(b, int64(offset)); err != nil && length > 0 {
		return nil, err
	}
	return b, nil
}

// search inflates a block and answers the last segment at or before column on
// line: its source, counted from one, or 0 when there is none.
func (f *file) search(data []byte, line, column int64) (int64, position, error) {
	if f.inflater == nil {
		f.inflater = flate.NewReader(bytes.NewReader(data))
	} else if err := f.inflater.(flate.Resetter).Reset(bytes.NewReader(data), nil); err != nil {
		return 0, position{}, err
	}
	raw, err := io.ReadAll(io.LimitReader(f.inflater, maxBlockBytes))
	if err != nil {
		return 0, position{}, err
	}
	var atLine, atColumn, source, found int64
	var pos, foundPos position
	for len(raw) > 0 {
		var field [5]int64
		for i := range field {
			var n int
			if i < 2 {
				var v uint64
				v, n = binary.Uvarint(raw)
				field[i] = int64(v & (1<<32 - 1))
			} else {
				field[i], n = binary.Varint(raw)
			}
			if n <= 0 {
				return 0, position{}, errBroken
			}
			raw = raw[n:]
		}
		if field[0] > 0 {
			atColumn = 0
		}
		atLine += field[0]
		atColumn += field[1]
		source += field[2]
		pos.line += field[3]
		pos.column += field[4]
		if atLine > line || (atLine == line && atColumn > column) {
			break
		}
		if atLine == line {
			found, foundPos = source, pos
		}
	}
	if foundPos.line < 0 || foundPos.column < 0 {
		return 0, position{}, errBroken
	}
	return found, foundPos, nil
}
