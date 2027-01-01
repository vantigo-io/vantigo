package management_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/vantigo-io/vantigo/server/internal/events"
	"github.com/vantigo-io/vantigo/server/internal/management"
)

var (
	nextToken  = strings.Repeat("n", 32)
	usageToken = strings.Repeat("u", 32)
	nextUsage  = strings.Repeat("v", 32)
)

func day(s string) time.Time {
	d, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return d
}

// noDeliveries fails the test when the outbox is reached.
type noDeliveries struct{ t *testing.T }

func (d noDeliveries) List(context.Context, string) ([]events.DeliveryRecord, error) {
	return nil, nil
}

func (d noDeliveries) Retry(context.Context, int64) error {
	d.t.Error("a retry reached the outbox")
	return nil
}

func (d noDeliveries) Skip(context.Context, int64, string) error {
	d.t.Error("a skip reached the outbox")
	return nil
}

func usageHandler(t *testing.T, o management.Options) http.Handler {
	t.Helper()
	o.UsageTokens = []string{usageToken, nextUsage}
	o.Deliveries = noDeliveries{t}
	if o.Clock == nil {
		o.Clock = func() time.Time { return time.Date(2026, 11, 21, 10, 0, 0, 5, time.UTC) }
	}
	if o.Usage == nil {
		o.Usage = func(context.Context, time.Time, time.Time) (management.Usage, error) { return management.Usage{}, nil }
	}
	return handler(o, token, nextToken)
}

// KR31: the answer, whole. It is compared as text so a field added later —
// which might say who was counted — fails here first.
func TestUsage_TheAnswer(t *testing.T) {
	h := usageHandler(t, management.Options{
		Tenant:  "acme",
		Modules: []string{"customers", "invoices"},
		Usage: func(context.Context, time.Time, time.Time) (management.Usage, error) {
			return management.Usage{
				Seats: 38, ActiveUsers30d: 30, Agents: 2, Integrations: 3, DatabaseBytes: 123456789,
				Counters: []management.UsageCounter{
					{Metric: "seats.max", Day: day("2026-11-17"), Value: 38, Final: true},
					{Metric: "users.active", Day: day("2026-11-20"), Value: 27},
				},
			}, nil
		},
	})
	res := get(t, h, "/management/usage", "Bearer "+usageToken, "10.1.2.3:9090")
	raw, _ := io.ReadAll(res.Body)
	want := `{"tenant":"acme","version":"1.4.2","generatedAt":"2026-11-21T10:00:00Z",` +
		`"gauges":{"seats":38,"activeUsers30d":30,"agents":2,"integrations":3,"modules":["customers","invoices"],"databaseBytes":123456789},` +
		`"counters":[{"metric":"seats.max","day":"2026-11-17","value":38,"final":true},` +
		`{"metric":"users.active","day":"2026-11-20","value":27,"final":false}]}`
	if res.StatusCode != http.StatusOK || strings.TrimSpace(string(raw)) != want {
		t.Errorf("%d\n got %s\nwant %s", res.StatusCode, raw, want)
	}
	if got := res.Header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q", got)
	}
}

func TestUsage_WithNothingToReport(t *testing.T) {
	raw, _ := io.ReadAll(get(t, usageHandler(t, management.Options{}), "/management/usage", "Bearer "+token, "").Body)
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	if tenant, there := body["tenant"]; !there || tenant != nil {
		t.Errorf("tenant = %v, want null when unset", tenant)
	}
	if !strings.Contains(string(raw), `"counters":[]`) || !strings.Contains(string(raw), `"modules":[]`) {
		t.Errorf("body = %s, want empty lists, not null", raw)
	}
}

func TestUsage_TheRange(t *testing.T) {
	var from, to time.Time
	h := usageHandler(t, management.Options{Usage: func(_ context.Context, f, u time.Time) (management.Usage, error) {
		from, to = f, u
		return management.Usage{}, nil
	}})
	for query, want := range map[string][2]string{
		"":                               {"2026-10-22", "2026-11-21"}, // 31 days
		"?to=2026-11-10":                 {"2026-10-11", "2026-11-10"},
		"?from=2026-11-01":               {"2026-11-01", "2026-11-21"},
		"?from=2026-11-20&to=2026-11-20": {"2026-11-20", "2026-11-20"},
		"?from=2025-10-18&to=2026-11-21": {"2025-10-18", "2026-11-21"}, // 400 days
	} {
		if res := get(t, h, "/management/usage"+query, "Bearer "+usageToken, ""); res.StatusCode != http.StatusOK {
			t.Errorf("%q: %d", query, res.StatusCode)
		}
		if !from.Equal(day(want[0])) || !to.Equal(day(want[1])) {
			t.Errorf("%q: %s to %s, want %v", query, from.Format(time.DateOnly), to.Format(time.DateOnly), want)
		}
	}
	for _, query := range []string{
		"?from=yesterday", "?to=2026-11-31", "?to=2026-11-20T10:00:00Z",
		"?from=2026-11-21&to=2026-11-20", "?from=2026-11-22",
		"?from=2025-10-17&to=2026-11-21", // 401 days
	} {
		if res := get(t, h, "/management/usage"+query, "Bearer "+usageToken, ""); res.StatusCode != http.StatusBadRequest {
			t.Errorf("%q: %d, want 400", query, res.StatusCode)
		}
	}
}

