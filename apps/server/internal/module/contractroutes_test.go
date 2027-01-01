package module

import (
	"testing"

	"github.com/vantigo-io/vantigo/server/internal/config"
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
