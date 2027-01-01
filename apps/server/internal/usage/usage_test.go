package usage_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vantigo-io/vantigo/server/internal/contracts"
	"github.com/vantigo-io/vantigo/server/internal/events"
	"github.com/vantigo-io/vantigo/server/internal/mail"
	"github.com/vantigo-io/vantigo/server/internal/testdb"
	"github.com/vantigo-io/vantigo/server/internal/usage"
)

// clock is a test's own time.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t
}

// 23:30 UTC on 20 November is already the 21st in Norway: a day is UTC's.
var start = time.Date(2026, 11, 20, 23, 30, 0, 0, time.UTC)

func setup(t *testing.T) (*pgxpool.Pool, *clock, *usage.Meter) {
	t.Helper()
	pool, _ := testdb.Migrated(t)
	c, m := meter(t, pool)
	return pool, c, m
}

func meter(t *testing.T, pool *pgxpool.Pool) (*clock, *usage.Meter) {
	t.Helper()
	c := &clock{t: start}
	m := usage.New(pool, c.now, slog.New(slog.DiscardHandler))
	t.Cleanup(m.Close)
	return c, m
}

// read is the counters of November and December 2026 as "metric day" to value.
func read(t *testing.T, pool *pgxpool.Pool) map[string]int64 {
	t.Helper()
	from := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	counters, err := usage.Read(context.Background(), pool, from, from.AddDate(0, 2, 0), start)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]int64{}
	for _, c := range counters {
		out[c.Metric+" "+c.Day.Format(time.DateOnly)] = c.Value
	}
	return out
}

func wantCounters(t *testing.T, pool *pgxpool.Pool, want map[string]int64) {
	t.Helper()
	got := read(t, pool)
	if len(got) != len(want) {
		t.Errorf("counters = %v, want %v", got, want)
		return
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("counters = %v, want %v", got, want)
			return
		}
	}
}

// KR32: a count is the caller's transaction's — gone with its rollback — and
// lands on the UTC day it is given, whatever zone that is in.
func TestCount_IsTheCallersTransaction(t *testing.T) {
	t.Parallel()
	pool, _, _ := setup(t)
	ctx := context.Background()
	oslo := time.FixedZone("CET", 3600)
	undone := errors.New("undone")
	for _, outcome := range []error{undone, nil, nil} {
		err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			if err := usage.Count(ctx, tx, usage.InvoicesSentEHF, 2, start.In(oslo)); err != nil {
				return err
			}
			return outcome
		})
		if !errors.Is(err, outcome) {
			t.Fatal(err)
		}
	}
	wantCounters(t, pool, map[string]int64{"invoices.sent.ehf 2026-11-20": 4})
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error { return usage.Count(ctx, tx, usage.InvoicesSentEHF, -1, start) })
	if err == nil {
		t.Error("a negative count was taken")
	}
}

// KR32: an event counts once, on the day it occurred, however late it is
// delivered, and only the three events that are metrics do.
func TestEventHandler_CountsOnTheEventsDay(t *testing.T) {
	t.Parallel()
	pool, c, _ := setup(t)
	ctx := context.Background()
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		for i, ev := range []contracts.Event{
			contracts.DocumentIssued{DocumentID: 1, Kind: "invoice"},
			contracts.DocumentIssued{DocumentID: 2, Kind: "credit_note"},
			contracts.SalesOrderConfirmed{},
			contracts.PurchaseOrderSent{OrderID: 4},
			contracts.PurchaseOrderClosed{OrderID: 4},
		} {
			if err := events.Publish(ctx, tx, "test", ev, start); err != nil {
				return errors.New(strconv.Itoa(i) + ": " + err.Error())
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	c.set(start.AddDate(0, 0, 3))
	d := events.NewDispatcher(pool, []events.Handler{usage.EventHandler()}, nil, c.now)
	for range 2 { // the second pass finds nothing left to count
		if err := d.RunOnce(ctx); err != nil {
			t.Fatal(err)
		}
	}
	wantCounters(t, pool, map[string]int64{
		"invoices.issued 2026-11-20": 2, "orders.confirmed 2026-11-20": 1, "purchasing.orders.sent 2026-11-20": 1,
	})
}

// KR32: what is buffered is split by the day it was counted on, added to
// what other processes wrote, and written once, by Flush or Close.
func TestMeter_BuffersAndFlushes(t *testing.T) {
	t.Parallel()
	pool, c, m := setup(t)
	other := usage.New(pool, c.now, nil)
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() { m.Add(usage.APIRequests, 1) })
	}
	wg.Wait()
	other.Add(usage.APIRequests, 7)
	wantCounters(t, pool, map[string]int64{})
	m.Flush()
	m.Flush()
	other.Close()
	c.set(start.Add(time.Hour))
	m.Add(usage.APIRequests, 1)
	in, out := int32(100), int32(0)
	m.AI("gpt-5", &in, &out)
	m.AI("gpt-5", &in, nil)
	m.Add(usage.APIRequests, 0)
	m.Close()
	m.Close()
	wantCounters(t, pool, map[string]int64{
		"api.requests 2026-11-20": 57, "api.requests 2026-11-21": 1,
		"ai.requests.gpt-5 2026-11-21": 2, "ai.tokens.input.gpt-5 2026-11-21": 200,
	})
}

