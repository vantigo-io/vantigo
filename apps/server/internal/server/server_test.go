package server

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/google/uuid"

	"github.com/vantigo-io/vantigo/server/internal/config"
	"github.com/vantigo-io/vantigo/server/internal/contracts"
	"github.com/vantigo-io/vantigo/server/internal/health"
	"github.com/vantigo-io/vantigo/server/internal/httpx"
	"github.com/vantigo-io/vantigo/server/internal/module"
	"github.com/vantigo-io/vantigo/server/internal/web"
)

const indexHTML = `<!doctype html><html><head><title>Vantigo</title>` +
	`<script type="module" src="/assets/app-1.js"></script></head><body><div id="root"></div></body></html>`

type fixture struct {
	handler http.Handler
	index   *web.Index
	logs    *bytes.Buffer
}

// TestNew_DoesNotCleanAPIPaths proves the /api subtree bypasses
// http.ServeMux's path cleaning. Registering /api/ on the mux made it
// answer "/api/v1/customers//contacts" with a 307 to the cleaned
// "/api/v1/customers/contacts", so the request never reached the API at all
// — where .NET answered 404 and where the module router's own matcher
// deliberately refuses the empty segment a doubled slash produces. Every
// API path is declared exactly by a contract, so nothing under /api wants
// cleaning; health and the SPA keep the mux's, which they do want.
//
// The API handler is replaced with one that records the path it was given,
// because the fixture's default API is itself an http.ServeMux and would
// clean the path a second time, hiding the behaviour under test.
func TestNew_DoesNotCleanAPIPaths(t *testing.T) {
	var seen []string
	f := newFixture(t, func(_ *config.Config, o *Options) {
		o.API = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			seen = append(seen, r.URL.EscapedPath())
			httpx.NotFound(w, r)
		})
	})

	paths := []string{
		"/api/v1//ping",
		"/api/v1/customers//contacts",
		"/api//v1/ping",
		"/api/v1/customers//",
		"/api/v1/customers/7/timeline/",
	}
	for _, path := range paths {
		req := httptest.NewRequest(http.MethodGet, "https://vantigo.example.com"+path, nil)
		rec := httptest.NewRecorder()
		f.handler.ServeHTTP(rec, req)

		if rec.Code == http.StatusTemporaryRedirect || rec.Code == http.StatusMovedPermanently {
			t.Errorf("%s: status = %d with Location %q, want the API handler's own answer and no redirect",
				path, rec.Code, rec.Header().Get("Location"))
		}
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s: status = %d, want the API handler's 404 problem", path, rec.Code)
		}
	}
	if len(seen) != len(paths) {
		t.Fatalf("the API handler saw %d of %d requests (%q): every /api path must reach it", len(seen), len(paths), seen)
	}
	for i, path := range paths {
		if seen[i] != path {
			t.Errorf("the API handler saw %q, want %q unchanged", seen[i], path)
		}
	}
}

func newFixture(t *testing.T, mutate func(*config.Config, *Options)) fixture {
	t.Helper()
	cfg := &config.Config{
		Env:             config.Production,
		AppOrigin:       "https://vantigo.example.com",
		AppHostname:     "vantigo.example.com",
		Port:            8080,
		ShutdownTimeout: time.Second,
		LogLevel:        slog.LevelInfo,
	}
	assets := fstest.MapFS{
		"index.html":      {Data: []byte(indexHTML)},
		"assets/app-1.js": {Data: []byte("console.log(1)")},
	}

	api := http.NewServeMux()
	api.HandleFunc("GET /api/v1/ping", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("pong:" + r.URL.Path)) })
	api.HandleFunc("POST /api/v1/ping", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	api.HandleFunc("GET /api/v1/panic", func(http.ResponseWriter, *http.Request) { panic("boom: secret detail") })
	api.HandleFunc("/", httpx.NotFound)

	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	o := Options{
		Config: cfg,
		Logger: logger,
		Assets: assets,
		Health: health.Handler(logger, "test", health.Check{Name: "postgres", Run: func(context.Context) error { return nil }}),
		API:    api,
	}
	if mutate != nil {
		mutate(cfg, &o)
	}
	idx, err := web.NewIndex(assets, cfg.BasePath, cfg.Branding, cfg.Modules)
	if err != nil {
		t.Fatal(err)
	}
	o.Index = idx
	return fixture{handler: New(o), index: idx, logs: &logs}
}

