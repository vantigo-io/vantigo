package module

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/vantigo-io/vantigo/server/internal/config"
	"github.com/vantigo-io/vantigo/server/internal/contracts"
	"github.com/vantigo-io/vantigo/server/internal/openapi"
)

const alphaContract = `
openapi: 3.0.3
info: { title: Alpha, version: "1" }
paths:
  /api/v1/alpha/x:
    get:
      operationId: getAlphaX
      x-vantigo-access: anonymous
      responses:
        "204": { description: ok }
components:
  schemas:
    Shared:
      type: object
      properties:
        id: { type: string }
`

// alphaRootContract declares the module's own root path, "/api/v1/alpha", as
// the real customers contract declares "/api/v1/customers" for the customer
// listing and its create, alongside a path below it.
const alphaRootContract = `
openapi: 3.0.3
info: { title: Alpha, version: "1" }
paths:
  /api/v1/alpha:
    get:
      operationId: getAlpha
      x-vantigo-access: anonymous
      responses:
        "204": { description: ok }
  /api/v1/alpha/x:
    get:
      operationId: getAlphaX
      x-vantigo-access: anonymous
      responses:
        "204": { description: ok }
`

const betaContract = `
openapi: 3.0.3
info: { title: Beta, version: "1" }
paths:
  /api/v1/beta/y:
    get:
      operationId: getBetaY
      x-vantigo-access: session
      responses:
        "204": { description: ok }
components:
  schemas:
    Shared:
      type: object
      properties:
        id: { type: string }
`

// betaConflictContract's Shared schema differs from alphaContract's (an
// integer id, not a string), so merging alpha with this instead of beta must
// fail.
const betaConflictContract = `
openapi: 3.0.3
info: { title: Beta, version: "1" }
paths:
  /api/v1/beta/y:
    get:
      operationId: getBetaY
      x-vantigo-access: session
      responses:
        "204": { description: ok }
components:
  schemas:
    Shared:
      type: object
      properties:
        id: { type: integer }
`

// identityContract is a fixture standing in for the real identity module: a
// module named "identity", the one name enabledModules always mounts
// regardless of Deps.Config.Modules.
const identityContract = `
openapi: 3.0.3
info: { title: Identity, version: "1" }
paths:
  /api/v1/identity/z:
    get:
      operationId: getIdentityZ
      x-vantigo-access: anonymous
      responses:
        "204": { description: ok }
`

// gammaDuplicatePathContract declares the exact same path alphaContract
// does, under a different module name — a path two modules both declare.
const gammaDuplicatePathContract = `
openapi: 3.0.3
info: { title: Gamma, version: "1" }
paths:
  /api/v1/alpha/x:
    get:
      operationId: getGammaDuplicate
      x-vantigo-access: anonymous
      responses:
        "204": { description: ok }
`

// gammaContract and deltaContract are minimal fixtures for tests that need a
// third and fourth distinct module name alongside alpha and beta, each with
// its own path so composing all four never trips mergeContract's
// duplicate-path check.
const gammaContract = `
openapi: 3.0.3
info: { title: Gamma, version: "1" }
paths:
  /api/v1/gamma/g:
    get:
      operationId: getGammaG
      x-vantigo-access: anonymous
      responses:
        "204": { description: ok }
`

const deltaContract = `
openapi: 3.0.3
info: { title: Delta, version: "1" }
paths:
  /api/v1/delta/d:
    get:
      operationId: getDeltaD
      x-vantigo-access: anonymous
      responses:
        "204": { description: ok }
`

// fakeLoad is a compose loader over in-memory fixtures, the seam decision 3
// asks for so Compose is unit-testable without the embedded specs.
func fakeLoad(docs map[string]string) func(context.Context, string) (*openapi3.T, error) {
	return func(_ context.Context, name string) (*openapi3.T, error) {
		yaml, ok := docs[name]
		if !ok {
			return nil, fmt.Errorf("fakeLoad: no fixture for %q", name)
		}
		return openapi3.NewLoader().LoadFromData([]byte(yaml))
	}
}

// staticHandler is a Module.Mount that answers every request with body and
// the path it was actually called with, so a test can tell Compose forwarded
// the full, unstripped path.
func staticHandler(body string) func(Deps) (http.Handler, error) {
	return func(Deps) (http.Handler, error) {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = fmt.Fprintf(w, "%s:%s", body, r.URL.Path)
		}), nil
	}
}

func TestCompose_RoutesToModulesAndAnswers404Otherwise(t *testing.T) {
	handler, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "alpha", Mount: staticHandler("alpha")},
		Module{Name: "beta", Mount: staticHandler("beta")},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/alpha/x", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if want := "alpha:/api/v1/alpha/x"; rec.Body.String() != want {
		t.Errorf("body = %q, want %q (the full path, unstripped)", rec.Body.String(), want)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/other", nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
		t.Errorf("Content-Type = %q, want application/problem+json", ct)
	}
}

// A module whose contract declares its own root path receives requests for
// it, path unchanged. The subtree pattern alone does not cover that path:
// http.ServeMux would answer it with a redirect to the trailing-slash form,
// which no contract declares and the module's own router would then answer
// 404, leaving the customer listing unreachable.
func TestCompose_RoutesTheModulesOwnRootPath(t *testing.T) {
	handler, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaRootContract, "beta": betaContract}),
		Module{Name: "alpha", Mount: staticHandler("alpha")},
		Module{Name: "beta", Mount: staticHandler("beta")},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/alpha", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if want := "alpha:/api/v1/alpha"; rec.Body.String() != want {
		t.Errorf("root path: body = %q, want %q (the full path, unstripped, and no redirect)", rec.Body.String(), want)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/alpha/x", nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if want := "alpha:/api/v1/alpha/x"; rec.Body.String() != want {
		t.Errorf("subtree: body = %q, want %q", rec.Body.String(), want)
	}

	// beta's contract declares no root path of its own. The bare path is
	// registered for it all the same, so the request reaches beta's handler
	// and beta's own router gets to decide — which, for a path its contract
	// does not declare, is the 404 problem. What it must never be is
	// http.ServeMux's subtree redirect: that answered 307 with a text/html
	// body and ran no Access.Check at all, contradicting internal/server's
	// rule that every unknown /api path is a problem document. (The stub
	// handler here is not a router, so it answers 200 with the path it saw;
	// the assertion is that the path arrives unchanged and nothing redirects.)
	req = httptest.NewRequest(http.MethodGet, "/api/v1/beta", nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code == http.StatusMovedPermanently || rec.Code == http.StatusTemporaryRedirect {
		t.Fatalf("a module without a root path: status = %d with Location %q, want beta's own answer and no redirect",
			rec.Code, rec.Header().Get("Location"))
	}
	if want := "beta:/api/v1/beta"; rec.Body.String() != want {
		t.Errorf("a module without a root path: body = %q, want %q (the path must reach the module unchanged)",
			rec.Body.String(), want)
	}
}

// GET /api itself answers the 404 problem, not http.ServeMux's automatic
// redirect to "/api/". The redirect answered 307 with a text/html body and ran
// no Access.Check, where internal/server/server.go hands both "/api" and the
// "/api/" subtree to this handler and every undeclared API path is a problem
// document.
func TestCompose_BareAPIPathIsTheProblemNotARedirect(t *testing.T) {
	handler, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaRootContract}),
		Module{Name: "alpha", Mount: staticHandler("alpha")},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}

	for _, path := range []string{"/api", "/api/"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code == http.StatusMovedPermanently || rec.Code == http.StatusTemporaryRedirect {
			t.Fatalf("%s: status = %d with Location %q, want the 404 problem and no redirect",
				path, rec.Code, rec.Header().Get("Location"))
		}
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s: status = %d, want 404", path, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
			t.Errorf("%s: Content-Type = %q, want application/problem+json", path, ct)
		}
	}
}

// A doubled slash inside a module's subtree reaches the module verbatim
// instead of being folded onto the real path by http.ServeMux's cleaning
// and answered with a redirect. .NET answered 404 for these paths, and
// Router.matches deliberately refuses the empty segment a doubled slash
// produces so it falls through to the module's own 404 problem — a guard the
// outer mux's redirect reached around before dispatchModules existed. The
// module's handler here echoes the path it was given, so the assertion is
// that the path arrives unchanged and the status is not a redirect.
func TestCompose_DoubledSlashReachesTheModuleUnchanged(t *testing.T) {
	handler, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaRootContract, "beta": betaContract}),
		Module{Name: "alpha", Mount: staticHandler("alpha")},
		Module{Name: "beta", Mount: staticHandler("beta")},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}

	for _, path := range []string{
		"/api/v1/alpha//x",  // a doubled slash mid-path: 307 to /api/v1/alpha/x before the fix
		"/api/v1/alpha//",   // a doubled trailing slash: 307 to /api/v1/alpha/
		"/api/v1/alpha///x", // more than two
		"/api/v1/alpha/",    // a plain trailing slash, which never redirected
		"/api/v1/alpha/x/",
		"/api/v1/beta//x", // a module without its own root path, same subtree rule
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		modName := "alpha"
		if strings.HasPrefix(path, "/api/v1/beta") {
			modName = "beta"
		}
		if want := modName + ":" + path; rec.Body.String() != want {
			t.Errorf("%s: body = %q, want %q (the path must reach the module unchanged)", path, rec.Body.String(), want)
		}
		if rec.Code == http.StatusTemporaryRedirect || rec.Code == http.StatusMovedPermanently {
			t.Errorf("%s: status = %d with Location %q, want the module's own answer and no redirect",
				path, rec.Code, rec.Header().Get("Location"))
		}
	}
}

// A module cfg.Modules does not enable contributes no route, no
// permission-catalog entry and no contract path: its paths fall through to
// the /api 404 problem, exactly as if it had never been passed to Compose.
func TestCompose_DisabledModuleContributesNothing(t *testing.T) {
	alphaPerm := contracts.Permission{Key: "alpha:manage", Display: "d", Description: "d", Category: "c"}
	betaPerm := contracts.Permission{Key: "beta:manage", Display: "d", Description: "d", Category: "c"}
	var gotCatalog map[string]contracts.Permission

	handler, err := compose(
		Deps{Access: personAccess(), Config: &config.Config{Modules: []string{"alpha"}}},
		fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "alpha", Permissions: []contracts.Permission{alphaPerm}, Mount: func(d Deps) (http.Handler, error) {
			gotCatalog = d.Catalog
			return staticHandler("alpha")(d)
		}},
		Module{Name: "beta", Permissions: []contracts.Permission{betaPerm}, Mount: staticHandler("beta")},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/alpha/x", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if want := "alpha:/api/v1/alpha/x"; rec.Body.String() != want {
		t.Errorf("enabled module: body = %q, want %q", rec.Body.String(), want)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/beta/y", nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Errorf("disabled module: status = %d, want 404", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
		t.Errorf("disabled module: Content-Type = %q, want application/problem+json", ct)
	}

	if _, ok := gotCatalog["alpha:manage"]; !ok {
		t.Error("catalog is missing the enabled module's permission")
	}
	if _, ok := gotCatalog["beta:manage"]; ok {
		t.Error("catalog holds the disabled module's permission")
	}

	req = httptest.NewRequest(http.MethodGet, "/api/openapi.json", nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("openapi.json: status = %d, want 200: %s", rec.Code, rec.Body)
	}
	var doc struct {
		Paths map[string]any `json:"paths"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("openapi.json: invalid JSON: %v", err)
	}
	if _, ok := doc.Paths["/api/v1/alpha/x"]; !ok {
		t.Error("combined contract is missing the enabled module's path")
	}
	if _, ok := doc.Paths["/api/v1/beta/y"]; ok {
		t.Error("combined contract holds the disabled module's path")
	}
}

// Identity is always mounted, even against the production shape of
// Deps.Config, where Modules never contains "identity" itself (config.Load
// never puts it there). A module Config.Modules does not enable still gets
// nothing, alongside it.
func TestCompose_IdentityMountsRegardlessOfConfigModules(t *testing.T) {
	handler, err := compose(
		Deps{Access: &fakeAccess{}, Config: &config.Config{Modules: []string{"alpha"}}},
		fakeLoad(map[string]string{"identity": identityContract, "beta": betaContract}),
		Module{Name: "identity", Mount: staticHandler("identity")},
		Module{Name: "beta", Mount: staticHandler("beta")},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/v1/identity/z", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if want := "identity:/api/v1/identity/z"; rec.Body.String() != want {
		t.Errorf("identity: body = %q, want %q", rec.Body.String(), want)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/beta/y", nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Errorf("beta (disabled, not in Config.Modules): status = %d, want 404", rec.Code)
	}
}

// The exported Compose fails closed without a Config: enablement is
// meaningless without one, and every real caller (cmd/vantigo, the identity
// test harness) already loads a real one before composing.
func TestCompose_RequiresAConfig(t *testing.T) {
	_, err := Compose(Deps{Access: &fakeAccess{}}, Module{Name: "identity", Mount: staticHandler("identity")})
	if err == nil {
		t.Fatal("Compose: want an error when Deps.Config is nil")
	}
	if !strings.Contains(err.Error(), "Config") {
		t.Errorf("error %q does not name the missing config", err)
	}
}

func TestCompose_OpenAPIJSONRequiresACallerAndListsEveryPath(t *testing.T) {
	access := &fakeAccess{check: func(*http.Request, contracts.Rule) (contracts.Principal, error) {
		return contracts.Principal{}, contracts.ErrUnauthenticated
	}}
	handler, err := compose(Deps{Access: access}, fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "alpha", Mount: staticHandler("alpha")},
		Module{Name: "beta", Mount: staticHandler("beta")},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/openapi.json", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("without a session: status = %d, want 401", rec.Code)
	}
	if len(access.rejected) != 1 {
		t.Fatalf("Reject was called %d times, want 1", len(access.rejected))
	}
	if access.rejected[0].rule.Kind != contracts.RuleAnonymous || access.rejected[0].rule.API != contracts.APIRead {
		t.Errorf("Reject's rule = %+v, want the anonymous rule a read-only key meets too", access.rejected[0].rule)
	}

	access.check = personAccess().check
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("with a session: status = %d, want 200: %s", rec.Code, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}

	var doc struct {
		Paths      map[string]any `json:"paths"`
		Components struct {
			Schemas map[string]any `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	for _, want := range []string{"/api/v1/alpha/x", "/api/v1/beta/y"} {
		if _, ok := doc.Paths[want]; !ok {
			t.Errorf("combined contract missing path %q", want)
		}
	}
	// alpha and beta declare an identical Shared schema: it is kept once.
	if _, ok := doc.Components.Schemas["Shared"]; !ok {
		t.Error("combined contract missing the Shared schema")
	}
	if len(doc.Components.Schemas) != 1 {
		t.Errorf("Schemas = %v, want exactly one (the shared component kept once)", doc.Components.Schemas)
	}
}

func TestCompose_DifferingComponentUnderTheSameNameFails(t *testing.T) {
	_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaConflictContract}),
		Module{Name: "alpha", Mount: staticHandler("alpha")},
		Module{Name: "beta", Mount: staticHandler("beta")},
	)
	if err == nil {
		t.Fatal("compose: want an error for the differing Shared component")
	}
	if !strings.Contains(err.Error(), "Shared") {
		t.Errorf("error %q does not name the differing component", err)
	}
}

func TestCompose_DuplicatePathAcrossModulesFails(t *testing.T) {
	_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract, "gamma": gammaDuplicatePathContract}),
		Module{Name: "alpha", Mount: staticHandler("alpha")},
		Module{Name: "gamma", Mount: staticHandler("gamma")},
	)
	if err == nil {
		t.Fatal("compose: want an error for the path both modules declare")
	}
	if !strings.Contains(err.Error(), "/api/v1/alpha/x") {
		t.Errorf("error %q does not name the duplicate path", err)
	}
}

func TestCompose_DuplicateModuleNameFails(t *testing.T) {
	_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract}),
		Module{Name: "alpha", Mount: staticHandler("alpha")},
		Module{Name: "alpha", Mount: staticHandler("alpha")},
	)
	if err == nil {
		t.Fatal("compose: want an error for the duplicate module name")
	}
}

func TestCompose_DuplicatePermissionFails(t *testing.T) {
	perm := contracts.Permission{Key: "alpha:manage", Display: "d", Description: "d", Category: "c"}
	_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract}),
		Module{Name: "alpha", Permissions: []contracts.Permission{perm, perm}, Mount: staticHandler("alpha")},
	)
	if err == nil {
		t.Fatal("compose: want an error for the duplicate permission")
	}
}

func TestCompose_InvalidPermissionFails(t *testing.T) {
	// The key's module prefix ("beta") does not match the owning module ("alpha").
	perm := contracts.Permission{Key: "beta:manage", Display: "d", Description: "d", Category: "c"}
	_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract}),
		Module{Name: "alpha", Permissions: []contracts.Permission{perm}, Mount: staticHandler("alpha")},
	)
	if err == nil {
		t.Fatal("compose: want an error for the invalid permission")
	}
}

func TestCompose_MountErrorFails(t *testing.T) {
	_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract}),
		Module{Name: "alpha", Mount: func(Deps) (http.Handler, error) { return nil, errors.New("boom") }},
	)
	if err == nil {
		t.Fatal("compose: want an error when Mount fails")
	}
}

