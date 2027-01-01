package browsertelemetry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/trace"

	"github.com/vantigo-io/vantigo/server/internal/ratelimit"
	"github.com/vantigo-io/vantigo/server/internal/telemetry"
)

var reader = sdkmetric.NewManualReader()

func TestMain(m *testing.M) {
	otel.SetMeterProvider(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)))
	os.Exit(m.Run())
}

// droppedNow is vantigo.browser.dropped by reason so far.
func droppedNow(t *testing.T) map[string]int64 {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	out := map[string]int64{}
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if sum, ok := m.Data.(metricdata.Sum[int64]); ok && m.Name == "vantigo.browser.dropped" {
				for _, dp := range sum.DataPoints {
					v, _ := dp.Attributes.Value("reason")
					out[v.AsString()] = dp.Value
				}
			}
		}
	}
	return out
}

// fakeLimiter admits what each policy's limit says, per client, for ever.
type fakeLimiter struct {
	hits map[string]int
	err  error
}

func (f *fakeLimiter) Count(_ context.Context, p ratelimit.Policy, client string) (ratelimit.Decision, error) {
	if f.err != nil {
		return ratelimit.Decision{}, f.err
	}
	f.hits[p.Name+":"+client]++
	return ratelimit.Decision{Allowed: f.hits[p.Name+":"+client] <= p.Limit}, nil
}

type rig struct {
	t       *testing.T
	h       http.Handler
	logs    bytes.Buffer
	limiter *fakeLimiter
	user    uuid.UUID
	userErr error
	now     time.Time
}

func newRig(t *testing.T) *rig {
	r := &rig{t: t, limiter: &fakeLimiter{hits: map[string]int{}}, now: time.Unix(1_800_000_000, 0)}
	r.h = Handler(Options{
		Logger:      telemetry.NewLogger(&r.logs, slog.LevelInfo, false, "acme"),
		Limiter:     r.limiter,
		SessionUser: func(*http.Request) (uuid.UUID, bool, error) { return r.user, r.user != uuid.Nil, r.userErr },
		Route: func(method, path string) string {
			if method == http.MethodGet && path == "/api/v1/customers/{id}" {
				return "/api/v1/customers/{customerId}"
			}
			return ""
		},
		Modules: []string{"customers"},
		Clock:   func() time.Time { return r.now },
	})
	return r
}

func (r *rig) post(body string, headers ...string) {
	r.t.Helper()
	req := httptest.NewRequest(http.MethodPost, Path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	rec := httptest.NewRecorder()
	r.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		r.t.Errorf("answered %d %q, want an empty 204", rec.Code, rec.Body)
	}
}

func (r *rig) send(release string, events ...event) {
	r.t.Helper()
	body, err := json.Marshal(batch{Release: release, Events: events})
	if err != nil {
		r.t.Fatal(err)
	}
	r.post(string(body))
}

// records are the log lines so far, which it forgets.
func (r *rig) records() []map[string]any {
	r.t.Helper()
	var out []map[string]any
	for line := range strings.Lines(r.logs.String()) {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			r.t.Fatalf("log line %q: %v", line, err)
		}
		if m["msg"] != Record {
			r.t.Errorf("msg = %v", m["msg"])
		}
		out = append(out, m)
	}
	r.logs.Reset()
	return out
}

func boom() event {
	return event{Kind: "error", Route: "/customers/", Type: "TypeError", Message: "boom"}
}

func wantFields(t *testing.T, got map[string]any, want map[string]any) {
	t.Helper()
	for k, v := range want {
		if fmt.Sprint(got[k]) != fmt.Sprint(v) {
			t.Errorf("%s = %v, want %v", k, got[k], v)
		}
	}
}