func (f fixture) do(req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	f.handler.ServeHTTP(rec, req)
	return rec
}

func request(method, target string, headers ...string) *http.Request {
	req := httptest.NewRequest(method, target, nil)
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	return req
}

func TestNew_ServesTheSPAWithTheSecurityHeaders(t *testing.T) {
	f := newFixture(t, nil)
	rec := f.do(request(http.MethodGet, "https://vantigo.example.com/customers/42"))

	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "window.__VANTIGO_APP__") {
		t.Fatalf("status %d body %q", rec.Code, rec.Body.String())
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self' "+f.index.InlineScriptHash) {
		t.Errorf("CSP does not allow the index script: %q", csp)
	}
	for name, want := range map[string]string{
		"X-Frame-Options":           "DENY",
		"X-Content-Type-Options":    "nosniff",
		"Strict-Transport-Security": "max-age=2592000",
	} {
		if got := rec.Header().Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}

func TestNew_HealthRoutesToTheHealthHandler(t *testing.T) {
	rec := newFixture(t, nil).do(request(http.MethodGet, "https://vantigo.example.com/health/ready"))
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/json" {
		t.Errorf("status %d Content-Type %q", rec.Code, rec.Header().Get("Content-Type"))
	}
}

// allowAllAccess is a contracts.Access that admits everything: these tests are
// about routing, never about authorization.
type allowAllAccess struct{}

func (allowAllAccess) Check(*http.Request, contracts.Rule) (contracts.Principal, error) {
	return contracts.Principal{}, nil
}

func (allowAllAccess) UserHolds(context.Context, uuid.UUID, ...string) (bool, error) {
	return true, nil
}

func (allowAllAccess) Reject(w http.ResponseWriter, r *http.Request, _ contracts.Rule, _ error) {
	httpx.WriteProblem(w, r, http.StatusUnauthorized, "")
}

// composedAPI is the real API handler production runs: module.Compose over a
// real embedded contract, rather than a stub. energy is deliberately the
// module: its contract declares no bare "/api/v1/energy" root, which is
// exactly the case that used to escape through http.ServeMux's redirect. Its
// Mount answers the 404 problem, which is what a module's own router answers
// for a path its contract does not declare.
func composedAPI(t *testing.T) http.Handler {
	t.Helper()
	api, err := module.Compose(
		module.Deps{Config: &config.Config{Modules: []string{"energy"}}, Access: allowAllAccess{}},
		module.Module{Name: "energy", Mount: func(module.Deps) (http.Handler, error) {
			return http.HandlerFunc(httpx.NotFound), nil
		}},
	)
	if err != nil {
		t.Fatalf("compose the API: %v", err)
	}
	return api
}

// Every unknown path under /api is a problem document, never the SPA and never
// a redirect. This runs against the composed API rather than a nil one: with
// o.API = nil every path was answered by httpx.NotFound directly, which made
// the test blind to how the real composition answers. Through the real stack
// both "/api" and a module subtree with no declared bare root ("/api/v1/energy")
// used to answer 307 with a text/html body and no Access.Check at all.
func TestNew_UnknownAPIPathsAreProblemsNeverTheSPA(t *testing.T) {
	f := newFixture(t, func(_ *config.Config, o *Options) { o.API = composedAPI(t) })

	for _, path := range []string{"/api", "/api/", "/api/v1/customers", "/api/v1/energy", "/api/v1/energy/"} {
		rec := f.do(request(http.MethodGet, "https://vantigo.example.com"+path))

		if rec.Code == http.StatusTemporaryRedirect || rec.Code == http.StatusMovedPermanently {
			t.Errorf("%s: status %d with Location %q, want the 404 problem and no redirect",
				path, rec.Code, rec.Header().Get("Location"))
			continue
		}
		if rec.Code != http.StatusNotFound || rec.Header().Get("Content-Type") != "application/problem+json" {
			t.Errorf("%s: status %d Content-Type %q, want 404 application/problem+json",
				path, rec.Code, rec.Header().Get("Content-Type"))
		}
	}
}

