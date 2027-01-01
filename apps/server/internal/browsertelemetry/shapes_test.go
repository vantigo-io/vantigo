package browsertelemetry

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/vantigo-io/vantigo/server/internal/openapi"
)

// TestRouteShape_AdmitsEveryPageOfTheApp reads the host's generated route
// tree: a page whose route this package does not admit would be reported
// without it.
func TestRouteShape_AdmitsEveryPageOfTheApp(t *testing.T) {
	tree, err := os.ReadFile(filepath.Join("..", "..", "..", "host", "frontend", "src", "routeTree.gen.ts"))
	if err != nil {
		t.Fatal(err)
	}
	_, block, _ := strings.Cut(string(tree), "\n  fullPaths:")
	block, _, _ = strings.Cut(block, "fileRoutesByTo")
	routes := regexp.MustCompile(`'([^']+)'`).FindAllStringSubmatch(block, -1)
	if len(routes) < 50 {
		t.Fatalf("read %d routes from the tree; has its format changed?", len(routes))
	}
	for _, m := range routes {
		if shaped(m[1], maxRouteBytes, routeShape) == "" {
			t.Errorf("the page route %q is not admitted", m[1])
		}
	}
}

var pathParameter = regexp.MustCompile(`\{[^}]*\}`)

// TestPathShape_AdmitsEveryOperationReduced fails when a contract gains a
// path this package would not admit as the shell reduces it. That the shell
// reduces each one so is browser-telemetry.test.ts's.
func TestPathShape_AdmitsEveryOperationReduced(t *testing.T) {
	entries, err := fs.ReadDir(openapi.Files(), ".")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, entry := range entries {
		doc, err := openapi.Load(context.Background(), strings.TrimSuffix(entry.Name(), ".yaml"))
		if err != nil {
			t.Fatal(err)
		}
		for path := range doc.Paths.Map() {
			if strings.Contains(path, "/scim/") {
				continue // called by directory providers, never by the web app
			}
			checked++
			if shaped(pathParameter.ReplaceAllString(path, "{id}"), maxPathBytes, pathShape) == "" {
				t.Errorf("%s: the path %q is not admitted", entry.Name(), path)
			}
		}
	}
	if checked < 200 {
		t.Errorf("checked %d paths; were the contracts read?", checked)
	}
}