func TestHandler_RecordsAnErrorAndAFailedRequest(t *testing.T) {
	r := newRig(t)
	r.user = uuid.MustParse("0195f3a2-1111-7abc-8def-0123456789ab")
	body, _ := json.Marshal(batch{Release: "v1.2.3", Events: []event{
		{Kind: "render", Route: "/customers/$customerId", Type: "TypeError", Message: "x.map is not a function",
			Stack: "at render (/assets/index-BfQ1.js:1:2345)\nat async new (/assets/a.js:1:2)"},
		{Kind: "request", Route: "/customers/$customerId", Method: "GET", Path: "/api/v1/customers/{id}", Status: 502,
			TraceID: "0af7651916cd43dd8448eb211c80319c", SpanID: "b7ad6b7169203331"},
	}})
	r.post(string(body), "User-Agent", "Mozilla/5.0 (X11; Linux) Chrome/150.0 Safari/537.36 Edg/150.0")

	got := r.records()
	if len(got) != 2 {
		t.Fatalf("%d records, want 2", len(got))
	}
	common := map[string]any{"app": "customers", "route": "/customers/$customerId", "release": "v1.2.3", "browser": "edge",
		"user_id": r.user.String(), "user_kind": "person", "tenant": "acme"}
	wantFields(t, got[0], common)
	wantFields(t, got[1], common)
	wantFields(t, got[0], map[string]any{"level": "ERROR", "kind": "render", "error_type": "TypeError",
		"error_message": "x.map is not a function", "stack": "at render (/assets/index-BfQ1.js:1:2345)\nat async new (/assets/a.js:1:2)"})
	wantFields(t, got[1], map[string]any{"level": "WARN", "kind": "request", "method": "GET", "status": 502,
		"api_route": "/api/v1/customers/{customerId}", "browser_trace_id": "0af7651916cd43dd8448eb211c80319c", "browser_span_id": "b7ad6b7169203331"})
}

// Every field carries personal data, a token or an attempt to forge a line;
// none of it may reach a record.
func TestHandler_HostileFieldsNeverReachARecord(t *testing.T) {
	const evil = "kari@example.com?token=s3cr3t\n{\"level\":\"ERROR\",\"msg\":\"forged\"}"
	r := newRig(t)
	r.send(evil,
		event{Kind: "error", Route: "/customers?search=Kari", Type: evil, Message: evil, Stack: evil + "\nat kari@example.com (/assets/a.js:1:1)\nat ok (https://evil.example/Kari.js:1:1)"},
		event{Kind: "request", Route: "/customers/Kari", Method: "GET", Path: "/api/v1/customers/Kari?token=s3cr3t", Status: 500, TraceID: evil, SpanID: evil},
		event{Kind: "request", Route: "/customers/4711", Method: "GET", Path: "/api/v1/unknown/{id}", Status: 0, TraceID: strings.Repeat("A", 32), SpanID: "b7ad6b7169203331"},
		event{Kind: evil, Message: "x"},
		event{Kind: "request", Method: evil, Status: 500},
		event{Kind: "request", Method: "GET", Status: 404},
		event{Kind: "request", Method: "GET", Status: 200},
	)
	raw := r.logs.String()
	for _, bad := range []string{"kari", "Kari", "example", "s3cr3t", "4711", "AAAA"} {
		if strings.Contains(raw, bad) {
			t.Errorf("the log holds %q:\n%s", bad, raw)
		}
	}
	got := r.records()
	if len(got) != 3 {
		t.Fatalf("%d records, want the error and the two 5xx or unanswered requests", len(got))
	}
	wantFields(t, got[0], map[string]any{"level": "ERROR", "route": "", "app": "host", "release": "", "error_type": "Error", "stack": ""})
	if _, ok := got[1]["browser_trace_id"]; ok {
		t.Error("a malformed trace ID was recorded")
	}
	wantFields(t, got[2], map[string]any{"api_route": "", "status": 0})
}

func TestHandler_TruncatesMessagesAndStacks(t *testing.T) {
	r := newRig(t)
	frame := "at render (/assets/index-BfQ1.js:1:2345)\n"
	r.send("v1", event{Kind: "error", Message: strings.Repeat("blåbær ", 2000), Stack: strings.Repeat(frame, 500)})
	got := r.records()[0]
	msg, stack := got["error_message"].(string), got["stack"].(string)
	if len(msg) > maxMessageBytes || len(msg) < maxMessageBytes-8 || !utf8.ValidString(msg) {
		t.Errorf("message is %d bytes, valid %v", len(msg), utf8.ValidString(msg))
	}
	if len(stack) > maxStackBytes || len(stack) < maxStackBytes-len(frame) {
		t.Errorf("stack is %d bytes", len(stack))
	}
}

