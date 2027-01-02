package invoices_test

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vantigo-io/vantigo/server/internal/db"
	"github.com/vantigo-io/vantigo/server/internal/invoices"
	"github.com/vantigo-io/vantigo/server/internal/invoices/accesspoint/storecovetest"
)

// keptNotice is one row of invoices.received_documents.
type keptNotice struct {
	EventID, Kind string
	ProviderRef   *string
	LegalEntityID int64
	ReceivedAt    time.Time
	RawNotice     []byte
}

func keptNotices(t *testing.T, h *harness) []keptNotice {
	t.Helper()
	rows, err := h.Pool().Query(context.Background(), `SELECT event_id, kind, provider_ref, legal_entity_id, received_at, raw_notice
		FROM invoices.received_documents WHERE provider = 'storecove' ORDER BY id`)
	if err != nil {
		t.Fatalf("read the kept notices: %v", err)
	}
	kept, err := pgx.CollectRows(rows, pgx.RowToStructByPos[keptNotice])
	if err != nil {
		t.Fatalf("read the kept notices: %v", err)
	}
	return kept
}

// receivedNotice is a received-document notice naming document ref, with a
// sender's name a log must never show.
func receivedNotice(ref string) storecovetest.Event {
	return storecovetest.Event{RawBody: `{"event_type":"received_document","event_group":"document","event":"received","document_guid":"` +
		ref + `","sender":"Kari Hemmelig"}`}
}

// The notice of a received document between two submission events is stored,
// whole, before it is acknowledged, and both submission events still apply.
// An event the adapter does not recognise is stored as well. The log warns
// with the count and nothing of the content, and GET /meta answers the count.
func TestEhfEventsWorker_KeepsANoticeBeforeAcknowledgingIt(t *testing.T) {
	t.Parallel()
	h, w := eventsReady(t)
	if meta := getMeta(t, h, "invoices:access"); meta.ReceivedNotices == nil || *meta.ReceivedNotices != 0 {
		t.Errorf("meta before = %v, want 0", meta.ReceivedNotices)
	}
	first, second := plantWithRef(t, h, "submitted", "guid-first"), plantWithRef(t, h, "submitted", "guid-second")
	before := h.storecove.Enqueue(storecovetest.Event{Event: "succeeded", SubmissionGUID: "guid-first"})
	notice := h.storecove.Enqueue(receivedNotice("doc-1"))
	noRef := h.storecove.Enqueue(storecovetest.Event{RawBody: `{"event_type":"received_document","sender":"Kari Hemmelig"}`})
	unknown := h.storecove.Enqueue(storecovetest.Event{RawBody: `not json, from Kari Hemmelig`})
	after := h.storecove.Enqueue(storecovetest.Event{Event: "failed", SubmissionGUID: "guid-second", Details: "no"})
	raw := map[string][]byte{}
	for _, id := range []string{notice, noRef, unknown} {
		raw[id] = h.storecove.Instance(id)
	}
	// Read over another connection than the worker's: what it sees is committed.
	storedAtAck := map[string]int{}
	h.storecove.OnAck(func(guid string) {
		var n int
		if err := h.Pool().QueryRow(context.Background(), `SELECT count(*) FROM invoices.received_documents WHERE event_id = $1`, guid).Scan(&n); err != nil {
			t.Errorf("read at the acknowledgement: %v", err)
		}
		storedAtAck[guid] = n
	})
	now := h.Now()
	runEvents(t, w)

	if acked := h.storecove.Acked(); !slices.Equal(acked, []string{before, notice, noRef, unknown, after}) {
		t.Errorf("acknowledged = %v, want all five in order", acked)
	}
	for _, id := range []string{notice, noRef, unknown} {
		if storedAtAck[id] != 1 {
			t.Errorf("event %s was acknowledged with %d rows committed, want 1", id, storedAtAck[id])
		}
	}
	if a, b := txRow(t, h, first).Status, txRow(t, h, second).Status; a != "delivered" || b != "failed" {
		t.Errorf("the submissions around the notice = %s, %s; want delivered, failed", a, b)
	}
	kept := keptNotices(t, h)
	if len(kept) != 3 {
		t.Fatalf("kept %d rows, want 3", len(kept))
	}
	for i, want := range []struct{ id, kind, ref string }{{notice, "received", "doc-1"}, {noRef, "received", ""}, {unknown, "other", ""}} {
		got, ref := kept[i], ""
		if got.ProviderRef != nil {
			ref = *got.ProviderRef
		}
		if got.EventID != want.id || got.Kind != want.kind || ref != want.ref || (want.ref == "") != (got.ProviderRef == nil) {
			t.Errorf("row %d = %s %s %q, want %+v", i, got.EventID, got.Kind, ref, want)
		}
		if !bytes.Equal(got.RawNotice, raw[want.id]) {
			t.Errorf("row %d raw = %s, want the answer as served, %s", i, got.RawNotice, raw[want.id])
		}
		if got.LegalEntityID != storecovetest.LegalEntityID || !got.ReceivedAt.Equal(now) {
			t.Errorf("row %d = legal entity %d at %v, want %d at %v", i, got.LegalEntityID, got.ReceivedAt, storecovetest.LegalEntityID, now)
		}
	}
	logs := h.Logs()
	if strings.Count(logs, "events that are not about a document sent from here") != 1 || !strings.Contains(logs, `"count":3`) {
		t.Errorf("want one warning with the count 3")
	}
	if strings.Contains(logs, "Hemmelig") || strings.Contains(logs, "doc-1") {
		t.Errorf("the log shows a notice's content")
	}
	if meta := getMeta(t, h, "invoices:access"); meta.ReceivedNotices == nil || *meta.ReceivedNotices != 3 {
		t.Errorf("meta after = %v, want 3", meta.ReceivedNotices)
	}
}