// A flush the database refused is kept for the next; nothing is lost and
// nothing is added twice.
func TestMeter_KeepsWhatTheDatabaseRefused(t *testing.T) {
	t.Parallel()
	pool, _, owner := testdb.MigratedAsRuntimeWithOwner(t)
	_, m := meter(t, pool)
	ctx := context.Background()
	exec := func(sql string) {
		t.Helper()
		if _, err := owner.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	m.Add(usage.MCPRequests, 3)
	exec(`ALTER TABLE platform.usage_counters RENAME TO gone`)
	m.Flush()
	m.Add(usage.MCPRequests, 1)
	exec(`ALTER TABLE platform.gone RENAME TO usage_counters`)
	m.Flush()
	wantCounters(t, pool, map[string]int64{"mcp.requests 2026-11-20": 4})
}

func TestMeter_NilCountsNothing(t *testing.T) {
	t.Parallel()
	var m *usage.Meter
	m.Add(usage.APIRequests, 1)
	m.AI("m", nil, nil)
	m.Active(context.Background(), uuid.New())
	m.Flush()
	m.Close()
	if err := m.Seats(context.Background(), 1); err != nil {
		t.Error(err)
	}
}

// KR43: the day's highest count stands.
func TestMeter_SeatsOnlyRises(t *testing.T) {
	t.Parallel()
	pool, c, m := setup(t)
	for _, n := range []int64{5, 8, 3} {
		if err := m.Seats(context.Background(), n); err != nil {
			t.Fatal(err)
		}
	}
	c.set(start.Add(time.Hour))
	if err := m.Seats(context.Background(), 3); err != nil {
		t.Fatal(err)
	}
	wantCounters(t, pool, map[string]int64{"seats.max 2026-11-20": 8, "seats.max 2026-11-21": 3})
}

// KR43: a person is one row a day however many requests and processes they
// reach, and ActiveUsers30d counts each person once over 30 days.
func TestMeter_ActivePeople(t *testing.T) {
	t.Parallel()
	pool, c, m := setup(t)
	ctx := context.Background()
	other := usage.New(pool, c.now, nil)
	kari, ola, per := uuid.New(), uuid.New(), uuid.New()
	m.Active(ctx, kari)
	m.Active(ctx, kari)
	other.Active(ctx, kari)
	m.Active(ctx, ola)
	m.Active(ctx, uuid.Nil)
	wantActive30d := func(want int64) {
		t.Helper()
		if n, err := usage.ActiveUsers30d(ctx, pool, c.now()); err != nil || n != want {
			t.Errorf("%s: %d people in 30 days, %v; want %d", c.now().Format(time.DateOnly), n, err, want)
		}
	}
	c.set(start.AddDate(0, 0, 1))
	m.Active(ctx, kari)
	wantActive30d(2)
	c.set(start.AddDate(0, 0, 29))
	wantActive30d(2)
	// The 20th has left the window, and Ola with it; Per has come.
	c.set(start.AddDate(0, 0, 30))
	m.Active(ctx, per)
	wantActive30d(2)
	c.set(start.AddDate(0, 0, 31))
	wantActive30d(1)
	wantCounters(t, pool, map[string]int64{
		"users.active 2026-11-20": 2, "users.active 2026-11-21": 1, "users.active 2026-12-20": 1,
	})
}

// A person whose row could not be written is tried again at the next request.
func TestMeter_ActiveIsTriedAgain(t *testing.T) {
	t.Parallel()
	pool, _, m := setup(t)
	id := uuid.New()
	stopped, cancel := context.WithCancel(context.Background())
	cancel()
	m.Active(stopped, id)
	wantCounters(t, pool, map[string]int64{})
	m.Active(context.Background(), id)
	wantCounters(t, pool, map[string]int64{"users.active 2026-11-20": 1})
}

// KR32: a day is final 72 hours after it ends.
func TestRead_Final(t *testing.T) {
	t.Parallel()
	pool, _, m := setup(t)
	if err := m.Seats(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	settled := time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)
	for now, want := range map[time.Time]bool{settled.Add(-time.Second): false, settled: true} {
		got, err := usage.Read(context.Background(), pool, start, start, now)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0].Final != want {
			t.Errorf("at %s: %+v, want final %v", now, got, want)
		}
	}
	got, err := usage.Read(context.Background(), pool, start.AddDate(0, 0, 1), start.AddDate(0, 0, 9), settled)
	if err != nil || len(got) != 0 {
		t.Errorf("other days: %v, %v", got, err)
	}
}