func TestHandler_DropsWhatItCannotTake(t *testing.T) {
	r := newRig(t)
	before := droppedNow(t)
	good, _ := json.Marshal(batch{Events: []event{boom()}})
	r.post(`{"events":[{"kind":"error","message":"` + strings.Repeat("a", maxBodyBytes) + `"}]}`) // too_large
	r.post(`not json`)
	r.post(``)
	r.post(`[]`)
	r.post(`{"events":[]}`)
	r.post(`{"events":[{"kind":"request","status":"500"}]}`)
	r.post(string(good), "Content-Type", "text/plain")
	if got := r.records(); len(got) != 0 {
		t.Errorf("%d records, want none", len(got))
	}
	many := make([]event, maxEvents+5)
	for i := range many {
		many[i] = boom()
	}
	r.user = uuid.New()
	r.send("v1", many...)
	if got := r.records(); len(got) != maxEvents {
		t.Errorf("%d records of one batch, want %d", len(got), maxEvents)
	}
	after := droppedNow(t)
	for reason, want := range map[string]int64{droppedTooLarge: 1, droppedInvalid: 6, droppedBatch: 5} {
		if got := after[reason] - before[reason]; got != want {
			t.Errorf("dropped %s = %d, want %d", reason, got, want)
		}
	}
}

func TestHandler_LimitsEachClient(t *testing.T) {
	r := newRig(t)
	before := droppedNow(t)
	send := func(n int) int {
		for range n {
			r.now = r.now.Add(time.Second) // past the per-process caps
			r.send("v1", boom())
		}
		return len(r.records())
	}
	if got := send(8); got != signedOut.Limit {
		t.Errorf("signed out: %d of 8 batches recorded, want %d", got, signedOut.Limit)
	}
	r.user = uuid.New()
	if got := send(35); got != signedIn.Limit {
		t.Errorf("signed in: %d of 35 batches recorded, want %d", got, signedIn.Limit)
	}
	r.user = uuid.New()
	if got := send(1); got != 1 {
		t.Error("another person is held to the first one's count")
	}
	if got := droppedNow(t)[droppedRateLimited] - before[droppedRateLimited]; got != 8 {
		t.Errorf("dropped rate_limited = %d, want 8", got)
	}
}

func TestHandler_CapsWhatOneProcessWrites(t *testing.T) {
	r := newRig(t)
	before := droppedNow(t)
	batchOf20 := make([]event, maxEvents)
	for i := range batchOf20 {
		batchOf20[i] = boom()
	}
	r.send("v1", batchOf20...)
	if got := len(r.records()); got != podAnonymousPerSecond {
		t.Errorf("signed out: %d records in one second, want %d", got, podAnonymousPerSecond)
	}
	// Signed-out pages used 10 of the second's 50: 40 are left for everyone.
	for range 4 {
		r.user = uuid.New()
		r.send("v1", batchOf20...)
	}
	if got := len(r.records()); got != podPerSecond-podAnonymousPerSecond {
		t.Errorf("signed in: %d records in the rest of the second, want %d", got, podPerSecond-podAnonymousPerSecond)
	}
	r.now = r.now.Add(time.Second)
	r.send("v1", boom())
	got := r.records()
	if len(got) != 1 {
		t.Fatalf("the next second recorded %d, want 1", len(got))
	}
	wantFields(t, got[0], map[string]any{"route": "/customers", "app": "customers"})
	if got := droppedNow(t)[droppedPod] - before[droppedPod]; got != 50 {
		t.Errorf("dropped pod_limit = %d, want 50", got)
	}
}

func TestHandler_ADependencyAwayDropsTheBatch(t *testing.T) {
	r := newRig(t)
	r.userErr = errors.New("no database")
	r.send("v1", boom())
	r.userErr, r.limiter.err = nil, errors.New("no database")
	r.send("v1", boom())
	if got := r.records(); len(got) != 0 {
		t.Errorf("%d records, want none", len(got))
	}
}

// The report's own span must not be what the record leads to.
func TestHandler_ARecordIsNotInTheReportsTrace(t *testing.T) {
	r := newRig(t)
	body, _ := json.Marshal(batch{Events: []event{boom()}})
	sc := trace.NewSpanContext(trace.SpanContextConfig{TraceID: trace.TraceID{1}, SpanID: trace.SpanID{1}})
	req := httptest.NewRequest(http.MethodPost, Path, bytes.NewReader(body)).WithContext(trace.ContextWithSpanContext(context.Background(), sc))
	req.Header.Set("Content-Type", "application/json")
	r.h.ServeHTTP(httptest.NewRecorder(), req)
	if _, ok := r.records()[0]["trace_id"]; ok {
		t.Error("the record carries the report's trace_id")
	}
}

