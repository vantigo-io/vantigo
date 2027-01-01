package management

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/vantigo-io/vantigo/server/internal/httpx"
)

const (
	// usageDefaultDays is the range answered when none is asked for.
	usageDefaultDays = 31
	// usageMaxDays is the longest range, which is as long as days are kept
	// (usage.RetentionDays).
	usageMaxDays = 400
)

// Usage is the installation's consumption: what there is now, and the
// counters of the days asked for.
type Usage struct {
	Seats          int64
	ActiveUsers30d int64
	Agents         int64
	Integrations   int64
	DatabaseBytes  int64
	Counters       []UsageCounter
}

// UsageCounter is one metric on one UTC day. Final says that nothing adds to
// the day by itself any more.
type UsageCounter struct {
	Metric string
	Day    time.Time
	Value  int64
	Final  bool
}

type usageBody struct {
	// Tenant is null when VANTIGO_TENANT_ID is unset.
	Tenant      *string            `json:"tenant"`
	Version     string             `json:"version"`
	GeneratedAt time.Time          `json:"generatedAt"`
	Gauges      usageGauges        `json:"gauges"`
	Counters    []usageCounterBody `json:"counters"`
}

type usageGauges struct {
	Seats          int64    `json:"seats"`
	ActiveUsers30d int64    `json:"activeUsers30d"`
	Agents         int64    `json:"agents"`
	Integrations   int64    `json:"integrations"`
	Modules        []string `json:"modules"`
	DatabaseBytes  int64    `json:"databaseBytes"`
}

type usageCounterBody struct {
	Metric string `json:"metric"`
	Day    string `json:"day"`
	Value  int64  `json:"value"`
	Final  bool   `json:"final"`
}

// mountUsage serves GET /management/usage (Kubernetes readiness design KR31):
// numbers, metric names and the enabled modules, never who or what was
// counted.
func mountUsage(mux *http.ServeMux, o Options) {
	clock := o.Clock
	if clock == nil {
		clock = time.Now
	}
	mux.HandleFunc("GET /management/usage", func(w http.ResponseWriter, r *http.Request) {
		now := clock().UTC()
		from, to, err := usageRange(r.URL.Query(), now)
		if err != nil {
			httpx.WriteProblem(w, r, http.StatusBadRequest, err.Error())
			return
		}
		u, err := o.Usage(r.Context(), from, to)
		if err != nil {
			o.Logger.ErrorContext(r.Context(), "management usage failed", "error", err)
			httpx.WriteProblem(w, r, http.StatusServiceUnavailable, "The usage is not available.")
			return
		}
		body := usageBody{
			Version:     o.Version,
			GeneratedAt: now.Truncate(time.Second),
			Gauges: usageGauges{
				Seats: u.Seats, ActiveUsers30d: u.ActiveUsers30d, Agents: u.Agents, Integrations: u.Integrations,
				Modules: append([]string{}, o.Modules...), DatabaseBytes: u.DatabaseBytes,
			},
			Counters: make([]usageCounterBody, 0, len(u.Counters)),
		}
		if o.Tenant != "" {
			body.Tenant = &o.Tenant
		}
		for _, c := range u.Counters {
			body.Counters = append(body.Counters, usageCounterBody{c.Metric, c.Day.Format(time.DateOnly), c.Value, c.Final})
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(body)
	})
}

// usageRange reads ?from= and ?to=, UTC dates and both included. to defaults
// to today and from to 30 days before to. The error is the caller's to read.
func usageRange(q url.Values, now time.Time) (from, to time.Time, err error) {
	read := func(name string, fallback time.Time) (time.Time, error) {
		v := q.Get(name)
		if v == "" {
			return fallback, nil
		}
		d, err := time.Parse(time.DateOnly, v)
		if err != nil {
			return time.Time{}, fmt.Errorf("%s is a date, such as 2026-11-20", name)
		}
		return d, nil
	}
	if to, err = read("to", now.Truncate(24*time.Hour)); err != nil {
		return from, to, err
	}
	if from, err = read("from", to.AddDate(0, 0, 1-usageDefaultDays)); err != nil {
		return from, to, err
	}
	if from.After(to) {
		return from, to, fmt.Errorf("from must not be after to")
	}
	if !from.AddDate(0, 0, usageMaxDays).After(to) {
		return from, to, fmt.Errorf("the range is at most %d days", usageMaxDays)
	}
	return from, to, nil
}
