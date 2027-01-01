package module

import (
	"context"
	"io/fs"
	"regexp"
	"strings"
	"testing"

	"github.com/vantigo-io/vantigo/server/internal/config"
	"github.com/vantigo-io/vantigo/server/internal/openapi"
)

func TestContractRoutes(t *testing.T) {
	deps := Deps{Config: &config.Config{Modules: []string{"customers"}}}
	routeOf, err := ContractRoutes(deps, Module{Name: "customers"}, Module{Name: "energy"})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ method, path, want string }{
		{"GET", "/api/v1/customers", "/api/v1/customers"},
		{"GET", "/api/v1/customers/{id}", "/api/v1/customers/{id}"},
		{"GET", "/api/v1/customers/4711", "/api/v1/customers/{id}"},
		{"PATCH", "/api/v1/customers", ""},
		{"GET", "/api/v1/customers/", ""},
		{"GET", "/api/v1/energy/metering-points", ""}, // not enabled
		{"GET", "/etc/passwd", ""},
	} {
		if got := routeOf(c.method, c.path); got != c.want {
			t.Errorf("%s %s = %q, want %q", c.method, c.path, got, c.want)
		}
	}
}

// reducedSegment is a path segment the shell sends as it is
// (apps/host/frontend/src/lib/browser-telemetry-scrub.ts) and
// internal/browsertelemetry admits; it replaces every other with {id}.
var reducedSegment = regexp.MustCompile(`^(?:[a-z][a-z.-]{0,59}|v[0-9]{1,2}|2fa)$`)

// TestContractRoutes_EveryLiteralSurvivesTheShellsReduction fails when a
// contract gains a literal segment the shell would take for a value, whose
// failed requests would then be reported without their route.
func TestContractRoutes_EveryLiteralSurvivesTheShellsReduction(t *testing.T) {
	entries, err := fs.ReadDir(openapi.Files(), ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		name := strings.TrimSuffix(entry.Name(), ".yaml")
		doc, err := embedded.doc(context.Background(), name)
		if err != nil {
			t.Fatal(err)
		}
		for path := range doc.Paths.Map() {
			if strings.Contains(path, "/scim/") {
				continue // called by directory providers, never by the web app
			}
			for _, seg := range splitSegments(path) {
				if !seg.param && !reducedSegment.MatchString(seg.literal) {
					t.Errorf("%s: %s has the literal %q", name, path, seg.literal)
				}
			}
		}
	}
}
