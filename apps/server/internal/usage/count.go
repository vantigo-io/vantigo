package usage

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/vantigo-io/vantigo/server/internal/contracts"
	"github.com/vantigo-io/vantigo/server/internal/events"
)

// execer is a transaction or a pool.
type execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

const addSQL = `INSERT INTO platform.usage_counters (metric, day, value) VALUES ($1, $2, $3)
ON CONFLICT (metric, day) DO UPDATE SET value = usage_counters.value + EXCLUDED.value`

// Count adds n to metric on the UTC day of at, in the caller's transaction
// tx, so what is counted is exactly what committed. It never begins, commits
// or rolls back tx.
//
// It holds the metric's row of the day until tx ends, so every transaction
// that counts the same metric waits for the one before: call it last, or right
// after a lock the same transactions already share.
func Count(ctx context.Context, tx pgx.Tx, metric string, n int64, at time.Time) error {
	if metric == "" || n < 1 {
		return fmt.Errorf("usage: count %d of %q: a metric and a positive number are required", n, metric)
	}
	if _, err := tx.Exec(ctx, addSQL, metric, dayOf(at), n); err != nil {
		return fmt.Errorf("usage: count %s: %w", metric, err)
	}
	return nil
}

// dayOf is the UTC day of at, as a date.
func dayOf(at time.Time) time.Time {
	y, m, d := at.UTC().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// EventHandlerName is the name of EventHandler's handler.
const EventHandlerName = "platform.usage"

// eventMetrics is the metrics that are counted from a domain event.
var eventMetrics = map[string]contracts.Event{
	InvoicesIssued:       contracts.DocumentIssued{},
	OrdersConfirmed:      contracts.SalesOrderConfirmed{},
	PurchasingOrdersSent: contracts.PurchaseOrderSent{},
}

// EventHandler counts the metrics that have a domain event (KR32). The
// delivery's own transaction makes a count happen once, however often the
// delivery is retried, and the day is the event's, so one delivered late
// counts on its own day.
func EventHandler() events.Handler {
	metrics := map[string]string{}
	var refs []events.EventRef
	for metric, ev := range eventMetrics {
		metrics[ev.EventName()] = metric
		refs = append(refs, events.EventRef{Name: ev.EventName(), Version: ev.EventVersion()})
	}
	return events.Handler{
		Name:   EventHandlerName,
		Events: refs,
		Handle: func(ctx context.Context, tx pgx.Tx, ev events.Delivered) error {
			metric, ok := metrics[ev.Name]
			if !ok {
				return fmt.Errorf("usage: no metric for the event %s", ev.Name)
			}
			return Count(ctx, tx, metric, 1, ev.OccurredAt)
		},
	}
}