// KR32: however long the workers were down, a day is not final while one of
// its events waits to be counted. A delivery that is dead, or that waits
// behind a dead one, holds no day open; nor does an event no metric counts.
func TestRead_ADayWithAWaitingEventIsNotFinal(t *testing.T) {
	t.Parallel()
	pool, c, m := setup(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	publish := func(ev contracts.Event) {
		t.Helper()
		if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error { return events.Publish(ctx, tx, "test", ev, start) }); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Seats(ctx, 1); err != nil {
		t.Fatal(err)
	}
	m.Active(ctx, uuid.New())
	c.set(start.AddDate(0, 0, 1))
	if err := m.Seats(ctx, 1); err != nil {
		t.Fatal(err)
	}
	late := start.AddDate(0, 0, 10)
	c.set(late)
	wantFinal := func(what string, want bool) {
		t.Helper()
		got, err := usage.Read(ctx, pool, start, late, late)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) < 3 {
			t.Fatalf("%s: %+v", what, got)
		}
		for _, ctr := range got {
			// The next day has nothing waiting whatever the 20th has.
			if first := ctr.Day.Day() == 20; ctr.Final != (want || !first) {
				t.Errorf("%s: %+v, want the 20th final %v", what, ctr, want)
			}
		}
	}
	wantFinal("nothing waits", true)
	publish(contracts.PurchaseOrderClosed{OrderID: 1})
	wantFinal("an event no metric counts", true)
	publish(contracts.SalesOrderConfirmed{OrderID: 1})
	wantFinal("an event not fanned out", false)

	// Fanned out and failing: still to be counted.
	h := usage.EventHandler()
	handle := h.Handle
	h.Handle = func(context.Context, pgx.Tx, events.Delivered) error { return errors.New("down") }
	if err := events.NewDispatcher(pool, []events.Handler{h}, nil, c.now).RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	wantFinal("a delivery that failed and is tried again", false)
	exec(`UPDATE platform.event_deliveries SET state = 'dead'`)
	wantFinal("a dead delivery", true)
	publish(contracts.SalesOrderConfirmed{OrderID: 1})
	h.Handle = handle
	d := events.NewDispatcher(pool, []events.Handler{h}, nil, c.now)
	if err := d.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	wantFinal("a delivery behind a dead one", true)

	// The operator retries the dead one: the day opens, and settles again
	// with both counted.
	exec(`UPDATE platform.event_deliveries SET state = 'pending', next_attempt_at = $1 WHERE state = 'dead'`, late)
	wantFinal("a dead delivery tried again", false)
	if err := d.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	wantFinal("all counted", true)
	if got := read(t, pool)["orders.confirmed 2026-11-20"]; got != 2 {
		t.Errorf("orders.confirmed = %d, want 2", got)
	}
}

