package invoices

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/vantigo-io/vantigo/server/internal/invoices/accesspoint"
	"github.com/vantigo-io/vantigo/server/internal/invoices/store"
	"github.com/vantigo-io/vantigo/server/internal/module"
	"github.com/vantigo-io/vantigo/server/internal/worker"
)

// This file is the invoices-ehf-events worker (EHF and KID design D9): the
// provider's event queue drained under an advisory lease, one replica at a
// time (the customers module's shape). Each event is applied to the row it
// names — by its provider reference, or by its idempotency key when the row
// never learned the reference — idempotently and without a row lease: the
// UPDATE only moves a row that is still queued, submitted or unconfirmed, so
// an event for a row the probe already delivered, a duplicate, or an event
// for no row of ours changes nothing. An event not recognised as a submission's
// — the notice of a received document, or one the adapter does not recognise
// — is stored before it is acknowledged (incoming EHF design E1). Every event
// read is acknowledged once dealt with, which
// is why an installation must have the provider account to itself (reading
// 17): a shared account would lose another system's events.

const (
	// ehfEventsWorkerName is what the runner logs this worker as.
	ehfEventsWorkerName = "invoices-ehf-events"
	// ehfEventsInterval is the poll cadence between drains (D9).
	ehfEventsInterval = 30 * time.Second
	// ehfEventsLeaseKey is the ASCII string "INVEHF1" read as a big-endian
	// integer: this worker's own advisory lock key.
	ehfEventsLeaseKey int64 = 0x494E5645484631
	// ehfEventsPerCycle bounds one drain: a queue that never empties — an
	// acknowledgement the provider keeps ignoring — must not hold the lease
	// for ever.
	ehfEventsPerCycle = 500

	// ehfEventNote is the resolution note of an unconfirmed row an event
	// resolved: resolved_by_user_id stays NULL.
	ehfEventNote = "Resolved by the provider's event."
	// reasonEventFailed is last_error when a failure event names no reason.
	reasonEventFailed = "The access point reported that the document could not be delivered."
)

// EhfEventsWorker drains the access point's event queue. It implements
// worker.Worker; Module.Workers registers it only when INVOICES_EHF_ENABLED
// is on.
type EhfEventsWorker struct {
	srv    *server
	srvErr error
	deps   module.Deps
}

var _ worker.Worker = (*EhfEventsWorker)(nil)

// NewEhfEventsWorker builds the worker over worker mode's Deps.
func NewEhfEventsWorker(d module.Deps) *EhfEventsWorker {
	srv, err := newServer(d)
	return &EhfEventsWorker{srv: srv, srvErr: err, deps: d}
}

// Name identifies this worker in the runner's logs.
func (w *EhfEventsWorker) Name() string { return ehfEventsWorkerName }

// Interval is the poll cadence between drains.
func (w *EhfEventsWorker) Interval() time.Duration { return ehfEventsInterval }

