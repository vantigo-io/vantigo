package sourcemaps

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

const fixture = "testdata/app-Fix1.js.smap"

func packed(t testing.TB) []byte {
	t.Helper()
	b, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func mapsOf(b []byte) *Maps {
	return New(fstest.MapFS{"app-Fix1.js.smap": {Data: b}})
}

// The fixture's positions, as apps/host/frontend/source-maps.test.ts writes
// them: on the first and the third line a segment every four columns, the
// i-th from source i%3, line i*2, column i%7; every tenth of the third line's
// has no source, and source 2 is no file to name.
func TestStack_MapsEveryPosition(t *testing.T) {
	m := mapsOf(packed(t))
	paths := []string{"apps/customers/frontend/src/pages/$customerId.tsx", "node_modules/react-dom/client.js"}
	for line, count := range map[int]int{1: 700, 3: 600} {
		for i := range count {
			for _, within := range []int{0, 3} {
				in := fmt.Sprintf("at render (/assets/app-Fix1.js:%d:%d)", line, 4*i+within+1)
				want := in
				if i%3 < 2 && (line == 1 || i%10 != 9) {
					want = fmt.Sprintf("at render (%s:%d:%d)", paths[i%3], 2*i+1, i%7+1)
				}
				if got := m.Stack(in); got != want {
					t.Fatalf("Stack(%q) = %q, want %q", in, got, want)
				}
			}
		}
	}
}

func TestStack_LeavesWhatItCannotMap(t *testing.T) {
	m := mapsOf(packed(t))
	mapped := "at a (/assets/app-Fix1.js:1:1)"
	stack := strings.Join([]string{
		"at b (/assets/app-Fix1.js:2:1)", // a line without segments
		"at c (/assets/app-Fix1.js:9999999:9999999)",
		"at d (/assets/app-Fix1.js:0:0)",
		"at e (/assets/other-Abc1.js:1:1)", // no map: another build's script
		"at f (/assets/../app-Fix1.js:1:1)",
		"at g (/assets/...js:1:1)",
		"at h (<other>:1:1)",
		"not a frame",
		mapped,
	}, "\n")
	want := strings.Replace(stack, mapped, "at a (apps/customers/frontend/src/pages/$customerId.tsx:1:1)", 1)
	if got := m.Stack(stack); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if got := Embedded().Stack(mapped); got != mapped {
		t.Errorf("a build without the frontend mapped a frame: %q", got)
	}
	if got := m.Stack(""); got != "" {
		t.Errorf("an empty stack became %q", got)
	}
}

func TestStack_MapsAtMostFiftyFrames(t *testing.T) {
	lines := strings.Split(mapsOf(packed(t)).Stack(strings.TrimSuffix(strings.Repeat("at a (/assets/app-Fix1.js:1:1)\n", 200), "\n")), "\n")
	mapped := 0
	for _, l := range lines {
		if strings.Contains(l, "customers") {
			mapped++
		}
	}
	if len(lines) != 200 || mapped != maxFrames {
		t.Errorf("%d of %d frames mapped, want %d of 200", mapped, len(lines), maxFrames)
	}
}

// A map that is cut short, garbled or lies about its sizes never fails the
// report, and never has a large buffer read: the frame stays or maps to some
// path the map itself holds.
func TestStack_SurvivesABrokenMap(t *testing.T) {
	const in = "at a (/assets/app-Fix1.js:1:1401)"
	whole := packed(t)
	try := func(name string, b []byte) {
		t.Helper()
		start := time.Now()
		if got := mapsOf(b).Stack(in); !strings.HasPrefix(got, "at a (") || strings.Contains(got, "\n") || len(got) > 2*maxPathLength {
			t.Errorf("%s: %q", name, got)
		}
		if took := time.Since(start); took > 2*time.Second {
			t.Errorf("%s took %v", name, took)
		}
	}
	for n := range len(whole) {
		try(fmt.Sprintf("cut to %d bytes", n), whole[:n])
	}
	huge := bytes.Clone(whole)
	binary.LittleEndian.PutUint32(huge[4:], 1<<32-1)
	try("four billion blocks", huge)
	for at := headerBytes; at < headerBytes+3*blockEntry; at += 4 {
		b := bytes.Clone(whole)
		binary.LittleEndian.PutUint32(b[at:], 1<<32-1)
		try(fmt.Sprintf("index word at %d", at), b)
	}
	r := rand.New(rand.NewPCG(1, 2))
	for i := range 3000 {
		b := bytes.Clone(whole)
		for range 1 + r.IntN(4) {
			b[r.IntN(len(b))] = byte(r.Uint32())
		}
		try(fmt.Sprintf("garbled %d", i), b)
	}
}

// BenchmarkStack_RealMaps is the worst stack a report can hold, 50 frames all
// over the largest map, when SOURCEMAPS_DIR names a real build's maps.
func BenchmarkStack_RealMaps(b *testing.B) {
	dir := os.Getenv("SOURCEMAPS_DIR")
	if dir == "" {
		b.Skip("SOURCEMAPS_DIR names no build")
	}
	files := os.DirFS(dir)
	var largest string
	var size int64
	entries, _ := fs.ReadDir(files, ".")
	for _, e := range entries {
		if info, err := e.Info(); err == nil && info.Size() > size {
			largest, size = strings.TrimSuffix(e.Name(), ".smap"), info.Size()
		}
	}
	data, err := fs.ReadFile(files, largest+".smap")
	if err != nil {
		b.Fatal(err)
	}
	m := New(fstest.MapFS{largest + ".smap": {Data: data}})
	blocks := int(binary.LittleEndian.Uint32(data[4:]))
	lines := make([]string, maxFrames)
	for i := range lines {
		at := headerBytes + blockEntry*(i*blocks/maxFrames)
		lines[i] = fmt.Sprintf("at f (/assets/%s:%d:%d)", largest, binary.LittleEndian.Uint32(data[at:])+1, binary.LittleEndian.Uint32(data[at+4:])+500)
	}
	stack := strings.Join(lines, "\n")
	b.ReportAllocs()
	for b.Loop() {
		m.Stack(stack)
	}
}
