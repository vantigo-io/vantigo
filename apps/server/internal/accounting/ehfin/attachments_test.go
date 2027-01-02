package ehfin

import (
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
)

func embedded(mimeCode, name, content string) string {
	return fmt.Sprintf(`<cac:AdditionalDocumentReference><cbc:ID>v</cbc:ID><cac:Attachment>`+
		`<cbc:EmbeddedDocumentBinaryObject mimeCode="%s" filename="%s">%s</cbc:EmbeddedDocumentBinaryObject>`+
		`</cac:Attachment></cac:AdditionalDocumentReference>`, mimeCode, name, content)
}

func attached(t *testing.T, lim limits, references ...string) []Attachment {
	t.Helper()
	doc := with(t, "  <cac:AccountingSupplierParty>", strings.Join(references, "")+"<cac:AccountingSupplierParty>")
	d, err := read(t.Context(), []byte(doc), lim)
	if err != nil {
		t.Fatal(err)
	}
	return d.Attachments
}

// Only the six types of Peppol are taken out, and only when the first bytes
// agree. The others are named, and the invoice is read all the same.
func TestAttachments_Types(t *testing.T) {
	t.Parallel()
	const xlsx = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	const ods = "application/vnd.oasis.opendocument.spreadsheet"
	for name, c := range map[string]struct {
		mimeCode, content string
		want              SkipReason
	}{
		"PDF":              {"application/pdf", "%PDF-1.7", ""},
		"PNG":              {"image/png", "\x89PNG\r\n\x1a\nx", ""},
		"JPEG":             {"image/jpeg", "\xff\xd8\xff\xe0", ""},
		"CSV":              {"text/csv", "a;b", ""},
		"XLSX":             {xlsx, "PK\x03\x04x", ""},
		"ODS":              {ods, "PK\x03\x04x", ""},
		"capitals":         {"Application/PDF", "%PDF-1.7", ""},
		"HTML":             {"text/html", "<html>", SkipType},
		"SVG":              {"image/svg+xml", "<svg/>", SkipType},
		"no type":          {"", "%PDF-1.7", SkipType},
		"with parameters":  {"text/csv; charset=utf-8", "a;b", SkipType},
		"HTML as PDF":      {"application/pdf", "<html>", SkipContent},
		"PDF as PNG":       {"image/png", "%PDF-1.7", SkipContent},
		"PDF after a line": {"application/pdf", "\r\n%PDF-1.7", ""},
		"PDF after a mark": {"application/pdf", "\xef\xbb\xbf%PDF-1.7", ""},
		"PDF after 1 KiB":  {"application/pdf", strings.Repeat(" ", 1024) + "%PDF-1.7", ""},
		"PDF after more":   {"application/pdf", strings.Repeat(" ", 1025) + "%PDF-1.7", SkipContent},
		"PDF after HTML":   {"application/pdf", "<html><!--%PDF-1.7", SkipContent},
		"PNG after a line": {"image/png", "\n\x89PNG\r\n\x1a\n", SkipContent},
		"empty":            {"application/pdf", "", SkipEncoding},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := attached(t, defaultLimits, embedded(c.mimeCode, "a", base64.StdEncoding.EncodeToString([]byte(c.content))))
			if len(a) != 1 || a[0].Skipped != c.want || !a[0].Embedded {
				t.Fatalf("read as %+v, want skipped %q", a, c.want)
			}
			if got := string(a[0].Content); c.want == "" && got != c.content || c.want != "" && got != "" {
				t.Errorf("the content is %q", got)
			}
		})
	}
	if a := attached(t, defaultLimits, embedded("text/csv", "a", "not base64!")); a[0].Skipped != SkipEncoding {
		t.Errorf("read as %+v, want skipped for its encoding", a[0])
	}
}

func TestAttachments_Limits(t *testing.T) {
	t.Parallel()
	csv := func(n int) string {
		return embedded("text/csv", "a.csv", base64.StdEncoding.EncodeToString([]byte(strings.Repeat("a", n))))
	}
	many := make([]string, 51)
	for i := range many {
		many[i] = csv(1)
	}
	a := attached(t, defaultLimits, many...)
	if len(a) != 51 || a[49].Skipped != "" || a[50].Skipped != SkipTooMany {
		t.Errorf("%d read, the 50th skipped %q and the 51st %q; want only the 51st, for the number", len(a), a[49].Skipped, a[50].Skipped)
	}
	lim := defaultLimits
	lim.attachmentBytes = 10
	// The second does not fit in what the first left, and the third does.
	a = attached(t, lim, csv(6), csv(5), csv(4), csv(1))
	for i, want := range []SkipReason{"", SkipTooLarge, "", SkipTooLarge} {
		if a[i].Skipped != want {
			t.Errorf("number %d skipped %q, want %q", i+1, a[i].Skipped, want)
		}
	}
}

func TestFileName(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"faktura.pdf": "faktura.pdf", "FAKTURA.PDF": "FAKTURA.pdf", "faktura": "faktura.pdf", "faktura.exe": "faktura.exe.pdf",
		"../../etc/passwd": "passwd.pdf", `C:\temp\a.pdf`: "a.pdf", "": "attachment-3.pdf", ".pdf": "attachment-3.pdf",
		"...": "attachment-3.pdf", "a\u202efdp.exe": "afdp.exe.pdf", `a"b<c>.pdf`: "a_b_c_.pdf",
		strings.Repeat("å", 300) + ".pdf": strings.Repeat("å", maxFileName) + ".pdf",
	} {
		if got := fileName(in, ".pdf", 3); got != want {
			t.Errorf("fileName(%q) = %q, want %q", in, got, want)
		}
	}
	a := attached(t, defaultLimits, embedded("image/jpeg", "foto.JPEG", "/9j/"))
	if a[0].FileName != "foto.jpeg" {
		t.Errorf("foto.JPEG is called %q", a[0].FileName)
	}
}
