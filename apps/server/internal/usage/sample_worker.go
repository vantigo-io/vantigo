package usage

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric"

	"github.com/vantigo-io/vantigo/server/internal/worker"
)

const (
	// WorkerName is the worker's name.
	WorkerName = "platform.usage"
	// sampleInterval is how often the seats are sampled (KR43).
	sampleInterval = 15 * time.Minute
	// gaugeTimeout bounds one collection of the gauges.
	gaugeTimeout = 5 * time.Second
)

// Worker is the platform's usage worker: every 15 minutes it raises the day's
// seats.max to the seats there are and deletes the days past RetentionDays,
// and while it runs it reports the usage gauges. Both steps are idempotent, so
// any number of instances may run it at once, with no lock and no lease.
type Worker struct {
	pool          *pgxpool.Pool
	meter         *Meter
	logger        *slog.Logger
	seats         func(context.Context) (int64, error)
	databaseBytes func(context.Context) (int64, error)
}

var _ worker.Worker = (*Worker)(nil)

// NewWorker is the worker over pool, on meter's clock. seats counts the
// seats now, which identity knows, and databaseBytes is the database's size.
func NewWorker(pool *pgxpool.Pool, meter *Meter, logger *slog.Logger, seats, databaseBytes func(context.Context) (int64, error)) *Worker {
	return &Worker{pool: pool, meter: meter, logger: logger, seats: seats, databaseBytes: databaseBytes}
}

// Name identifies the worker in the runner's logs.
func (w *Worker) Name() string { return WorkerName }

// Interval is the sampling cadence.
func (w *Worker) Interval() time.Duration { return sampleInterval }

// Run samples at once and then every interval until ctx is done. A failed
// pass is logged and the loop goes on.
func (w *Worker) Run(ctx context.Context) error {
	if unregister, err := w.observe(); err != nil {
		w.logger.Warn("usage: the gauges are not reported", "worker", WorkerName, "error", err)
	} else {
		defer unregister()
	}
	ticker := time.NewTicker(sampleInterval)
	defer ticker.Stop()
	for {
		cycleCtx, endCycle := worker.StartCycle(ctx, w.Name())
		err := w.RunOnce(cycleCtx)
		endCycle(err)
		if err != nil && ctx.Err() == nil {
			w.logger.ErrorContext(cycleCtx, "usage sample failed", "worker", WorkerName, "error", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// RunOnce is one pass: sample the seats, then delete what is past retention.
func (w *Worker) RunOnce(ctx context.Context) error {
	seats, err := w.seats(ctx)
	if err != nil {
		return err
	}
	if err := w.meter.Seats(ctx, seats); err != nil {
		return err
	}
	oldest := dayOf(w.meter.now()).AddDate(0, 0, -RetentionDays)
	for _, sql := range []string{
		`DELETE FROM platform.usage_counters WHERE day < $1`,
		`DELETE FROM platform.usage_active_users WHERE day < $1`,
	} {
		if _, err := w.pool.Exec(ctx, sql, oldest); err != nil {
			return fmt.Errorf("usage: prune: %w", err)
		}
	}
	return nil
}

// observe registers the usage gauges (KR35), read whenever the meter
// collects, and returns the func that unregisters them. They are for
// dashboards: a bill reads the endpoint. Every worker process reports the
// same values, so read them as a maximum, not a sum.
func (w *Worker) observe() (func(), error) {
	meter := otel.Meter("github.com/vantigo-io/vantigo/server/internal/usage")
	seats, err := meter.Int64ObservableGauge("vantigo.usage.seats",
		metric.WithDescription("People who can sign in."), metric.WithUnit("{user}"))
	if err != nil {
		return nil, fmt.Errorf("usage: seats gauge: %w", err)
	}
	active, err := meter.Int64ObservableGauge("vantigo.usage.active_users",
		metric.WithDescription("People active in the last 30 days."), metric.WithUnit("{user}"))
	if err != nil {
		return nil, fmt.Errorf("usage: active users gauge: %w", err)
	}
	size, err := meter.Int64ObservableGauge("vantigo.usage.database.size",
		metric.WithDescription("The size of the database."), metric.WithUnit("By"))
	if err != nil {
		return nil, fmt.Errorf("usage: database size gauge: %w", err)
	}
	reg, err := meter.RegisterCallback(func(ctx context.Context, o metric.Observer) error {
		ctx, cancel := context.WithTimeout(ctx, gaugeTimeout)
		defer cancel()
		for _, g := range []struct {
			gauge metric.Int64Observable
			read  func(context.Context) (int64, error)
		}{
			{seats, w.seats},
			{active, func(ctx context.Context) (int64, error) { return ActiveUsers30d(ctx, w.pool, w.meter.now()) }},
			{size, w.databaseBytes},
		} {
			n, err := g.read(ctx)
			if err != nil {
				return err
			}
			o.ObserveInt64(g.gauge, n)
		}
		return nil
	}, seats, active, size)
	if err != nil {
		return nil, fmt.Errorf("usage: gauges callback: %w", err)
	}
	return func() { _ = reg.Unregister() }, nil
}
