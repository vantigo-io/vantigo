package identity

import (
	"context"
	"fmt"
	"time"

	"github.com/vantigo-io/vantigo/server/internal/contracts"
	"github.com/vantigo-io/vantigo/server/internal/identity/store"
	"github.com/vantigo-io/vantigo/server/internal/usage"
)

// What identity counts for the operator who bills (Kubernetes readiness
// design KR43): the seats, the people active (Access.authenticate and
// checkStation) and the integrations' requests.

// seatSampleTimeout bounds one sample of the seats.
const seatSampleTimeout = 5 * time.Second

// UsageAccounts is the accounts the usage endpoint reports.
type UsageAccounts struct {
	// Seats is the people who can sign in now.
	Seats int64
	// Agents and Integrations are those switched on; neither is a seat.
	Agents       int64
	Integrations int64
}

// UsageAccounts counts the accounts at the clock's now.
func (a *Access) UsageAccounts(ctx context.Context) (UsageAccounts, error) {
	sso, err := a.sso.get(ctx)
	if err != nil {
		return UsageAccounts{}, fmt.Errorf("identity: count the accounts: %w", err)
	}
	row, err := a.q.CountUsageAccounts(ctx, store.CountUsageAccountsParams{Now: a.now(), ScimEnabled: sso.SCIM != nil})
	if err != nil {
		return UsageAccounts{}, fmt.Errorf("identity: count the accounts: %w", err)
	}
	return UsageAccounts{Seats: row.Seats, Agents: row.Agents, Integrations: row.Integrations}, nil
}

// Seats is UsageAccounts' seats, for the usage worker's samples.
func (a *Access) Seats(ctx context.Context) (int64, error) {
	accounts, err := a.UsageAccounts(ctx)
	return accounts.Seats, err
}

// sampleSeats raises today's seats.max to the seats there are now. It is
// called once a change that may add a seat has committed, never inside a
// transaction, so a count can neither fail the change nor hold its locks. A
// failure is logged: the worker samples every 15 minutes too.
func (a *Access) sampleSeats(ctx context.Context) {
	if a.usage == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), seatSampleTimeout)
	defer cancel()
	seats, err := a.Seats(ctx)
	if err == nil {
		err = a.usage.Seats(ctx, seats)
	}
	if err != nil && a.log != nil {
		a.log.WarnContext(ctx, "identity: the seats could not be counted", "error", err)
	}
}

// seatsAround samples the seats now and again when the func it answers is
// called: around a change that may take a seat away as well as add one, so
// the seat taken is counted on the day it was last there.
//
//	defer a.seatsAround(ctx)()
func (a *Access) seatsAround(ctx context.Context) func() {
	a.sampleSeats(ctx)
	return func() { a.sampleSeats(ctx) }
}

// countRequest counts one request of an integration's key or connection that
// was let through: to the MCP endpoint as mcp.requests, to the API itself as
// api.requests. A refused one is not counted, nor is the API request an MCP
// tool call makes, which its envelope was counted for.
func (a *Access) countRequest(req contracts.APIRequest) {
	if req.Reason != "" && req.Reason != contracts.APIReasonIdempotentReplay {
		return
	}
	switch req.MCP {
	case contracts.MCPNone:
		a.usage.Add(usage.APIRequests, 1)
	case contracts.MCPEnvelope:
		a.usage.Add(usage.MCPRequests, 1)
	}
}
