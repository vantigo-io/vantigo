package db_test

import (
	"context"
	"testing"

	"github.com/vantigo-io/vantigo/server/internal/db"
	"github.com/vantigo-io/vantigo/server/internal/testdb"
)

// receivedDocumentsVersion is 00223_invoices_received_documents.sql.
const receivedDocumentsVersion = 223

// TestInvoicesReceivedDocuments_AppliesAndIsIdempotent proves the migration
// applies, rolls back and re-applies cleanly, and pins its columns: the raw
// notice is bytea, which refuses nothing a provider can send.
func TestInvoicesReceivedDocuments_AppliesAndIsIdempotent(t *testing.T) {
	t.Parallel()
	url := testdb.MigratedURL(t)
	applyUpDownUp(t, url, receivedDocumentsVersion)

	ctx := context.Background()
	pool, err := db.Open(ctx, url)
	if err != nil {
		t.Fatalf("open pool: %v", err)
	}
	defer pool.Close()
	got := staffCollect(t, ctx, pool, "the columns", `
		SELECT column_name || ':' || data_type || ':' || is_nullable
		FROM information_schema.columns
		WHERE table_schema = 'invoices' AND table_name = 'received_documents'
		ORDER BY ordinal_position`)
	want := []string{
		"id:bigint:NO", "provider:character varying:NO", "event_id:text:NO", "kind:character varying:NO",
		"provider_ref:text:YES", "legal_entity_id:bigint:NO", "received_at:timestamp with time zone:NO", "raw_notice:bytea:NO",
	}
	if !equalStrings(got, want) {
		t.Errorf("columns = %v, want %v", got, want)
	}
}
