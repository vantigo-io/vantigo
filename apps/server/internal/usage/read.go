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
	// ended, so nothing adds to it by itself any more.
	Final bool
}

const readSQL = `SELECT metric, day, value FROM platform.usage_counters WHERE day BETWEEN $1 AND $2
UNION ALL
SELECT $3::text, day, count(*) FROM platform.usage_active_users WHERE day BETWEEN $1 AND $2 GROUP BY day
ORDER BY 2, 1`

// Read answers every counter of the UTC days from to to, both included, by
// day and then metric, judged final at now. A metric nothing was counted
// under on a day has no Counter for it.
func Read(ctx context.Context, pool *pgxpool.Pool, from, to, now time.Time) ([]Counter, error) {
	rows, err := pool.Query(ctx, readSQL, dayOf(from), dayOf(to), UsersActive)
	if err != nil {
		return nil, fmt.Errorf("usage: read the counters: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Counter, error) {
		var c Counter
		err := row.Scan(&c.Metric, &c.Day, &c.Value)
		c.Final = !now.Before(c.Day.AddDate(0, 0, 1).Add(settle))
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