func TestCompose_PassesTheComposedCatalogAndTheModulesOwnDocToMount(t *testing.T) {
	perm := contracts.Permission{Key: "alpha:manage", Display: "d", Description: "d", Category: "c"}
	var gotCatalog map[string]contracts.Permission
	var gotDoc *openapi3.T
	mount := func(d Deps) (http.Handler, error) {
		gotCatalog, gotDoc = d.Catalog, d.Doc
		return http.NotFoundHandler(), nil
	}

	_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract}),
		Module{Name: "alpha", Permissions: []contracts.Permission{perm}, Mount: mount},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if _, ok := gotCatalog["alpha:manage"]; !ok {
		t.Error("Mount's Deps.Catalog is missing the module's own permission")
	}
	if gotDoc == nil {
		t.Error("Mount's Deps.Doc is nil")
	}
}

// Decision 5: merge every real contract (identity plus every business
// module, each loaded by openapi.Load, common.yaml pulled in by reference)
// without error, and check that no common.yaml# reference survives, the
// path count matches the sum of the modules' own, and the served bytes
// reload and validate as a standalone OpenAPI document.
func TestCompose_MergesEveryRealContract(t *testing.T) {
	ctx := context.Background()

	var wantPaths int
	for _, name := range openapi.Modules {
		doc, err := openapi.Load(ctx, name)
		if err != nil {
			t.Fatalf("Load(%s): %v", name, err)
		}
		wantPaths += len(doc.Paths.Map())
	}

	access := personAccess()
	mods := make([]Module, len(openapi.Modules))
	for i, name := range openapi.Modules {
		mods[i] = Module{Name: name, Mount: func(Deps) (http.Handler, error) { return http.NotFoundHandler(), nil }}
	}

	// Every business module contract here must actually mount, so all of
	// them are enabled; identity mounts regardless.
	handler, err := Compose(Deps{Access: access, Config: &config.Config{Modules: []string{"customers", "products", "energy", "communications", "projects", "time", "expenses", "invoices", "staff", "planning", "inventory", "orders", "manufacturing", "accounting", "purchasing", "knowledge", "calendar", "entra", "google", "meta", "assistant", "agents"}}}, mods...)
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/openapi.json", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "common.yaml#") {
		t.Error("the combined contract still references common.yaml#")
	}

	var doc struct {
		Paths map[string]any `json:"paths"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if len(doc.Paths) != wantPaths {
		t.Errorf("combined contract has %d paths, want %d (the sum of every module's own)", len(doc.Paths), wantPaths)
	}

	reloaded, err := openapi3.NewLoader().LoadFromData(rec.Body.Bytes())
	if err != nil {
		t.Fatalf("reload the served bytes: %v", err)
	}
	if err := reloaded.Validate(ctx); err != nil {
		t.Errorf("the combined contract does not validate on its own: %v", err)
	}
}

// Decision 3/5: mergeContract's InternalizeRefs must not reach back into a
// module's own Doc (the *openapi3.T a module's Mount received and may keep):
// Compose merges independent copies.
func TestCompose_DoesNotMutateModulesDocs(t *testing.T) {
	ctx := context.Background()

	var identityDoc *openapi3.T
	mods := []Module{
		{Name: "identity", Mount: func(d Deps) (http.Handler, error) {
			identityDoc = d.Doc
			return http.NotFoundHandler(), nil
		}},
		{Name: "customers", Mount: func(Deps) (http.Handler, error) { return http.NotFoundHandler(), nil }},
	}
	if _, err := Compose(Deps{Access: &fakeAccess{}, Config: &config.Config{Modules: []string{"customers"}}}, mods...); err != nil {
		t.Fatalf("Compose: %v", err)
	}
	if identityDoc == nil {
		t.Fatal("identity's Mount never ran")
	}

	got, err := json.Marshal(identityDoc)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(got), "common.yaml#") {
		t.Fatal("sanity check failed: identity's own Doc has no common.yaml# ref to begin with")
	}

	fresh, err := openapi.Load(ctx, "identity")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want, err := json.Marshal(fresh)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(got) != string(want) {
		t.Error("Compose mutated the module's own Doc: its marshalled JSON changed after Compose ran")
	}
}

// fakeDirectory is a minimal contracts.CustomerDirectory: these tests only
// need a distinct, comparable value to inject through Deps and assert on,
// never its actual lookup behaviour.
type fakeDirectory struct{}

func (*fakeDirectory) Customer(context.Context, int32) (*contracts.CustomerEntry, error) {
	return nil, nil
}

func (*fakeDirectory) Customers(context.Context, []int32) ([]contracts.CustomerEntry, error) {
	return nil, nil
}

func (*fakeDirectory) Contact(context.Context, int32) (*contracts.ContactEntry, error) {
	return nil, nil
}

func (*fakeDirectory) ContactsByEmail(context.Context, string) ([]contracts.ContactMatch, error) {
	return nil, nil
}

// Groups answers no group: nothing under test here reads a price list's.
func (*fakeDirectory) Groups(context.Context, []uuid.UUID) ([]contracts.CustomerGroupEntry, error) {
	return []contracts.CustomerGroupEntry{}, nil
}

func (*fakeDirectory) ContactsForCustomer(context.Context, int32) ([]contracts.ContactEntry, error) {
	return nil, nil
}

func (*fakeDirectory) CustomersByLegalID(context.Context, string, []string) (map[string][]contracts.CustomerEntry, error) {
	return map[string][]contracts.CustomerEntry{}, nil
}

func (*fakeDirectory) BillingProfile(context.Context, int32, contracts.BillingProfileOptions) (*contracts.CustomerBillingProfile, error) {
	return nil, nil
}

// Decision 3: the module that declares Directory has it resolved before any
// Mount runs, and the result reaches every module's Deps — including a
// module that does not provide one itself, and the provider's own Mount.
func TestCompose_DirectoryProviderReachesEveryModulesMount(t *testing.T) {
	fake := &fakeDirectory{}
	var gotInAlpha, gotInBeta contracts.CustomerDirectory

	_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "alpha", Mount: func(d Deps) (http.Handler, error) {
			gotInAlpha = d.Directory
			return staticHandler("alpha")(d)
		}},
		Module{
			Name:      "beta",
			Directory: func(Deps) contracts.CustomerDirectory { return fake },
			Mount: func(d Deps) (http.Handler, error) {
				gotInBeta = d.Directory
				return staticHandler("beta")(d)
			},
		},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if gotInAlpha != fake {
		t.Errorf("alpha's Deps.Directory = %v, want the directory beta provides", gotInAlpha)
	}
	if gotInBeta != fake {
		t.Errorf("beta's own Deps.Directory = %v, want the directory it provides", gotInBeta)
	}
}

// With no module declaring Directory, Deps.Directory is nil in every Mount:
// Compose never invents a directory, and a consumer sees a plain nil rather
// than some zero-value stand-in.
func TestCompose_NoDirectoryProviderLeavesItNil(t *testing.T) {
	var got contracts.CustomerDirectory = &fakeDirectory{} // starts non-nil so a no-op would be caught

	_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract}),
		Module{Name: "alpha", Mount: func(d Deps) (http.Handler, error) {
			got = d.Directory
			return staticHandler("alpha")(d)
		}},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if got != nil {
		t.Errorf("Deps.Directory = %v, want nil with no provider", got)
	}
}

// Two modules both declaring Directory is a compose error naming both, in
// the style of the duplicate-name and duplicate-permission errors above.
func TestCompose_TwoDirectoryProvidersFails(t *testing.T) {
	_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "alpha", Directory: func(Deps) contracts.CustomerDirectory { return &fakeDirectory{} }, Mount: staticHandler("alpha")},
		Module{Name: "beta", Directory: func(Deps) contracts.CustomerDirectory { return &fakeDirectory{} }, Mount: staticHandler("beta")},
	)
	if err == nil {
		t.Fatal("compose: want an error when two modules declare a customer directory")
	}
	if !strings.Contains(err.Error(), "alpha") || !strings.Contains(err.Error(), "beta") {
		t.Errorf("error %q does not name both modules", err)
	}
}

// enabledModules filters before the directory scan runs, so a disabled
// module's Directory never counts toward the two-provider check and is
// never resolved: two modules declare Directory, only one (alpha) is
// enabled, Compose succeeds, and the enabled provider's own directory is
// what its Mount sees.
func TestCompose_DisabledDirectoryProviderDoesNotCount(t *testing.T) {
	enabled := &fakeDirectory{}
	var gotInAlpha contracts.CustomerDirectory

	_, err := compose(
		Deps{Access: &fakeAccess{}, Config: &config.Config{Modules: []string{"alpha"}}},
		fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{
			Name:      "alpha",
			Directory: func(Deps) contracts.CustomerDirectory { return enabled },
			Mount: func(d Deps) (http.Handler, error) {
				gotInAlpha = d.Directory
				return staticHandler("alpha")(d)
			},
		},
		Module{Name: "beta", Directory: func(Deps) contracts.CustomerDirectory { return &fakeDirectory{} }, Mount: staticHandler("beta")},
	)
	if err != nil {
		t.Fatalf("compose: %v, want no error: beta's Directory is disabled and must not count toward the two-provider check", err)
	}
	if gotInAlpha != enabled {
		t.Errorf("alpha's Deps.Directory = %v, want its own directory", gotInAlpha)
	}
}

// fakeUserDirectory, fakeProductCatalog and fakeProjectDirectory are minimal
// implementations of the three contracts this task adds: these tests only
// need a distinct, comparable value to inject through Deps and assert on,
// never their actual lookup behaviour.
type fakeUserDirectory struct{}

func (*fakeUserDirectory) User(context.Context, uuid.UUID) (*contracts.UserEntry, error) {
	return nil, nil
}

func (*fakeUserDirectory) Users(context.Context, []uuid.UUID) ([]contracts.UserEntry, error) {
	return nil, nil
}

func (*fakeUserDirectory) SearchUsers(context.Context, string, int, ...contracts.DirectoryOption) ([]contracts.UserEntry, error) {
	return nil, nil
}

func (*fakeUserDirectory) PermissionHolders(context.Context, string, ...contracts.DirectoryOption) ([]contracts.Holder, error) {
	return nil, nil
}

func (*fakeUserDirectory) Notify(context.Context, uuid.UUID, contracts.Notice) error { return nil }

func (*fakeUserDirectory) Avatar(context.Context, uuid.UUID) (*contracts.AvatarEntry, error) {
	return nil, nil
}

func (*fakeUserDirectory) AvatarInfo(context.Context, uuid.UUID) (*contracts.AvatarInfo, error) {
	return nil, nil
}

// fakeAccounts is a minimal contracts.AccountProvisioning: the slot's tests
// only need a distinct, comparable value to inject and assert on.
type fakeAccounts struct{ name string }

func (*fakeAccounts) Mode(context.Context) (string, error) { return contracts.AccountModeLocal, nil }

func (*fakeAccounts) Prepare(context.Context, contracts.Actor, contracts.AccountSpec) (contracts.AccountRef, error) {
	return contracts.AccountRef{}, nil
}

func (*fakeAccounts) Activate(context.Context, contracts.Actor, uuid.UUID, contracts.ActivateOpts) (contracts.AccountRef, error) {
	return contracts.AccountRef{}, nil
}

func (*fakeAccounts) Deactivate(context.Context, contracts.Actor, uuid.UUID) (contracts.AccountRef, error) {
	return contracts.AccountRef{}, nil
}

func (*fakeAccounts) Update(context.Context, contracts.Actor, uuid.UUID, contracts.AccountSpec) (contracts.AccountRef, error) {
	return contracts.AccountRef{}, nil
}

func (*fakeAccounts) Account(context.Context, uuid.UUID, string) (*contracts.AccountRef, error) {
	return nil, nil
}

func (*fakeAccounts) ProvisioningRoles(context.Context) ([]contracts.RoleRef, error) {
	return nil, nil
}

func (*fakeAccounts) Expect(context.Context, contracts.Actor, contracts.ExpectedAccount) error {
	return nil
}

func (*fakeAccounts) Unexpect(context.Context, contracts.Actor, string) error { return nil }

func (*fakeAccounts) Erase(context.Context, contracts.Actor, uuid.UUID) error { return nil }

func (*fakeAccounts) SetManagedAvatar(context.Context, contracts.Actor, uuid.UUID, *contracts.ManagedAvatar) error {
	return nil
}

type fakeProductCatalog struct{}

func (*fakeProductCatalog) Variant(context.Context, int32) (*contracts.VariantEntry, error) {
	return nil, nil
}

func (*fakeProductCatalog) Variants(context.Context, []int32) ([]contracts.VariantEntry, error) {
	return nil, nil
}

func (*fakeProductCatalog) ListPrice(context.Context, int32, string, time.Time) (*contracts.Money, error) {
	return nil, nil
}

// The catalog methods Inventory reads; this composition test asks none.
func (*fakeProductCatalog) VariantsOfProduct(context.Context, int32) ([]contracts.VariantEntry, error) {
	return nil, nil
}

func (*fakeProductCatalog) LookupCode(context.Context, string) ([]contracts.CodeMatch, error) {
	return nil, nil
}

func (*fakeProductCatalog) LookupSKUs(context.Context, []string) (map[string][]contracts.VariantEntry, error) {
	return nil, nil
}

func (*fakeProductCatalog) SearchVariants(context.Context, string, contracts.VariantSearch) ([]contracts.VariantEntry, error) {
	return nil, nil
}

func (*fakeProductCatalog) LockVariants(context.Context, pgx.Tx, []int32) ([]contracts.VariantEntry, error) {
	return nil, nil
}

type fakeProjectDirectory struct{}

func (*fakeProjectDirectory) Project(context.Context, int32) (*contracts.ProjectEntry, error) {
	return nil, nil
}

func (*fakeProjectDirectory) Role(context.Context, int32, uuid.UUID) (string, error) {
	return "", nil
}

func (*fakeProjectDirectory) BillingLine(context.Context, int32, int32) (*contracts.BillingLineEntry, error) {
	return nil, nil
}

func (*fakeProjectDirectory) ProjectsForUser(context.Context, uuid.UUID) ([]contracts.ProjectEntry, error) {
	return nil, nil
}

func (*fakeProjectDirectory) ProjectsForCustomer(context.Context, int32) ([]contracts.ProjectEntry, error) {
	return nil, nil
}

func (*fakeProjectDirectory) Projects(context.Context, []int32) ([]contracts.ProjectEntry, error) {
	return nil, nil
}

func (*fakeProjectDirectory) ProjectByCode(context.Context, string) (*contracts.ProjectEntry, error) {
	return nil, nil
}

func (*fakeProjectDirectory) BillingLines(context.Context, int32) ([]contracts.BillingLineEntry, error) {
	return nil, nil
}

func (*fakeProjectDirectory) Task(context.Context, int32) (*contracts.TaskEntry, error) {
	return nil, nil
}

func (*fakeProjectDirectory) OpenTasksForUser(context.Context, uuid.UUID) ([]contracts.TaskEntry, error) {
	return nil, nil
}

func (*fakeProjectDirectory) CanLogTime(context.Context, int32, uuid.UUID) (bool, error) {
	return false, nil
}

func (*fakeProjectDirectory) WorkType(context.Context, int32) (*contracts.WorkTypeEntry, error) {
	return nil, nil
}

func (*fakeProjectDirectory) WorkTypes(context.Context, int32) ([]contracts.WorkTypeEntry, error) {
	return nil, nil
}

type fakeProjectActuals struct {
	projects contracts.ProjectDirectory // whatever Deps carried when it was built
}

func (*fakeProjectActuals) Actuals(context.Context, contracts.ActualsRequest) (contracts.ProjectActualsEntry, error) {
	return contracts.ProjectActualsEntry{}, nil
}

func (*fakeProjectActuals) ActualsForProjects(context.Context, []contracts.ActualsRequest) (map[int32]contracts.ActualsTotals, error) {
	return nil, nil
}

// Actuals is the fifth provider slot (contracts.ProjectActuals) and resolves
// like the others: before any Mount runs, onto every module's Deps.
func TestCompose_InjectsActualsProvider(t *testing.T) {
	actuals := &fakeProjectActuals{}
	var got Deps

	_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "beta", Actuals: func(Deps) contracts.ProjectActuals { return actuals }, Mount: staticHandler("beta")},
		Module{Name: "alpha", Mount: func(d Deps) (http.Handler, error) {
			got = d
			return staticHandler("alpha")(d)
		}},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if got.Actuals != actuals {
		t.Errorf("Deps.Actuals = %v, want the provider's actuals", got.Actuals)
	}
}

// Actuals resolves after Projects: the module owning logged work is built on
// the one owning projects, so its provider func sees the project directory
// already on deps. Ordering is what this pins — the provider must not call
// the directory while it serves, which is the provider's own test.
func TestCompose_ActualsProviderSeesTheProjectDirectory(t *testing.T) {
	projects := &fakeProjectDirectory{}
	built := &fakeProjectActuals{}

	_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "beta", Actuals: func(d Deps) contracts.ProjectActuals {
			built.projects = d.Projects
			return built
		}, Mount: staticHandler("beta")},
		Module{Name: "alpha", Projects: func(Deps) contracts.ProjectDirectory { return projects }, Mount: staticHandler("alpha")},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if built.projects != projects {
		t.Errorf("the actuals provider saw Deps.Projects = %v, want the project directory resolved before it", built.projects)
	}
}

// Two modules both declaring Actuals is a compose error naming both.
func TestCompose_DuplicateActualsProvider_Fails(t *testing.T) {
	_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "alpha", Actuals: func(Deps) contracts.ProjectActuals { return &fakeProjectActuals{} }, Mount: staticHandler("alpha")},
		Module{Name: "beta", Actuals: func(Deps) contracts.ProjectActuals { return &fakeProjectActuals{} }, Mount: staticHandler("beta")},
	)
	if err == nil {
		t.Fatal("compose: want an error when two modules declare project actuals")
	}
	if !strings.Contains(err.Error(), "project actuals") {
		t.Errorf("error %q does not say \"project actuals\"", err)
	}
	if !strings.Contains(err.Error(), "alpha") || !strings.Contains(err.Error(), "beta") {
		t.Errorf("error %q does not name both modules", err)
	}
}

// With time disabled, the consumer's Deps.Actuals is nil rather than the
// disabled module's provider — which is how projects tells "time tracking is
// off" from "nothing logged".
func TestCompose_DisabledActualsProvider_LeavesNil(t *testing.T) {
	var got Deps
	_, err := compose(
		Deps{Access: &fakeAccess{}, Config: &config.Config{Modules: []string{"alpha"}}},
		fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "alpha", Mount: func(d Deps) (http.Handler, error) {
			got = d
			return staticHandler("alpha")(d)
		}},
		Module{Name: "beta", Actuals: func(Deps) contracts.ProjectActuals { return &fakeProjectActuals{} }, Mount: staticHandler("beta")},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if got.Actuals != nil {
		t.Errorf("Deps.Actuals = %v, want nil: beta (the actuals provider) is disabled", got.Actuals)
	}
}

// A value preset on Deps.Actuals survives when no enabled module declares
// Module.Actuals: the seam modtest.WithActuals relies on.
func TestCompose_PresetActualsSurviveWhenNoProvider(t *testing.T) {
	preset := &fakeProjectActuals{}
	var got Deps
	_, err := compose(Deps{Access: &fakeAccess{}, Actuals: preset}, fakeLoad(map[string]string{"alpha": alphaContract}),
		Module{Name: "alpha", Mount: func(d Deps) (http.Handler, error) {
			got = d
			return staticHandler("alpha")(d)
		}},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if got.Actuals != preset {
		t.Errorf("Deps.Actuals = %v, want the preset value to survive with no provider", got.Actuals)
	}
}

type fakeTimesheets struct{}

func (*fakeTimesheets) WeekHours(context.Context, time.Time, []uuid.UUID) (map[uuid.UUID]contracts.WeekHours, error) {
	return nil, nil
}

// Timesheets is a sole-provider slot (contracts.Timesheets) and resolves like
// Actuals: before any Mount runs, onto every module's Deps.
func TestCompose_InjectsTimesheetsProvider(t *testing.T) {
	timesheets := &fakeTimesheets{}
	var got Deps

	_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "beta", Timesheets: func(Deps) contracts.Timesheets { return timesheets }, Mount: staticHandler("beta")},
		Module{Name: "alpha", Mount: func(d Deps) (http.Handler, error) {
			got = d
			return staticHandler("alpha")(d)
		}},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if got.Timesheets != timesheets {
		t.Errorf("Deps.Timesheets = %v, want the provider's timesheets", got.Timesheets)
	}
}

type fakeContactChannels struct{}

func (*fakeContactChannels) ForContacts(context.Context, []int32) (map[int32][]contracts.ContactChannelEntry, error) {
	return nil, nil
}

// ContactChannels (Messenger design N22) is a sole-provider slot like Timesheets:
// resolved before any Mount runs, onto every module's Deps; nil when its provider
// is disabled; a preset value survives when no module provides it; two
// providers are a compose error naming both.
func TestCompose_ContactChannelsSlot(t *testing.T) {
	provided := &fakeContactChannels{}
	var got Deps
	_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "beta", ContactChannels: func(Deps) contracts.ContactChannels { return provided }, Mount: staticHandler("beta")},
		Module{Name: "alpha", Mount: func(d Deps) (http.Handler, error) {
			got = d
			return staticHandler("alpha")(d)
		}},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if got.ContactChannels != provided {
		t.Errorf("Deps.ContactChannels = %v, want the provider's", got.ContactChannels)
	}

	got = Deps{}
	_, err = compose(
		Deps{Access: &fakeAccess{}, Config: &config.Config{Modules: []string{"alpha"}}},
		fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "alpha", Mount: func(d Deps) (http.Handler, error) {
			got = d
			return staticHandler("alpha")(d)
		}},
		Module{Name: "beta", ContactChannels: func(Deps) contracts.ContactChannels { return provided }, Mount: staticHandler("beta")},
	)
	if err != nil {
		t.Fatalf("compose with the provider disabled: %v", err)
	}
	if got.ContactChannels != nil {
		t.Errorf("Deps.ContactChannels = %v, want nil: the provider is disabled", got.ContactChannels)
	}

	preset := &fakeContactChannels{}
	got = Deps{}
	_, err = compose(Deps{Access: &fakeAccess{}, ContactChannels: preset}, fakeLoad(map[string]string{"alpha": alphaContract}),
		Module{Name: "alpha", Mount: func(d Deps) (http.Handler, error) {
			got = d
			return staticHandler("alpha")(d)
		}},
	)
	if err != nil {
		t.Fatalf("compose with a preset: %v", err)
	}
	if got.ContactChannels != preset {
		t.Errorf("Deps.ContactChannels = %v, want the preset to survive with no provider", got.ContactChannels)
	}

	_, err = compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "alpha", ContactChannels: func(Deps) contracts.ContactChannels { return &fakeContactChannels{} }, Mount: staticHandler("alpha")},
		Module{Name: "beta", ContactChannels: func(Deps) contracts.ContactChannels { return &fakeContactChannels{} }, Mount: staticHandler("beta")},
	)
	if err == nil || !strings.Contains(err.Error(), "contact channels") || !strings.Contains(err.Error(), "alpha") || !strings.Contains(err.Error(), "beta") {
		t.Errorf("two providers: error %v, want one naming the slot and both modules", err)
	}
}

type fakeAgentMemory struct{}

func (*fakeAgentMemory) AboutCustomer(context.Context, int32) ([]contracts.AgentMemoryEntry, error) {
	return nil, nil
}

// AgentMemory (virtual employees design V27) is a sole-provider slot like ContactChannels:
// resolved before any Mount runs, onto every module's Deps; nil when its provider
// is disabled; a preset value survives when no module provides it; two
// providers are a compose error naming both.
func TestCompose_AgentMemorySlot(t *testing.T) {
	provided := &fakeAgentMemory{}
	var got Deps
	_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "beta", AgentMemory: func(Deps) contracts.AgentMemory { return provided }, Mount: staticHandler("beta")},
		Module{Name: "alpha", Mount: func(d Deps) (http.Handler, error) {
			got = d
			return staticHandler("alpha")(d)
		}},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if got.AgentMemory != provided {
		t.Errorf("Deps.AgentMemory = %v, want the provider's", got.AgentMemory)
	}

	got = Deps{}
	_, err = compose(
		Deps{Access: &fakeAccess{}, Config: &config.Config{Modules: []string{"alpha"}}},
		fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "alpha", Mount: func(d Deps) (http.Handler, error) {
			got = d
			return staticHandler("alpha")(d)
		}},
		Module{Name: "beta", AgentMemory: func(Deps) contracts.AgentMemory { return provided }, Mount: staticHandler("beta")},
	)
	if err != nil {
		t.Fatalf("compose with the provider disabled: %v", err)
	}
	if got.AgentMemory != nil {
		t.Errorf("Deps.AgentMemory = %v, want nil: the provider is disabled", got.AgentMemory)
	}

	preset := &fakeAgentMemory{}
	got = Deps{}
	_, err = compose(Deps{Access: &fakeAccess{}, AgentMemory: preset}, fakeLoad(map[string]string{"alpha": alphaContract}),
		Module{Name: "alpha", Mount: func(d Deps) (http.Handler, error) {
			got = d
			return staticHandler("alpha")(d)
		}},
	)
	if err != nil {
		t.Fatalf("compose with a preset: %v", err)
	}
	if got.AgentMemory != preset {
		t.Errorf("Deps.AgentMemory = %v, want the preset to survive with no provider", got.AgentMemory)
	}

	_, err = compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "alpha", AgentMemory: func(Deps) contracts.AgentMemory { return &fakeAgentMemory{} }, Mount: staticHandler("alpha")},
		Module{Name: "beta", AgentMemory: func(Deps) contracts.AgentMemory { return &fakeAgentMemory{} }, Mount: staticHandler("beta")},
	)
	if err == nil || !strings.Contains(err.Error(), "agent memory") || !strings.Contains(err.Error(), "alpha") || !strings.Contains(err.Error(), "beta") {
		t.Errorf("two providers: error %v, want one naming the slot and both modules", err)
	}
}

type fakeAgentColleagues struct{ contracts.AgentColleagues }

// AgentColleagues (virtual employees design V31) is a sole-provider slot like
// AgentMemory: resolved onto every module's Deps, nil when its provider is
// disabled, a preset survives when no module provides it, two providers are a
// compose error naming both.
func TestCompose_AgentColleaguesSlot(t *testing.T) {
	provided := &fakeAgentColleagues{}
	var got Deps
	_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "beta", AgentColleagues: func(Deps) contracts.AgentColleagues { return provided }, Mount: staticHandler("beta")},
		Module{Name: "alpha", Mount: func(d Deps) (http.Handler, error) {
			got = d
			return staticHandler("alpha")(d)
		}},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if got.AgentColleagues != provided {
		t.Errorf("Deps.AgentColleagues = %v, want the provider's", got.AgentColleagues)
	}

	got = Deps{}
	_, err = compose(
		Deps{Access: &fakeAccess{}, Config: &config.Config{Modules: []string{"alpha"}}},
		fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "alpha", Mount: func(d Deps) (http.Handler, error) {
			got = d
			return staticHandler("alpha")(d)
		}},
		Module{Name: "beta", AgentColleagues: func(Deps) contracts.AgentColleagues { return provided }, Mount: staticHandler("beta")},
	)
	if err != nil {
		t.Fatalf("compose with the provider disabled: %v", err)
	}
	if got.AgentColleagues != nil {
		t.Errorf("Deps.AgentColleagues = %v, want nil: the provider is disabled", got.AgentColleagues)
	}

	preset := &fakeAgentColleagues{}
	got = Deps{}
	_, err = compose(Deps{Access: &fakeAccess{}, AgentColleagues: preset}, fakeLoad(map[string]string{"alpha": alphaContract}),
		Module{Name: "alpha", Mount: func(d Deps) (http.Handler, error) {
			got = d
			return staticHandler("alpha")(d)
		}},
	)
	if err != nil {
		t.Fatalf("compose with a preset: %v", err)
	}
	if got.AgentColleagues != preset {
		t.Errorf("Deps.AgentColleagues = %v, want the preset to survive with no provider", got.AgentColleagues)
	}

	_, err = compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "alpha", AgentColleagues: func(Deps) contracts.AgentColleagues { return &fakeAgentColleagues{} }, Mount: staticHandler("alpha")},
		Module{Name: "beta", AgentColleagues: func(Deps) contracts.AgentColleagues { return &fakeAgentColleagues{} }, Mount: staticHandler("beta")},
	)
	if err == nil || !strings.Contains(err.Error(), "agent colleagues") || !strings.Contains(err.Error(), "alpha") || !strings.Contains(err.Error(), "beta") {
		t.Errorf("two providers: error %v, want one naming the slot and both modules", err)
	}
}

// Two modules both declaring Timesheets is a compose error naming both.
func TestCompose_DuplicateTimesheetsProvider_Fails(t *testing.T) {
	_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "alpha", Timesheets: func(Deps) contracts.Timesheets { return &fakeTimesheets{} }, Mount: staticHandler("alpha")},
		Module{Name: "beta", Timesheets: func(Deps) contracts.Timesheets { return &fakeTimesheets{} }, Mount: staticHandler("beta")},
	)
	if err == nil {
		t.Fatal("compose: want an error when two modules declare timesheets")
	}
	if !strings.Contains(err.Error(), "timesheets") {
		t.Errorf("error %q does not say \"timesheets\"", err)
	}
	if !strings.Contains(err.Error(), "alpha") || !strings.Contains(err.Error(), "beta") {
		t.Errorf("error %q does not name both modules", err)
	}
}

// With time disabled, the consumer's Deps.Timesheets is nil — which is how
// staff tells "time tracking is off" from "nothing logged".
func TestCompose_DisabledTimesheetsProvider_LeavesNil(t *testing.T) {
	var got Deps
	_, err := compose(
		Deps{Access: &fakeAccess{}, Config: &config.Config{Modules: []string{"alpha"}}},
		fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "alpha", Mount: func(d Deps) (http.Handler, error) {
			got = d
			return staticHandler("alpha")(d)
		}},
		Module{Name: "beta", Timesheets: func(Deps) contracts.Timesheets { return &fakeTimesheets{} }, Mount: staticHandler("beta")},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if got.Timesheets != nil {
		t.Errorf("Deps.Timesheets = %v, want nil: beta (the timesheets provider) is disabled", got.Timesheets)
	}
}

// A value preset on Deps.Timesheets survives when no enabled module declares
// Module.Timesheets: the seam modtest.WithTimesheets relies on.
func TestCompose_PresetTimesheetsSurviveWhenNoProvider(t *testing.T) {
	preset := &fakeTimesheets{}
	var got Deps
	_, err := compose(Deps{Access: &fakeAccess{}, Timesheets: preset}, fakeLoad(map[string]string{"alpha": alphaContract}),
		Module{Name: "alpha", Mount: func(d Deps) (http.Handler, error) {
			got = d
			return staticHandler("alpha")(d)
		}},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if got.Timesheets != preset {
		t.Errorf("Deps.Timesheets = %v, want the preset value to survive with no provider", got.Timesheets)
	}
}

type fakeProjectExpenses struct {
	projects contracts.ProjectDirectory // whatever Deps carried when it was built
}

func (*fakeProjectExpenses) ExpensesForProjects(context.Context, []int32) (map[int32]contracts.ProjectExpenseTotals, error) {
	return nil, nil
}

// Expenses is the sixth provider slot (contracts.ProjectExpenses) and
// resolves like the others: before any Mount runs, onto every module's Deps.
func TestCompose_InjectsExpensesProvider(t *testing.T) {
	expenses := &fakeProjectExpenses{}
	var got Deps

	_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "beta", Expenses: func(Deps) contracts.ProjectExpenses { return expenses }, Mount: staticHandler("beta")},
		Module{Name: "alpha", Mount: func(d Deps) (http.Handler, error) {
			got = d
			return staticHandler("alpha")(d)
		}},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if got.Expenses != expenses {
		t.Errorf("Deps.Expenses = %v, want the provider's expenses", got.Expenses)
	}
}

// Expenses resolves after Projects, as Actuals does: a provider may read the
// project directory while it is built. That it must not call it while it
// serves is the provider's own test.
func TestCompose_ExpensesProviderSeesTheProjectDirectory(t *testing.T) {
	projects := &fakeProjectDirectory{}
	built := &fakeProjectExpenses{}

	_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "beta", Expenses: func(d Deps) contracts.ProjectExpenses {
			built.projects = d.Projects
			return built
		}, Mount: staticHandler("beta")},
		Module{Name: "alpha", Projects: func(Deps) contracts.ProjectDirectory { return projects }, Mount: staticHandler("alpha")},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if built.projects != projects {
		t.Errorf("the expenses provider saw Deps.Projects = %v, want the project directory resolved before it", built.projects)
	}
}

// Two modules both declaring Expenses is a compose error naming both.
func TestCompose_DuplicateExpensesProvider_Fails(t *testing.T) {
	_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "alpha", Expenses: func(Deps) contracts.ProjectExpenses { return &fakeProjectExpenses{} }, Mount: staticHandler("alpha")},
		Module{Name: "beta", Expenses: func(Deps) contracts.ProjectExpenses { return &fakeProjectExpenses{} }, Mount: staticHandler("beta")},
	)
	if err == nil {
		t.Fatal("compose: want an error when two modules declare project expenses")
	}
	if !strings.Contains(err.Error(), "project expenses") {
		t.Errorf("error %q does not say \"project expenses\"", err)
	}
	if !strings.Contains(err.Error(), "alpha") || !strings.Contains(err.Error(), "beta") {
		t.Errorf("error %q does not name both modules", err)
	}
}

// With expenses disabled, the consumer's Deps.Expenses is nil rather than the
// disabled module's provider — which is how projects tells "expense tracking
// is off" from "nothing recorded".
func TestCompose_DisabledExpensesProvider_LeavesNil(t *testing.T) {
	var got Deps
	_, err := compose(
		Deps{Access: &fakeAccess{}, Config: &config.Config{Modules: []string{"alpha"}}},
		fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "alpha", Mount: func(d Deps) (http.Handler, error) {
			got = d
			return staticHandler("alpha")(d)
		}},
		Module{Name: "beta", Expenses: func(Deps) contracts.ProjectExpenses { return &fakeProjectExpenses{} }, Mount: staticHandler("beta")},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if got.Expenses != nil {
		t.Errorf("Deps.Expenses = %v, want nil: beta (the expenses provider) is disabled", got.Expenses)
	}
}

// A value preset on Deps.Expenses survives when no enabled module declares
// Module.Expenses: the seam modtest.WithExpenses relies on.
func TestCompose_PresetExpensesSurviveWhenNoProvider(t *testing.T) {
	preset := &fakeProjectExpenses{}
	var got Deps
	_, err := compose(Deps{Access: &fakeAccess{}, Expenses: preset}, fakeLoad(map[string]string{"alpha": alphaContract}),
		Module{Name: "alpha", Mount: func(d Deps) (http.Handler, error) {
			got = d
			return staticHandler("alpha")(d)
		}},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if got.Expenses != preset {
		t.Errorf("Deps.Expenses = %v, want the preset value to survive with no provider", got.Expenses)
	}
}

type fakeCustomerReceivables struct {
	directory contracts.CustomerDirectory // whatever Deps carried when it was built
}

func (*fakeCustomerReceivables) ReceivablesForCustomer(context.Context, int32) (contracts.CustomerReceivableTotals, error) {
	return contracts.CustomerReceivableTotals{}, nil
}

// Receivables is the seventh provider slot (contracts.CustomerReceivables)
// and resolves like the others: before any Mount runs, onto every module's
// Deps — after the customer directory, which its provider may see while it
// is built.
func TestCompose_InjectsReceivablesProvider(t *testing.T) {
	directory := &fakeDirectory{}
	receivables := &fakeCustomerReceivables{}
	var got Deps

	_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "beta", Receivables: func(d Deps) contracts.CustomerReceivables {
			receivables.directory = d.Directory
			return receivables
		}, Mount: staticHandler("beta")},
		Module{Name: "alpha", Directory: func(Deps) contracts.CustomerDirectory { return directory }, Mount: func(d Deps) (http.Handler, error) {
			got = d
			return staticHandler("alpha")(d)
		}},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if got.Receivables != receivables {
		t.Errorf("Deps.Receivables = %v, want the provider's receivables", got.Receivables)
	}
	if receivables.directory != directory {
		t.Errorf("the receivables provider saw Deps.Directory = %v, want the customer directory resolved before it", receivables.directory)
	}
}

// Two modules both declaring Receivables is a compose error naming both.
func TestCompose_DuplicateReceivablesProvider_Fails(t *testing.T) {
	_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "alpha", Receivables: func(Deps) contracts.CustomerReceivables { return &fakeCustomerReceivables{} }, Mount: staticHandler("alpha")},
		Module{Name: "beta", Receivables: func(Deps) contracts.CustomerReceivables { return &fakeCustomerReceivables{} }, Mount: staticHandler("beta")},
	)
	if err == nil {
		t.Fatal("compose: want an error when two modules declare customer receivables")
	}
	if !strings.Contains(err.Error(), "customer receivables") {
		t.Errorf("error %q does not say \"customer receivables\"", err)
	}
	if !strings.Contains(err.Error(), "alpha") || !strings.Contains(err.Error(), "beta") {
		t.Errorf("error %q does not name both modules", err)
	}
}

// With invoices disabled, the consumer's Deps.Receivables is nil rather than
// the disabled module's provider — which is how customers tells "invoicing is
// off" from "nothing is owed".
func TestCompose_DisabledReceivablesProvider_LeavesNil(t *testing.T) {
	var got Deps
	_, err := compose(
		Deps{Access: &fakeAccess{}, Config: &config.Config{Modules: []string{"alpha"}}},
		fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "alpha", Mount: func(d Deps) (http.Handler, error) {
			got = d
			return staticHandler("alpha")(d)
		}},
		Module{Name: "beta", Receivables: func(Deps) contracts.CustomerReceivables { return &fakeCustomerReceivables{} }, Mount: staticHandler("beta")},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if got.Receivables != nil {
		t.Errorf("Deps.Receivables = %v, want nil: beta (the receivables provider) is disabled", got.Receivables)
	}
}

// A value preset on Deps.Receivables survives when no enabled module declares
// Module.Receivables: the seam modtest.WithReceivables relies on.
func TestCompose_PresetReceivablesSurviveWhenNoProvider(t *testing.T) {
	preset := &fakeCustomerReceivables{}
	var got Deps
	_, err := compose(Deps{Access: &fakeAccess{}, Receivables: preset}, fakeLoad(map[string]string{"alpha": alphaContract}),
		Module{Name: "alpha", Mount: func(d Deps) (http.Handler, error) {
			got = d
			return staticHandler("alpha")(d)
		}},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if got.Receivables != preset {
		t.Errorf("Deps.Receivables = %v, want the preset value to survive with no provider", got.Receivables)
	}
}

// The two project-shaped providers are independent: a composition with only
// one of them leaves the other's slot nil, which is the "Time on, Expenses
// off" (and the reverse) installation the consumer must handle.
func TestCompose_ActualsAndExpensesAreIndependentSlots(t *testing.T) {
	var got Deps
	_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "beta", Expenses: func(Deps) contracts.ProjectExpenses { return &fakeProjectExpenses{} }, Mount: staticHandler("beta")},
		Module{Name: "alpha", Mount: func(d Deps) (http.Handler, error) {
			got = d
			return staticHandler("alpha")(d)
		}},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if got.Expenses == nil {
		t.Error("Deps.Expenses = nil, want the provider's expenses")
	}
	if got.Actuals != nil {
		t.Errorf("Deps.Actuals = %v, want nil: no module declares one here", got.Actuals)
	}
}

// Decision (task 1): the three new provider slots (Users, Products,
// Projects) resolve the same way Directory does — before any Mount runs —
// and each reaches every module's Deps, including a module that provides
// none of them.
func TestCompose_InjectsUsersProductsProjectsProviders(t *testing.T) {
	users := &fakeUserDirectory{}
	products := &fakeProductCatalog{}
	projects := &fakeProjectDirectory{}
	var got Deps

	_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{
		"alpha": alphaContract, "beta": betaContract, "gamma": gammaContract, "delta": deltaContract,
	}),
		Module{Name: "beta", Users: func(Deps) contracts.UserDirectory { return users }, Mount: staticHandler("beta")},
		Module{Name: "gamma", Products: func(Deps) contracts.ProductCatalog { return products }, Mount: staticHandler("gamma")},
		Module{Name: "delta", Projects: func(Deps) contracts.ProjectDirectory { return projects }, Mount: staticHandler("delta")},
		Module{Name: "alpha", Mount: func(d Deps) (http.Handler, error) {
			got = d
			return staticHandler("alpha")(d)
		}},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if got.Users != users {
		t.Errorf("Deps.Users = %v, want the provider's directory", got.Users)
	}
	if got.Products != products {
		t.Errorf("Deps.Products = %v, want the provider's catalog", got.Products)
	}
	if got.Projects != projects {
		t.Errorf("Deps.Projects = %v, want the provider's directory", got.Projects)
	}
}

// Two modules both declaring Users is a compose error naming both, in the
// style of TestCompose_TwoDirectoryProvidersFails.
func TestCompose_DuplicateUsersProvider_Fails(t *testing.T) {
	_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "alpha", Users: func(Deps) contracts.UserDirectory { return &fakeUserDirectory{} }, Mount: staticHandler("alpha")},
		Module{Name: "beta", Users: func(Deps) contracts.UserDirectory { return &fakeUserDirectory{} }, Mount: staticHandler("beta")},
	)
	if err == nil {
		t.Fatal("compose: want an error when two modules declare a user directory")
	}
	if !strings.Contains(err.Error(), "a user directory") {
		t.Errorf("error %q does not say \"a user directory\"", err)
	}
	if !strings.Contains(err.Error(), "alpha") || !strings.Contains(err.Error(), "beta") {
		t.Errorf("error %q does not name both modules", err)
	}
}

// Two modules both declaring Products is a compose error naming both.
func TestCompose_DuplicateProductsProvider_Fails(t *testing.T) {
	_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "alpha", Products: func(Deps) contracts.ProductCatalog { return &fakeProductCatalog{} }, Mount: staticHandler("alpha")},
		Module{Name: "beta", Products: func(Deps) contracts.ProductCatalog { return &fakeProductCatalog{} }, Mount: staticHandler("beta")},
	)
	if err == nil {
		t.Fatal("compose: want an error when two modules declare a product catalog")
	}
	if !strings.Contains(err.Error(), "a product catalog") {
		t.Errorf("error %q does not say \"a product catalog\"", err)
	}
	if !strings.Contains(err.Error(), "alpha") || !strings.Contains(err.Error(), "beta") {
		t.Errorf("error %q does not name both modules", err)
	}
}

// Two modules both declaring Projects is a compose error naming both.
func TestCompose_DuplicateProjectsProvider_Fails(t *testing.T) {
	_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "alpha", Projects: func(Deps) contracts.ProjectDirectory { return &fakeProjectDirectory{} }, Mount: staticHandler("alpha")},
		Module{Name: "beta", Projects: func(Deps) contracts.ProjectDirectory { return &fakeProjectDirectory{} }, Mount: staticHandler("beta")},
	)
	if err == nil {
		t.Fatal("compose: want an error when two modules declare a project directory")
	}
	if !strings.Contains(err.Error(), "a project directory") {
		t.Errorf("error %q does not say \"a project directory\"", err)
	}
	if !strings.Contains(err.Error(), "alpha") || !strings.Contains(err.Error(), "beta") {
		t.Errorf("error %q does not name both modules", err)
	}
}

// enabledModules filters before every provider slot is resolved, the same as
// for Directory: with the products provider excluded from Config.Modules,
// the consumer's Deps.Products is nil rather than the disabled module's
// catalog.
func TestCompose_DisabledProvider_LeavesNil(t *testing.T) {
	var got Deps
	_, err := compose(
		Deps{Access: &fakeAccess{}, Config: &config.Config{Modules: []string{"alpha"}}},
		fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "alpha", Mount: func(d Deps) (http.Handler, error) {
			got = d
			return staticHandler("alpha")(d)
		}},
		Module{Name: "beta", Products: func(Deps) contracts.ProductCatalog { return &fakeProductCatalog{} }, Mount: staticHandler("beta")},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if got.Products != nil {
		t.Errorf("Deps.Products = %v, want nil: beta (the products provider) is disabled", got.Products)
	}
}

// A value preset on Deps.Products before Compose runs survives when no
// enabled module declares Module.Products: the seam modtest.WithProducts
// relies on, mirroring WithDirectory's over Deps.Directory.
func TestCompose_PresetDepsSurviveWhenNoProvider(t *testing.T) {
	preset := &fakeProductCatalog{}
	var got Deps
	_, err := compose(Deps{Access: &fakeAccess{}, Products: preset}, fakeLoad(map[string]string{"alpha": alphaContract}),
		Module{Name: "alpha", Mount: func(d Deps) (http.Handler, error) {
			got = d
			return staticHandler("alpha")(d)
		}},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if got.Products != preset {
		t.Errorf("Deps.Products = %v, want the preset value to survive with no provider", got.Products)
	}
}

func TestDecodeError(t *testing.T) {
	write := func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"code":"invalid_request","message":"The request is invalid."}`))
	}
	handler := DecodeError(write)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/", nil)
	handler(rec, req, errors.New("column \"foo\" does not exist"))

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "does not exist") {
		t.Errorf("body echoes the error: %q", rec.Body.String())
	}
}

