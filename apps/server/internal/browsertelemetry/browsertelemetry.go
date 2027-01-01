// Package browsertelemetry takes the errors and failed requests the web app
// reports and writes each to the process log as a vantigo.browser.error
// record, which reaches the same telemetry stack as the server's own
// (Kubernetes readiness design KR26–KR30).
//
// The endpoint is open to signed-out pages, so it is a write path from the
// internet into the installation's logs. Every field is therefore hostile
// (scrub.go), a client is limited in PostgreSQL across replicas, each process
// caps what it writes, and whatever happens the answer is an empty 204: a
// broken page learns nothing it could retry on.
package browsertelemetry

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/vantigo-io/vantigo/server/internal/httpx"
	"github.com/vantigo-io/vantigo/server/internal/ratelimit"
	"github.com/vantigo-io/vantigo/server/internal/telemetry"
)

// Path is where the shell posts its batches, relative to the base path.
const Path = "/api/telemetry/browser"

// Record is the message of every record written.
const Record = "vantigo.browser.error"

// The limits (KR27, KR28).
const (
	maxBodyBytes          = 64 << 10
	maxEvents             = 20
	podPerSecond          = 50
	podAnonymousPerSecond = 10
)

var (
	signedIn  = ratelimit.Policy{Name: "browser_telemetry", Limit: 30, Window: 10 * time.Minute}
	signedOut = ratelimit.Policy{Name: "browser_telemetry_anonymous", Limit: 5, Window: 10 * time.Minute}
)

// Why events were dropped: the reason attribute of vantigo.browser.dropped.
const (
	droppedTooLarge    = "too_large"
	droppedInvalid     = "invalid"
	droppedBatch       = "batch_limit"
	droppedRateLimited = "rate_limited"
	droppedPod         = "pod_limit"
	droppedUnavailable = "unavailable"
)

var droppedEvents, _ = otel.Meter("github.com/vantigo-io/vantigo/server/internal/browsertelemetry").Int64Counter("vantigo.browser.dropped",
	metric.WithDescription("Browser error reports dropped before they were logged, by reason"), metric.WithUnit("{event}"))

// Options are the handler's collaborators.
type Options struct {
	Logger *slog.Logger
	// Limiter counts batches per client across replicas.
	Limiter interface {
		Count(context.Context, ratelimit.Policy, string) (ratelimit.Decision, error)
	}
	// SessionUser is the person whose live session the request carries. It
	// must not slide the session's idle window: a page that reports errors
	// by itself is not a person at work.
	SessionUser func(*http.Request) (uuid.UUID, bool, error)
	// Route is the contract path a method and an API path match, or "".
	Route func(method, path string) string
	// Modules are the enabled modules, which a page's route is attributed to.
	Modules []string
	// Clock is what the per-process caps count seconds by.
	Clock func() time.Time
	// Release is the version this binary is, and MapStack rewrites a stack of
	// its web app to the sources (KR30); nil leaves stacks minified. A tab on
	// another release keeps its stack: the maps here are not that build's.
	Release  string
	MapStack func(stack string) string
}

type batch struct {
	Release string  `json:"release"`
	Events  []event `json:"events"`
}

// event is one report as the shell sends it. Kind is "error" (uncaught),
// "rejection" (an unhandled promise), "render" (caught by an error page) or
// "request" (an API call that answered 5xx, or nothing: status 0).
type event struct {
	Kind    string `json:"kind"`
	Route   string `json:"route"`
	Type    string `json:"type"`
	Message string `json:"message"`
	Stack   string `json:"stack"`
	Method  string `json:"method"`
	Path    string `json:"path"`
	Status  int    `json:"status"`
	TraceID string `json:"traceId"`
	SpanID  string `json:"spanId"`
}

type handler struct {
	Options
	all, anonymous window
}