// A repeat is one row: the same queue entry read again because its
// acknowledgement was lost, and a second entry for the same document. Both
// are acknowledged, and neither warns again.
func TestEhfEventsWorker_ARepeatedNoticeIsOneRow(t *testing.T) {
	t.Parallel()
	h, w := eventsReady(t)
	plantWithRef(t, h, "submitted", "guid-a")
	notice := receivedNotice("doc-1")
	notice.GUID = "entry-1"
	other := storecovetest.Event{GUID: "entry-2", RawBody: `{"event_type":"something_new"}`}
	for range 2 {
		h.storecove.Enqueue(notice)
		h.storecove.Enqueue(other)
		runEvents(t, w)
	}
	h.storecove.Enqueue(receivedNotice("doc-1"))
	runEvents(t, w)
	if kept := keptNotices(t, h); len(kept) != 2 {
		t.Errorf("kept %d rows, want one per event", len(kept))
	}
	if acked, queued := len(h.storecove.Acked()), h.storecove.Queued(); acked != 5 || queued != 0 {
		t.Errorf("acknowledged %d with %d left, want all 5 and none", acked, queued)
	}
	if n := strings.Count(h.Logs(), "events that are not about a document sent from here"); n != 1 {
		t.Errorf("%d warnings, want one: a repeat is no news", n)
	}
}