func TestResponseError(t *testing.T) {
	t.Run("ErrNotImplemented", func(t *testing.T) {
		rec := httptest.NewRecorder()
		ResponseError()(rec, httptest.NewRequest(http.MethodGet, "/", nil), ErrNotImplemented)
		if rec.Code != http.StatusNotImplemented {
			t.Errorf("status = %d, want 501", rec.Code)
		}
	})

	t.Run("wrapped ErrNotImplemented", func(t *testing.T) {
		rec := httptest.NewRecorder()
		ResponseError()(rec, httptest.NewRequest(http.MethodGet, "/", nil), fmt.Errorf("handler getX: %w", ErrNotImplemented))
		if rec.Code != http.StatusNotImplemented {
			t.Errorf("status = %d, want 501", rec.Code)
		}
	})

	t.Run("any other error is a 500 that never echoes it", func(t *testing.T) {
		rec := httptest.NewRecorder()
		ResponseError()(rec, httptest.NewRequest(http.MethodGet, "/", nil), errors.New("column \"foo\" does not exist"))
		if rec.Code != http.StatusInternalServerError {
			t.Errorf("status = %d, want 500", rec.Code)
		}
		if strings.Contains(rec.Body.String(), "does not exist") {
			t.Errorf("body echoes the error: %q", rec.Body.String())
		}
	})
}

