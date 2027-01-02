package energy_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/vantigo-io/vantigo/server/internal/contracts"
	"github.com/vantigo-io/vantigo/server/internal/energy"
	"github.com/vantigo-io/vantigo/server/internal/modtest"
)

// newHarness is one energy installation for one test: internal/modtest's
// shared harness composing this module beside identity, with every exchange
// validated against energy.yaml through the package recorder. It also stubs
// Deps.Directory with fakeDirectory: Energy resolves customers only through
// contracts.CustomerDirectory (never the customers schema — depguard
// forbids internal/energy/** from importing internal/customers, even in
// tests), and .NET's own harness (EnergyApiFactory) always registers a
// FakeCustomerDirectory the same way, regardless of which test runs.
func newHarness(t *testing.T, opts ...modtest.Option) *modtest.Harness {
	t.Helper()
	return modtest.New(t, append([]modtest.Option{
		modtest.WithRecorder(recorder),
		modtest.WithModule(energy.Module()),
		modtest.WithDirectory(fakeDirectory{}),
	}, opts...)...)
}

// fakeDirectory is contracts.CustomerDirectory, ported from
// EnergyApiFactory.cs's FakeCustomerDirectory (energy inventory §7 line
// 430): customers 1001 and 1002 exist, everything else does not; 1002 holds
// the industry code 24.420 (aluminium), 1001 none. Only
// Customer is ever called by this task's operations (Create/Switch supply
// period); Contact, ContactsByEmail, CustomersByLegalID and BillingProfile are
// implemented to satisfy the interface and are never exercised here. Customers (the batch
// lookup) answers from the same two customers as Customer, for a future
// caller that needs several at once without a second fake.
type fakeDirectory struct{}

var _ contracts.CustomerDirectory = fakeDirectory{}

func (fakeDirectory) Customer(_ context.Context, id int32) (*contracts.CustomerEntry, error) {
	if id == 1001 || id == 1002 {
		return &contracts.CustomerEntry{ID: id, Name: "Test customer", IndustryCode: fakeIndustryCode(id)}, nil
	}
	return nil, nil
}

// fakeIndustryCode is the fake customers' industry code: 1002's is aluminium
// production, 1001 has none.
func fakeIndustryCode(id int32) string {
	if id == 1002 {
		return "24.420"
	}
	return ""
}

func (fakeDirectory) Customers(_ context.Context, ids []int32) ([]contracts.CustomerEntry, error) {
	entries := []contracts.CustomerEntry{}
	for _, id := range ids {
		if id == 1001 || id == 1002 {
			entries = append(entries, contracts.CustomerEntry{ID: id, Name: "Test customer", IndustryCode: fakeIndustryCode(id)})
		}
	}
	return entries, nil
}

func (fakeDirectory) Contact(context.Context, int32) (*contracts.ContactEntry, error) {
	return nil, nil
}

func (fakeDirectory) ContactsByEmail(context.Context, string) ([]contracts.ContactMatch, error) {
	return nil, nil
}

// Groups answers no group: nothing under test here reads a price list's.
func (fakeDirectory) Groups(context.Context, []uuid.UUID) ([]contracts.CustomerGroupEntry, error) {
	return []contracts.CustomerGroupEntry{}, nil
}

func (fakeDirectory) ContactsForCustomer(context.Context, int32) ([]contracts.ContactEntry, error) {
	return nil, nil
}

func (fakeDirectory) CustomersByLegalID(context.Context, string, []string) (map[string][]contracts.CustomerEntry, error) {
	return map[string][]contracts.CustomerEntry{}, nil
}

func (fakeDirectory) BillingProfile(_ context.Context, id int32, _ contracts.BillingProfileOptions) (*contracts.CustomerBillingProfile, error) {
	if id == 1001 || id == 1002 {
		return &contracts.CustomerBillingProfile{ID: id, Name: "Test customer"}, nil
	}
	return nil, nil
}