// A notice that cannot be stored is not acknowledged, even on an error that
// would dead-letter a submission event: the cycle fails, the event stays
// with the provider, and it is stored once the database takes it.
func TestEhfEventsWorker_LeavesANoticeItCannotStore(t *testing.T) {
	t.Parallel()
	h, w := eventsReady(t)
	plantWithRef(t, h, "submitted", "guid-a")
	guid := h.storecove.Enqueue(receivedNotice("doc-1"))
	h.Exec(t, `CREATE FUNCTION invoices.refuse_notice() RETURNS trigger LANGUAGE plpgsql AS
		$$ BEGIN RAISE EXCEPTION 'refused by the test'; END $$`)
	h.Exec(t, `CREATE TRIGGER refuse_notice BEFORE INSERT ON invoices.received_documents
		FOR EACH ROW EXECUTE FUNCTION invoices.refuse_notice()`)
	if ran, err := w.RunCycle(context.Background()); !ran || err == nil {
		t.Errorf("RunCycle = %v, %v; want it run and failed", ran, err)
	}
	if acked, queued := h.storecove.Acked(), h.storecove.Queued(); len(acked) != 0 || queued != 1 {
		t.Errorf("acknowledged %v with %d queued, want none and the notice kept", acked, queued)
	}
	h.Exec(t, `DROP TRIGGER refuse_notice ON invoices.received_documents`)
	runEvents(t, w)
	if kept := keptNotices(t, h); len(kept) != 1 || kept[0].EventID != guid {
		t.Errorf("kept = %+v, want the notice", kept)
	}
	if acked := h.storecove.Acked(); !slices.Equal(acked, []string{guid}) {
		t.Errorf("acknowledged = %v, want the notice once stored", acked)
	}
}

// No event is one the table refuses, which would hold every event behind it:
// a reference with a NUL or far too long is stored as its hash, a big notice
// whole, and the outgoing event behind them is applied.
func TestEhfEventsWorker_StoresAnyNoticeAndReadsOn(t *testing.T) {
	t.Parallel()
	h, w := eventsReady(t)
	behind := plantWithRef(t, h, "submitted", "guid-behind")
	h.storecove.Enqueue(receivedNotice(`nul\u0000ref`))
	h.storecove.Enqueue(receivedNotice(strings.Repeat("r", 10_000)))
	h.storecove.Enqueue(storecovetest.Event{RawBody: `{"event_type":"something_new","text":"\u0000"}`})
	big := h.storecove.Enqueue(storecovetest.Event{RawBody: strings.Repeat("b", 1<<20)})
	bigRaw := h.storecove.Instance(big)
	h.storecove.Enqueue(storecovetest.Event{GUID: "object", RawInstance: `{"guid":"object","body":{"event_type":"received_document"}}`})
	h.storecove.Enqueue(storecovetest.Event{Event: "succeeded", SubmissionGUID: "guid-behind"})
	runEvents(t, w)

	if row := txRow(t, h, behind); row.Status != "delivered" {
		t.Errorf("the event behind = %s, want delivered", row.Status)
	}
	kept := keptNotices(t, h)
	if len(kept) != 5 || h.storecove.Queued() != 0 {
		t.Fatalf("kept %d rows with %d queued, want 5 and none", len(kept), h.storecove.Queued())
	}
	for _, i := range []int{0, 1} {
		if ref := kept[i].ProviderRef; ref == nil || !strings.HasPrefix(*ref, "sha256:") || len(*ref) != 71 {
			t.Errorf("row %d reference = %v, want a hash", i, ref)
		}
	}
	if !bytes.Equal(kept[3].RawNotice, bigRaw) {
		t.Errorf("the big notice is stored as %d bytes, want %d", len(kept[3].RawNotice), len(bigRaw))
	}
}

// Storing a notice needs no connection but the one the lease holds.
func TestEhfEventsWorker_KeepsANoticeOnTheOneConnectionItHolds(t *testing.T) {
	t.Parallel()
	h, _ := eventsReady(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	one, err := db.Open(ctx, h.Pool().Config().ConnString(), db.WithMaxConns(1))
	if err != nil {
		t.Fatalf("open a pool of one: %v", err)
	}
	defer one.Close()
	d := h.Deps()
	d.Pool = one
	plantWithRef(t, h, "submitted", "guid-a")
	h.storecove.Enqueue(receivedNotice("doc-1"))
	if ran, err := invoices.NewEhfEventsWorker(d).RunCycle(ctx); err != nil || !ran {
		t.Fatalf("RunCycle with a notice on a pool of one = %v, %v; want true, nil", ran, err)
	}
	if kept := keptNotices(t, h); len(kept) != 1 {
		t.Errorf("kept %d rows, want 1", len(kept))
	}
}