func TestUsage_ASourceFailureIs503WithoutDetail(t *testing.T) {
	h := usageHandler(t, management.Options{Usage: func(context.Context, time.Time, time.Time) (management.Usage, error) {
		return management.Usage{}, errors.New("secret-database-detail")
	}})
	res := get(t, h, "/management/usage", "Bearer "+usageToken, "")
	raw, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusServiceUnavailable || strings.Contains(string(raw), "secret-database-detail") {
		t.Errorf("%d %s", res.StatusCode, raw)
	}
}

// KR40, KR41: what each token reaches. Both values of each variable work; a
// usage token is 403 everywhere else, existing or not; anything else is 401.
func TestTokens_WhatEachReaches(t *testing.T) {
	h := usageHandler(t, management.Options{})
	const status, usage, list, retry, skip, unknown = "GET /management/status", "GET /management/usage",
		"GET /management/events/deliveries", "POST /management/events/deliveries/1/retry",
		"POST /management/events/deliveries/1/skip", "GET /management/other"
	full := map[string]int{status: 200, usage: 200, list: 200, unknown: 404, "POST /management/usage": 405}
	usageOnly := map[string]int{status: 200, usage: 200, list: 403, retry: 403, skip: 403, unknown: 403, "POST /management/usage": 403}
	none := map[string]int{status: 401, usage: 401, list: 401, retry: 401, skip: 401, unknown: 401}
	for name, tc := range map[string]struct {
		authorization string
		want          map[string]int
	}{
		"management":             {"Bearer " + token, full},
		"management, the next":   {"Bearer " + nextToken, full},
		"usage":                  {"Bearer " + usageToken, usageOnly},
		"usage, the next":        {"Bearer " + nextUsage, usageOnly},
		"none":                   {"", none},
		"empty":                  {"Bearer ", none},
		"unknown":                {"Bearer " + strings.Repeat("x", 32), none},
		"a prefix":               {"Bearer " + usageToken[:31], none},
		"one character more":     {"Bearer " + usageToken + "u", none},
		"other case":             {"Bearer " + strings.ToUpper(usageToken), none},
		"the variable as it was": {"Bearer " + usageToken + "," + nextUsage, none},
		"wrong scheme":           {"Basic " + usageToken, none},
		"bare":                   {usageToken, none},
	} {
		for route, want := range tc.want {
			method, path, _ := strings.Cut(route, " ")
			req := httptest.NewRequest(method, path, strings.NewReader(`{"note":"x"}`))
			if tc.authorization != "" {
				req.Header.Set("Authorization", tc.authorization)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != want {
				t.Errorf("%s: %s answered %d, want %d", name, route, rec.Code, want)
			}
			if got := rec.Header().Get("WWW-Authenticate"); (rec.Code == 401) != (got == "Bearer") {
				t.Errorf("%s: %s answered %d with WWW-Authenticate %q", name, route, rec.Code, got)
			}
			if strings.Contains(rec.Body.String(), usageToken) {
				t.Errorf("%s: %s echoes a token", name, route)
			}
		}
	}
}

// A usage token alone leaves every other route closed, and an empty one is
// no token.
func TestTokens_AUsageTokenAlone(t *testing.T) {
	build := func(usageTokens ...string) http.Handler {
		return management.Handler(management.Options{
			Logger: slog.New(slog.DiscardHandler), UsageTokens: usageTokens, Deliveries: noDeliveries{t},
			Usage: func(context.Context, time.Time, time.Time) (management.Usage, error) { return management.Usage{}, nil },
		})
	}
	h := build(usageToken)
	if res := get(t, h, "/management/usage", "Bearer "+usageToken, ""); res.StatusCode != http.StatusOK {
		t.Errorf("usage: %d", res.StatusCode)
	}
	if res := get(t, h, "/management/events/deliveries", "Bearer "+usageToken, ""); res.StatusCode != http.StatusForbidden {
		t.Errorf("deliveries: %d, want 403", res.StatusCode)
	}
	for _, h := range []http.Handler{build(), build("")} {
		for _, authorization := range []string{"", "Bearer ", "Bearer x"} {
			if res := get(t, h, "/management/usage", authorization, ""); res.StatusCode != http.StatusUnauthorized {
				t.Errorf("no token configured, %q: %d, want 401", authorization, res.StatusCode)
			}
		}
	}
}