// fakeReferenceHolder is a contracts.CustomerReferenceHolder with only a name,
// so a test can tell whose holder landed where. It is never called: Compose
// collects holders, and only the module that merges customers calls them.
type fakeReferenceHolder struct{ name string }

func (*fakeReferenceHolder) RepointCustomer(context.Context, pgx.Tx, int32, int32) ([]contracts.RepointedReferences, error) {
	return nil, nil
}

// Customer reference holders are the many-provider slot (customers merge design
// D1): unlike Directory, every enabled module may declare one, and Compose
// collects them all, in the order the modules were given — the order the merge
// calls them in, the same on every run. Every module's Mount sees the one list:
// a provider's own, and one that provides nothing.
func TestCompose_CollectsEveryCustomerReferenceHolderInModuleOrder(t *testing.T) {
	alpha, gamma := &fakeReferenceHolder{name: "alpha"}, &fakeReferenceHolder{name: "gamma"}
	var inAlpha, inBeta []contracts.CustomerReferenceHolder

	_, err := compose(Deps{Access: &fakeAccess{}},
		fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract, "gamma": gammaContract}),
		Module{
			Name:               "alpha",
			CustomerReferences: func(Deps) contracts.CustomerReferenceHolder { return alpha },
			Mount: func(d Deps) (http.Handler, error) {
				inAlpha = d.CustomerReferenceHolders
				return staticHandler("alpha")(d)
			},
		},
		Module{Name: "beta", Mount: func(d Deps) (http.Handler, error) {
			inBeta = d.CustomerReferenceHolders
			return staticHandler("beta")(d)
		}},
		Module{
			Name:               "gamma",
			CustomerReferences: func(Deps) contracts.CustomerReferenceHolder { return gamma },
			Mount:              staticHandler("gamma"),
		},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	want := []contracts.CustomerReferenceHolder{alpha, gamma}
	if !slices.Equal(inAlpha, want) {
		t.Errorf("alpha's Deps.CustomerReferenceHolders = %v, want alpha's then gamma's", inAlpha)
	}
	if !slices.Equal(inBeta, want) {
		t.Errorf("beta's Deps.CustomerReferenceHolders = %v, want alpha's then gamma's", inBeta)
	}
}

// A module MODULES leaves out still contributes its holder, unlike its
// directory: every schema is migrated whatever MODULES says, so a merge must
// re-point a disabled module's rows too (customers merge design D1). The
// holder reaches the enabled modules' Deps, in the order the modules were
// given.
func TestCompose_DisabledModuleStillContributesItsCustomerReferenceHolder(t *testing.T) {
	var got []contracts.CustomerReferenceHolder
	beta := &fakeReferenceHolder{name: "beta"}
	gamma := &fakeReferenceHolder{name: "gamma"}

	_, err := compose(
		Deps{Access: &fakeAccess{}, Config: &config.Config{Modules: []string{"alpha", "gamma"}}},
		fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract, "gamma": gammaContract}),
		Module{Name: "alpha", Mount: func(d Deps) (http.Handler, error) {
			got = d.CustomerReferenceHolders
			return staticHandler("alpha")(d)
		}},
		Module{
			Name:               "beta",
			CustomerReferences: func(Deps) contracts.CustomerReferenceHolder { return beta },
			Mount:              staticHandler("beta"),
		},
		Module{
			Name:               "gamma",
			CustomerReferences: func(Deps) contracts.CustomerReferenceHolder { return gamma },
			Mount:              staticHandler("gamma"),
		},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if want := []contracts.CustomerReferenceHolder{beta, gamma}; !slices.Equal(got, want) {
		t.Errorf("Deps.CustomerReferenceHolders = %v, want beta's (disabled) then gamma's", got)
	}
}

// With no holder anywhere the slice stays nil rather than becoming an empty
// one Compose invented.
func TestCompose_NoCustomerReferenceHolderLeavesTheSliceNil(t *testing.T) {
	got := []contracts.CustomerReferenceHolder{&fakeReferenceHolder{}} // non-nil, so a no-op is caught

	_, err := compose(
		Deps{Access: &fakeAccess{}, Config: &config.Config{Modules: []string{"alpha"}}},
		fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "alpha", Mount: func(d Deps) (http.Handler, error) {
			got = d.CustomerReferenceHolders
			return staticHandler("alpha")(d)
		}},
		Module{Name: "beta", Mount: staticHandler("beta")},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if got != nil {
		t.Errorf("Deps.CustomerReferenceHolders = %v, want nil: no module declares a holder", got)
	}
}

