package usage

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	// RetentionDays is how long a day's counters and active people are kept,
	// and the longest range Read is asked for.
	RetentionDays = 400
	// settle is how long after a day's end its counters may still grow by
	// themselves: the outbox retries a delivery for about 39 hours.
	settle = 72 * time.Hour
	// activeDays is the window of ActiveUsers30d, today included.
	activeDays = 30
)

// Counter is one metric's value on one UTC day.
type Counter struct {
	Metric string
	Day    time.Time
	Value  int64
	// Final is whether the day is settled: 72 hours have passed since it
	// ended and no event of it waits to be counted, so nothing adds to it by
	// itself any more.
	Final bool
}

// readSQL reads the counters and, in the same snapshot, the metrics and days
// an event still waits to be counted on: one of the names and versions in $4
// and $5, counted as the metric in $7, that is not fanned out yet, or whose
// delivery to the handler $6 is still to come. So a day is never answered
// settled without a count that was on its way; and a metric that waits with no
// count of the day yet is answered as 0, so its absence is never read as a
// settled zero. A dead delivery holds no day open, nor does one that waits behind a
// dead one of the same aggregate: neither moves until an operator acts. Both
// waiting sets are on an index (ix_events_not_fanned_out,
// ix_event_deliveries_state_next_attempt_at) and empty while workers run.
const readSQL = `WITH waiting AS (
    SELECT s.metric, (e.occurred_at AT TIME ZONE 'UTC')::date AS day FROM platform.events e
    JOIN unnest($4::text[], $5::int[], $7::text[]) AS s (name, version, metric) ON s.name = e.name AND s.version = e.version
    WHERE e.fanned_out_at IS NULL
    UNION
    SELECT s.metric, (e.occurred_at AT TIME ZONE 'UTC')::date FROM platform.event_deliveries d
    JOIN platform.events e ON e.id = d.event_id
    JOIN unnest($4::text[], $7::text[]) AS s (name, metric) ON s.name = e.name
    WHERE d.state IN ('pending', 'failed') AND d.handler = $6
      AND NOT EXISTS (
          SELECT 1 FROM platform.event_deliveries p
          WHERE p.handler = d.handler AND p.aggregate = d.aggregate AND p.aggregate_id = d.aggregate_id
            AND p.event_id < d.event_id AND p.state = 'dead')
), counters AS (
    SELECT metric, day, value FROM platform.usage_counters WHERE day BETWEEN $1 AND $2
    UNION ALL
    SELECT $3::text, day, count(*) FROM platform.usage_active_users WHERE day BETWEEN $1 AND $2 GROUP BY day
    UNION ALL
    SELECT w.metric, w.day, 0 FROM waiting w
    WHERE w.day BETWEEN $1 AND $2
      AND NOT EXISTS (SELECT 1 FROM platform.usage_counters c WHERE c.metric = w.metric AND c.day = w.day)
)
SELECT metric, day, value, day IN (SELECT w.day FROM waiting w) AS waiting
FROM counters
ORDER BY day, metric`

// Read answers every counter of the UTC days from to to, both included, by
// day and then metric, judged final at now. A metric nothing was counted
// under on a day has no Counter for it, unless an event waits to be counted
// under it: then it has one, 0 or what there is so far, that is not final.
func Read(ctx context.Context, pool *pgxpool.Pool, from, to, now time.Time) ([]Counter, error) {
	var names, metrics []string
	var versions []int32
	for metric, ev := range eventMetrics {
		metrics = append(metrics, metric)
		names, versions = append(names, ev.EventName()), append(versions, int32(ev.EventVersion())) //nolint:gosec // a small constant
	}
	rows, err := pool.Query(ctx, readSQL, dayOf(from), dayOf(to), UsersActive, names, versions, EventHandlerName, metrics)
	if err != nil {
		return nil, fmt.Errorf("usage: read the counters: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Counter, error) {
		var c Counter
		var waiting bool
		err := row.Scan(&c.Metric, &c.Day, &c.Value, &waiting)
		c.Final = !waiting && !now.Before(c.Day.AddDate(0, 0, 1).Add(settle))
		return c, err
	})
	if err != nil {
		return nil, fmt.Errorf("usage: read the counters: %w", err)
	}
	return out, nil
}

// ActiveUsers30d is how many people were active on any of the last 30 UTC
// days, today included.
func ActiveUsers30d(ctx context.Context, pool *pgxpool.Pool, now time.Time) (int64, error) {
	var n int64
	err := pool.QueryRow(ctx, `SELECT count(DISTINCT user_id) FROM platform.usage_active_users WHERE day > $1`,
		dayOf(now).AddDate(0, 0, -activeDays)).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("usage: count the active people: %w", err)
	}
	return n, nil
}