// Handler serves Path. It must run behind the cross-origin guard.
func Handler(o Options) http.Handler {
	return &handler{Options: o, all: window{limit: podPerSecond}, anonymous: window{limit: podAnonymousPerSecond}}
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		httpx.WriteProblem(w, r, http.StatusMethodNotAllowed, "")
		return
	}
	telemetry.SetRoute(r.Context(), http.MethodPost, Path)
	w.Header().Set("Cache-Control", "no-store")
	h.take(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) take(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	// A form or text/plain is what another site can post without a
	// preflight; the shell sends neither.
	if ct, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || ct != "application/json" {
		drop(ctx, droppedInvalid, 1)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if err != nil {
		reason := droppedInvalid
		if tooLarge := (*http.MaxBytesError)(nil); errors.As(err, &tooLarge) {
			reason = droppedTooLarge
		}
		drop(ctx, reason, 1)
		return
	}
	var b batch
	if err := json.Unmarshal(body, &b); err != nil || len(b.Events) == 0 {
		drop(ctx, droppedInvalid, 1)
		return
	}
	if over := len(b.Events) - maxEvents; over > 0 {
		drop(ctx, droppedBatch, over)
		b.Events = b.Events[:maxEvents]
	}

	user, signed, err := h.SessionUser(r)
	if err != nil {
		drop(ctx, droppedUnavailable, len(b.Events))
		return
	}
	policy, client := signedOut, httpx.ClientIP(r)
	if signed {
		policy, client = signedIn, user.String()
	}
	// Fails closed: with the database away nothing bounds the client.
	d, err := h.Limiter.Count(ctx, policy, client)
	if err != nil {
		drop(ctx, droppedUnavailable, len(b.Events))
		return
	}
	if !d.Allowed {
		drop(ctx, droppedRateLimited, len(b.Events))
		return
	}

	common := []slog.Attr{
		slog.String("browser", browserFamily(r.UserAgent())),
		slog.String("release", shaped(b.Release, 64, releaseShape)),
	}
	if signed {
		common = append(common, slog.String("user_id", user.String()), slog.String("user_kind", "person"))
	}
	for _, e := range b.Events {
		level, attrs, stack, ok := h.record(e)
		if !ok {
			drop(ctx, droppedInvalid, 1)
			continue
		}
		now := h.Clock()
		if (!signed && !h.anonymous.take(now)) || !h.all.take(now) {
			drop(ctx, droppedPod, 1)
			continue
		}
		// Mapped only once admitted, so the caps bound that work too.
		if stack != "" && h.MapStack != nil && b.Release == h.Release {
			stack = wholeLines(h.MapStack(stack), maxStackBytes)
		}
		if level == slog.LevelError {
			attrs = append(attrs, slog.String("stack", stack))
		}
		// Not the request's context: its span is the report's own, and a
		// trace_id on the record would lead there rather than to the failure.
		h.Logger.LogAttrs(context.Background(), level, Record, append(attrs, common...)...)
	}
}

// record is e as the attributes to log and, for an error, its stack, or false
// when e is not a report the shell makes.
func (h *handler) record(e event) (slog.Level, []slog.Attr, string, bool) {
	// An index route is "/customers/" to the router: the same page as "/customers".
	route := shaped(e.Route, maxRouteBytes, routeShape)
	if len(route) > 1 {
		route = strings.TrimSuffix(route, "/")
	}
	attrs := []slog.Attr{slog.String("kind", e.Kind), slog.String("app", h.app(route)), slog.String("route", route)}
	switch e.Kind {
	case "error", "rejection", "render":
		typ := shaped(e.Type, 64, errorTypeShape)
		if typ == "" {
			typ = "Error"
		}
		return slog.LevelError, append(attrs,
			slog.String("error_type", typ),
			slog.String("error_message", scrubMessage(e.Message)),
		), scrubStack(e.Stack), true
	case "request":
		// 4xx answers are ordinary and never reported (KR26).
		if !knownMethod[e.Method] || (e.Status != 0 && (e.Status < 500 || e.Status > 599)) {
			return 0, nil, "", false
		}
		attrs = append(attrs, slog.String("method", e.Method), slog.Int("status", e.Status))
		if path := shaped(e.Path, maxPathBytes, pathShape); path != "" {
			attrs = append(attrs, slog.String("api_route", h.Route(e.Method, path)))
		}
		if traceShape.MatchString(e.TraceID) && spanShape.MatchString(e.SpanID) {
			attrs = append(attrs, slog.String("browser_trace_id", e.TraceID), slog.String("browser_span_id", e.SpanID))
		}
		return slog.LevelWarn, attrs, "", true
	default:
		return 0, nil, "", false
	}
}

// app is the enabled module a page's route belongs to, else "host".
func (h *handler) app(route string) string {
	first, _, _ := strings.Cut(strings.TrimPrefix(route, "/"), "/")
	if slices.Contains(h.Modules, first) {
		return first
	}
	return "host"
}

func drop(ctx context.Context, reason string, n int) {
	droppedEvents.Add(ctx, int64(n), metric.WithAttributes(attribute.String("reason", reason)))
}

// window admits limit events in each second of the clock.
type window struct {
	limit  int
	mu     sync.Mutex
	second int64
	taken  int
}

func (w *window) take(now time.Time) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if s := now.Unix(); s != w.second {
		w.second, w.taken = s, 0
	}
	if w.taken >= w.limit {
		return false
	}
	w.taken++
	return true
}
