// Package server assembles the production HTTP handler from the platform
// packages. cmd/vantigo builds the Options; tests drive the whole stack
// through New exactly as production runs it.
package server

import (
	"io/fs"
	"log/slog"
	"net/http"
	"strings"

	"github.com/vantigo-io/vantigo/server/internal/apiref"
	"github.com/vantigo-io/vantigo/server/internal/browsertelemetry"
	"github.com/vantigo-io/vantigo/server/internal/config"
	"github.com/vantigo-io/vantigo/server/internal/docs"
	"github.com/vantigo-io/vantigo/server/internal/httpx"
	"github.com/vantigo-io/vantigo/server/internal/module"
	"github.com/vantigo-io/vantigo/server/internal/security"
	"github.com/vantigo-io/vantigo/server/internal/web"
)

// Options are the collaborators the handler is assembled from.
type Options struct {
	Config *config.Config
	Logger *slog.Logger
	Index  *web.Index
	Assets fs.FS
	// Docs is the embedded documentation site served under /docs. Nil serves
	// the build compiled into this binary (the placeholder in a test build).
	Docs   fs.FS
	Health http.Handler
	// API serves everything under /api/ and receives the full path. Nil
	// answers every API path with a 404 problem.
	API http.Handler
	// Live is the live hub's socket endpoint (live design L2), matched at
	// exactly /api/v1/live inside the /api branch, ahead of API and the
	// CSRF guard (which lets every GET through regardless): the hub checks
	// the handshake's origin itself. Nil — LIVE_ENABLED=0, or a process that
	// builds no hub — leaves the path to API, which answers 404.
	Live http.Handler
	// BrowserTelemetry takes the web app's error reports (Kubernetes
	// readiness KR27), matched at exactly browsertelemetry.Path ahead of API
	// and behind the CSRF guard. Nil — BROWSER_TELEMETRY_ENABLED off — leaves
	// the path to API, which answers 404.
	BrowserTelemetry http.Handler
}

// livePath is where Options.Live is matched.
const livePath = "/api/v1/live"

// New returns the process's HTTP handler.
func New(o Options) http.Handler {
	api := o.API
	if api == nil {
		api = http.HandlerFunc(httpx.NotFound)
	}

	// CSRF: unsafe cross-site browser requests are rejected (Sec-Fetch-Site,
	// falling back to Origin against Host). APP_URL is trusted explicitly so a
	// proxy that rewrites Host does not turn same-origin requests into
	// rejections. Requests with neither header are non-browser clients and
	// pass. Session cookies are SameSite=Strict as the second layer.
	csrf := http.NewCrossOriginProtection()
	if err := csrf.AddTrustedOrigin(o.Config.AppOrigin); err != nil {
		panic("server: APP_URL is not a valid origin: " + err.Error()) // config.Load already validated it
	}
	csrf.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpx.WriteProblem(w, r, http.StatusForbidden, "Cross-origin requests are not allowed.")
	}))
	apiHandler := csrf.Handler(api)
	var browserReports http.Handler
	if o.BrowserTelemetry != nil {
		browserReports = csrf.Handler(o.BrowserTelemetry)
	}

	documentation := o.Docs
	if documentation == nil {
		documentation = docs.Assets()
	}
	docsHandler := docs.Handler(documentation, o.Config.BasePath)
	reference := apiref.Handler(apiref.Assets())
	discovery := oauthDiscovery(o.Config)

	mux := http.NewServeMux()
	mux.Handle("/health/", o.Health)
	// Both patterns: the exact one keeps mux from answering /docs with its own
	// redirect, which would not carry the base path.
	mux.Handle(docs.Prefix, docsHandler)
	mux.Handle(docs.Prefix+"/", docsHandler)
	mux.Handle("/", web.Handler(o.Assets, o.Index))

	// The API subtree is matched here rather than registered on mux, because
	// http.ServeMux cleans the request path and redirects when the cleaned
	// form differs: "/api/v1/customers//contacts" would answer 307 pointing
	// at the real path instead of reaching the API at all. .NET answered 404
	// there, and the module router's own matcher deliberately refuses the
	// empty segment a doubled slash produces so it falls through to the 404
	// problem. Every API path is declared exactly by a contract, so nothing
	// under /api wants cleaning; health and the SPA keep mux's, which they do
	// want.
	root := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if path := r.URL.EscapedPath(); path == "/api" || strings.HasPrefix(path, "/api/") {
			if path == livePath && o.Live != nil {
				o.Live.ServeHTTP(w, r)
				return
			}
			if path == browsertelemetry.Path && browserReports != nil {
				browserReports.ServeHTTP(w, r)
				return
			}
			// The OAuth token and revocation endpoints are ahead of the CSRF
			// guard too (OAuth connections design A9): they read no cookie,
			// and a client that sends Origin must get RFC 6749's JSON, not
			// the guard's 403. The composition serves them only while
			// OAUTH_ENABLED is on.
			if path == module.OAuthTokenPath || path == module.OAuthRevokePath {
				api.ServeHTTP(w, r)
				return
			}
			// The API reference (API access design K26): /api itself for a
			// browser, and the page's files. Everything else under /api,
			// /api for an API client included, is the API's.
			if path == apiref.Path {
				w.Header().Add("Vary", "Accept")
			}
			if apiref.Serves(r, path) {
				reference.ServeHTTP(w, r)
				return
			}
			apiHandler.ServeHTTP(w, r)
			return
		}
		// The OAuth discovery documents, and the 404 every other path under
		// /.well-known/ answers instead of the SPA (C12, A13).
		if isWellKnown(r.URL.EscapedPath()) {
			discovery.ServeHTTP(w, r)
			return
		}
		mux.ServeHTTP(w, r)
	})

	// config.Load refuses hops without CIDRs outside development, so in a
	// loaded configuration this only ever fires in development.
	if o.Config.TrustedProxyHops > 0 && len(o.Config.TrustedProxyCIDRs) == 0 {
		o.Logger.Warn("TRUSTED_PROXY_HOPS is set without TRUSTED_PROXY_CIDRS; forwarded headers are trusted from any peer")
	}

	middleware := []func(http.Handler) http.Handler{
		httpx.Forwarded(o.Config.TrustedProxyHops, o.Config.TrustedProxyCIDRs),
		httpx.RequestID,
		httpx.RequestLog(o.Logger, o.Config.BasePath),
		httpx.Recover(o.Logger),
		security.Headers(security.HeaderOptions{
			InlineScriptHash: o.Index.InlineScriptHash,
			ReportOnly:       o.Config.CSPReportOnly,
			HSTS:             !o.Config.IsDevelopment(),
		}),
		security.HostFilter(security.AllowedHosts(o.Config.AppHostname, o.Config.PublicHostname)),
		httpx.StripBasePath(o.Config.BasePath),
	}
	// PUBLIC_BASE_URL on a host of its own (payments port design D14): on it
	// the server serves only the pay page's allowlist, matched on
	// base-relative paths, so the gate runs after StripBasePath. On the same
	// host there is no gate: the operator has published APP_URL itself. The
	// public origin is deliberately not a trusted CSRF origin: the proxy
	// preserves Host, so the pay page's POST is same-origin already.
	if o.Config.PublicHostname != "" && o.Config.PublicHostname != o.Config.AppHostname {
		middleware = append(middleware, security.PublicHostGate(o.Config.PublicHostname, security.PayRoutes()))
	}
	return httpx.Chain(root, middleware...)
}