// KR32: a metric whose events wait is answered as 0 and not final where it has
// no count yet, so a reader that takes a missing row for zero never bills it
// as settled: on a day with no row at all, and beside other metrics' rows.
func TestRead_AWaitingMetricWithoutACountIsAnsweredAsOpen(t *testing.T) {
	t.Parallel()
	pool, c, m := setup(t)
	ctx := context.Background()
	if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		for id, at := range []time.Time{start, start, start.AddDate(0, 0, 1), start.AddDate(0, 0, -1)} {
			if err := events.Publish(ctx, tx, "test", contracts.SalesOrderConfirmed{OrderID: int64(id + 1)}, at); err != nil {
				return err
			}
		}
		return events.Publish(ctx, tx, "test", contracts.DocumentIssued{DocumentID: 1}, start)
	}); err != nil {
		t.Fatal(err)
	}
	c.set(start.AddDate(0, 0, 1))
	if err := m.Seats(ctx, 3); err != nil {
		t.Fatal(err)
	}
	late := start.AddDate(0, 0, 10)
	c.set(late)
	want := func(what string, rows ...string) {
		t.Helper()
		// The 19th, which has a waiting event too, is outside the range.
		got, err := usage.Read(ctx, pool, start, late, late)
		if err != nil {
			t.Fatal(err)
		}
		var have []string
		for _, r := range got {
			have = append(have, fmt.Sprintf("%s %s %d %v", r.Day.Format(time.DateOnly), r.Metric, r.Value, r.Final))
		}
		if !slices.Equal(have, rows) {
			t.Errorf("%s:\n got %q\nwant %q", what, have, rows)
		}
	}
	open := []string{"2026-11-20 invoices.issued 0 false", "2026-11-20 orders.confirmed 0 false",
		"2026-11-21 orders.confirmed 0 false", "2026-11-21 seats.max 3 false"}
	want("no worker has run", open...)

	h := usage.EventHandler()
	handle := h.Handle
	h.Handle = func(ctx context.Context, tx pgx.Tx, ev events.Delivered) error {
		if ev.AggregateID == "2" || ev.Name == "invoices.document.issued" {
			return errors.New("down")
		}
		return handle(ctx, tx, ev)
	}
	if err := events.NewDispatcher(pool, []events.Handler{h}, nil, c.now).RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	want("some are counted and some still fail", "2026-11-20 invoices.issued 0 false", "2026-11-20 orders.confirmed 1 false",
		"2026-11-21 orders.confirmed 1 true", "2026-11-21 seats.max 3 true")

	c.set(late.Add(time.Hour))
	if err := events.NewDispatcher(pool, []events.Handler{usage.EventHandler()}, nil, c.now).RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	want("all are counted", "2026-11-20 invoices.issued 1 true", "2026-11-20 orders.confirmed 2 true",
		"2026-11-21 orders.confirmed 1 true", "2026-11-21 seats.max 3 true")
}

// The worker samples the seats and deletes what is past 400 days, no sooner.
func TestWorker_RunOnce(t *testing.T) {
	t.Parallel()
	pool, c, m := setup(t)
	ctx := context.Background()
	if err := m.Seats(ctx, 9); err != nil {
		t.Fatal(err)
	}
	m.Active(ctx, uuid.New())
	seats := func(context.Context) (int64, error) { return 4, nil }
	w := usage.NewWorker(pool, m, slog.New(slog.DiscardHandler), seats, seats)
	rows := func() (n int) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM platform.usage_counters WHERE day = '2026-11-20')
			+ (SELECT count(*) FROM platform.usage_active_users)`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	c.set(start.AddDate(0, 0, usage.RetentionDays))
	if err := w.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if got := rows(); got != 2 {
		t.Errorf("at the end of retention: %d rows, want 2", got)
	}
	c.set(start.AddDate(0, 0, usage.RetentionDays+1))
	if err := w.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if got := rows(); got != 0 {
		t.Errorf("past retention: %d rows are left", got)
	}
	var sampled int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM platform.usage_counters WHERE metric = 'seats.max' AND value = 4`).Scan(&sampled); err != nil || sampled != 2 {
		t.Errorf("%d days sampled, %v; want 2", sampled, err)
	}
}

type failingSender struct{}

func (failingSender) Send(context.Context, mail.Message) error { return errors.New("refused") }

// Only a mail that was delivered counts.
func TestSender_CountsWhatIsDelivered(t *testing.T) {
	t.Parallel()
	pool, _, m := setup(t)
	fake := &mail.Fake{}
	if err := m.Sender(fake).Send(context.Background(), mail.Message{To: "a@example.test"}); err != nil {
		t.Fatal(err)
	}
	if err := m.Sender(failingSender{}).Send(context.Background(), mail.Message{}); err == nil {
		t.Error("the failure was swallowed")
	}
	m.Flush()
	wantCounters(t, pool, map[string]int64{"mail.sent 2026-11-20": 1})
}
