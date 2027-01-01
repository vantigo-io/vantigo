package usage

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vantigo-io/vantigo/server/internal/config"
	"github.com/vantigo-io/vantigo/server/internal/mail"
)

const (
	// flushEvery is how often the buffer is added to the rows, and so the
	// most a crash can lose.
	flushEvery = 30 * time.Second
	// writeTimeout bounds one write.
	writeTimeout = 5 * time.Second
)

// Meter counts what has no transaction to be counted in, and the people
// active. One process holds one, as module.Deps.Usage. A nil Meter counts
// nothing, so a Deps built without one works.
type Meter struct {
	pool   *pgxpool.Pool
	now    func() time.Time
	logger *slog.Logger

	mu     sync.Mutex
	buffer map[bucket]int64
	// activeDay and active are the people Active has recorded today.
	activeDay time.Time
	active    map[uuid.UUID]struct{}

	flushing sync.Mutex
	flusher  sync.Once
	closing  sync.Once
	stop     chan struct{}
	stopped  chan struct{}
}

// bucket is one counter row.
type bucket struct {
	metric string
	day    time.Time
}

// New is a Meter over pool on the clock now (module.Deps.Clock). Close it
// before the pool.
func New(pool *pgxpool.Pool, now func() time.Time, logger *slog.Logger) *Meter {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	return &Meter{
		pool: pool, now: now, logger: logger,
		buffer: map[bucket]int64{}, active: map[uuid.UUID]struct{}{},
		stop: make(chan struct{}), stopped: make(chan struct{}),
	}
}

// Add counts n of metric now, in process; a flusher adds it to today's row
// within 30 seconds. It never waits on the database. A process that stops
// without Close loses at most those 30 seconds.
func (m *Meter) Add(metric string, n int64) {
	if m == nil || metric == "" || n < 1 {
		return
	}
	m.flusher.Do(func() { go m.runFlusher() })
	key := bucket{metric, dayOf(m.now())}
	m.mu.Lock()
	m.buffer[key] += n
	m.mu.Unlock()
}

// AI counts one answered request to model, and the tokens its provider
// reported, nil where it reported none (ai.WithUsage).
func (m *Meter) AI(model string, input, output *int32) {
	m.Add(aiRequests+model, 1)
	if input != nil {
		m.Add(aiTokensInput+model, int64(*input))
	}
	if output != nil {
		m.Add(aiTokensOutput+model, int64(*output))
	}
}

// runFlusher flushes every flushEvery until Close, and once more then.
func (m *Meter) runFlusher() {
	defer close(m.stopped)
	ticker := time.NewTicker(flushEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			m.Flush()
		case <-m.stop:
			m.Flush()
			return
		}
	}
}

// Close stops the flusher after a last flush, and waits for it a bounded
// time. Nothing is counted after it.
func (m *Meter) Close() {
	if m == nil {
		return
	}
	m.closing.Do(func() {
		started := true
		m.flusher.Do(func() { started = false })
		close(m.stop)
		if !started {
			return
		}
		select {
		case <-m.stopped:
		case <-time.After(2 * writeTimeout):
		}
	})
}

// flushSQL adds every bucket in one statement, so a flush is added whole or
// not at all, in one order, so two processes flushing cannot deadlock.
const flushSQL = `INSERT INTO platform.usage_counters (metric, day, value)
SELECT f.metric, f.day, f.value FROM unnest($1::text[], $2::date[], $3::bigint[]) AS f (metric, day, value)
ORDER BY f.metric, f.day
ON CONFLICT (metric, day) DO UPDATE SET value = usage_counters.value + EXCLUDED.value`

// Flush adds the buffer to the rows now. The flusher calls it; a test that
// reads a count right after it was made does too. A flush the database
// refused, or that never reached it, is kept for the next one; one whose
// outcome is unknown is dropped, since adding it again could count it twice.
func (m *Meter) Flush() {
	if m == nil {
		return
	}
	m.flushing.Lock()
	defer m.flushing.Unlock()
	m.mu.Lock()
	taken := m.buffer
	m.buffer = map[bucket]int64{}
	m.mu.Unlock()
	if len(taken) == 0 {
		return
	}
	keys := make([]bucket, 0, len(taken))
	for k := range taken {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b bucket) int { return cmp.Or(cmp.Compare(a.metric, b.metric), a.day.Compare(b.day)) })
	metrics, days, values := make([]string, len(keys)), make([]time.Time, len(keys)), make([]int64, len(keys))
	for i, k := range keys {
		metrics[i], days[i], values[i] = k.metric, k.day, taken[k]
	}

	kept, err := m.write(metrics, days, values)
	if err == nil {
		return
	}
	m.logger.Warn("usage: the counters could not be written", "counters", len(keys), "kept_for_next_flush", kept, "error", err)
	if !kept {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, n := range taken {
		m.buffer[k] += n
	}
}

