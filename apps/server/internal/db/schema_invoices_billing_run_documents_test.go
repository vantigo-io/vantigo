package db_test

import (
	"context"
	"testing"

	"github.com/vantigo-io/vantigo/server/internal/db"
	"github.com/vantigo-io/vantigo/server/internal/testdb"
)

// invoicesBillingRunDocumentsVersion is
// 00224_invoices_billing_run_documents.sql (scheduled billing design SB6):
// whether a billing run of orders takes orders, subscriptions or both.
const invoicesBillingRunDocumentsVersion = 224

// TestInvoicesBillingRunDocuments_AppliesAndIsIdempotent proves the
// migration applies, rolls back and re-applies cleanly; that a run of orders
// made before it reads 'all' and one of consumption nothing; that the
// previous release, which does not name the column, still makes both; and
// that another word is refused.
func TestInvoicesBillingRunDocuments_AppliesAndIsIdempotent(t *testing.T) {
	t.Parallel()
	url := testdb.MigratedURL(t)
	applyUpDownUp(t, url, invoicesBillingRunDocumentsVersion)

	ctx := context.Background()
	pool, err := db.Open(ctx, url)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	defer pool.Close()

	// The insert as the release before the column writes it.
	const old = `
		INSERT INTO invoices.billing_runs (through, issue, source, customers, created_by_user_id, created_at, status, finished_at)
		VALUES (DATE '2026-09-30', false, $1, 1, gen_random_uuid(), now(), 'done', now())`
	documentsOf := func(source string) []string {
		t.Helper()
		var got []string
		if err := pool.QueryRow(ctx, `SELECT array_agg(coalesce(documents, 'none') ORDER BY id) FROM invoices.billing_runs WHERE source = $1`, source).Scan(&got); err != nil {
			t.Fatalf("read the %s runs' documents: %v", source, err)
		}
		return got
	}

	migrateTo(t, url, invoicesBillingRunDocumentsVersion-1)
	for _, source := range []string{"orders", "consumption"} {
		if _, err := pool.Exec(ctx, old, source); err != nil {
			t.Fatalf("a run of %s before the migration: %v", source, err)
		}
	}
	migrateTo(t, url, invoicesBillingRunDocumentsVersion)
	if got := documentsOf("orders"); len(got) != 1 || got[0] != "all" {
		t.Errorf("a run of orders made before = %v, want all", got)
	}
	if got := documentsOf("consumption"); len(got) != 1 || got[0] != "none" {
		t.Errorf("a run of consumption made before = %v, want none", got)
	}

	for _, source := range []string{"orders", "consumption"} {
		if _, err := pool.Exec(ctx, old, source); err != nil {
			t.Errorf("the previous release's run of %s: %v, want it written", source, err)
		}
	}

	const run = `
		INSERT INTO invoices.billing_runs (through, issue, source, documents, customers, created_by_user_id, created_at, status, finished_at)
		VALUES (DATE '2026-09-30', false, $1, $2, 1, gen_random_uuid(), now(), 'done', now())`
	for _, documents := range []string{"all", "orders", "subscriptions"} {
		if _, err := pool.Exec(ctx, run, "orders", documents); err != nil {
			t.Errorf("a run of orders taking %s: %v, want it written", documents, err)
		}
	}
	if _, err := pool.Exec(ctx, run, "orders", "quotes"); !checkViolationOf(err, "ck_billing_runs_documents") {
		t.Errorf("a run of orders taking quotes: %v, want ck_billing_runs_documents", err)
	}
}