// Holders a caller preset on Deps — modtest.WithCustomerReferenceHolders' seam —
// survive Compose and come first, and Compose appends the composed modules'
// own to a copy: the caller's backing array is never written through.
func TestCompose_PresetCustomerReferenceHoldersComeFirstAndAreNotWrittenThrough(t *testing.T) {
	preset := &fakeReferenceHolder{name: "preset"}
	own := &fakeReferenceHolder{name: "alpha"}
	presetList := make([]contracts.CustomerReferenceHolder, 1, 4)
	presetList[0] = preset
	var got []contracts.CustomerReferenceHolder

	_, err := compose(Deps{Access: &fakeAccess{}, CustomerReferenceHolders: presetList},
		fakeLoad(map[string]string{"alpha": alphaContract}),
		Module{
			Name:               "alpha",
			CustomerReferences: func(Deps) contracts.CustomerReferenceHolder { return own },
			Mount: func(d Deps) (http.Handler, error) {
				got = d.CustomerReferenceHolders
				return staticHandler("alpha")(d)
			},
		},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if want := []contracts.CustomerReferenceHolder{preset, own}; !slices.Equal(got, want) {
		t.Errorf("Deps.CustomerReferenceHolders = %v, want the preset then alpha's", got)
	}
	if spare := presetList[:2]; spare[1] != nil {
		t.Errorf("Compose wrote %v into the caller's own backing array", spare[1])
	}
}

// fakePersonalData is a contracts.CustomerPersonalData with only a name, so a
// test can tell whose landed where. It is never called: Compose collects, and
// only the customers module calls.
type fakePersonalData struct{ name string }

func (*fakePersonalData) ExportCustomerData(context.Context, int32) (any, error) { return nil, nil }

func (*fakePersonalData) EraseCustomerData(context.Context, pgx.Tx, int32) ([]contracts.ErasedData, error) {
	return nil, nil
}

// Customer personal data is the second many-provider slot (customers GDPR
// design D2): every module given may declare one, Compose collects them all in
// the order given, and each is filed under its module's name — the export's
// key for that module's section. Every module's Mount sees the one list.
func TestCompose_CollectsEveryModulesCustomerPersonalDataUnderItsName(t *testing.T) {
	alpha, gamma := &fakePersonalData{name: "alpha"}, &fakePersonalData{name: "gamma"}
	var inAlpha, inBeta []contracts.CustomerPersonalDataHolder

	_, err := compose(Deps{Access: &fakeAccess{}},
		fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract, "gamma": gammaContract}),
		Module{
			Name:                 "alpha",
			CustomerPersonalData: func(Deps) contracts.CustomerPersonalData { return alpha },
			Mount: func(d Deps) (http.Handler, error) {
				inAlpha = d.CustomerPersonalData
				return staticHandler("alpha")(d)
			},
		},
		Module{Name: "beta", Mount: func(d Deps) (http.Handler, error) {
			inBeta = d.CustomerPersonalData
			return staticHandler("beta")(d)
		}},
		Module{
			Name:                 "gamma",
			CustomerPersonalData: func(Deps) contracts.CustomerPersonalData { return gamma },
			Mount:                staticHandler("gamma"),
		},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	want := []contracts.CustomerPersonalDataHolder{{Module: "alpha", Data: alpha}, {Module: "gamma", Data: gamma}}
	if !slices.Equal(inAlpha, want) {
		t.Errorf("alpha's Deps.CustomerPersonalData = %v, want alpha's then gamma's", inAlpha)
	}
	if !slices.Equal(inBeta, want) {
		t.Errorf("beta's Deps.CustomerPersonalData = %v, want alpha's then gamma's", inBeta)
	}
}

// A module MODULES leaves out still contributes, for the holders' reason: its
// schema is migrated and still holds what it held about a person, and an
// anonymisation that skipped it would leave that behind for good.
func TestCompose_DisabledModuleStillContributesItsCustomerPersonalData(t *testing.T) {
	var got []contracts.CustomerPersonalDataHolder
	beta := &fakePersonalData{name: "beta"}

	_, err := compose(
		Deps{Access: &fakeAccess{}, Config: &config.Config{Modules: []string{"alpha"}}},
		fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "alpha", Mount: func(d Deps) (http.Handler, error) {
			got = d.CustomerPersonalData
			return staticHandler("alpha")(d)
		}},
		Module{
			Name:                 "beta",
			CustomerPersonalData: func(Deps) contracts.CustomerPersonalData { return beta },
			Mount:                staticHandler("beta"),
		},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if want := []contracts.CustomerPersonalDataHolder{{Module: "beta", Data: beta}}; !slices.Equal(got, want) {
		t.Errorf("Deps.CustomerPersonalData = %v, want beta's, disabled or not", got)
	}
}

// With nothing declared anywhere the slice stays nil.
func TestCompose_NoCustomerPersonalDataLeavesTheSliceNil(t *testing.T) {
	got := []contracts.CustomerPersonalDataHolder{{Module: "stale"}} // non-nil, so a no-op is caught

	_, err := compose(Deps{Access: &fakeAccess{}},
		fakeLoad(map[string]string{"alpha": alphaContract}),
		Module{Name: "alpha", Mount: func(d Deps) (http.Handler, error) {
			got = d.CustomerPersonalData
			return staticHandler("alpha")(d)
		}},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if got != nil {
		t.Errorf("Deps.CustomerPersonalData = %v, want nil: no module declares any", got)
	}
}

// What a caller preset — modtest.WithCustomerPersonalData's seam — survives
// and comes first, and Compose appends to a copy.
func TestCompose_PresetCustomerPersonalDataComesFirstAndIsNotWrittenThrough(t *testing.T) {
	preset := contracts.CustomerPersonalDataHolder{Module: "preset", Data: &fakePersonalData{name: "preset"}}
	own := &fakePersonalData{name: "alpha"}
	presetList := make([]contracts.CustomerPersonalDataHolder, 1, 4)
	presetList[0] = preset
	var got []contracts.CustomerPersonalDataHolder

	_, err := compose(Deps{Access: &fakeAccess{}, CustomerPersonalData: presetList},
		fakeLoad(map[string]string{"alpha": alphaContract}),
		Module{
			Name:                 "alpha",
			CustomerPersonalData: func(Deps) contracts.CustomerPersonalData { return own },
			Mount: func(d Deps) (http.Handler, error) {
				got = d.CustomerPersonalData
				return staticHandler("alpha")(d)
			},
		},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if want := []contracts.CustomerPersonalDataHolder{preset, {Module: "alpha", Data: own}}; !slices.Equal(got, want) {
		t.Errorf("Deps.CustomerPersonalData = %v, want the preset then alpha's", got)
	}
	if spare := presetList[:2]; spare[1] != (contracts.CustomerPersonalDataHolder{}) {
		t.Errorf("Compose wrote %v into the caller's own backing array", spare[1])
	}
}

// fakeInvoicedWork is a contracts.InvoicedWorkHolder with a name and the kinds
// it claims, so a test can tell whose holder landed where. It is never called:
// Compose collects holders, and only the invoices issue calls them.
type fakeInvoicedWork struct {
	name  string
	kinds []contracts.WorkSourceKind
}

func (f *fakeInvoicedWork) Kinds() []contracts.WorkSourceKind { return f.kinds }

func (*fakeInvoicedWork) MarkInvoiced(context.Context, pgx.Tx, contracts.InvoiceRef, []contracts.WorkSource) error {
	return nil
}

func (*fakeInvoicedWork) ReleaseInvoiced(context.Context, pgx.Tx, contracts.InvoiceRef, []contracts.WorkSource) error {
	return nil
}

type fakeBillableHours struct{ projects contracts.ProjectDirectory }

func (*fakeBillableHours) BillableHours(context.Context, contracts.BillableRequest) (contracts.BillableHoursPage, error) {
	return contracts.BillableHoursPage{}, nil
}

type fakeBillableExpenses struct{}

func (*fakeBillableExpenses) BillableExpenses(context.Context, contracts.BillableRequest) (contracts.BillableExpensesPage, error) {
	return contracts.BillableExpensesPage{}, nil
}

type fakeBillableMilestones struct{ projects contracts.ProjectDirectory }

func (*fakeBillableMilestones) BillableMilestones(context.Context, contracts.BillableRequest) (contracts.BillableMilestonesPage, error) {
	return contracts.BillableMilestonesPage{}, nil
}

// The invoiced-work holders are a many-provider slot (rule 10): every module
// given contributes its holder, a disabled one included — its schema is
// migrated whatever MODULES says, so an issue must still stamp its rows and a
// credit note still release them. They follow whatever a caller preset, in the
// order the modules were given, and every module's Mount sees the one list.
func TestCompose_InvoicedWorkIsCollectedFromEveryModuleGiven(t *testing.T) {
	preset := &fakeInvoicedWork{name: "preset"}
	alpha := &fakeInvoicedWork{name: "alpha", kinds: []contracts.WorkSourceKind{contracts.WorkSourceHours}}
	beta := &fakeInvoicedWork{name: "beta", kinds: []contracts.WorkSourceKind{contracts.WorkSourceExpense}}
	presetList := make([]contracts.InvoicedWorkHolder, 1, 4)
	presetList[0] = preset
	var got []contracts.InvoicedWorkHolder

	_, err := compose(
		Deps{Access: &fakeAccess{}, Config: &config.Config{Modules: []string{"alpha"}}, InvoicedWork: presetList},
		fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{
			Name:         "alpha",
			InvoicedWork: func(Deps) contracts.InvoicedWorkHolder { return alpha },
			Mount: func(d Deps) (http.Handler, error) {
				got = d.InvoicedWork
				return staticHandler("alpha")(d)
			},
		},
		Module{
			Name:         "beta",
			InvoicedWork: func(Deps) contracts.InvoicedWorkHolder { return beta },
			Mount:        staticHandler("beta"),
		},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if want := []contracts.InvoicedWorkHolder{preset, alpha, beta}; !slices.Equal(got, want) {
		t.Errorf("Deps.InvoicedWork = %v, want the preset, alpha's, then beta's (disabled)", got)
	}
	if spare := presetList[:2]; spare[1] != nil {
		t.Errorf("Compose wrote %v into the caller's own backing array", spare[1])
	}
}

// One kind has one holder: two claiming it would leave the issue no way to
// know whose rows a source names. Compose refuses, naming the kind and both
// modules — a disabled module's claim counts, since its holder is collected.
func TestCompose_RefusesAKindClaimedTwice(t *testing.T) {
	_, err := compose(
		Deps{Access: &fakeAccess{}, Config: &config.Config{Modules: []string{"alpha"}}},
		fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "alpha", Mount: staticHandler("alpha"), InvoicedWork: func(Deps) contracts.InvoicedWorkHolder {
			return &fakeInvoicedWork{name: "alpha", kinds: []contracts.WorkSourceKind{contracts.WorkSourceHours}}
		}},
		Module{Name: "beta", Mount: staticHandler("beta"), InvoicedWork: func(Deps) contracts.InvoicedWorkHolder {
			return &fakeInvoicedWork{name: "beta", kinds: []contracts.WorkSourceKind{contracts.WorkSourceExpense, contracts.WorkSourceHours}}
		}},
	)
	if err == nil {
		t.Fatal("compose: want an error when two modules both stamp time.entry")
	}
	if want := `module: two modules both stamp "time.entry": alpha, beta`; err.Error() != want {
		t.Errorf("error = %q, want %q", err, want)
	}
}

// A holder preset on Deps claims its kinds before any module's: a module
// claiming one of them is refused, the preset named as Deps.InvoicedWork —
// the issue would otherwise hand one kind's sources to two holders. A nil
// preset entry claims nothing and is dropped from the slot.
func TestCompose_RefusesAKindAPresetHolderClaims(t *testing.T) {
	preset := &fakeInvoicedWork{name: "preset", kinds: []contracts.WorkSourceKind{contracts.WorkSourceHours}}
	_, err := compose(
		Deps{Access: &fakeAccess{}, Config: &config.Config{Modules: []string{"alpha"}},
			InvoicedWork: []contracts.InvoicedWorkHolder{nil, preset}},
		fakeLoad(map[string]string{"alpha": alphaContract}),
		Module{Name: "alpha", Mount: staticHandler("alpha"), InvoicedWork: func(Deps) contracts.InvoicedWorkHolder {
			return &fakeInvoicedWork{name: "alpha", kinds: []contracts.WorkSourceKind{contracts.WorkSourceHours}}
		}},
	)
	if want := `module: two modules both stamp "time.entry": Deps.InvoicedWork, alpha`; err == nil || err.Error() != want {
		t.Errorf("error = %v, want %q", err, want)
	}

	alpha := &fakeInvoicedWork{name: "alpha", kinds: []contracts.WorkSourceKind{contracts.WorkSourceExpense}}
	var got []contracts.InvoicedWorkHolder
	_, err = compose(
		Deps{Access: &fakeAccess{}, Config: &config.Config{Modules: []string{"alpha"}},
			InvoicedWork: []contracts.InvoicedWorkHolder{nil, preset}},
		fakeLoad(map[string]string{"alpha": alphaContract}),
		Module{Name: "alpha", InvoicedWork: func(Deps) contracts.InvoicedWorkHolder { return alpha },
			Mount: func(d Deps) (http.Handler, error) {
				got = d.InvoicedWork
				return staticHandler("alpha")(d)
			}},
	)
	if err != nil {
		t.Fatalf("compose with a nil preset and disjoint kinds: %v", err)
	}
	if want := []contracts.InvoicedWorkHolder{preset, alpha}; !slices.Equal(got, want) {
		t.Errorf("Deps.InvoicedWork = %v, want the preset then alpha's, the nil dropped: the issue calls Kinds on every one", got)
	}
}

// Each billable read is a single-provider slot, like ProjectActuals: two
// enabled modules declaring one is a compose error naming both.
func TestCompose_RefusesTwoProvidersOfEachBillableRead(t *testing.T) {
	cases := []struct {
		what    string
		declare func(*Module)
	}{
		{"billable hours", func(m *Module) {
			m.BillableHours = func(Deps) contracts.BillableHours { return &fakeBillableHours{} }
		}},
		{"billable expenses", func(m *Module) {
			m.BillableExpenses = func(Deps) contracts.BillableExpenses { return &fakeBillableExpenses{} }
		}},
		{"billable milestones", func(m *Module) {
			m.BillableMilestones = func(Deps) contracts.BillableMilestones { return &fakeBillableMilestones{} }
		}},
	}
	for _, tc := range cases {
		t.Run(tc.what, func(t *testing.T) {
			alpha := Module{Name: "alpha", Mount: staticHandler("alpha")}
			beta := Module{Name: "beta", Mount: staticHandler("beta")}
			tc.declare(&alpha)
			tc.declare(&beta)
			_, err := compose(Deps{Access: &fakeAccess{}},
				fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}), alpha, beta)
			if err == nil {
				t.Fatalf("compose: want an error when two modules declare %s", tc.what)
			}
			if !strings.Contains(err.Error(), tc.what) {
				t.Errorf("error %q does not say %q", err, tc.what)
			}
			if !strings.Contains(err.Error(), "alpha") || !strings.Contains(err.Error(), "beta") {
				t.Errorf("error %q does not name both modules", err)
			}
		})
	}
}

// The billable reads are ordinary optional slots: an enabled provider fills
// them on every module's Deps — built after Projects, so its constructor may
// read the project directory — and a disabled one leaves them nil, which
// Invoices reads as "that kind of work is off".
func TestCompose_BillableReadsComeOnlyFromEnabledModules(t *testing.T) {
	projects := &fakeProjectDirectory{}
	hours, expenses, milestones := &fakeBillableHours{}, &fakeBillableExpenses{}, &fakeBillableMilestones{}
	var got Deps

	_, err := compose(
		Deps{Access: &fakeAccess{}, Config: &config.Config{Modules: []string{"alpha", "beta", "gamma"}}},
		fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract, "gamma": gammaContract, "delta": deltaContract}),
		Module{Name: "alpha", Mount: func(d Deps) (http.Handler, error) {
			got = d
			return staticHandler("alpha")(d)
		}},
		Module{Name: "beta", Mount: staticHandler("beta"),
			BillableHours: func(d Deps) contracts.BillableHours {
				hours.projects = d.Projects
				return hours
			},
			BillableMilestones: func(d Deps) contracts.BillableMilestones {
				milestones.projects = d.Projects
				return milestones
			},
		},
		Module{Name: "gamma", Mount: staticHandler("gamma"), Projects: func(Deps) contracts.ProjectDirectory { return projects }},
		// delta is not enabled: its provider must never reach anyone's Deps.
		Module{Name: "delta", Mount: staticHandler("delta"),
			BillableExpenses: func(Deps) contracts.BillableExpenses { return expenses },
		},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if got.BillableHours != hours || got.BillableMilestones != milestones {
		t.Errorf("Deps.BillableHours, BillableMilestones = %v, %v; want beta's providers", got.BillableHours, got.BillableMilestones)
	}
	if got.BillableExpenses != nil {
		t.Errorf("Deps.BillableExpenses = %v, want nil: delta, its provider, is disabled", got.BillableExpenses)
	}
	if hours.projects != projects || milestones.projects != projects {
		t.Error("a billable provider was built before the project directory was resolved")
	}
}

