package invoices

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/vantigo-io/vantigo/server/internal/usage"
)

// How a transmission counts as sent (Kubernetes readiness design, as built
// E): once, when the provider is known to have taken the document.
//
// Its provider reference says whether that has happened. A submission the
// provider accepts stores the reference and counts, in one transaction. One
// whose answer was lost, or was ambiguous, stores none and counts nothing; it
// counts when it settles on a proof that the provider had it — the provider's
// event or status, or a person resolving it as delivered — and a settled row
// never moves again. One that settles without proof never counts.

// countTransmission counts one transmission by channel as sent at at, in the
// transaction that moved it.
func countTransmission(ctx context.Context, tx pgx.Tx, channel string, at time.Time) error {
	metric := usage.InvoicesSentEHF
	if channel == channelEfaktura {
		metric = usage.InvoicesSentEfaktura
	}
	return usage.Count(ctx, tx, metric, 1, at)
}