// A nil Options.API answers every API path with the 404 problem, which is what
// the field documents.
func TestNew_NilAPIAnswersEveryAPIPathWithAProblem(t *testing.T) {
	f := newFixture(t, func(_ *config.Config, o *Options) { o.API = nil })
	for _, path := range []string{"/api", "/api/", "/api/v1/customers"} {
		rec := f.do(request(http.MethodGet, "https://vantigo.example.com"+path))
		if rec.Code != http.StatusNotFound || rec.Header().Get("Content-Type") != "application/problem+json" {
			t.Errorf("%s: status %d Content-Type %q", path, rec.Code, rec.Header().Get("Content-Type"))
		}
	}
}

func TestNew_RoutesAPIRequestsWithTheirFullPath(t *testing.T) {
	rec := newFixture(t, nil).do(request(http.MethodGet, "https://vantigo.example.com/api/v1/ping"))
	if rec.Body.String() != "pong:/api/v1/ping" {
		t.Errorf("body = %q", rec.Body.String())
	}
}

func TestNew_RejectsForeignHostsButNotLoopback(t *testing.T) {
	f := newFixture(t, nil)
	if rec := f.do(request(http.MethodGet, "https://evil.example/")); rec.Code != http.StatusBadRequest {
		t.Errorf("foreign host: %d, want 400", rec.Code)
	}
	if rec := f.do(request(http.MethodGet, "http://127.0.0.1:8080/health/ready")); rec.Code != http.StatusOK {
		t.Errorf("loopback probe: %d, want 200", rec.Code)
	}
}

func TestNew_CrossOriginProtection(t *testing.T) {
	f := newFixture(t, nil)
	tests := []struct {
		name string
		req  *http.Request
		want int
	}{
		{"cross-site browser POST", request(http.MethodPost, "https://vantigo.example.com/api/v1/ping", "Origin", "https://evil.example", "Sec-Fetch-Site", "cross-site"), http.StatusForbidden},
		{"same-origin browser POST", request(http.MethodPost, "https://vantigo.example.com/api/v1/ping", "Origin", "https://vantigo.example.com", "Sec-Fetch-Site", "same-origin"), http.StatusNoContent},
		{"non-browser client without either header", request(http.MethodPost, "https://vantigo.example.com/api/v1/ping"), http.StatusNoContent},
		{"APP_URL origin through a proxy that rewrote Host", request(http.MethodPost, "http://localhost:8080/api/v1/ping", "Origin", "https://vantigo.example.com"), http.StatusNoContent},
		{"cross-site GET is safe", request(http.MethodGet, "https://vantigo.example.com/api/v1/ping", "Origin", "https://evil.example", "Sec-Fetch-Site", "cross-site"), http.StatusOK},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := f.do(tc.req)
			if rec.Code != tc.want {
				t.Errorf("status %d, want %d (%s)", rec.Code, tc.want, rec.Body.String())
			}
			if tc.want == http.StatusForbidden && rec.Header().Get("Content-Type") != "application/problem+json" {
				t.Errorf("rejection is not a problem document")
			}
		})
	}
}

func TestNew_BasePathMountsTheApplication(t *testing.T) {
	f := newFixture(t, func(cfg *config.Config, _ *Options) { cfg.BasePath = "/vantigo" })

	if rec := f.do(request(http.MethodGet, "https://vantigo.example.com/vantigo/")); !strings.Contains(rec.Body.String(), `src="/vantigo/assets/app-1.js"`) {
		t.Errorf("index under the base path: %d %q", rec.Code, rec.Body.String())
	}
	if rec := f.do(request(http.MethodGet, "https://vantigo.example.com/vantigo/api/v1/ping")); rec.Body.String() != "pong:/api/v1/ping" {
		t.Errorf("API under the base path: %q", rec.Body.String())
	}
	if rec := f.do(request(http.MethodGet, "http://127.0.0.1:8080/health/ready")); rec.Code != http.StatusOK {
		t.Errorf("unprefixed probe: %d", rec.Code)
	}
}

func TestNew_HSTS(t *testing.T) {
	dev := newFixture(t, func(cfg *config.Config, _ *Options) { cfg.Env = config.Development })
	if got := dev.do(request(http.MethodGet, "https://vantigo.example.com/")).Header().Get("Strict-Transport-Security"); got != "" {
		t.Errorf("development sent HSTS %q", got)
	}

	proxied := newFixture(t, func(cfg *config.Config, _ *Options) { cfg.TrustedProxyHops = 1 })
	req := request(http.MethodGet, "http://vantigo.example.com/", "X-Forwarded-Proto", "https", "X-Forwarded-For", "203.0.113.7")
	if got := proxied.do(req).Header().Get("Strict-Transport-Security"); got != "max-age=2592000" {
		t.Errorf("https behind a trusted proxy: HSTS %q", got)
	}
}

