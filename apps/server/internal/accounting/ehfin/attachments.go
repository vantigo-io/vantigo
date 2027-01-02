package ehfin

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"path"
	"strings"
)

// SkipReason is why an embedded document is not taken out. It stays in the
// original, and the invoice is read all the same.
type SkipReason string

// The reasons.
const (
	SkipType     SkipReason = "type"      // not one of the six types Peppol allows
	SkipContent  SkipReason = "content"   // its first bytes are not its type's
	SkipEncoding SkipReason = "encoding"  // not Base64, or empty
	SkipTooMany  SkipReason = "too_many"  // past the number taken out
	SkipTooLarge SkipReason = "too_large" // past the bytes taken out
)

// maxFileName is the most characters of an embedded document's name.
const maxFileName = 120

// fileType is a type Peppol allows an embedded document: the extensions its
// name may have, the first the one it is given, and its first bytes.
type fileType struct {
	extensions []string
	signature  string
}

const pdfSignature = "%PDF-"

var fileTypes = map[string]fileType{
	"application/pdf": {[]string{".pdf"}, pdfSignature},
	"image/png":       {[]string{".png"}, "\x89PNG\r\n\x1a\n"},
	"image/jpeg":      {[]string{".jpg", ".jpeg"}, "\xff\xd8\xff"},
	"text/csv":        {[]string{".csv"}, ""},
	"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet": {[]string{".xlsx"}, "PK\x03\x04"},
	"application/vnd.oasis.opendocument.spreadsheet":                    {[]string{".ods"}, "PK\x03\x04"},
}

// extract decodes the embedded document of n into a, or says why not. taken
// is what is already out of this document.
func (a *Attachment) extract(n *node, taken *extracted, lim limits) {
	a.Embedded = true
	a.ContentType = strings.ToLower(clean(n.attr("mimeCode")))
	kind, ok := fileTypes[a.ContentType]
	if !ok {
		a.ContentType = ""
		a.FileName = fileName(n.attr("filename"), "", a.Position)
		a.Skipped = SkipType
		return
	}
	a.FileName = fileName(n.attr("filename"), kind.extension(n.attr("filename")), a.Position)
	if taken.files >= lim.attachments {
		a.Skipped = SkipTooMany
		return
	}
	// Base64 is a third longer than what it holds, so this is refused before
	// it is decoded; the exact size is held after.
	left := lim.attachmentBytes - taken.bytes
	if base64.StdEncoding.DecodedLen(len(n.embedded)) > left+2 {
		a.Skipped = SkipTooLarge
		return
	}
	content := make([]byte, base64.StdEncoding.DecodedLen(len(n.embedded)))
	size, err := base64.StdEncoding.Decode(content, n.embedded)
	content, n.embedded = content[:size], nil
	switch {
	case err != nil || size == 0:
		a.Skipped = SkipEncoding
	case size > left:
		a.Skipped = SkipTooLarge
	case !kind.begins(content):
		a.Skipped = SkipContent
	default:
		a.Content = content
		taken.files++
		taken.bytes += size
	}
}

// maxLeadIn is how far into a file readers look for a PDF's first bytes.
const maxLeadIn = 1024

// begins says whether content has the type's first bytes. Before a PDF's,
// some systems leave an empty line or a byte order mark, which readers skip.
// Only white space and that mark may stand there, though readers skip anything
// else too: markup before the PDF would make a file that is both, and white
// space is nothing else however it is opened.
func (f fileType) begins(content []byte) bool {
	if f.signature == pdfSignature {
		lead := bytes.Index(content[:min(len(content), maxLeadIn+len(pdfSignature))], []byte(pdfSignature))
		return lead >= 0 && len(bytes.Trim(bytes.TrimPrefix(content[:lead], []byte("\xef\xbb\xbf")), " \t\r\n\f")) == 0
	}
	return bytes.HasPrefix(content, []byte(f.signature))
}

// extracted counts what is taken out of one document.
type extracted struct{ files, bytes int }

// extension is the extension a file of this type is given: the one its name
// has when that is the type's, else the type's first.
func (f fileType) extension(name string) string {
	have := strings.ToLower(path.Ext(clean(name)))
	for _, e := range f.extensions {
		if e == have {
			return e
		}
	}
	return f.extensions[0]
}

// fileName is a name safe to save under: no folder, no character a file
// system refuses, no leading or trailing point, and always the extension of
// the type — "faktura.exe" that is a PDF is "faktura.exe.pdf". Without a name
// it is called by its place in the document.
func fileName(name, extension string, position int) string {
	name = clean(name)
	name = name[strings.LastIndexAny(name, `/\`)+1:]
	name = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`<>:"|?*`, r) {
			return '_'
		}
		return r
	}, name)
	if extension != "" && strings.EqualFold(path.Ext(name), extension) {
		name = name[:len(name)-len(extension)]
	}
	name = strings.Trim(name, ". ")
	if r := []rune(name); len(r) > maxFileName {
		name = strings.Trim(string(r[:maxFileName]), ". ")
	}
	if name == "" {
		name = fmt.Sprintf("attachment-%d", position)
	}
	return name + extension
}
