package ehfin

import (
	"go/build"
	"slices"
	"testing"
)

// Bytes in, a value or a refusal out (design E12): the package can reach no
// network, database or file, and nothing of Vantigo's.
func TestPurity(t *testing.T) {
	t.Parallel()
	p, err := build.ImportDir(".", 0)
	if err != nil {
		t.Fatal(err)
	}
	allowed := []string{"bytes", "context", "encoding/base64", "encoding/xml", "errors", "fmt", "io", "math/big", "path",
		"slices", "strings", "time", "unicode", "unicode/utf8"}
	if len(p.Imports) == 0 {
		t.Error("no imports read; the test is not looking")
	}
	for _, i := range p.Imports {
		if !slices.Contains(allowed, i) {
			t.Errorf("imports %s", i)
		}
	}
}