// Run drains the queue, sleeps the interval, and repeats until ctx is done.
func (w *EhfEventsWorker) Run(ctx context.Context) error {
	ticker := time.NewTicker(ehfEventsInterval)
	defer ticker.Stop()
	for {
		cycleCtx, endCycle := worker.StartCycle(ctx, w.Name())
		_, err := w.RunCycle(cycleCtx)
		endCycle(err)
		if err != nil && ctx.Err() == nil {
			w.logger().ErrorContext(cycleCtx, "invoices: an EHF events cycle failed", "worker", ehfEventsWorkerName, "error", err.Error())
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// RunCycle is one drain under the advisory lease, answering whether this
// replica held it. Nothing is asked of the provider unless a row awaits an
// event. A NextEvent or AckEvent failure ends the cycle; the next one reads
// the same event again.
func (w *EhfEventsWorker) RunCycle(ctx context.Context) (bool, error) {
	if w.srvErr != nil {
		return false, w.srvErr
	}
	return w.underLease(ctx, func(ctx context.Context, conn *pgxpool.Conn) error {
		// Everything in the cycle runs on the lease's own connection: a
		// second one from the pool, held while the lease is, would deadlock a
		// pool as small as the lease workers are many (four at startup on a
		// four-connection pool).
		q := store.New(conn)
		awaiting, err := q.AnyAwaitingEvents(ctx, w.now())
		if err != nil {
			return fmt.Errorf("invoices: read whether a transmission awaits an event: %w", err)
		}
		if !awaiting {
			return nil
		}
		ap, legalEntityID, err := w.srv.accessPointAndEntityOn(ctx, conn)
		if err != nil {
			w.logger().ErrorContext(ctx, "invoices: the access point cannot be opened; the event queue is not drained",
				"worker", ehfEventsWorkerName, "error", err.Error())
			w.flagRejected(ctx, conn)
			return nil
		}
		var kept int64
		defer func() {
			if kept > 0 {
				// The count and nothing else: a notice may hold personal data.
				w.logger().WarnContext(ctx, "invoices: the access point's queue held events Vantigo does not process: notices of received documents, or events it could not recognise; they are kept in invoices.received_documents",
					"worker", ehfEventsWorkerName, "count", kept)
			}
		}()
		for range ehfEventsPerCycle {
			if ctx.Err() != nil {
				return nil
			}
			callCtx, cancel := callContext(ctx)
			event, ok, err := ap.NextEvent(callCtx)
			cancel()
			if err != nil {
				if errors.Is(err, accesspoint.ErrUnauthorized) {
					w.logger().ErrorContext(ctx, "invoices: the access point refused the key; the event queue is not drained",
						"worker", ehfEventsWorkerName)
					w.flagRejected(ctx, conn)
					return nil
				}
				if errors.Is(err, accesspoint.ErrUnreadableEvent) {
					// It can be neither stored nor acknowledged, and is never
					// skipped unseen: a person has to take it up with the provider.
					return fmt.Errorf("invoices: the access point's queue is blocked, and nothing behind the event at its head is read until the provider removes it: %w", err)
				}
				return fmt.Errorf("invoices: read the access point's next event: %w", err)
			}
			w.clearRejected(ctx, conn)
			if !ok {
				return nil
			}
			if event.Kind != accesspoint.EventSubmission {
				n, err := w.keep(ctx, conn, event, legalEntityID)
				if err != nil {
					// Never acknowledged, whatever the failure: the event is
					// the only copy, and is read again next cycle.
					return err
				}
				kept += n
			} else if err := w.apply(ctx, conn, event); err != nil {
				if !isPoisonEvent(err) {
					// A connection or a context failure: not acknowledged,
					// and the event is read again next cycle.
					return err
				}
				// The database refuses the event itself — it would refuse it
				// every cycle, and the queue is first in, first out, so it
				// would hold every event behind it. Dead-lettered: logged
				// and acknowledged.
				w.logger().ErrorContext(ctx, "invoices: an access point event the database refuses is dead-lettered and acknowledged",
					"worker", ehfEventsWorkerName, "event", event.ID, "provider_ref", string(event.SubmissionRef),
					"state", string(event.State), "sqlstate", sqlState(err))
			}
			callCtx, cancel = callContext(ctx)
			err = ap.AckEvent(callCtx, event.ID)
			cancel()
			if err != nil {
				return fmt.Errorf("invoices: acknowledge event %s: %w", event.ID, err)
			}
		}
		return nil
	})
}

// keep stores an event not recognised as a submission's, answering how many rows
// that added: none for a repeat. The insert commits before keep returns.
func (w *EhfEventsWorker) keep(ctx context.Context, conn *pgxpool.Conn, e accesspoint.Event, legalEntityID int64) (int64, error) {
	var ref *string
	if e.DocumentRef != "" {
		ref = ptr(storableRef(e.DocumentRef))
	}
	n, err := store.New(conn).KeepReceivedDocument(ctx, store.KeepReceivedDocumentParams{
		Provider: providerStorecove, EventID: storableRef(e.ID), Kind: string(e.Kind), ProviderRef: ref,
		LegalEntityID: legalEntityID, ReceivedAt: w.now(), RawNotice: e.Raw,
	})
	if err != nil {
		return 0, fmt.Errorf("invoices: keep an access point event not recognised as a submission's: %w", err)
	}
	return n, nil
}

// storableRef is a provider's reference as a unique text column can always
// hold it: itself, or its SHA-256 when it is longer than any reference should
// be or holds a NUL, which PostgreSQL refuses. Without it such an event could
// never be stored, and would hold every event behind it. The raw notice keeps
// the reference as it came.
func storableRef(ref string) string {
	if len(ref) <= 200 && !strings.ContainsRune(ref, 0) {
		return ref
	}
	sum := sha256.Sum256([]byte(ref))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// apply moves the row an event names, if it is still in flight. An event for
// a row that never learned its reference proves the access point had the
// document after all, so the row counts as sent now (usage.go); a failure
// proves it only by naming the submission.
func (w *EhfEventsWorker) apply(ctx context.Context, conn *pgxpool.Conn, e accesspoint.Event) error {
	if e.State != accesspoint.StateDelivered && e.State != accesspoint.StateFailed {
		// submitted, or a state short of an outcome: nothing to record.
		return nil
	}
	ref, now := string(e.SubmissionRef), w.now()
	var n int64
	err := pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		q := store.New(tx)
		rows, err := q.LockTransmissionsOfEvent(ctx, store.LockTransmissionsOfEventParams{ProviderRef: &ref, IdempotencyKey: e.IdempotencyKey})
		if err != nil || len(rows) == 0 {
			return err
		}
		if e.State == accesspoint.StateDelivered {
			n, err = q.ApplyEventDelivered(ctx, store.ApplyEventDeliveredParams{
				Now: now, ProviderRef: &ref, MachineNote: ptr(ehfEventNote), IdempotencyKey: e.IdempotencyKey,
			})
		} else {
			reason := redactReason(e.Reason)
			if reason == "" {
				reason = reasonEventFailed
			}
			n, err = q.ApplyEventFailed(ctx, store.ApplyEventFailedParams{
				Now: now, LastError: &reason, ProviderRef: &ref, MachineNote: ptr(ehfEventNote), IdempotencyKey: e.IdempotencyKey,
			})
		}
		if err != nil {
			return err
		}
		for _, row := range rows {
			if row.ProviderRef == nil && (e.State == accesspoint.StateDelivered || ref != "") {
				if err := countTransmission(ctx, tx, channelEhf, now); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("invoices: apply event %s: %w", e.ID, err)
	}
	if n == 0 {
		w.logger().InfoContext(ctx, "invoices: an access point event matched no transmission in flight",
			"worker", ehfEventsWorkerName, "event", e.ID, "provider_ref", ref, "state", string(e.State))
		return nil
	}
	w.logger().InfoContext(ctx, "invoices: a transmission moved by an access point event",
		"worker", ehfEventsWorkerName, "event", e.ID, "provider_ref", ref, "state", string(e.State))
	return nil
}

// isPoisonEvent is whether applying an event failed on the event itself: a
// value the column refuses (SQLSTATE class 22), a constraint (class 23) or
// a trigger's refusal (P0001). Anything else — a lost connection, a
// cancelled context, a lock timeout — is transient.
func isPoisonEvent(err error) bool {
	code := sqlState(err)
	return strings.HasPrefix(code, "22") || strings.HasPrefix(code, "23") || code == "P0001"
}

// sqlState is err's SQLSTATE, "" when it is not a PostgreSQL error.
func sqlState(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	return ""
}

// underLease runs action holding the advisory lock on its own connection,
// and hands action that connection: the cycle runs on it and asks the pool
// for nothing else (the customers anonymisation worker's shape). The unlock
// runs on a context stripped of cancellation, and a failed unlock discards
// the connection.
func (w *EhfEventsWorker) underLease(ctx context.Context, action func(context.Context, *pgxpool.Conn) error) (bool, error) {
	conn, err := w.deps.Pool.Acquire(ctx)
	if err != nil {
		return false, fmt.Errorf("invoices: acquire a connection for the EHF events lease: %w", err)
	}
	defer conn.Release()

	var acquired bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, ehfEventsLeaseKey).Scan(&acquired); err != nil {
		return false, fmt.Errorf("invoices: take the EHF events lease: %w", err)
	}
	if !acquired {
		w.logger().DebugContext(ctx, "invoices: the EHF events lease is held by another replica; skipping this cycle",
			"worker", ehfEventsWorkerName)
		return false, nil
	}
	defer func() {
		release := context.WithoutCancel(ctx)
		if _, err := conn.Exec(release, `SELECT pg_advisory_unlock($1)`, ehfEventsLeaseKey); err != nil {
			w.logger().Error("invoices: releasing the EHF events lease failed; discarding the connection",
				"worker", ehfEventsWorkerName, "error", err.Error())
			_ = conn.Conn().Close(release)
		}
	}()
	return true, action(ctx, conn)
}

func (w *EhfEventsWorker) flagRejected(ctx context.Context, db store.DBTX) {
	if err := store.New(db).MarkAccessPointRejected(ctx, w.now()); err != nil {
		w.logger().ErrorContext(ctx, "invoices: flag the access point key as rejected", "worker", ehfEventsWorkerName, "error", err.Error())
	}
}

func (w *EhfEventsWorker) clearRejected(ctx context.Context, db store.DBTX) {
	if err := store.New(db).ClearAccessPointRejected(ctx); err != nil {
		w.logger().WarnContext(ctx, "invoices: clear the access point key's refusal", "worker", ehfEventsWorkerName, "error", err.Error())
	}
}

func (w *EhfEventsWorker) now() time.Time { return w.deps.Clock().UTC() }

func (w *EhfEventsWorker) logger() *slog.Logger {
	if w.deps.Logger != nil {
		return w.deps.Logger
	}
	return slog.Default()
}