// recordingReferenceHolder and recordingPersonalData record, into one shared
// log, the order a merge-shaped walk over the composed slot calls them in.
type recordingReferenceHolder struct {
	name string
	log  *[]string
}

func (h *recordingReferenceHolder) RepointCustomer(context.Context, pgx.Tx, int32, int32) ([]contracts.RepointedReferences, error) {
	*h.log = append(*h.log, h.name)
	return nil, nil
}

type recordingPersonalData struct {
	name string
	log  *[]string
}

func (*recordingPersonalData) ExportCustomerData(context.Context, int32) (any, error) {
	return nil, nil
}

func (p *recordingPersonalData) EraseCustomerData(context.Context, pgx.Tx, int32) ([]contracts.ErasedData, error) {
	*p.log = append(*p.log, p.name)
	return nil, nil
}

// partitionModules are four modules given as [holderA, plain1, holderB,
// plain2]: alpha and gamma provide invoiced work, beta and delta do not, and
// all four hold customer references and personal data that record when
// they are called.
func partitionModules(log *[]string, mount func(string) func(Deps) (http.Handler, error)) []Module {
	mods := make([]Module, 0, 4)
	for _, m := range []struct {
		name   string
		holder bool
	}{{"alpha", true}, {"beta", false}, {"gamma", true}, {"delta", false}} {
		mod := Module{
			Name:  m.name,
			Mount: mount(m.name),
			CustomerReferences: func(Deps) contracts.CustomerReferenceHolder {
				return &recordingReferenceHolder{name: m.name, log: log}
			},
			CustomerPersonalData: func(Deps) contracts.CustomerPersonalData {
				return &recordingPersonalData{name: m.name, log: log}
			},
		}
		if m.holder {
			kind := contracts.WorkSourceHours
			if m.name == "gamma" {
				kind = contracts.WorkSourceMilestone
			}
			mod.InvoicedWork = func(Deps) contracts.InvoicedWorkHolder {
				return &fakeInvoicedWork{name: m.name, kinds: []contracts.WorkSourceKind{kind}}
			}
		}
		mods = append(mods, mod)
	}
	return mods
}

var partitionContracts = map[string]string{
	"alpha": alphaContract, "beta": betaContract, "gamma": gammaContract, "delta": deltaContract,
}

// The merge locks the invoices documents before any project row only because
// Compose hands it the invoiced-work providers' reference holders after every
// other module's (rule 10's lock order): a stable partition, each side in the
// order given.
func TestCompose_InvoicedWorkProvidersReferencesComeLast(t *testing.T) {
	var log []string
	var got []contracts.CustomerReferenceHolder
	mount := func(name string) func(Deps) (http.Handler, error) {
		return func(d Deps) (http.Handler, error) {
			got = d.CustomerReferenceHolders
			return staticHandler(name)(d)
		}
	}
	_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(partitionContracts), partitionModules(&log, mount)...)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	for _, holder := range got { // the merge's own loop
		if _, err := holder.RepointCustomer(context.Background(), nil, 1, 2); err != nil {
			t.Fatal(err)
		}
	}
	if want := []string{"beta", "delta", "alpha", "gamma"}; !slices.Equal(log, want) {
		t.Errorf("the merge walked the holders as %v, want %v", log, want)
	}
}

// Personal data is partitioned the same way, so no later erase that writes a
// source row can invert the order either.
func TestCompose_PersonalDataIsPartitionedTheSameWay(t *testing.T) {
	var log []string
	var got []contracts.CustomerPersonalDataHolder
	mount := func(name string) func(Deps) (http.Handler, error) {
		return func(d Deps) (http.Handler, error) {
			got = d.CustomerPersonalData
			return staticHandler(name)(d)
		}
	}
	_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(partitionContracts), partitionModules(&log, mount)...)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	var names []string
	for _, holder := range got {
		names = append(names, holder.Module)
		if _, err := holder.Data.EraseCustomerData(context.Background(), nil, 1); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"beta", "delta", "alpha", "gamma"}
	if !slices.Equal(names, want) {
		t.Errorf("Deps.CustomerPersonalData modules = %v, want %v", names, want)
	}
	if !slices.Equal(log, want) {
		t.Errorf("the anonymisation walked the data as %v, want %v", log, want)
	}
}

// The Accounts slot (contracts.AccountProvisioning) resolves the way Users
// does — before any Mount runs, after Users, so its provider may read
// deps.Users while it is built — and reaches every module's Deps, a module
// providing none included.
func TestCompose_InjectsTheAccountsProviderAfterUsers(t *testing.T) {
	users := &fakeUserDirectory{}
	accounts := &fakeAccounts{name: "beta"}
	var sawUsers contracts.UserDirectory
	var got Deps
	_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "beta", Users: func(Deps) contracts.UserDirectory { return users },
			Accounts: func(d Deps) contracts.AccountProvisioning {
				sawUsers = d.Users
				return accounts
			}, Mount: staticHandler("beta")},
		Module{Name: "alpha", Mount: func(d Deps) (http.Handler, error) {
			got = d
			return staticHandler("alpha")(d)
		}},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if got.Accounts != accounts {
		t.Errorf("Deps.Accounts = %v, want the provider's", got.Accounts)
	}
	if sawUsers != users {
		t.Errorf("the accounts provider saw Deps.Users = %v, want the user directory resolved first", sawUsers)
	}
}

// Two modules both declaring Accounts is a compose error naming both.
func TestCompose_DuplicateAccountsProvider_Fails(t *testing.T) {
	provide := func(Deps) contracts.AccountProvisioning { return &fakeAccounts{} }
	_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "alpha", Accounts: provide, Mount: staticHandler("alpha")},
		Module{Name: "beta", Accounts: provide, Mount: staticHandler("beta")},
	)
	if err == nil || !strings.Contains(err.Error(), "account provisioning") ||
		!strings.Contains(err.Error(), "alpha") || !strings.Contains(err.Error(), "beta") {
		t.Errorf("compose = %v, want an error naming account provisioning, alpha and beta", err)
	}
}

// A disabled provider fills no slot: Deps.Accounts stays nil, which a
// consumer answers as "accounts are unavailable".
func TestCompose_DisabledAccountsProvider_LeavesNil(t *testing.T) {
	var got Deps
	_, err := compose(
		Deps{Access: &fakeAccess{}, Config: &config.Config{Modules: []string{"alpha"}}},
		fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "alpha", Mount: func(d Deps) (http.Handler, error) {
			got = d
			return staticHandler("alpha")(d)
		}},
		Module{Name: "beta", Accounts: func(Deps) contracts.AccountProvisioning { return &fakeAccounts{} }, Mount: staticHandler("beta")},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if got.Accounts != nil {
		t.Errorf("Deps.Accounts = %v, want nil: beta (the provider) is disabled", got.Accounts)
	}
}

// fakeSSOConnections is a contracts.SSOConnections that answers nothing:
// the slot's tests only need a distinct value to assert on.
type fakeSSOConnections struct{}

func (*fakeSSOConnections) Unconnected(context.Context, int) ([]contracts.ConnectCandidate, error) {
	return nil, nil
}

func (*fakeSSOConnections) KeyHolders(context.Context, []contracts.DirectoryKey) ([]contracts.KeyHolder, error) {
	return nil, nil
}

// The SSOConnections slot (contracts.SSOConnections) resolves the way
// Accounts does — before any Mount runs, after Users, so its provider may
// read deps.Users while it is built — and reaches every module's Deps, a
// module providing none included.
func TestCompose_InjectsTheSSOConnectionsProviderAfterUsers(t *testing.T) {
	users := &fakeUserDirectory{}
	connections := &fakeSSOConnections{}
	var sawUsers contracts.UserDirectory
	var got Deps
	_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "beta", Users: func(Deps) contracts.UserDirectory { return users },
			SSOConnections: func(d Deps) contracts.SSOConnections {
				sawUsers = d.Users
				return connections
			}, Mount: staticHandler("beta")},
		Module{Name: "alpha", Mount: func(d Deps) (http.Handler, error) {
			got = d
			return staticHandler("alpha")(d)
		}},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if got.SSOConnections != connections {
		t.Errorf("Deps.SSOConnections = %v, want the provider's", got.SSOConnections)
	}
	if sawUsers != users {
		t.Errorf("the SSO connections provider saw Deps.Users = %v, want the user directory resolved first", sawUsers)
	}
}

// Two modules both declaring SSOConnections is a compose error naming both.
func TestCompose_DuplicateSSOConnectionsProvider_Fails(t *testing.T) {
	provide := func(Deps) contracts.SSOConnections { return &fakeSSOConnections{} }
	_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "alpha", SSOConnections: provide, Mount: staticHandler("alpha")},
		Module{Name: "beta", SSOConnections: provide, Mount: staticHandler("beta")},
	)
	if err == nil || !strings.Contains(err.Error(), "SSO connections") ||
		!strings.Contains(err.Error(), "alpha") || !strings.Contains(err.Error(), "beta") {
		t.Errorf("compose = %v, want an error naming SSO connections, alpha and beta", err)
	}
}

// fakeCalendarSource is a contracts.CalendarSource that answers nothing:
// these tests only need distinct values to collect and assert on, and what
// Deps carried when each was built.
type fakeCalendarSource struct {
	name     string
	calendar contracts.BusinessCalendar // whatever Deps carried when it was built
}

func (f *fakeCalendarSource) CalendarKinds() []contracts.CalendarKind {
	return []contracts.CalendarKind{{Key: f.name + ".thing", Module: f.name}}
}

func (*fakeCalendarSource) CalendarItems(context.Context, contracts.CalendarQuery) ([]contracts.CalendarItem, error) {
	return nil, nil
}

// Calendar sources are the fourth many-provider slot (calendar design D1) and
// the first collected from the enabled modules only: an enabled module's
// source reaches every Mount, a disabled one's does not, the order is the
// modules' own, a nil source is dropped, and a preset list is kept ahead of
// them without being written through.
func TestCompose_CollectsCalendarSourcesFromEnabledModulesOnly(t *testing.T) {
	alpha := &fakeCalendarSource{name: "alpha"}
	gamma := &fakeCalendarSource{name: "gamma"}
	disabled := &fakeCalendarSource{name: "beta"}
	preset := &fakeCalendarSource{name: "preset"}
	presetList := []contracts.CalendarSource{preset}
	var got Deps
	_, err := compose(
		Deps{Access: &fakeAccess{}, Config: &config.Config{Modules: []string{"alpha", "gamma", "delta"}}, CalendarSources: presetList},
		fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract, "gamma": gammaContract, "delta": deltaContract}),
		Module{Name: "alpha", CalendarSource: func(Deps) contracts.CalendarSource { return alpha }, Mount: func(d Deps) (http.Handler, error) {
			got = d
			return staticHandler("alpha")(d)
		}},
		Module{Name: "beta", CalendarSource: func(Deps) contracts.CalendarSource { return disabled }, Mount: staticHandler("beta")},
		Module{Name: "gamma", CalendarSource: func(Deps) contracts.CalendarSource { return gamma }, Mount: staticHandler("gamma")},
		Module{Name: "delta", CalendarSource: func(Deps) contracts.CalendarSource { return nil }, Mount: staticHandler("delta")},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if want := []contracts.CalendarSource{preset, alpha, gamma}; !slices.Equal(got.CalendarSources, want) {
		t.Errorf("Deps.CalendarSources = %v, want the preset, then alpha and gamma (beta is disabled, delta's is nil)", got.CalendarSources)
	}
	if len(presetList) != 1 || cap(presetList) != 1 {
		t.Errorf("the preset list was written through: %v", presetList)
	}
}

// A calendar source is built after every single-provider slot is resolved,
// so a provider may read the business calendar while it is built.
func TestCompose_CalendarSourceSeesTheBusinessCalendar(t *testing.T) {
	var built *fakeCalendarSource
	_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "alpha", Calendar: func(Deps) contracts.BusinessCalendar { return fakeBusinessCalendar{} }, Mount: staticHandler("alpha")},
		Module{Name: "beta", CalendarSource: func(d Deps) contracts.CalendarSource {
			built = &fakeCalendarSource{name: "beta", calendar: d.Calendar}
			return built
		}, Mount: staticHandler("beta")},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if built == nil || built.calendar == nil {
		t.Errorf("the calendar source was built without Deps.Calendar; want the business calendar resolved before it")
	}
}

// fakeBusinessCalendar is a contracts.BusinessCalendar on UTC.
type fakeBusinessCalendar struct{}

func (fakeBusinessCalendar) Zone(context.Context) (*time.Location, error) { return time.UTC, nil }

func (fakeBusinessCalendar) Today(_ context.Context, now time.Time) (time.Time, error) {
	return now.UTC().Truncate(24 * time.Hour), nil
}

func (fakeBusinessCalendar) Day(_ context.Context, t time.Time) (time.Time, error) {
	return t.UTC().Truncate(24 * time.Hour), nil
}

// fakeWorkforce is a contracts.Workforce that answers nothing: these tests
// only need a distinct value to assert on, and what Deps carried when it was
// built.
type fakeWorkforce struct {
	name     string
	calendar contracts.BusinessCalendar // whatever Deps carried when it was built
}

func (*fakeWorkforce) Competences(context.Context) ([]contracts.CompetenceEntry, error) {
	return nil, nil
}

func (*fakeWorkforce) HeldCompetences(context.Context, time.Time, []int64) (map[int64][]contracts.HeldCompetence, error) {
	return nil, nil
}

// The Workforce slot (contracts.Workforce, staff competence design S15) is a
// sole-provider slot, resolved before any Mount runs and after the business
// calendar, so its provider may read deps.Calendar while it is built; it
// reaches every module's Deps, a module providing none included. Two
// enabled providers are a compose error naming both, and a disabled one
// leaves the slot nil.
func TestCompose_ResolvesTheWorkforceSlot(t *testing.T) {
	specs := map[string]string{"alpha": alphaContract, "beta": betaContract}
	t.Run("resolved after the calendar", func(t *testing.T) {
		var built *fakeWorkforce
		var got Deps
		_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(specs),
			Module{Name: "beta", Workforce: func(d Deps) contracts.Workforce {
				built = &fakeWorkforce{name: "beta", calendar: d.Calendar}
				return built
			}, Mount: staticHandler("beta")},
			Module{Name: "alpha", Calendar: func(Deps) contracts.BusinessCalendar { return fakeBusinessCalendar{} },
				Mount: func(d Deps) (http.Handler, error) {
					got = d
					return staticHandler("alpha")(d)
				}},
		)
		if err != nil {
			t.Fatalf("compose: %v", err)
		}
		if built == nil || got.Workforce != built {
			t.Errorf("Deps.Workforce = %v, want the provider's", got.Workforce)
		}
		if built != nil && built.calendar == nil {
			t.Errorf("the workforce provider was built without Deps.Calendar; want the business calendar resolved before it")
		}
	})
	t.Run("two providers", func(t *testing.T) {
		provide := func(Deps) contracts.Workforce { return &fakeWorkforce{} }
		_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(specs),
			Module{Name: "alpha", Workforce: provide, Mount: staticHandler("alpha")},
			Module{Name: "beta", Workforce: provide, Mount: staticHandler("beta")},
		)
		if err == nil || !strings.Contains(err.Error(), "a workforce directory") ||
			!strings.Contains(err.Error(), "alpha") || !strings.Contains(err.Error(), "beta") {
			t.Errorf("compose = %v, want an error naming a workforce directory, alpha and beta", err)
		}
	})
	t.Run("disabled provider", func(t *testing.T) {
		var got Deps
		_, err := compose(
			Deps{Access: &fakeAccess{}, Config: &config.Config{Modules: []string{"alpha"}}},
			fakeLoad(specs),
			Module{Name: "alpha", Mount: func(d Deps) (http.Handler, error) {
				got = d
				return staticHandler("alpha")(d)
			}},
			Module{Name: "beta", Workforce: func(Deps) contracts.Workforce { return &fakeWorkforce{name: "beta"} }, Mount: staticHandler("beta")},
		)
		if err != nil {
			t.Fatalf("compose: %v", err)
		}
		if got.Workforce != nil {
			t.Errorf("Deps.Workforce = %v, want nil: beta (the provider) is disabled", got.Workforce)
		}
	})
}

// fakeMailboxCalendar is a contracts.MailboxCalendar that answers nothing
// but its key: these tests only need distinct values to assert on. The
// embedded nil interface panics on any other call, which no test here makes.
type fakeMailboxCalendar struct {
	contracts.MailboxCalendar
	key string
}

func (f *fakeMailboxCalendar) Key() string { return f.key }

// fakeChannelMailbox is a contracts.ChannelMailbox that answers nothing but
// its key: these tests only need distinct values to assert on. The embedded
// nil interface panics on any other call, which no test here makes.
type fakeChannelMailbox struct {
	contracts.ChannelMailbox
	key string
}

func (f *fakeChannelMailbox) Key() string { return f.key }