func TestNew_WarnsWhenTrustedProxyHopsHasNoCIDRs(t *testing.T) {
	unguarded := newFixture(t, func(cfg *config.Config, _ *Options) { cfg.TrustedProxyHops = 1 })
	if !strings.Contains(unguarded.logs.String(), "TRUSTED_PROXY_HOPS is set without TRUSTED_PROXY_CIDRS") {
		t.Errorf("missing warning: %s", unguarded.logs.String())
	}

	guarded := newFixture(t, func(cfg *config.Config, _ *Options) {
		cfg.TrustedProxyHops = 1
		cfg.TrustedProxyCIDRs = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	})
	if strings.Contains(guarded.logs.String(), "TRUSTED_PROXY_HOPS is set without") {
		t.Errorf("unexpected warning with CIDRs configured: %s", guarded.logs.String())
	}

	noHops := newFixture(t, nil)
	if strings.Contains(noHops.logs.String(), "TRUSTED_PROXY_HOPS is set without") {
		t.Errorf("unexpected warning with hops at their default of 0: %s", noHops.logs.String())
	}
}

func TestNew_APIPanicIsASanitisedProblemCorrelatedWithTheLog(t *testing.T) {
	f := newFixture(t, nil)
	rec := f.do(request(http.MethodGet, "https://vantigo.example.com/api/v1/panic"))

	var p httpx.Problem
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
		t.Fatalf("decode: %v (%q)", err, rec.Body.String())
	}
	if rec.Code != http.StatusInternalServerError || p.Detail != httpx.UnexpectedErrorDetail {
		t.Errorf("status %d problem %+v", rec.Code, p)
	}
	if strings.Contains(rec.Body.String(), "secret detail") {
		t.Error("response leaks the panic value")
	}
	if rec.Header().Get("Content-Security-Policy") == "" {
		t.Error("the 500 response lost the security headers")
	}
	if !strings.Contains(f.logs.String(), "secret detail") || !strings.Contains(f.logs.String(), p.TraceID) {
		t.Errorf("log does not carry the panic and trace id %s: %s", p.TraceID, f.logs.String())
	}
}

// The documentation site is served under /docs beside the SPA, with the
// site's own content security policy in place of the application's, and
// under the base path when one is set — every other security header stays.
func TestNew_ServesTheDocumentationUnderDocs(t *testing.T) {
	site := fstest.MapFS{
		"index.html":    {Data: []byte(`<title>Vantigo documentation</title><a href="/docs/en/">English</a>`)},
		"en/index.html": {Data: []byte(`<h1>Guide</h1>`)},
		"404.html":      {Data: []byte(`<p>nothing here</p>`)},
	}
	f := newFixture(t, func(_ *config.Config, o *Options) { o.Docs = site })

	rec := f.do(request(http.MethodGet, "https://vantigo.example.com/docs/en/"))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<h1>Guide</h1>") {
		t.Fatalf("status %d body %q", rec.Code, rec.Body.String())
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "'wasm-unsafe-eval'") || strings.Contains(csp, f.index.InlineScriptHash) {
		t.Errorf("CSP is not the site's own: %q", csp)
	}
	if got := rec.Header().Get("X-Frame-Options"); got != "DENY" {
		t.Errorf("X-Frame-Options = %q", got)
	}
	if rec := f.do(request(http.MethodGet, "https://vantigo.example.com/docs")); rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != "/docs/" {
		t.Errorf("/docs: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := f.do(request(http.MethodGet, "https://vantigo.example.com/docs/nope/")); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "nothing here") {
		t.Errorf("unknown page: %d %q", rec.Code, rec.Body.String())
	}
	// The SPA still owns everything else, including a path that merely
	// starts with the same letters.
	if rec := f.do(request(http.MethodGet, "https://vantigo.example.com/documents")); !strings.Contains(rec.Body.String(), "window.__VANTIGO_APP__") {
		t.Errorf("/documents is not the SPA: %q", rec.Body.String())
	}

	based := newFixture(t, func(cfg *config.Config, o *Options) { cfg.BasePath = "/vantigo"; o.Docs = site })
	rec = based.do(request(http.MethodGet, "https://vantigo.example.com/vantigo/docs/"))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `href="/vantigo/docs/en/"`) {
		t.Errorf("under the base path: %d %q", rec.Code, rec.Body.String())
	}
	if rec := based.do(request(http.MethodGet, "https://vantigo.example.com/vantigo/docs")); rec.Header().Get("Location") != "/vantigo/docs/" {
		t.Errorf("redirect under the base path: %q", rec.Header().Get("Location"))
	}
}