func TestHandler_OnlyPost(t *testing.T) {
	rec := httptest.NewRecorder()
	newRig(t).h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, Path, nil))
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodPost {
		t.Errorf("GET: %d, Allow %q", rec.Code, rec.Header().Get("Allow"))
	}
}

func TestScrubMessage(t *testing.T) {
	data, err := os.ReadFile("testdata/scrub.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct{ In, Out string }
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		got := scrubMessage(c.In)
		if got != c.Out {
			t.Errorf("scrubMessage(%q)\n got %q\nwant %q", c.In, got, c.Out)
		}
		// The shell has cleaned the message already.
		if again := scrubMessage(got); again != got {
			t.Errorf("scrubMessage(%q) is not stable: %q", got, again)
		}
	}
}

func TestBrowserFamily(t *testing.T) {
	for ua, want := range map[string]string{
		"Mozilla/5.0 (Windows NT 10.0) AppleWebKit/537.36 Chrome/150.0 Safari/537.36":      "chrome",
		"Mozilla/5.0 (Windows NT 10.0) Chrome/150.0 Safari/537.36 Edg/150.0":               "edge",
		"Mozilla/5.0 (X11; Linux x86_64; rv:150.0) Gecko/20100101 Firefox/150.0":           "firefox",
		"Mozilla/5.0 (Macintosh) AppleWebKit/605.1.15 Version/26.0 Safari/605.1.15":        "safari",
		"Mozilla/5.0 (iPhone) AppleWebKit/605.1.15 CriOS/150.0 Mobile/15E148 Safari/604.1": "chrome",
		"kari@example.com": "other",
		"":                 "other",
	} {
		if got := browserFamily(ua); got != want {
			t.Errorf("browserFamily(%q) = %q, want %q", ua, got, want)
		}
	}
}

// KR30: a stack is mapped for this release's tabs alone, after it is cleaned
// and only for an admitted event, and the record keeps its cap.
func TestHandler_MapsTheStacksOfItsOwnRelease(t *testing.T) {
	r := newRig(t)
	r.user = uuid.New()
	var asked []string
	long := false
	o := r.h.(*handler)
	o.Release = "v2"
	o.MapStack = func(stack string) string {
		asked = append(asked, stack)
		if long {
			return strings.Repeat("at f (apps/host/frontend/src/main.tsx:1:1)\n", 1000)
		}
		return strings.ReplaceAll(stack, "/assets/a.js:1:2", "apps/host/frontend/src/main.tsx:3:4")
	}
	const frame = "at f (/assets/a.js:1:2)"
	e := event{Kind: "error", Message: "boom", Stack: "Error: kari@example.com\n" + frame + "\nat f (/assets/a.js:1:2) Kari"}

	r.send("v2", e)
	if got := r.records()[0]["stack"]; got != "at f (apps/host/frontend/src/main.tsx:3:4)" {
		t.Errorf("stack = %q", got)
	}
	if len(asked) != 1 || asked[0] != frame {
		t.Errorf("mapped %q, want the cleaned stack alone", asked)
	}
	for _, release := range []string{"v1", "", "v2 "} {
		r.send(release, e)
		if got := r.records()[0]["stack"]; got != frame {
			t.Errorf("release %q: stack = %q, want it as it came", release, got)
		}
	}
	long = true
	r.send("v2", e)
	got := r.records()[0]["stack"].(string)
	if len(got) > maxStackBytes || !strings.HasSuffix(got, ":1:1)") {
		t.Errorf("a long mapped stack is %d bytes and ends %q", len(got), got[max(len(got)-20, 0):])
	}

	asked = nil
	many := make([]event, maxEvents)
	for i := range many {
		many[i] = e
	}
	r.now = r.now.Add(time.Minute)
	for range 4 {
		r.user = uuid.New()
		r.send("v2", many...)
	}
	if len(asked) != podPerSecond {
		t.Errorf("mapped %d stacks in one second, want the %d admitted", len(asked), podPerSecond)
	}
}