// fakeChannelMessenger is a contracts.ChannelMessenger that answers nothing
// but its key. The embedded nil interface panics on any other call, which no
// test here makes.
type fakeChannelMessenger struct {
	contracts.ChannelMessenger
	key string
}

func (f *fakeChannelMessenger) Key() string { return f.key }

// fakePersonalMailbox is a contracts.PersonalMailbox that answers nothing
// but its key. The embedded nil interface panics on any other call, which no
// test here makes.
type fakePersonalMailbox struct {
	contracts.PersonalMailbox
	key string
}

func (f *fakePersonalMailbox) Key() string { return f.key }

// fakeDirectorySearch is a contracts.DirectorySearch that answers nothing
// but its key. The embedded nil interface panics on any other call, which no
// test here makes.
type fakeDirectorySearch struct {
	contracts.DirectorySearch
	key string
}

func (f *fakeDirectorySearch) Key() string { return f.key }

// directorySearchCase is the directory searches' slot (Google Workspace
// design G8) as the keyed-slot tests drive it: Compose collects it as it
// does the mailbox slots; Workers does not.
func directorySearchCase() keyedSlotCase {
	return keyedSlotCase{
		name: "directory searches", what: "a directory search",
		provide: func(key string) (Module, any) {
			p := &fakeDirectorySearch{key: key}
			return Module{DirectorySearch: func(Deps) contracts.DirectorySearch { return p }}, p
		},
		preset: func(d *Deps, key string) any {
			p := &fakeDirectorySearch{key: key}
			d.DirectorySearches = append(d.DirectorySearches, p)
			return p
		},
		read: func(d Deps) []any {
			var out []any
			for _, p := range d.DirectorySearches {
				out = append(out, p)
			}
			return out
		},
	}
}

// keyedSlotCase is one many-provider mailbox slot (Google Workspace design
// G2) as the tests below drive it: a provider builder under a key, the
// module field it goes in, the preset it goes in, and the slot read back.
type keyedSlotCase struct {
	name, what string
	provide    func(key string) (Module, any) // a module "beta"-less field set, and the provider
	preset     func(d *Deps, key string) any  // presets one provider under key
	read       func(d Deps) []any             // the slot's providers
}

func keyedSlotCases() []keyedSlotCase {
	return []keyedSlotCase{
		{
			name: "mailbox calendars", what: "a mailbox calendar",
			provide: func(key string) (Module, any) {
				p := &fakeMailboxCalendar{key: key}
				return Module{MailboxCalendar: func(Deps) contracts.MailboxCalendar { return p }}, p
			},
			preset: func(d *Deps, key string) any {
				p := &fakeMailboxCalendar{key: key}
				d.MailboxCalendars = append(d.MailboxCalendars, p)
				return p
			},
			read: func(d Deps) []any {
				var out []any
				for _, p := range d.MailboxCalendars {
					out = append(out, p)
				}
				return out
			},
		},
		{
			name: "channel mailboxes", what: "a channel mailbox",
			provide: func(key string) (Module, any) {
				p := &fakeChannelMailbox{key: key}
				return Module{ChannelMailbox: func(Deps) contracts.ChannelMailbox { return p }}, p
			},
			preset: func(d *Deps, key string) any {
				p := &fakeChannelMailbox{key: key}
				d.ChannelMailboxes = append(d.ChannelMailboxes, p)
				return p
			},
			read: func(d Deps) []any {
				var out []any
				for _, p := range d.ChannelMailboxes {
					out = append(out, p)
				}
				return out
			},
		},
		{
			name: "channel messengers", what: "a channel messenger",
			provide: func(key string) (Module, any) {
				p := &fakeChannelMessenger{key: key}
				return Module{ChannelMessenger: func(Deps) contracts.ChannelMessenger { return p }}, p
			},
			preset: func(d *Deps, key string) any {
				p := &fakeChannelMessenger{key: key}
				d.ChannelMessengers = append(d.ChannelMessengers, p)
				return p
			},
			read: func(d Deps) []any {
				var out []any
				for _, p := range d.ChannelMessengers {
					out = append(out, p)
				}
				return out
			},
		},
		{
			name: "personal mailboxes", what: "a personal mailbox",
			provide: func(key string) (Module, any) {
				p := &fakePersonalMailbox{key: key}
				return Module{PersonalMailbox: func(Deps) contracts.PersonalMailbox { return p }}, p
			},
			preset: func(d *Deps, key string) any {
				p := &fakePersonalMailbox{key: key}
				d.PersonalMailboxes = append(d.PersonalMailboxes, p)
				return p
			},
			read: func(d Deps) []any {
				var out []any
				for _, p := range d.PersonalMailboxes {
					out = append(out, p)
				}
				return out
			},
		},
	}
}

// named is m with its name and a static mount.
func named(m Module, name string) Module {
	m.Name = name
	m.Mount = staticHandler(name)
	return m
}

// The three mailbox slots (contracts.MailboxCalendar, ChannelMailbox and
// PersonalMailbox) are many-provider slots keyed by Key (Google Workspace
// design G2), collected before any Mount runs, after the identity
// provisioners; they reach every module's Deps. Two providers under two
// keys are both kept, presets first; a key two claim and a reserved key are
// compose errors naming the providers; a disabled module contributes none.
// The directory searches (G8) are collected the same way.
func TestCompose_CollectsTheMailboxSlots(t *testing.T) {
	specs := map[string]string{"alpha": alphaContract, "beta": betaContract}
	for _, tc := range append(keyedSlotCases(), directorySearchCase()) {
		t.Run(tc.name+"/two providers", func(t *testing.T) {
			deps := Deps{Access: &fakeAccess{}}
			preset := tc.preset(&deps, "preset")
			betaMod, beta := tc.provide("entra")
			alphaMod, alpha := tc.provide("google")
			alphaMod.Name = "alpha"
			var got Deps
			alphaMod.Mount = func(d Deps) (http.Handler, error) {
				got = d
				return staticHandler("alpha")(d)
			}
			_, err := compose(deps, fakeLoad(specs), named(betaMod, "beta"), alphaMod)
			if err != nil {
				t.Fatalf("compose: %v", err)
			}
			if slot := tc.read(got); len(slot) != 3 || slot[0] != preset || slot[1] != beta || slot[2] != alpha {
				t.Errorf("the slot = %v, want the preset, beta's and alpha's in that order", slot)
			}
		})
		t.Run(tc.name+"/a duplicate key refused", func(t *testing.T) {
			alphaMod, _ := tc.provide("entra")
			betaMod, _ := tc.provide("entra")
			_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(specs), named(alphaMod, "alpha"), named(betaMod, "beta"))
			if err == nil || !strings.Contains(err.Error(), tc.what) || !strings.Contains(err.Error(), `"entra"`) ||
				!strings.Contains(err.Error(), "alpha") || !strings.Contains(err.Error(), "beta") {
				t.Errorf("compose = %v, want an error naming %s, the key, alpha and beta", err, tc.what)
			}
		})
		t.Run(tc.name+"/a reserved key refused", func(t *testing.T) {
			for _, key := range []string{"", "identity", "local", "external"} {
				betaMod, _ := tc.provide(key)
				_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(specs), named(betaMod, "beta"))
				if err == nil || !strings.Contains(err.Error(), "reserved key") || !strings.Contains(err.Error(), "beta") {
					t.Errorf("compose with key %q = %v, want a reserved-key error naming beta", key, err)
				}
			}
		})
		t.Run(tc.name+"/a disabled provider contributes none", func(t *testing.T) {
			deps := Deps{Access: &fakeAccess{}, Config: &config.Config{Modules: []string{"alpha"}}}
			preset := tc.preset(&deps, "preset")
			betaMod, _ := tc.provide("entra")
			var got Deps
			_, err := compose(deps, fakeLoad(specs),
				Module{Name: "alpha", Mount: func(d Deps) (http.Handler, error) {
					got = d
					return staticHandler("alpha")(d)
				}},
				named(betaMod, "beta"),
			)
			if err != nil {
				t.Fatalf("compose: %v", err)
			}
			if slot := tc.read(got); len(slot) != 1 || slot[0] != preset {
				t.Errorf("the slot = %v, want the preset alone: beta (the provider) is disabled", slot)
			}
		})
	}
}

// A key filled in both the channel mailbox slot and the channel messenger
// slot is refused (Messenger design N1), whichever module fills which and
// whether the one is a preset: a channel's provider names one kind of
// provider, so one key under both would be served by either.
func TestCompose_RefusesAKeyInBothChannelSlots(t *testing.T) {
	specs := map[string]string{"alpha": alphaContract, "beta": betaContract}
	mailbox := func(key string) Module {
		p := &fakeChannelMailbox{key: key}
		return Module{ChannelMailbox: func(Deps) contracts.ChannelMailbox { return p }}
	}
	messenger := func(key string) Module {
		p := &fakeChannelMessenger{key: key}
		return Module{ChannelMessenger: func(Deps) contracts.ChannelMessenger { return p }}
	}
	t.Run("two modules", func(t *testing.T) {
		_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(specs), named(mailbox("meta"), "alpha"), named(messenger("meta"), "beta"))
		if err == nil || !strings.Contains(err.Error(), `"meta"`) || !strings.Contains(err.Error(), "channel mailbox") ||
			!strings.Contains(err.Error(), "channel messenger") {
			t.Errorf("compose = %v, want an error naming the key and both slots", err)
		}
	})
	t.Run("a preset mailbox", func(t *testing.T) {
		deps := Deps{Access: &fakeAccess{}, ChannelMailboxes: []contracts.ChannelMailbox{&fakeChannelMailbox{key: "meta"}}}
		_, err := compose(deps, fakeLoad(specs), named(messenger("meta"), "beta"))
		if err == nil || !strings.Contains(err.Error(), `"meta"`) {
			t.Errorf("compose = %v, want an error naming the key", err)
		}
	})
	t.Run("two keys are both kept", func(t *testing.T) {
		if _, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(specs), named(mailbox("entra"), "alpha"), named(messenger("meta"), "beta")); err != nil {
			t.Errorf("compose = %v, want none: the keys differ", err)
		}
	})
}

// fakeOutboundMail is a contracts.OutboundMail that answers nothing: these
// tests only need distinct values to assert on, and what Deps carried when it
// was built. The embedded nil interface panics on a call, which no test here
// makes.
type fakeOutboundMail struct {
	contracts.OutboundMail
	name    string
	channel contracts.ChannelMailbox // whatever Deps carried when it was built
}

// The OutboundMail slot (contracts.OutboundMail, integrations design T4) is a
// sole-provider slot, resolved before any Mount runs and after the channel and
// personal mailboxes, so its provider sees them on Deps; it reaches every
// module's Deps. Two enabled providers are a compose error naming both, and a
// preset value survives when no enabled module provides one.
func TestCompose_ResolvesTheOutboundMailSlot(t *testing.T) {
	specs := map[string]string{"alpha": alphaContract, "beta": betaContract}
	t.Run("one provider", func(t *testing.T) {
		mailbox := &fakeChannelMailbox{key: "entra"}
		var provider *fakeOutboundMail
		var got Deps
		_, err := compose(Deps{Access: &fakeAccess{}, OutboundMail: &fakeOutboundMail{name: "preset"}}, fakeLoad(specs),
			Module{Name: "beta", ChannelMailbox: func(Deps) contracts.ChannelMailbox { return mailbox }, Mount: staticHandler("beta")},
			Module{Name: "alpha",
				OutboundMail: func(d Deps) contracts.OutboundMail {
					var first contracts.ChannelMailbox
					if len(d.ChannelMailboxes) > 0 {
						first = d.ChannelMailboxes[0]
					}
					provider = &fakeOutboundMail{name: "alpha", channel: first}
					return provider
				},
				Mount: func(d Deps) (http.Handler, error) {
					got = d
					return staticHandler("alpha")(d)
				}},
		)
		if err != nil {
			t.Fatalf("compose: %v", err)
		}
		if provider == nil || got.OutboundMail != provider {
			t.Errorf("Deps.OutboundMail = %v, want the provider's", got.OutboundMail)
		}
		if provider != nil && provider.channel != mailbox {
			t.Errorf("the provider was built seeing Deps.ChannelMailboxes[0] = %v, want the channel mailboxes resolved first", provider.channel)
		}
	})
	t.Run("two providers", func(t *testing.T) {
		provide := func(Deps) contracts.OutboundMail { return &fakeOutboundMail{} }
		_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(specs),
			Module{Name: "alpha", OutboundMail: provide, Mount: staticHandler("alpha")},
			Module{Name: "beta", OutboundMail: provide, Mount: staticHandler("beta")},
		)
		if err == nil || !strings.Contains(err.Error(), "outbound mail") ||
			!strings.Contains(err.Error(), "alpha") || !strings.Contains(err.Error(), "beta") {
			t.Errorf("compose = %v, want an error naming outbound mail, alpha and beta", err)
		}
	})
	t.Run("preset kept", func(t *testing.T) {
		preset := &fakeOutboundMail{name: "preset"}
		var got Deps
		_, err := compose(
			Deps{Access: &fakeAccess{}, Config: &config.Config{Modules: []string{"alpha"}}, OutboundMail: preset},
			fakeLoad(specs),
			Module{Name: "alpha", Mount: func(d Deps) (http.Handler, error) {
				got = d
				return staticHandler("alpha")(d)
			}},
			Module{Name: "beta", OutboundMail: func(Deps) contracts.OutboundMail { return &fakeOutboundMail{name: "beta"} }, Mount: staticHandler("beta")},
		)
		if err != nil {
			t.Fatalf("compose: %v", err)
		}
		if got.OutboundMail != preset {
			t.Errorf("Deps.OutboundMail = %v, want the preset: beta (the provider) is disabled", got.OutboundMail)
		}
	})
}

// fakeCalendarBusy is a contracts.CalendarBusy that answers nothing: these
// tests only need distinct values to assert on, and what Deps carried when
// it was built. The embedded nil interface panics on a call, which no test
// here makes.
type fakeCalendarBusy struct {
	contracts.CalendarBusy
	mailbox contracts.MailboxCalendar // whatever Deps carried when it was built
}

// The CalendarBusy slot (contracts.CalendarBusy, calendar Outlook sync
// design O9.8) is a sole-provider slot, resolved last, after the mailbox
// calendar, so its provider sees it on Deps; it reaches every module's Deps.
// Two enabled providers are a compose error naming both.
func TestCompose_ResolvesTheCalendarBusySlot(t *testing.T) {
	specs := map[string]string{"alpha": alphaContract, "beta": betaContract}
	t.Run("one provider", func(t *testing.T) {
		mailbox := &fakeMailboxCalendar{key: "entra"}
		var provider *fakeCalendarBusy
		var got Deps
		_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(specs),
			Module{Name: "beta", MailboxCalendar: func(Deps) contracts.MailboxCalendar { return mailbox }, Mount: staticHandler("beta")},
			Module{Name: "alpha",
				CalendarBusy: func(d Deps) contracts.CalendarBusy {
					var first contracts.MailboxCalendar
					if len(d.MailboxCalendars) > 0 {
						first = d.MailboxCalendars[0]
					}
					provider = &fakeCalendarBusy{mailbox: first}
					return provider
				},
				Mount: func(d Deps) (http.Handler, error) {
					got = d
					return staticHandler("alpha")(d)
				}},
		)
		if err != nil {
			t.Fatalf("compose: %v", err)
		}
		if provider == nil || got.CalendarBusy != provider {
			t.Errorf("Deps.CalendarBusy = %v, want the provider's", got.CalendarBusy)
		}
		if provider != nil && provider.mailbox != mailbox {
			t.Errorf("the provider was built seeing Deps.MailboxCalendars[0] = %v, want the mailbox calendars resolved first", provider.mailbox)
		}
	})
	t.Run("two providers", func(t *testing.T) {
		provide := func(Deps) contracts.CalendarBusy { return &fakeCalendarBusy{} }
		_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(specs),
			Module{Name: "alpha", CalendarBusy: provide, Mount: staticHandler("alpha")},
			Module{Name: "beta", CalendarBusy: provide, Mount: staticHandler("beta")},
		)
		if err == nil || !strings.Contains(err.Error(), "calendar busy time") ||
			!strings.Contains(err.Error(), "alpha") || !strings.Contains(err.Error(), "beta") {
			t.Errorf("compose = %v, want an error naming calendar busy time, alpha and beta", err)
		}
	})
}

// fakeIdentityProvisioner is a contracts.IdentityProvisioner that answers
// nothing but its key: these tests only need distinct values to collect and
// assert on, and what Deps carried when each was built. The embedded nil
// interface panics on any other call, which no test here makes.
type fakeIdentityProvisioner struct {
	contracts.IdentityProvisioner
	key      string
	accounts contracts.AccountProvisioning // whatever Deps carried when it was built
}

func (f *fakeIdentityProvisioner) Key() string { return f.key }