// TestServer_PublicHostEndToEnd drives the whole stack with PUBLIC_BASE_URL on
// a host of its own (payments port design D14): the host filter admits it,
// the gate answers 404 for everything off its allowlist there while APP_URL's
// host serves as before, and with the two hosts equal there is no gate.
func TestServer_PublicHostEndToEnd(t *testing.T) {
	for _, base := range []string{"", "/vantigo"} {
		t.Run("base path "+base, func(t *testing.T) {
			f := newFixture(t, func(cfg *config.Config, _ *Options) {
				cfg.BasePath = base
				cfg.PublicOrigin = "https://pay.example.com"
				cfg.PublicHostname = "pay.example.com"
				cfg.PublicBaseURL = cfg.PublicOrigin + base
			})

			if rec := f.do(request(http.MethodGet, "https://pay.example.com"+base+"/sign-in")); rec.Code != http.StatusNotFound {
				t.Errorf("/sign-in on the public host: %d, want 404", rec.Code)
			}
			if rec := f.do(request(http.MethodGet, "https://vantigo.example.com"+base+"/sign-in")); rec.Code != http.StatusOK {
				t.Errorf("/sign-in on APP_URL's host: %d, want 200", rec.Code)
			}
			if rec := f.do(request(http.MethodGet, "https://pay.example.com"+base+"/pay?token=x")); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "window.__VANTIGO_APP__") {
				t.Errorf("/pay on the public host: %d, want the SPA's index", rec.Code)
			}
			if rec := f.do(request(http.MethodGet, "https://pay.example.com"+base+"/api/v1/ping")); rec.Code != http.StatusNotFound || rec.Header().Get("Content-Type") != "application/problem+json" {
				t.Errorf("an API path off the list on the public host: %d %q, want the 404 problem", rec.Code, rec.Header().Get("Content-Type"))
			}
			if rec := f.do(request(http.MethodGet, "http://127.0.0.1:8080/health/ready")); rec.Code != http.StatusOK {
				t.Errorf("loopback probe: %d, want 200", rec.Code)
			}
			if rec := f.do(request(http.MethodGet, "https://other.example.com"+base+"/pay")); rec.Code != http.StatusBadRequest {
				t.Errorf("a third host: %d, want 400", rec.Code)
			}
		})
	}

	t.Run("the same host", func(t *testing.T) {
		f := newFixture(t, func(cfg *config.Config, _ *Options) {
			cfg.PublicOrigin = cfg.AppOrigin
			cfg.PublicHostname = cfg.AppHostname
			cfg.PublicBaseURL = cfg.AppOrigin
		})
		if rec := f.do(request(http.MethodGet, "https://vantigo.example.com/sign-in")); rec.Code != http.StatusOK {
			t.Errorf("/sign-in with the two hosts equal: %d, want 200 — no gate", rec.Code)
		}
	})
}

// An encoded "/" joins two segments for the API router, which splits the
// escaped path, while the decoded path reads as an allowlisted one:
// "/api/v1/invoices/pay%2Fattempts/pdf" decodes to an attempt's status yet
// would route as the document "pay/attempts"'s PDF. Sent without the base
// path, StripBasePath leaves it as it came, so the gate itself must refuse a
// non-canonical escape before the API ever sees it.
func TestServer_PublicHostRefusesAnEncodedSlash(t *testing.T) {
	var reached []string
	f := newFixture(t, func(cfg *config.Config, o *Options) {
		cfg.BasePath = "/vantigo"
		cfg.PublicOrigin = "https://pay.example.com"
		cfg.PublicHostname = "pay.example.com"
		cfg.PublicBaseURL = cfg.PublicOrigin + cfg.BasePath
		o.API = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			reached = append(reached, r.URL.EscapedPath())
			w.WriteHeader(http.StatusOK)
		})
	})

	rec := f.do(request(http.MethodGet, "https://pay.example.com/api/v1/invoices/pay%2Fattempts/pdf"))
	if rec.Code != http.StatusNotFound || rec.Header().Get("Content-Type") != "application/problem+json" {
		t.Errorf("an encoded slash on the public host: %d %q, want the 404 problem", rec.Code, rec.Header().Get("Content-Type"))
	}
	if len(reached) != 0 {
		t.Errorf("the API was reached with %q, want the gate to refuse first", reached)
	}
	if rec := f.do(request(http.MethodGet, "https://pay.example.com/vantigo/api/v1/invoices/pay/attempts/abc")); rec.Code != http.StatusOK {
		t.Errorf("an attempt's status on the public host: %d, want it to reach the API", rec.Code)
	}
}