// write makes one flush. retry says, with an error, that nothing was written:
// no connection was had, the statement was never sent, or the server refused it.
func (m *Meter) write(metrics []string, days []time.Time, values []int64) (retry bool, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), writeTimeout)
	defer cancel()
	conn, err := m.pool.Acquire(ctx)
	if err != nil {
		return true, err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, flushSQL, metrics, days, values); err != nil {
		var refused *pgconn.PgError
		return errors.As(err, &refused) || pgconn.SafeToRetry(err), err
	}
	return false, nil
}

const activeSQL = `INSERT INTO platform.usage_active_users (day, user_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`

// Active records that the person userID used Vantigo today (KR43): one row
// per person and day, written at the first request of each in this process,
// which waits for it. A failure is logged and tried again at the person's next
// request; it never fails this one.
func (m *Meter) Active(ctx context.Context, userID uuid.UUID) {
	if m == nil || userID == uuid.Nil {
		return
	}
	today := dayOf(m.now())
	m.mu.Lock()
	if !m.activeDay.Equal(today) {
		m.activeDay = today
		clear(m.active)
	}
	_, known := m.active[userID]
	m.mu.Unlock()
	if known {
		return
	}
	wctx, cancel := context.WithTimeout(ctx, writeTimeout)
	defer cancel()
	if _, err := m.pool.Exec(wctx, activeSQL, today, userID); err != nil {
		if ctx.Err() == nil {
			m.logger.WarnContext(ctx, "usage: an active person could not be recorded", "error", err)
		}
		return
	}
	m.mu.Lock()
	if m.activeDay.Equal(today) {
		m.active[userID] = struct{}{}
	}
	m.mu.Unlock()
}

// raiseSQL writes nothing, and so waits for no one, when the row already has
// the value or more.
const raiseSQL = `INSERT INTO platform.usage_counters (metric, day, value)
SELECT $1::text, $2::date, $3::bigint
WHERE NOT EXISTS (SELECT 1 FROM platform.usage_counters c WHERE c.metric = $1 AND c.day = $2 AND c.value >= $3)
ON CONFLICT (metric, day) DO UPDATE SET value = GREATEST(usage_counters.value, EXCLUDED.value)`

// Seats raises the day's seats.max to seats, unless it is that high already
// (KR43).
func (m *Meter) Seats(ctx context.Context, seats int64) error {
	if m == nil {
		return nil
	}
	return raise(ctx, m.pool, seats, m.now())
}

func raise(ctx context.Context, db execer, seats int64, at time.Time) error {
	if _, err := db.Exec(ctx, raiseSQL, SeatsMax, dayOf(at), seats); err != nil {
		return fmt.Errorf("usage: record the seats: %w", err)
	}
	return nil
}

// Sender is s with every mail it delivers counted as mail.sent.
func (m *Meter) Sender(s mail.Sender) mail.Sender { return countedSender{s, m} }

type countedSender struct {
	mail.Sender
	meter *Meter
}

func (c countedSender) Send(ctx context.Context, msg mail.Message) error {
	err := c.Sender.Send(ctx, msg)
	if err == nil {
		c.meter.Add(MailSent, 1)
	}
	return err
}

// Outbound is send, which is mail.SendOutbound in production, with every mail
// it delivers counted as mail.sent: what module.Deps.SMTPSend is.
func (m *Meter) Outbound(send func(context.Context, config.MailConfig, mail.Outbound) error) func(context.Context, config.MailConfig, mail.Outbound) error {
	return func(ctx context.Context, cfg config.MailConfig, out mail.Outbound) error {
		err := send(ctx, cfg, out)
		if err == nil {
			m.Add(MailSent, 1)
		}
		return err
	}
}