// Identity provisioners are the fifth many-provider slot (Entra design D6),
// collected from the enabled modules only as the calendar sources are: an
// enabled module's provider reaches every Mount, a disabled one's does not,
// the order is the modules' own, a nil provider is dropped, and a preset
// list is kept ahead of them without being written through.
func TestCompose_CollectsIdentityProvisionersFromEnabledModulesOnly(t *testing.T) {
	alpha := &fakeIdentityProvisioner{key: "alpha-directory"}
	gamma := &fakeIdentityProvisioner{key: "gamma-directory"}
	disabled := &fakeIdentityProvisioner{key: "beta-directory"}
	preset := &fakeIdentityProvisioner{key: "preset-directory"}
	presetList := []contracts.IdentityProvisioner{preset}
	var got Deps
	_, err := compose(
		Deps{Access: &fakeAccess{}, Config: &config.Config{Modules: []string{"alpha", "gamma", "delta"}}, IdentityProvisioners: presetList},
		fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract, "gamma": gammaContract, "delta": deltaContract}),
		Module{Name: "alpha", IdentityProvisioner: func(Deps) contracts.IdentityProvisioner { return alpha }, Mount: func(d Deps) (http.Handler, error) {
			got = d
			return staticHandler("alpha")(d)
		}},
		Module{Name: "beta", IdentityProvisioner: func(Deps) contracts.IdentityProvisioner { return disabled }, Mount: staticHandler("beta")},
		Module{Name: "gamma", IdentityProvisioner: func(Deps) contracts.IdentityProvisioner { return gamma }, Mount: staticHandler("gamma")},
		Module{Name: "delta", IdentityProvisioner: func(Deps) contracts.IdentityProvisioner { return nil }, Mount: staticHandler("delta")},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if want := []contracts.IdentityProvisioner{preset, alpha, gamma}; !slices.Equal(got.IdentityProvisioners, want) {
		t.Errorf("Deps.IdentityProvisioners = %v, want the preset, then alpha's and gamma's (beta is disabled, delta's is nil)", got.IdentityProvisioners)
	}
	if len(presetList) != 1 || cap(presetList) != 1 {
		t.Errorf("the preset list was written through: %v", presetList)
	}
}

// A provider is built after the single-provider slots are resolved, so it
// may read the account provisioning while it is built.
func TestCompose_IdentityProvisionerSeesTheAccounts(t *testing.T) {
	var built *fakeIdentityProvisioner
	_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "alpha", Accounts: func(Deps) contracts.AccountProvisioning { return &fakeAccounts{} }, Mount: staticHandler("alpha")},
		Module{Name: "beta", IdentityProvisioner: func(d Deps) contracts.IdentityProvisioner {
			built = &fakeIdentityProvisioner{key: "beta-directory", accounts: d.Accounts}
			return built
		}, Mount: staticHandler("beta")},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if built == nil || built.accounts == nil {
		t.Errorf("the identity provisioner was built without Deps.Accounts; want it resolved before")
	}
}

// Two providers answering one Key fail composition, naming the key and
// both — a preset one as Deps.IdentityProvisioners: Staff writes one
// provider's links under each key.
func TestCompose_TwoIdentityProvisionersWithOneKeyFail(t *testing.T) {
	provider := func(Deps) contracts.IdentityProvisioner { return &fakeIdentityProvisioner{key: "entra"} }
	_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "alpha", IdentityProvisioner: provider, Mount: staticHandler("alpha")},
		Module{Name: "beta", IdentityProvisioner: provider, Mount: staticHandler("beta")},
	)
	if err == nil || !strings.Contains(err.Error(), `"entra"`) || !strings.Contains(err.Error(), "alpha") || !strings.Contains(err.Error(), "beta") {
		t.Errorf("compose = %v, want an error naming entra, alpha and beta", err)
	}

	_, err = compose(Deps{Access: &fakeAccess{}, IdentityProvisioners: []contracts.IdentityProvisioner{&fakeIdentityProvisioner{key: "entra"}}},
		fakeLoad(map[string]string{"alpha": alphaContract}),
		Module{Name: "alpha", IdentityProvisioner: provider, Mount: staticHandler("alpha")},
	)
	if err == nil || !strings.Contains(err.Error(), "Deps.IdentityProvisioners") || !strings.Contains(err.Error(), "alpha") {
		t.Errorf("compose with a preset = %v, want an error naming Deps.IdentityProvisioners and alpha", err)
	}
}

// A provider under a reserved key — none, identity, local or external —
// fails composition naming its module (a preset one as
// Deps.IdentityProvisioners): Staff's identity link and the two kinds that
// name no provider are not a provider's.
func TestCompose_IdentityProvisionerWithAReservedKeyFails(t *testing.T) {
	for _, key := range []string{"", "identity", contracts.AccountKindLocal, contracts.AccountKindExternal} {
		provider := func(Deps) contracts.IdentityProvisioner { return &fakeIdentityProvisioner{key: key} }
		_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract}),
			Module{Name: "alpha", IdentityProvisioner: provider, Mount: staticHandler("alpha")},
		)
		if err == nil || !strings.Contains(err.Error(), "alpha") || !strings.Contains(err.Error(), "reserved") {
			t.Errorf("compose with the key %q = %v, want an error naming alpha and the reserved key", key, err)
		}
		_, err = compose(Deps{Access: &fakeAccess{}, IdentityProvisioners: []contracts.IdentityProvisioner{&fakeIdentityProvisioner{key: key}}},
			fakeLoad(map[string]string{"alpha": alphaContract}),
			Module{Name: "alpha", Mount: staticHandler("alpha")},
		)
		if err == nil || !strings.Contains(err.Error(), "Deps.IdentityProvisioners") || !strings.Contains(err.Error(), "reserved") {
			t.Errorf("compose with a preset under %q = %v, want an error naming Deps.IdentityProvisioners and the reserved key", key, err)
		}
	}
}

// ProjectsByStatus answers nothing: no test here lists projects by status.
func (*fakeProjectDirectory) ProjectsByStatus(context.Context, []string) ([]contracts.ProjectEntry, error) {
	return nil, nil
}

func (*fakeWorkforce) People(context.Context, time.Time, time.Time) ([]contracts.PersonEntry, error) {
	return nil, nil
}

func (*fakeWorkforce) Capacity(context.Context, time.Time, time.Time, []int64) (map[int64]contracts.PersonCapacity, error) {
	return nil, nil
}

func (*fakeWorkforce) Self(context.Context) (*contracts.PersonEntry, error) { return nil, nil }

func (*fakeWorkforce) DirectoryAccount(context.Context) (*contracts.DirectoryAccount, error) {
	return nil, nil
}

func (*fakeWorkforce) PreferenceFits(context.Context, []int64, contracts.Booking) (map[int64]contracts.Fit, error) {
	return nil, nil
}

type fakeConsumption struct {
	directory  contracts.CustomerDirectory  // whatever Deps carried when it was built
	milestones contracts.BillableMilestones // likewise
}

func (*fakeConsumption) DueSupplies(context.Context, contracts.DueSuppliesRequest) (contracts.DueSuppliesPage, error) {
	return contracts.DueSuppliesPage{}, nil
}

func (*fakeConsumption) Settle(context.Context, contracts.SettleRequest) (contracts.SettlementsPage, error) {
	return contracts.SettlementsPage{}, nil
}

func (*fakeConsumption) Settlements(context.Context, []int64) (contracts.SettlementsPage, error) {
	return contracts.SettlementsPage{}, nil
}

// Consumption is a sole-provider slot (contracts.ConsumptionProvider, energy
// consumption billing design D1), resolved before any Mount runs onto every
// module's Deps, after the customer directory and the billable reads, so its
// provider is built on Deps carrying both.
func TestCompose_InjectsConsumptionProvider(t *testing.T) {
	var built *fakeConsumption
	var got Deps
	_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "beta", Consumption: func(d Deps) contracts.ConsumptionProvider {
			built = &fakeConsumption{directory: d.Directory, milestones: d.BillableMilestones}
			return built
		}, Mount: staticHandler("beta")},
		Module{Name: "alpha",
			Directory:          func(Deps) contracts.CustomerDirectory { return &fakeDirectory{} },
			BillableMilestones: func(Deps) contracts.BillableMilestones { return &fakeBillableMilestones{} },
			Mount: func(d Deps) (http.Handler, error) {
				got = d
				return staticHandler("alpha")(d)
			}},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if built == nil || got.Consumption != built {
		t.Fatalf("Deps.Consumption = %v, want the provider's", got.Consumption)
	}
	if built.directory == nil || built.milestones == nil {
		t.Errorf("the consumption provider was built on Deps without the directory (%v) or the billable reads (%v)", built.directory, built.milestones)
	}
}

// Two modules both declaring Consumption is a compose error naming both.
func TestCompose_DuplicateConsumptionProvider_Fails(t *testing.T) {
	_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "alpha", Consumption: func(Deps) contracts.ConsumptionProvider { return &fakeConsumption{} }, Mount: staticHandler("alpha")},
		Module{Name: "beta", Consumption: func(Deps) contracts.ConsumptionProvider { return &fakeConsumption{} }, Mount: staticHandler("beta")},
	)
	if err == nil {
		t.Fatal("compose: want an error when two modules declare consumption")
	}
	if !strings.Contains(err.Error(), "consumption") || !strings.Contains(err.Error(), "alpha") || !strings.Contains(err.Error(), "beta") {
		t.Errorf("error %q does not say \"consumption\" and name both modules", err)
	}
}

// With Energy disabled, the consumer's Deps.Consumption is nil: optional for
// its consumer.
func TestCompose_DisabledConsumptionProvider_LeavesNil(t *testing.T) {
	var got Deps
	_, err := compose(
		Deps{Access: &fakeAccess{}, Config: &config.Config{Modules: []string{"alpha"}}},
		fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "alpha", Mount: func(d Deps) (http.Handler, error) {
			got = d
			return staticHandler("alpha")(d)
		}},
		Module{Name: "beta", Consumption: func(Deps) contracts.ConsumptionProvider { return &fakeConsumption{} }, Mount: staticHandler("beta")},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if got.Consumption != nil {
		t.Errorf("Deps.Consumption = %v, want nil: beta (the consumption provider) is disabled", got.Consumption)
	}
}

// A value preset on Deps.Consumption survives when no enabled module declares
// Module.Consumption, as every single-provider slot's does.
func TestCompose_PresetConsumptionSurvivesWhenNoProvider(t *testing.T) {
	preset := &fakeConsumption{}
	var got Deps
	_, err := compose(Deps{Access: &fakeAccess{}, Consumption: preset}, fakeLoad(map[string]string{"alpha": alphaContract}),
		Module{Name: "alpha", Mount: func(d Deps) (http.Handler, error) {
			got = d
			return staticHandler("alpha")(d)
		}},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if got.Consumption != preset {
		t.Errorf("Deps.Consumption = %v, want the preset value to survive with no provider", got.Consumption)
	}
}

// ProductImages and OpenProductImage are the catalog's image calls (messenger
// design N15), which this test never asks.
func (*fakeProductCatalog) ProductImages(context.Context, int32, string) ([]contracts.ProductImage, error) {
	return nil, nil
}

// ResolvePrices answers nothing: no module under test here prices from lists.
func (*fakeProductCatalog) ResolvePrices(context.Context, contracts.PriceRequest) ([]contracts.ResolvedPrice, error) {
	return nil, nil
}

func (*fakeProductCatalog) OpenProductImage(context.Context, int32) (io.ReadCloser, contracts.ProductImage, error) {
	return nil, contracts.ProductImage{}, nil
}

// fakeSalesJournal is a contracts.SalesJournal no test calls.
type fakeSalesJournal struct{ contracts.SalesJournal }

// The sales journal (contracts.SalesJournal, accounting design A12) resolves
// like the other single-provider slots: onto every module's Deps before any
// Mount runs, and two providers are a compose error naming the slot.
func TestCompose_InjectsTheSalesJournal(t *testing.T) {
	journal := &fakeSalesJournal{}
	var got Deps
	_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "beta", SalesJournal: func(Deps) contracts.SalesJournal { return journal }, Mount: staticHandler("beta")},
		Module{Name: "alpha", Mount: func(d Deps) (http.Handler, error) {
			got = d
			return staticHandler("alpha")(d)
		}},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if got.SalesJournal != journal {
		t.Errorf("Deps.SalesJournal = %v, want the provider's", got.SalesJournal)
	}
	_, err = compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "alpha", SalesJournal: func(Deps) contracts.SalesJournal { return &fakeSalesJournal{} }, Mount: staticHandler("alpha")},
		Module{Name: "beta", SalesJournal: func(Deps) contracts.SalesJournal { return &fakeSalesJournal{} }, Mount: staticHandler("beta")},
	)
	if err == nil || !strings.Contains(err.Error(), "a sales journal") {
		t.Errorf("two sales journals: %v, want an error naming the slot", err)
	}
}

// fakeExchangeRates is a contracts.ExchangeRates that answers no rate.
type fakeExchangeRates struct{}

func (*fakeExchangeRates) Rate(context.Context, string, time.Time) (contracts.ExchangeRate, bool, error) {
	return contracts.ExchangeRate{}, false, nil
}

// The exchange rates (invoices phase 6 design I18) reach every module's Deps
// from their one provider, and two providers are a compose error naming the
// slot.
func TestCompose_InjectsTheExchangeRates(t *testing.T) {
	rates := &fakeExchangeRates{}
	var got Deps
	_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "beta", ExchangeRates: func(Deps) contracts.ExchangeRates { return rates }, Mount: staticHandler("beta")},
		Module{Name: "alpha", Mount: func(d Deps) (http.Handler, error) {
			got = d
			return staticHandler("alpha")(d)
		}},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if got.ExchangeRates != rates {
		t.Errorf("Deps.ExchangeRates = %v, want the provider's", got.ExchangeRates)
	}
	_, err = compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "alpha", ExchangeRates: func(Deps) contracts.ExchangeRates { return &fakeExchangeRates{} }, Mount: staticHandler("alpha")},
		Module{Name: "beta", ExchangeRates: func(Deps) contracts.ExchangeRates { return &fakeExchangeRates{} }, Mount: staticHandler("beta")},
	)
	if err == nil || !strings.Contains(err.Error(), "exchange rates") {
		t.Errorf("two exchange rates providers: %v, want an error naming the slot", err)
	}
}

// fakeExpenseJournal is a contracts.ExpenseJournal no test calls.
type fakeExpenseJournal struct{ contracts.ExpenseJournal }

// The expense journal (contracts.ExpenseJournal, accounting design A20)
// resolves like the sales journal: onto every module's Deps before any Mount
// runs, and two providers are a compose error naming the slot.
func TestCompose_InjectsTheExpenseJournal(t *testing.T) {
	journal := &fakeExpenseJournal{}
	var got Deps
	_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "beta", ExpenseJournal: func(Deps) contracts.ExpenseJournal { return journal }, Mount: staticHandler("beta")},
		Module{Name: "alpha", Mount: func(d Deps) (http.Handler, error) {
			got = d
			return staticHandler("alpha")(d)
		}},
	)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if got.ExpenseJournal != journal {
		t.Errorf("Deps.ExpenseJournal = %v, want the provider's", got.ExpenseJournal)
	}
	_, err = compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "alpha", ExpenseJournal: func(Deps) contracts.ExpenseJournal { return &fakeExpenseJournal{} }, Mount: staticHandler("alpha")},
		Module{Name: "beta", ExpenseJournal: func(Deps) contracts.ExpenseJournal { return &fakeExpenseJournal{} }, Mount: staticHandler("beta")},
	)
	if err == nil || !strings.Contains(err.Error(), "an expense journal") {
		t.Errorf("two expense journals: %v, want an error naming the slot", err)
	}
}

// fakeBankFeed is a contracts.BankFeed no test calls.
type fakeBankFeed struct{ contracts.BankFeed }

// The bank feed (contracts.BankFeed, accounting design A29) resolves like the
// expense journal: onto every module's Deps before any Mount runs; a provider
// answering nil — the feed switched off — leaves it nil; and two providers
// are a compose error naming the slot.
func TestCompose_InjectsTheBankFeed(t *testing.T) {
	feed := &fakeBankFeed{}
	var got Deps
	alpha := Module{Name: "alpha", Mount: func(d Deps) (http.Handler, error) {
		got = d
		return staticHandler("alpha")(d)
	}}
	_, err := compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "beta", BankFeed: func(Deps) contracts.BankFeed { return feed }, Mount: staticHandler("beta")}, alpha)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if got.BankFeed != feed {
		t.Errorf("Deps.BankFeed = %v, want the provider's", got.BankFeed)
	}
	_, err = compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "beta", BankFeed: func(Deps) contracts.BankFeed { return nil }, Mount: staticHandler("beta")}, alpha)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if got.BankFeed != nil {
		t.Errorf("Deps.BankFeed = %v, want nil when the provider is switched off", got.BankFeed)
	}
	_, err = compose(Deps{Access: &fakeAccess{}}, fakeLoad(map[string]string{"alpha": alphaContract, "beta": betaContract}),
		Module{Name: "alpha", BankFeed: func(Deps) contracts.BankFeed { return &fakeBankFeed{} }, Mount: staticHandler("alpha")},
		Module{Name: "beta", BankFeed: func(Deps) contracts.BankFeed { return &fakeBankFeed{} }, Mount: staticHandler("beta")},
	)
	if err == nil || !strings.Contains(err.Error(), "a bank feed") {
		t.Errorf("two bank feeds: %v, want an error naming the slot", err)
	}
}