// UserSatisfies is not what this fake is about: true.
func (allowAllAccess) UserSatisfies(context.Context, uuid.UUID, contracts.Rule) (bool, error) {
	return true, nil
}

func (allowAllAccess) SessionLive(context.Context, uuid.UUID) (uuid.UUID, bool, error) {
	return uuid.Nil, false, nil
}

// Options.Live answers exactly /api/v1/live, ahead of the API; without it
// (LIVE_ENABLED=0) the path is the API's 404 problem.
func TestNew_MountsTheLiveEndpointAtItsPathOnly(t *testing.T) {
	live := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	f := newFixture(t, func(_ *config.Config, o *Options) {
		o.API = composedAPI(t)
		o.Live = live
	})
	if rec := f.do(request(http.MethodGet, "https://vantigo.example.com/api/v1/live?v=1")); rec.Code != http.StatusTeapot {
		t.Errorf("/api/v1/live: status %d, want the live handler's", rec.Code)
	}
	for _, path := range []string{"/api/v1/live/", "/api/v1/livex"} {
		if rec := f.do(request(http.MethodGet, "https://vantigo.example.com"+path)); rec.Code != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", path, rec.Code)
		}
	}

	off := newFixture(t, func(_ *config.Config, o *Options) { o.API = composedAPI(t) })
	rec := off.do(request(http.MethodGet, "https://vantigo.example.com/api/v1/live?v=1"))
	if rec.Code != http.StatusNotFound || rec.Header().Get("Content-Type") != "application/problem+json" {
		t.Errorf("no live handler: status %d Content-Type %q, want the 404 problem", rec.Code, rec.Header().Get("Content-Type"))
	}
}

// The browser reports' endpoint is behind the cross-origin guard, absent from
// the public host, and the API's 404 when reporting is off.
func TestServer_BrowserTelemetry(t *testing.T) {
	const app, pay, path = "https://vantigo.example.com", "https://pay.example.com", "/api/telemetry/browser"
	taken := 0
	on := newFixture(t, func(cfg *config.Config, o *Options) {
		cfg.PublicOrigin, cfg.PublicHostname, cfg.PublicBaseURL = pay, "pay.example.com", pay
		o.BrowserTelemetry = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			taken++
			w.WriteHeader(http.StatusNoContent)
		})
	})
	for _, c := range []struct {
		name string
		req  *http.Request
		want int
	}{
		{"same origin", request(http.MethodPost, app+path, "Sec-Fetch-Site", "same-origin"), http.StatusNoContent},
		{"another site", request(http.MethodPost, app+path, "Sec-Fetch-Site", "cross-site"), http.StatusForbidden},
		{"a sibling subdomain", request(http.MethodPost, app+path, "Sec-Fetch-Site", "same-site"), http.StatusForbidden},
		{"another origin", request(http.MethodPost, app+path, "Origin", "https://evil.example"), http.StatusForbidden},
		{"the public host", request(http.MethodPost, pay+path, "Sec-Fetch-Site", "same-origin"), http.StatusNotFound},
		{"below the path", request(http.MethodPost, app+path+"/x", "Sec-Fetch-Site", "same-origin"), http.StatusNotFound},
	} {
		if rec := on.do(c.req); rec.Code != c.want {
			t.Errorf("%s: %d, want %d", c.name, rec.Code, c.want)
		}
	}
	if taken != 1 {
		t.Errorf("the endpoint was reached %d times, want once", taken)
	}
	if rec := newFixture(t, nil).do(request(http.MethodPost, app+path)); rec.Code != http.StatusNotFound {
		t.Errorf("off: %d, want the API's 404", rec.Code)
	}
}
