package modtest

import (
	"context"
	"testing"

	"github.com/vantigo-io/vantigo/server/internal/usage"
)

// WantUsage fails t unless exactly want has been counted under metric, over
// every day, once what is buffered in process is written.
func (h *Harness) WantUsage(t testing.TB, metric string, want int64) {
	t.Helper()
	h.deps.Usage.Flush()
	var got int64
	if err := h.Pool().QueryRow(context.Background(),
		`SELECT coalesce(sum(value), 0)::bigint FROM platform.usage_counters WHERE metric = $1`, metric).Scan(&got); err != nil {
		t.Fatalf("modtest: read the usage of %s: %v", metric, err)
	}
	if got != want {
		t.Errorf("usage: %s = %d, want %d", metric, got, want)
	}
}

// The metrics a module's tests name without importing internal/usage.
const (
	UsageAPIRequests = usage.APIRequests
	UsageMCPRequests = usage.MCPRequests
	UsageMailSent    = usage.MailSent
)
