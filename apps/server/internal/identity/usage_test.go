package identity_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/vantigo-io/vantigo/server/internal/identity"
	"github.com/vantigo-io/vantigo/server/internal/usage"
)

// counted is what metric holds over every day, once what is buffered is
// written.
func (h *harness) counted(t testing.TB, metric string) int {
	t.Helper()
	h.deps.Usage.Flush()
	return h.count(t, `SELECT coalesce(sum(value), 0)::int FROM platform.usage_counters WHERE metric = $1`, metric)
}

func (h *harness) accountsInUse(t testing.TB) identity.UsageAccounts {
	t.Helper()
	got, err := h.access.UsageAccounts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// activeDays is how many days userID has been recorded active.
func (h *harness) activeDays(t testing.TB, userID uuid.UUID) int {
	t.Helper()
	return h.count(t, `SELECT count(*) FROM platform.usage_active_users WHERE user_id = $1`, userID)
}

// KR43: a seat is a person who can sign in. Agents and integrations are
// counted on their own, and only while they are on.
func TestUsageAccounts_WhatIsASeat(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	owner, _ := h.bootstrapOwner(t)
	h.insertUser(t, "seat@example.test")
	for email, set := range map[string]string{
		"disabled@example.test": "is_disabled = true",
		"locked@example.test":   "lockout_end = '" + h.now().Add(time.Minute).Format(time.RFC3339) + "'",
		"unlocked@example.test": "lockout_end = '" + h.now().Format(time.RFC3339) + "'",
		"pending@example.test":  "pending_since = now(), managed_by = 'staff', employee_number = '7', employee_number_key = '7'",
	} {
		h.exec(t, `UPDATE identity.users SET `+set+` WHERE id = $1`, h.insertUser(t, email))
	}
	for email, off := range map[string]bool{"agent@example.test": false, "agent-off@example.test": true} {
		h.exec(t, `INSERT INTO identity.users (id, email, normalized_email, email_confirmed, display_name, kind, is_disabled, version, created_at, updated_at)
			VALUES ($1, $2, upper($2), true, $2, 'agent', $3, $1, now(), now())`, uuid.New(), email, off)
	}
	createIntegration(t, owner, "On")
	for name, action := range map[string]string{"Off": "disable", "Gone": "archive"} {
		id := createIntegration(t, owner, name).Integration.ID
		if r := owner.do(http.MethodPost, integrationsPath+"/"+id.String()+"/"+action, nil); r.status != http.StatusOK {
			t.Fatalf("%s: %d %s", action, r.status, r.body)
		}
	}
	// The Owner, the plain person and the one whose lockout has run out.
	want := identity.UsageAccounts{Seats: 3, Agents: 1, Integrations: 1}
	if got := h.accountsInUse(t); got != want {
		t.Errorf("accounts = %+v, want %+v", got, want)
	}
}

// KR43: a seat added and removed the same day is in the day's highest count,
// with no worker to sample it, and one taken away is counted on the day it
// was last there.
func TestSeatsMax_EveryChangeIsSampled(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	owner, _ := h.bootstrapOwner(t)
	seatsOn := func(what string, want int) {
		t.Helper()
		if n := h.count(t, `SELECT coalesce(max(value), 0)::int FROM platform.usage_counters WHERE metric = 'seats.max' AND day = $1`,
			h.now().UTC().Format(time.DateOnly)); n != want {
			t.Errorf("%s: seats.max = %d, want %d", what, n, want)
		}
	}
	seatsOn("the first Owner", 1)
	id := h.createUser(t, owner, "brief@example.test", identity.RoleUser)
	seatsOn("a user created", 2)
	path := "/api/v1/identity/owner/users/" + id.String()
	if r := owner.do(http.MethodPost, path+"/disable", nil); r.status != http.StatusOK {
		t.Fatalf("disable: %d %s", r.status, r.body)
	}
	seatsOn("disabled", 2)

	h.advance(24 * time.Hour)
	owner = h.signIn(t, h.ownerID(t), true)
	seatsOn("a new day, not sampled yet", 0)
	if r := owner.do(http.MethodPost, path+"/enable", nil); r.status != http.StatusOK {
		t.Fatalf("enable: %d %s", r.status, r.body)
	}
	seatsOn("enabled", 2)

	h.advance(24 * time.Hour)
	owner = h.signIn(t, h.ownerID(t), true)
	if r := owner.do(http.MethodDelete, path, nil); r.status != http.StatusNoContent {
		t.Fatalf("delete: %d %s", r.status, r.body)
	}
	seatsOn("deleted", 2)
	if got := h.accountsInUse(t).Seats; got != 1 {
		t.Errorf("seats now = %d, want 1", got)
	}
}

// Turning SCIM on takes a seat from everyone the directory deactivated, and
// turning it off gives it back: each is sampled, before and after.
func TestSeatsMax_TurningSCIMOnAndOffIsSampled(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	_, ownerID := h.bootstrapOwner(t)
	h.exec(t, `INSERT INTO identity.scim_user_mappings (resource_id, user_id, external_id, user_name, upstream_active, version, etag, created_at, updated_at)
		VALUES ($1, $2, 'ext-1', 'gone@example.test', false, 1, 'etag1', now(), now())`, uuid.New(), h.insertUser(t, "gone@example.test"))
	today := func() int {
		t.Helper()
		return h.count(t, `SELECT coalesce(max(value), 0)::int FROM platform.usage_counters WHERE metric = 'seats.max' AND day = $1`,
			h.now().UTC().Format(time.DateOnly))
	}

	// On, the first thing that happens that day: the seat there was counts.
	h.advance(24 * time.Hour)
	issueScimToken(t, h.signIn(t, ownerID, true), nil)
	if n := today(); n != 2 {
		t.Errorf("SCIM on: seats.max = %d, want the 2 there were before", n)
	}
	if n := h.accountsInUse(t).Seats; n != 1 {
		t.Errorf("with SCIM on: %d seats, want 1", n)
	}

	// Off, on another day: the seat that came back counts.
	h.advance(24 * time.Hour)
	if r := h.signIn(t, ownerID, true).do(http.MethodDelete, ssoScimPath, nil); r.status != http.StatusOK {
		t.Fatalf("SCIM off: %d %s", r.status, r.body)
	}
	if n := today(); n != 2 {
		t.Errorf("SCIM off: seats.max = %d, want 2", n)
	}
}

// ownerID is the one Owner there is.
func (h *harness) ownerID(t testing.TB) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := h.pool.QueryRow(context.Background(), `SELECT ur.user_id FROM identity.user_roles ur
		JOIN identity.roles r ON r.id = ur.role_id WHERE r.name = 'Owner'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// KR43: a person's own session makes them active, once a day. An API key,
// a request without a session and a locked-out person's session do not.
func TestActivePeople_BySessionOnly(t *testing.T) {
	t.Parallel()
	h, _, integration := keyHarness(t)
	_, secret := createKey(t, h.signIn(t, h.ownerID(t), true), integration, nil)
	id := h.insertUser(t, "kari@example.test")
	locked := h.insertUser(t, "locked@example.test")

	c := h.signIn(t, id, false)
	if n := h.activeDays(t, id); n != 0 {
		t.Fatalf("%d days before any request", n)
	}
	for range 3 {
		if r := c.do(http.MethodGet, "/api/v1/identity/session", nil); r.status != http.StatusOK {
			t.Fatalf("session: %d %s", r.status, r.body)
		}
	}
	if n := h.activeDays(t, id); n != 1 {
		t.Errorf("%d rows after three requests, want 1", n)
	}

	h.exec(t, `UPDATE identity.users SET lockout_end = $2 WHERE id = $1`, locked, h.now().Add(time.Hour))
	h.signIn(t, locked, false).do(http.MethodGet, "/api/v1/identity/session", nil)
	if n := h.activeDays(t, locked); n != 0 {
		t.Errorf("a locked-out person: %d days, want none", n)
	}

	before := h.count(t, `SELECT count(*) FROM platform.usage_active_users`)
	h.client(t).do(http.MethodGet, integrationsPath, nil, header("Authorization", "Bearer "+secret))
	h.client(t).do(http.MethodGet, "/api/v1/identity/session", nil)
	if n := h.count(t, `SELECT count(*) FROM platform.usage_active_users`); n != before {
		t.Errorf("a key and an anonymous request added %d active rows", n-before)
	}

	// A person deleted by an Owner keeps the days a bill was based on (the
	// design's owner decision 8); Staff's erase is in provisioning_test.go.
	owner := h.signIn(t, h.ownerID(t), true)
	if r := owner.do(http.MethodDelete, "/api/v1/identity/owner/users/"+id.String(), nil); r.status != http.StatusNoContent {
		t.Fatalf("delete: %d %s", r.status, r.body)
	}
	if n := h.activeDays(t, id); n != 1 {
		t.Errorf("%d active days are left after the delete, want 1", n)
	}
}

// An operator at a station is a person at work, if with a station's session.
func TestActivePeople_AStationsOperator(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	owner, _ := h.bootstrapOwner(t)
	station := h.pairStation(t, registerStation(t, owner, map[string]any{"name": "Tablet"}).PairingCode)
	id, _ := h.operator(t, "op", shopFloorKeys...)
	// Setting the PIN took a session of their own; midnight, UTC, puts that on
	// the day before.
	midnight := h.now().UTC().Truncate(24*time.Hour).AddDate(0, 0, 1)
	h.advance(midnight.Sub(h.now()) + time.Minute)
	op := mustSwitchIn(t, station, id)
	if _, err := h.access.Check(h.stationRequest(station, op.Token), allowedRule); err != nil {
		t.Fatal(err)
	}
	if n := h.activeDays(t, id); n != 2 {
		t.Errorf("%d days, want 2: their own browser's and the station's", n)
	}
}

// A refused request is recorded in the log and not counted.
func TestAPIRequests_ARefusedOneIsNotCounted(t *testing.T) {
	t.Parallel()
	h, owner, integration := keyHarness(t)
	_, secret := createKey(t, owner, integration, nil)
	if r := h.client(t).do(http.MethodGet, integrationsPath, nil, header("Authorization", "Bearer "+secret)); r.status != http.StatusForbidden {
		t.Fatalf("a key on an Owner's route: %d", r.status)
	}
	if n := h.counted(t, usage.APIRequests); n != 0 {
		t.Errorf("%d requests counted, want none", n)
	}
}
