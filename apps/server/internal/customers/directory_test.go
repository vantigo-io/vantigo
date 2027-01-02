package customers_test

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/vantigo-io/vantigo/server/internal/contracts"
	"github.com/vantigo-io/vantigo/server/internal/customers"
	"github.com/vantigo-io/vantigo/server/internal/modtest"
	"github.com/vantigo-io/vantigo/server/internal/module"
)

// newDirectory builds the module's customer directory over the harness's
// dependencies, exactly as module.Compose builds it before any module mounts.
func newDirectory(t *testing.T, h *modtest.Harness) contracts.CustomerDirectory {
	t.Helper()
	d := customers.Module().Directory
	if d == nil {
		t.Fatal("the module declares no customer directory")
	}
	return d(h.Deps())
}

// TestDirectory_ResolvesACustomer proves a customer another module references
// resolves to its name, the only thing the directory ever exposes of it.
func TestDirectory_ResolvesACustomer(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := insertCustomer(t, h, "Nordvest Kraft AS", "active")

	got, err := newDirectory(t, h).Customer(context.Background(), id)
	if err != nil {
		t.Fatalf("Customer: %v", err)
	}
	if got == nil || *got != (contracts.CustomerEntry{ID: id, Name: "Nordvest Kraft AS", Archived: false}) {
		t.Errorf("Customer = %+v, want {%d Nordvest Kraft AS false}", got, id)
	}
}

// TestDirectory_GroupsAnswersTheOnesThatExist is the lookup Products names and
// validates a price list's groups through (pricing and units design PU16).
func TestDirectory_GroupsAnswersTheOnesThatExist(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	schools, resellers, deleted := uuid.New(), uuid.New(), uuid.New()
	for id, name := range map[uuid.UUID]string{schools: "Schools", resellers: "Resellers", uuid.New(): "Unasked"} {
		h.Exec(t, `INSERT INTO customers.customer_groups (id, name, created_at, updated_at) VALUES ($1, $2, now(), now())`, id, name)
	}
	d := newDirectory(t, h)
	got, err := d.Groups(context.Background(), []uuid.UUID{schools, deleted, resellers, schools})
	if want := []contracts.CustomerGroupEntry{{ID: resellers, Name: "Resellers"}, {ID: schools, Name: "Schools"}}; err != nil || !slices.Equal(got, want) {
		t.Errorf("Groups = %v, %v; want %v", got, err, want)
	}
	if got, err := d.Groups(context.Background(), nil); err != nil || got == nil || len(got) != 0 {
		t.Errorf("Groups(nil) = %v, %v; want empty, not nil", got, err)
	}
}

// TestDirectory_ArchivedCustomerStillResolves proves archival does not hide a
// customer from the modules holding historical references to it: it resolves,
// flagged, rather than reading as deleted (inventory §6).
func TestDirectory_ArchivedCustomerStillResolves(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := insertCustomer(t, h, "Fjordkraft Sør AS", "archived")

	got, err := newDirectory(t, h).Customer(context.Background(), id)
	if err != nil {
		t.Fatalf("Customer: %v", err)
	}
	if got == nil || !got.Archived || got.Name != "Fjordkraft Sør AS" {
		t.Errorf("Customer = %+v, want the customer with Archived true", got)
	}
}

// TestDirectory_UnknownIdsAreNilWithoutAnError proves a missing row is
// (nil, nil) for both lookups: a caller tells "does not exist" from "the
// lookup failed" by checking err, never by reading nil as failure.
func TestDirectory_UnknownIdsAreNilWithoutAnError(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	dir := newDirectory(t, h)
	ctx := context.Background()

	customer, err := dir.Customer(ctx, 999_999)
	if customer != nil || err != nil {
		t.Errorf("Customer(unknown) = %+v, %v, want nil, nil", customer, err)
	}
	contact, err := dir.Contact(ctx, 999_999)
	if contact != nil || err != nil {
		t.Errorf("Contact(unknown) = %+v, %v, want nil, nil", contact, err)
	}
}

// TestDirectory_ResolvesAContact proves a contact resolves with the four
// fields the directory publishes, its canonical email included.
func TestDirectory_ResolvesAContact(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := insertContact(t, h, "Ola", "Nordmann", ptr("ola@example.test"))

	got, err := newDirectory(t, h).Contact(context.Background(), id)
	if err != nil {
		t.Fatalf("Contact: %v", err)
	}
	if got == nil || got.ID != id || got.FirstName != "Ola" || got.LastName != "Nordmann" ||
		got.Email == nil || *got.Email != "ola@example.test" {
		t.Errorf("Contact = %+v, want Ola Nordmann <ola@example.test>", got)
	}
}

// TestDirectory_ContactsByEmailMatchesTheCanonicalEmail proves a contact
// matched on its own address offers every customer it is linked to, and that
// the address is compared trimmed and case-folded, as .NET normalised it
// before comparing.
func TestDirectory_ContactsByEmailMatchesTheCanonicalEmail(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	contactID := insertContact(t, h, "Kari", "Nordmann", ptr("kari@example.test"))
	first := insertCustomer(t, h, "First AS", "active")
	second := insertCustomer(t, h, "Second AS", "active")
	associate(t, h, first, contactID, nil)
	associate(t, h, second, contactID, nil)

	got, err := newDirectory(t, h).ContactsByEmail(context.Background(), "  KARI@Example.TEST ")
	if err != nil {
		t.Fatalf("ContactsByEmail: %v", err)
	}
	if len(got) != 1 || got[0].ContactID != contactID || !slices.Equal(got[0].CandidateCustomerIDs, []int32{first, second}) {
		t.Errorf("ContactsByEmail = %+v, want one match for contact %d with customers %v", got, contactID, []int32{first, second})
	}
}

// TestDirectory_ContactsByEmailMatchesACustomerSpecificEmail proves an address
// that belongs to one relationship rather than to the contact resolves, and
// offers only the customer whose association carries it — never the contact's
// other customers (TS/CustomerDirectoryEmailResolutionTests.cs:40-55).
func TestDirectory_ContactsByEmailMatchesACustomerSpecificEmail(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	contactID := insertContact(t, h, "Per", "Hansen", nil)
	billing := insertCustomer(t, h, "Billing AS", "active")
	unrelated := insertCustomer(t, h, "Unrelated AS", "active")
	associate(t, h, billing, contactID, ptr("per@billing.example.test"))
	associate(t, h, unrelated, contactID, nil)

	got, err := newDirectory(t, h).ContactsByEmail(context.Background(), "PER@Billing.example.test")
	if err != nil {
		t.Fatalf("ContactsByEmail: %v", err)
	}
	if len(got) != 1 || got[0].ContactID != contactID || !slices.Equal(got[0].CandidateCustomerIDs, []int32{billing}) {
		t.Errorf("ContactsByEmail = %+v, want one match for contact %d with only customer %d", got, contactID, unrelated)
	}
}

// TestDirectory_ContactsByEmailIsAmbiguousForTwoContacts proves the directory
// never chooses for the caller: two contacts sharing an address come back as
// two matches, each with its own candidates, and deciding between them is the
// caller's business (contracts.CustomerDirectory).
func TestDirectory_ContactsByEmailIsAmbiguousForTwoContacts(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	const shared = "shared@example.test"
	firstContact := insertContact(t, h, "Ada", "Berg", ptr(shared))
	secondContact := insertContact(t, h, "Bo", "Dahl", ptr(shared))
	firstCustomer := insertCustomer(t, h, "Ada AS", "active")
	secondCustomer := insertCustomer(t, h, "Bo AS", "active")
	associate(t, h, firstCustomer, firstContact, nil)
	associate(t, h, secondCustomer, secondContact, nil)

	got, err := newDirectory(t, h).ContactsByEmail(context.Background(), shared)
	if err != nil {
		t.Fatalf("ContactsByEmail: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("ContactsByEmail = %+v, want two matches", got)
	}
	if got[0].ContactID != firstContact || !slices.Equal(got[0].CandidateCustomerIDs, []int32{firstCustomer}) ||
		got[1].ContactID != secondContact || !slices.Equal(got[1].CandidateCustomerIDs, []int32{secondCustomer}) {
		t.Errorf("ContactsByEmail = %+v, want contacts %d and %d with customers %d and %d",
			got, firstContact, secondContact, firstCustomer, secondCustomer)
	}
}

// TestDirectory_ContactsByEmailWithoutAMatchIsEmpty proves an address nobody
// holds is an empty result, not an error.
func TestDirectory_ContactsByEmailWithoutAMatchIsEmpty(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	insertContact(t, h, "Ola", "Nordmann", ptr("ola@example.test"))

	got, err := newDirectory(t, h).ContactsByEmail(context.Background(), "nobody@example.test")
	if err != nil || len(got) != 0 {
		t.Errorf("ContactsByEmail = %+v, %v, want an empty result and no error", got, err)
	}
}

// TestDirectory_ContactsForCustomerAnswersTheReachableContactsByName proves
// the picker's list (calendar invitations design D2): the customer's own
// contacts with an address of their own, by last name then first name, each
// with that address; never a contact without one or with a blank one, nor
// one reachable only through the association's address (Contact would not
// resolve it), nor another customer's contact.
func TestDirectory_ContactsForCustomerAnswersTheReachableContactsByName(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	customer := insertCustomer(t, h, "Kunde AS", "active")
	other := insertCustomer(t, h, "Annen AS", "active")
	berit := insertContact(t, h, "Berit", "Hansen", ptr("berit@example.test"))
	anders := insertContact(t, h, "Anders", "Hansen", ptr("anders@example.test"))
	ola := insertContact(t, h, "Ola", "Aasen", ptr("ola@example.test"))
	noAddress := insertContact(t, h, "Per", "Berg", nil)
	blank := insertContact(t, h, "Siri", "Dahl", ptr("  "))
	associationOnly := insertContact(t, h, "Liv", "Eik", nil)
	elsewhere := insertContact(t, h, "Kari", "Fjell", ptr("kari@example.test"))
	for _, c := range []int32{berit, anders, ola, noAddress, blank} {
		associate(t, h, customer, c, nil)
	}
	associate(t, h, customer, associationOnly, ptr("liv@kunde.example.test"))
	associate(t, h, other, elsewhere, nil)

	got, err := newDirectory(t, h).ContactsForCustomer(context.Background(), customer)
	if err != nil {
		t.Fatalf("ContactsForCustomer: %v", err)
	}
	want := []contracts.ContactEntry{
		{ID: ola, FirstName: "Ola", LastName: "Aasen", Email: ptr("ola@example.test")},
		{ID: anders, FirstName: "Anders", LastName: "Hansen", Email: ptr("anders@example.test")},
		{ID: berit, FirstName: "Berit", LastName: "Hansen", Email: ptr("berit@example.test")},
	}
	if len(got) != len(want) {
		t.Fatalf("ContactsForCustomer = %+v, want %d contacts", got, len(want))
	}
	for i := range want {
		g, w := got[i], want[i]
		if g.ID != w.ID || g.FirstName != w.FirstName || g.LastName != w.LastName || g.Email == nil || *g.Email != *w.Email {
			t.Errorf("ContactsForCustomer[%d] = %+v (%v), want %+v (%s)", i, g, g.Email, w, *w.Email)
		}
	}
}

// TestDirectory_ContactsForAnUnknownCustomerIsEmpty proves a customer nobody
// holds, like one with no contacts, is an empty, non-nil result and no error.
func TestDirectory_ContactsForAnUnknownCustomerIsEmpty(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	dir := newDirectory(t, h)
	empty := insertCustomer(t, h, "Tom AS", "active")

	for name, id := range map[string]int32{"unknown": 999_999, "no contacts": empty} {
		got, err := dir.ContactsForCustomer(context.Background(), id)
		if err != nil || got == nil || len(got) != 0 {
			t.Errorf("ContactsForCustomer(%s) = %#v, %v, want an empty, non-nil result and no error", name, got, err)
		}
	}
}

// --- Customers (batch) ------------------------------------------------------

// TestDirectory_Customers_ReturnsFoundOnesOnly proves the batch lookup
// answers with exactly the customers it found, silently dropping an id that
// does not exist rather than erroring or padding the result.
func TestDirectory_Customers_ReturnsFoundOnesOnly(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	first := insertCustomer(t, h, "Nordvest Kraft AS", "active")
	second := insertCustomer(t, h, "Sørvest Energi AS", "active")

	got, err := newDirectory(t, h).Customers(context.Background(), []int32{first, 999_999, second})
	if err != nil {
		t.Fatalf("Customers: %v", err)
	}
	want := []contracts.CustomerEntry{
		{ID: first, Name: "Nordvest Kraft AS"},
		{ID: second, Name: "Sørvest Energi AS"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("Customers = %+v, want %+v", got, want)
	}
}

// TestDirectory_Customers_ArchivedIncluded proves the batch lookup resolves
// an archived customer, flagged, exactly as the single lookup does.
func TestDirectory_Customers_ArchivedIncluded(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := insertCustomer(t, h, "Fjordkraft Sør AS", "archived")

	got, err := newDirectory(t, h).Customers(context.Background(), []int32{id})
	if err != nil {
		t.Fatalf("Customers: %v", err)
	}
	if len(got) != 1 || !got[0].Archived || got[0].Name != "Fjordkraft Sør AS" {
		t.Errorf("Customers = %+v, want one archived Fjordkraft Sør AS", got)
	}
}

// TestDirectory_Customers_EmptyOrNilInputQueriesNothing proves both a nil and
// an empty ids answer an empty, non-nil slice without ever querying: the
// directory here is built on a nil pool (module.Deps{}, the same technique
// TestActualsForProjectsWithoutRequestsQueriesNothing and
// TestProjectExpensesWithoutProjectsQueriesNothing use), so any query at all
// would panic rather than answer — proving the guard runs before the query,
// not merely that the query happens to behave for an empty input.
func TestDirectory_Customers_EmptyOrNilInputQueriesNothing(t *testing.T) {
	t.Parallel()
	dir := customers.Module().Directory(module.Deps{})

	for name, ids := range map[string][]int32{"nil": nil, "empty": {}} {
		got, err := dir.Customers(context.Background(), ids)
		if err != nil {
			t.Errorf("Customers(%s) error = %v, want nil", name, err)
		}
		if got == nil || len(got) != 0 {
			t.Errorf("Customers(%s) = %#v, want a non-nil empty slice", name, got)
		}
	}
}

// TestDirectory_Customers_DuplicateIdsAreNotDuplicatedInTheResult proves a
// repeated id in the request comes back once, not once per repetition.
func TestDirectory_Customers_DuplicateIdsAreNotDuplicatedInTheResult(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := insertCustomer(t, h, "Nordvest Kraft AS", "active")

	got, err := newDirectory(t, h).Customers(context.Background(), []int32{id, id, id})
	if err != nil {
		t.Fatalf("Customers: %v", err)
	}
	if len(got) != 1 || got[0].ID != id {
		t.Errorf("Customers = %+v, want exactly one entry for %d", got, id)
	}
}

// TestDirectory_Customers_OrderedByAscendingID proves the result is ordered
// by id, not by the request's own order, so two callers asking for the same
// set always see it the same way.
func TestDirectory_Customers_OrderedByAscendingID(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	first := insertCustomer(t, h, "First AS", "active")
	second := insertCustomer(t, h, "Second AS", "active")
	third := insertCustomer(t, h, "Third AS", "active")

	got, err := newDirectory(t, h).Customers(context.Background(), []int32{third, first, second})
	if err != nil {
		t.Fatalf("Customers: %v", err)
	}
	if len(got) != 3 || got[0].ID != first || got[1].ID != second || got[2].ID != third {
		t.Errorf("Customers = %+v, want ascending order [%d %d %d]", got, first, second, third)
	}
}

// --- CustomersByLegalID -------------------------------------------------

// TestDirectory_CustomersByLegalID_FoundAndNotFound proves a held number
// resolves to its customer under the id as given, and a number nobody holds is
// absent from the map, not an error.
func TestDirectory_CustomersByLegalID_FoundAndNotFound(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := insertCustomer(t, h, "Nordvest Kraft AS", "active")
	setLegalIdentity(t, h, id, "no", "923609016", "NORDVEST KRAFT AS")

	got, err := newDirectory(t, h).CustomersByLegalID(context.Background(), "no", []string{"923609016", "999999999"})
	if err != nil {
		t.Fatalf("CustomersByLegalID: %v", err)
	}
	if len(got) != 1 || len(got["923609016"]) != 1 || got["923609016"][0] != (contracts.CustomerEntry{ID: id, Name: "Nordvest Kraft AS"}) {
		t.Errorf("CustomersByLegalID = %+v, want only 923609016 → %d", got, id)
	}
	if _, ok := got["999999999"]; ok {
		t.Errorf("an unheld number is in the map: %+v", got)
	}
}

// TestDirectory_CustomersByLegalID_TwoHoldersInIDOrder proves an ambiguous
// number returns every holder, ordered by ascending id, for the caller to
// refuse.
func TestDirectory_CustomersByLegalID_TwoHoldersInIDOrder(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	first := insertCustomer(t, h, "Første AS", "active")
	second := insertCustomer(t, h, "Andre AS", "active")
	setLegalIdentity(t, h, second, "no", "923609016", "ANDRE AS")
	setLegalIdentity(t, h, first, "no", "923609016", "FØRSTE AS")

	got, err := newDirectory(t, h).CustomersByLegalID(context.Background(), "no", []string{"923609016"})
	if err != nil {
		t.Fatalf("CustomersByLegalID: %v", err)
	}
	holders := got["923609016"]
	if len(holders) != 2 || holders[0].ID != first || holders[1].ID != second {
		t.Errorf("holders = %+v, want [%d %d]", holders, first, second)
	}
}

// TestDirectory_CustomersByLegalID_NormalisesButKeysAsGiven proves the
// comparison is the duplicate guard's — whitespace in the id dropped, the
// country in any case — and that each key is the id exactly as given, two ids
// that normalise alike each getting the customer.
func TestDirectory_CustomersByLegalID_NormalisesButKeysAsGiven(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := insertCustomer(t, h, "Nordvest Kraft AS", "active")
	setLegalIdentity(t, h, id, "no", "923609016", "NORDVEST KRAFT AS")

	got, err := newDirectory(t, h).CustomersByLegalID(context.Background(), " NO ", []string{"923 609 016", "923609016", " 923 609 016", "923609016"})
	if err != nil {
		t.Fatalf("CustomersByLegalID: %v", err)
	}
	if len(got) != 3 {
		t.Errorf("keys = %d, want 3 (one per distinct id as given): %+v", len(got), got)
	}
	for _, key := range []string{"923 609 016", "923609016", " 923 609 016"} {
		if len(got[key]) != 1 || got[key][0].ID != id {
			t.Errorf("got[%q] = %+v, want exactly customer %d", key, got[key], id)
		}
	}
	other, err := newDirectory(t, h).CustomersByLegalID(context.Background(), "se", []string{"923609016"})
	if err != nil || len(other) != 0 {
		t.Errorf("another country = %+v, %v; want an empty map", other, err)
	}
}

// TestDirectory_CustomersByLegalID_ArchivedAndMergedAwayReturned proves the
// directory does not filter holders the caller cannot write to: they come back
// with Archived and MergedInto set, and the caller decides.
func TestDirectory_CustomersByLegalID_ArchivedAndMergedAwayReturned(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	archived := insertCustomer(t, h, "Arkivert AS", "archived")
	setLegalIdentity(t, h, archived, "no", "923609016", "ARKIVERT AS")
	survivor := insertCustomer(t, h, "Overlever AS", "active")
	absorbed := insertCustomer(t, h, "Slått sammen AS", "active")
	setLegalIdentity(t, h, absorbed, "no", "974760673", "SLÅTT SAMMEN AS")
	h.Exec(t, `UPDATE customers.customers SET status = 'archived', merged_into_customer_id = $1 WHERE id = $2`, survivor, absorbed)

	got, err := newDirectory(t, h).CustomersByLegalID(context.Background(), "no", []string{"923609016", "974760673"})
	if err != nil {
		t.Fatalf("CustomersByLegalID: %v", err)
	}
	if a := got["923609016"]; len(a) != 1 || a[0].ID != archived || !a[0].Archived || a[0].MergedInto != nil {
		t.Errorf("archived holder = %+v, want %d with Archived and no MergedInto", a, archived)
	}
	if m := got["974760673"]; len(m) != 1 || m[0].ID != absorbed || !m[0].Archived || m[0].MergedInto == nil || *m[0].MergedInto != survivor {
		t.Errorf("merged-away holder = %+v, want %d archived with MergedInto %d", m, absorbed, survivor)
	}
}

// TestDirectory_CustomersByLegalID_EmptyOrNilInputQueriesNothing proves the
// no-input case answers an empty, non-nil map without touching the database
// (the directory has no pool here, so a query would fail) — and so does an
// input of ids that are blank once their whitespace is gone.
func TestDirectory_CustomersByLegalID_EmptyOrNilInputQueriesNothing(t *testing.T) {
	t.Parallel()
	dir := customers.Module().Directory(module.Deps{})

	for name, ids := range map[string][]string{"nil": nil, "empty": {}, "blank": {"", "  "}} {
		got, err := dir.CustomersByLegalID(context.Background(), "no", ids)
		if err != nil {
			t.Errorf("CustomersByLegalID(%s) error = %v, want nil", name, err)
		}
		if got == nil || len(got) != 0 {
			t.Errorf("CustomersByLegalID(%s) = %#v, want a non-nil empty map", name, got)
		}
	}
}

// insertIndustryCode writes a registry record holding industryCode for the
// customer, under organisationNumber: the directory tests below need only the
// code, so the row is built straight rather than through a refresh.
func insertIndustryCode(t *testing.T, h *modtest.Harness, customerID int32, organisationNumber, industryCode string) {
	t.Helper()
	h.Exec(t, `
		INSERT INTO customers.customer_registry_records
			(customer_id, organisation_number, name, industry_code, vat_registered, bankrupt, under_liquidation, under_forced_liquidation, fetched_at)
		VALUES ($1, $2, 'REGISTRY NAME', $3, true, false, false, false, $4)`,
		customerID, organisationNumber, industryCode, h.Now())
}

// TestDirectory_IndustryCodeComesFromTheRegistryRecord proves all three
// customer lookups carry the industry code of the customer's registry record
// (energy electricity-tax suggestion design), and that a customer without a
// record answers an empty code rather than an error.
func TestDirectory_IndustryCodeComesFromTheRegistryRecord(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	smelter := insertCustomer(t, h, "Finnfjord Smelteverk AS", "active")
	setLegalIdentity(t, h, smelter, "no", "923609016", "FINNFJORD SMELTEVERK AS")
	insertIndustryCode(t, h, smelter, "923609016", "24.420")
	plain := insertCustomer(t, h, "Uten Register AS", "active")
	dir := newDirectory(t, h)

	one, err := dir.Customer(context.Background(), smelter)
	if err != nil {
		t.Fatalf("Customer: %v", err)
	}
	if one == nil || one.IndustryCode != "24.420" {
		t.Errorf("Customer = %+v, want IndustryCode 24.420", one)
	}

	batch, err := dir.Customers(context.Background(), []int32{smelter, plain})
	if err != nil {
		t.Fatalf("Customers: %v", err)
	}
	if len(batch) != 2 || batch[0].IndustryCode != "24.420" || batch[1].IndustryCode != "" {
		t.Errorf("Customers = %+v, want 24.420 then no code", batch)
	}

	byLegalID, err := dir.CustomersByLegalID(context.Background(), "no", []string{"923609016"})
	if err != nil {
		t.Fatalf("CustomersByLegalID: %v", err)
	}
	if got := byLegalID["923609016"]; len(got) != 1 || got[0].IndustryCode != "24.420" {
		t.Errorf("CustomersByLegalID = %+v, want the smelter with IndustryCode 24.420", byLegalID)
	}
}

// TestDirectory_IndustryCodeIgnoresAnotherCompanysRecord proves a registry
// record left behind under an organisation number the customer no longer
// holds answers no code: a record counts only while it is still the company
// the legal identity names.
func TestDirectory_IndustryCodeIgnoresAnotherCompanysRecord(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := insertCustomer(t, h, "Nordvest Kraft AS", "active")
	setLegalIdentity(t, h, id, "no", "923609016", "NORDVEST KRAFT AS")
	insertIndustryCode(t, h, id, "987654321", "24.420")

	got, err := newDirectory(t, h).Customer(context.Background(), id)
	if err != nil {
		t.Fatalf("Customer: %v", err)
	}
	if got == nil || got.IndustryCode != "" {
		t.Errorf("Customer = %+v, want no industry code", got)
	}
}

// --- BillingProfile -----------------------------------------------------

// setCustomerType sets a customer's type column directly, bypassing the
// customer-type sub-resource's own write (customer_type.go), which this
// file's resolution tests have no business exercising.
func setCustomerType(t *testing.T, h *modtest.Harness, id int32, customerType string) {
	t.Helper()
	h.Exec(t, `UPDATE customers.customers SET type = $2 WHERE id = $1`, id, customerType)
}

// setLegalIdentity sets a customer's five legal-identity columns directly,
// all together — the same all-or-none invariant identityFromRow assumes.
func setLegalIdentity(t *testing.T, h *modtest.Harness, id int32, country, legalID, name string) {
	t.Helper()
	h.Exec(t, `UPDATE customers.customers SET legal_country = $2, legal_id = $3, legal_name = $4, legal_source = 'manual', legal_type = $5 WHERE id = $1`,
		id, country, legalID, name, "business")
}

// setBillingFields sets a customer's own invoiceEmail/reminderEmail/peppolId
// billing columns directly, bypassing PUT .../billing-profile: this file's
// resolution tests seed the stored values BillingProfile then resolves.
func setBillingFields(t *testing.T, h *modtest.Harness, id int32, invoiceEmail, reminderEmail, peppolID *string) {
	t.Helper()
	h.Exec(t, `UPDATE customers.customers SET invoice_email = $2, reminder_email = $3, peppol_id = $4 WHERE id = $1`,
		id, invoiceEmail, reminderEmail, peppolID)
}

// setContactEmail sets a customer's own contact-info email directly.
func setContactEmail(t *testing.T, h *modtest.Harness, id int32, email *string) {
	t.Helper()
	h.Exec(t, `UPDATE customers.customers SET email = $2 WHERE id = $1`, id, email)
}

// insertFullAddress inserts one address with every printable column set, so
// a BillingProfile test can prove InvoiceAddress carries every field across,
// not merely picks the right type — insertAddress (addresses_test.go) leaves
// most columns blank, which is enough for the address sub-resource's own
// tests but not for this one.
func insertFullAddress(t *testing.T, h *modtest.Harness, customerID int32, addrType string, isPrimary bool) int32 {
	t.Helper()
	return modtest.One[int32](t, h, `
		INSERT INTO customers.customer_addresses (customer_id, type, label, line1, line2, postal_code, city, region, country, is_primary, created_at, updated_at)
		VALUES ($1, $2, 'HQ', 'Storgata 1', 'Suite 2', '0155', 'Oslo', 'Oslo', 'no', $3, $4, $4)
		RETURNING id`, customerID, addrType, isPrimary, h.Now())
}

// TestDirectory_BillingProfile_DeliveryAndContactsOnlyWhenAsked pins orders
// design O10: the delivery addresses, primary first and each with its id, and
// the contacts with the association's own e-mail and their roles, are filled
// only for a caller that asks; the resolved invoice address carries id 0.
func TestDirectory_BillingProfile_DeliveryAndContactsOnlyWhenAsked(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ctx := context.Background()
	id := insertCustomer(t, h, "Levering AS", "active")
	insertFullAddress(t, h, id, "invoice", true)
	other := insertFullAddress(t, h, id, "delivery", false)
	primary := insertFullAddress(t, h, id, "delivery", true)
	contact := insertContact(t, h, "Kari", "Nordmann", ptr("kari@example.com"))
	associate(t, h, id, contact, ptr("kari.levering@example.com"))
	h.Exec(t, `INSERT INTO customers.customer_contact_roles (customer_id, contact_id, role, is_primary, created_at)
		VALUES ($1, $2, 'billing', true, $3)`, id, contact, h.Now())
	dir := newDirectory(t, h)

	plain, err := dir.BillingProfile(ctx, id, contracts.BillingProfileOptions{})
	if err != nil || plain == nil || plain.DeliveryAddresses != nil || plain.Contacts != nil {
		t.Fatalf("BillingProfile(no options) = %+v, %v, want neither list", plain, err)
	}
	if plain.InvoiceAddress == nil || plain.InvoiceAddress.ID != 0 {
		t.Errorf("InvoiceAddress = %+v, want one with id 0", plain.InvoiceAddress)
	}

	got, err := dir.BillingProfile(ctx, id, contracts.BillingProfileOptions{WithDelivery: true, WithContacts: true})
	if err != nil || got == nil {
		t.Fatalf("BillingProfile(both) = %+v, %v", got, err)
	}
	// Every address a delivery may go to: the delivery addresses first, the
	// primary one first, then the others — here the invoice address.
	if len(got.DeliveryAddresses) != 3 || got.DeliveryAddresses[0].ID != primary || got.DeliveryAddresses[1].ID != other ||
		got.DeliveryAddresses[0].City != "Oslo" || got.DeliveryAddresses[0].Type != "delivery" || got.DeliveryAddresses[2].Type != "invoice" {
		t.Errorf("DeliveryAddresses = %+v, want %d (primary) then %d, then the invoice address", got.DeliveryAddresses, primary, other)
	}
	want := contracts.CustomerContactEntry{ID: contact, Name: "Kari Nordmann", Email: "kari.levering@example.com", Roles: []string{"billing"}}
	if len(got.Contacts) != 1 || !reflect.DeepEqual(got.Contacts[0], want) {
		t.Errorf("Contacts = %+v, want [%+v]", got.Contacts, want)
	}
}

// TestDirectory_BillingProfile_UnknownIdIsNilWithoutAnError proves a missing
// customer is (nil, nil), the same rule every other lookup here follows.
func TestDirectory_BillingProfile_UnknownIdIsNilWithoutAnError(t *testing.T) {
	t.Parallel()
	h := newHarness(t)

	got, err := newDirectory(t, h).BillingProfile(context.Background(), 999_999, contracts.BillingProfileOptions{})
	if got != nil || err != nil {
		t.Errorf("BillingProfile(unknown) = %+v, %v, want nil, nil", got, err)
	}
}

// TestDirectory_BillingProfile_ArchivedResolves proves an archived customer's
// billing profile still resolves, flagged — a past invoice can hold a
// reference to a customer archived since, and must still be shown and
// credited.
func TestDirectory_BillingProfile_ArchivedResolves(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := insertCustomer(t, h, "Nedlagt Handel AS", "archived")

	got, err := newDirectory(t, h).BillingProfile(context.Background(), id, contracts.BillingProfileOptions{})
	if err != nil {
		t.Fatalf("BillingProfile: %v", err)
	}
	if got == nil || !got.Archived || got.Name != "Nedlagt Handel AS" {
		t.Errorf("BillingProfile = %+v, want an archived Nedlagt Handel AS", got)
	}
}

// TestDirectory_BillingProfile_CarriesStatusAndMergedInto proves the two
// fields invoices foundation design D10 adds to the contract: Status is the
// customer's own for an active, a disabled and an archived customer, and
// MergedInto names the survivor of a merged-away one and is nil otherwise — so
// one read answers every gate Invoices keeps.
func TestDirectory_BillingProfile_CarriesStatusAndMergedInto(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	dir := newDirectory(t, h)
	ctx := context.Background()
	for _, status := range []string{"active", "disabled", "archived"} {
		id := insertCustomer(t, h, "Status "+status+" AS", status)
		got, err := dir.BillingProfile(ctx, id, contracts.BillingProfileOptions{})
		if err != nil {
			t.Fatalf("BillingProfile(%s): %v", status, err)
		}
		if got == nil || got.Status != status || got.MergedInto != nil {
			t.Errorf("BillingProfile of a %s customer = %+v, want Status %q and no MergedInto", status, got, status)
		}
	}

	survivor := insertCustomer(t, h, "Overlever AS", "active")
	absorbed := insertCustomer(t, h, "Slått sammen AS", "active")
	h.Exec(t, `UPDATE customers.customers SET status = 'archived', merged_into_customer_id = $1 WHERE id = $2`, survivor, absorbed)
	got, err := dir.BillingProfile(ctx, absorbed, contracts.BillingProfileOptions{})
	if err != nil {
		t.Fatalf("BillingProfile(merged): %v", err)
	}
	if got == nil || got.Status != "archived" || got.MergedInto == nil || *got.MergedInto != survivor {
		t.Errorf("BillingProfile of a merged-away customer = %+v, want archived and MergedInto %d", got, survivor)
	}
}

// TestDirectory_BillingProfile_DefaultBillRate_IsTheCustomersOwn proves the
// directory reads the stored rate through to the contract (customers bill-rate
// design D2) — the value Time's rate chain prices hours with — in the profile's
// currency, and nil for a customer that set none.
func TestDirectory_BillingProfile_DefaultBillRate_IsTheCustomersOwn(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	dir := newDirectory(t, h)
	priced := insertCustomer(t, h, "Timepris AS", "active")
	h.Exec(t, `UPDATE customers.customers SET currency = 'NOK', default_bill_rate = 1250.50 WHERE id = $1`, priced)
	unpriced := insertCustomer(t, h, "Uten Pris AS", "active")

	got, err := dir.BillingProfile(context.Background(), priced, contracts.BillingProfileOptions{})
	if err != nil {
		t.Fatalf("BillingProfile(priced): %v", err)
	}
	if got.DefaultBillRate == nil || *got.DefaultBillRate != 1250.5 || got.Currency != "NOK" {
		t.Errorf("DefaultBillRate/Currency = %v/%q, want 1250.5 in NOK", got.DefaultBillRate, got.Currency)
	}

	got, err = dir.BillingProfile(context.Background(), unpriced, contracts.BillingProfileOptions{})
	if err != nil {
		t.Fatalf("BillingProfile(unpriced): %v", err)
	}
	if got.DefaultBillRate != nil {
		t.Errorf("DefaultBillRate = %v, want nil for a customer that set none", *got.DefaultBillRate)
	}
}

// TestDirectory_BillingProfile_InvoiceEmail_FallsBackToContactEmail proves
// the resolution order both ways: the billing profile's own invoiceEmail
// wins when set, and the customer's own contact-info email is used only
// when it is not.
func TestDirectory_BillingProfile_InvoiceEmail_FallsBackToContactEmail(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	withBoth := insertCustomer(t, h, "Med Begge AS", "active")
	setBillingFields(t, h, withBoth, ptr("faktura@medbegge.example.test"), nil, nil)
	setContactEmail(t, h, withBoth, ptr("post@medbegge.example.test"))

	withOnlyContact := insertCustomer(t, h, "Kun Kontakt AS", "active")
	setContactEmail(t, h, withOnlyContact, ptr("post@kunkontakt.example.test"))

	withNeither := insertCustomer(t, h, "Uten Epost AS", "active")

	dir := newDirectory(t, h)

	got, err := dir.BillingProfile(context.Background(), withBoth, contracts.BillingProfileOptions{})
	if err != nil {
		t.Fatalf("BillingProfile(withBoth): %v", err)
	}
	if got.InvoiceEmail != "faktura@medbegge.example.test" {
		t.Errorf("InvoiceEmail = %q, want the billing profile's own address, not the contact one", got.InvoiceEmail)
	}

	got, err = dir.BillingProfile(context.Background(), withOnlyContact, contracts.BillingProfileOptions{})
	if err != nil {
		t.Fatalf("BillingProfile(withOnlyContact): %v", err)
	}
	if got.InvoiceEmail != "post@kunkontakt.example.test" {
		t.Errorf("InvoiceEmail = %q, want the contact-info email as fallback", got.InvoiceEmail)
	}

	got, err = dir.BillingProfile(context.Background(), withNeither, contracts.BillingProfileOptions{})
	if err != nil {
		t.Fatalf("BillingProfile(withNeither): %v", err)
	}
	if got.InvoiceEmail != "" {
		t.Errorf("InvoiceEmail = %q, want empty when neither is set", got.InvoiceEmail)
	}
}

// TestDirectory_BillingProfile_ReminderEmail_FallsBackToResolvedInvoiceEmail
// proves the reminder rule both ways: the billing profile's own
// reminderEmail wins when set, and the *resolved* invoice email — itself
// possibly the contact-info fallback — is used when it is not.
func TestDirectory_BillingProfile_ReminderEmail_FallsBackToResolvedInvoiceEmail(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	withOwnReminder := insertCustomer(t, h, "Egen Purring AS", "active")
	setBillingFields(t, h, withOwnReminder, ptr("faktura@egenpurring.example.test"), ptr("purring@egenpurring.example.test"), nil)

	fallsBack := insertCustomer(t, h, "Faller Tilbake AS", "active")
	setContactEmail(t, h, fallsBack, ptr("post@fallertilbake.example.test"))

	dir := newDirectory(t, h)

	got, err := dir.BillingProfile(context.Background(), withOwnReminder, contracts.BillingProfileOptions{})
	if err != nil {
		t.Fatalf("BillingProfile(withOwnReminder): %v", err)
	}
	if got.ReminderEmail != "purring@egenpurring.example.test" {
		t.Errorf("ReminderEmail = %q, want the billing profile's own reminder address", got.ReminderEmail)
	}

	got, err = dir.BillingProfile(context.Background(), fallsBack, contracts.BillingProfileOptions{})
	if err != nil {
		t.Fatalf("BillingProfile(fallsBack): %v", err)
	}
	if got.ReminderEmail != "post@fallertilbake.example.test" {
		t.Errorf("ReminderEmail = %q, want the resolved invoice email (the contact-info fallback) as reminder", got.ReminderEmail)
	}
}

// TestDirectory_BillingProfile_PeppolID_ExplicitWinsOverDerived proves the
// explicit peppolId always wins, even for a Norwegian business identity that
// could otherwise derive one.
func TestDirectory_BillingProfile_PeppolID_ExplicitWinsOverDerived(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	id := insertCustomer(t, h, "Eksplisitt Peppol AS", "active")
	setCustomerType(t, h, id, "business")
	setLegalIdentity(t, h, id, "no", "923609016", "Eksplisitt Peppol AS")
	setBillingFields(t, h, id, nil, nil, ptr("9908:999999999"))

	got, err := newDirectory(t, h).BillingProfile(context.Background(), id, contracts.BillingProfileOptions{})
	if err != nil {
		t.Fatalf("BillingProfile: %v", err)
	}
	if got.PeppolID != "9908:999999999" {
		t.Errorf("PeppolID = %q, want the explicit id, not a derived one", got.PeppolID)
	}
}

// TestDirectory_BillingProfile_PeppolID_DerivedForNorwegianBusinessIdentity
// proves the derivation rule both ways: a Norwegian business identity with
// no explicit peppolId derives "0192:<orgnr>", and each condition that rule
// needs — Norwegian country, business type, an identity at all — being
// false in turn leaves PeppolID empty instead.
func TestDirectory_BillingProfile_PeppolID_DerivedForNorwegianBusinessIdentity(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	dir := newDirectory(t, h)

	derived := insertCustomer(t, h, "Avledet Peppol AS", "active")
	setCustomerType(t, h, derived, "business")
	setLegalIdentity(t, h, derived, "no", "974760673", "Avledet Peppol AS")

	got, err := dir.BillingProfile(context.Background(), derived, contracts.BillingProfileOptions{})
	if err != nil {
		t.Fatalf("BillingProfile(derived): %v", err)
	}
	if got.PeppolID != "0192:974760673" {
		t.Errorf("PeppolID = %q, want the derived 0192:974760673", got.PeppolID)
	}

	notNorwegian := insertCustomer(t, h, "Utenlandsk AS", "active")
	setCustomerType(t, h, notNorwegian, "business")
	setLegalIdentity(t, h, notNorwegian, "se", "5560360793", "Utenlandsk AS")
	got, err = dir.BillingProfile(context.Background(), notNorwegian, contracts.BillingProfileOptions{})
	if err != nil {
		t.Fatalf("BillingProfile(notNorwegian): %v", err)
	}
	if got.PeppolID != "" {
		t.Errorf("PeppolID = %q, want empty for a non-Norwegian identity", got.PeppolID)
	}

	person := insertCustomer(t, h, "Ola Privatperson", "active")
	setCustomerType(t, h, person, "person")
	setLegalIdentity(t, h, person, "no", "01019012345", "Ola Privatperson")
	got, err = dir.BillingProfile(context.Background(), person, contracts.BillingProfileOptions{})
	if err != nil {
		t.Fatalf("BillingProfile(person): %v", err)
	}
	if got.PeppolID != "" {
		t.Errorf("PeppolID = %q, want empty for a person, business type only", got.PeppolID)
	}

	noIdentity := insertCustomer(t, h, "Uten Identitet AS", "active")
	setCustomerType(t, h, noIdentity, "business")
	got, err = dir.BillingProfile(context.Background(), noIdentity, contracts.BillingProfileOptions{})
	if err != nil {
		t.Fatalf("BillingProfile(noIdentity): %v", err)
	}
	if got.PeppolID != "" {
		t.Errorf("PeppolID = %q, want empty with no legal identity to derive from", got.PeppolID)
	}
}

// TestDirectory_BillingProfile_InvoiceAddress_PrefersPrimaryInvoiceOverPostal
// proves D3's resolution order both ways: a primary invoice address wins
// over a primary postal one when both exist, and the postal one is used
// when there is no invoice address at all.
func TestDirectory_BillingProfile_InvoiceAddress_PrefersPrimaryInvoiceOverPostal(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	dir := newDirectory(t, h)

	both := insertCustomer(t, h, "Begge Adresser AS", "active")
	insertAddress(t, h, both, "postal", true)
	insertFullAddress(t, h, both, "invoice", true)

	got, err := dir.BillingProfile(context.Background(), both, contracts.BillingProfileOptions{})
	if err != nil {
		t.Fatalf("BillingProfile(both): %v", err)
	}
	if got.InvoiceAddress == nil || got.InvoiceAddress.Line1 != "Storgata 1" || got.InvoiceAddress.City != "Oslo" {
		t.Errorf("InvoiceAddress = %+v, want the primary invoice address, not the postal one", got.InvoiceAddress)
	}

	postalOnly := insertCustomer(t, h, "Kun Postadresse AS", "active")
	insertFullAddress(t, h, postalOnly, "postal", true)
	got, err = dir.BillingProfile(context.Background(), postalOnly, contracts.BillingProfileOptions{})
	if err != nil {
		t.Fatalf("BillingProfile(postalOnly): %v", err)
	}
	if got.InvoiceAddress == nil || got.InvoiceAddress.Line1 != "Storgata 1" {
		t.Errorf("InvoiceAddress = %+v, want the primary postal address as fallback", got.InvoiceAddress)
	}

	neither := insertCustomer(t, h, "Ingen Adresse AS", "active")
	insertAddress(t, h, neither, "delivery", true)
	got, err = dir.BillingProfile(context.Background(), neither, contracts.BillingProfileOptions{})
	if err != nil {
		t.Fatalf("BillingProfile(neither): %v", err)
	}
	if got.InvoiceAddress != nil {
		t.Errorf("InvoiceAddress = %+v, want nil with no invoice or postal address", got.InvoiceAddress)
	}
}

// TestDirectory_BillingProfile_MalformedLegacyLegalId_DerivesNothing_AndEHFWarningFires
// pins final review fix I1: a row seeded before this module's own legal-id
// validation existed can hold a legal_id that is not a valid Norwegian
// organisation number (e.g. "NO 923 609 016 MVA", spaced and lettered rather
// than the nine bare digits validateLegalIdentity would store today).
// derivedPeppolID (billing_values.go), the one predicate both the directory
// and billingWarnings now share, must refuse to derive a Peppol recipient
// from it, and PUT .../billing-profile's own ehf_without_recipient warning
// must still fire — the two must never disagree about whether a recipient
// exists.
func TestDirectory_BillingProfile_MalformedLegacyLegalId_DerivesNothing_AndEHFWarningFires(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	c := authenticatedClient(t, h)
	created := createCustomer(t, c, "Legacy Malformed Id AS")
	setCustomerType(t, h, created.Id, "business")
	setLegalIdentity(t, h, created.Id, "no", "NO 923 609 016 MVA", "Legacy Malformed Id AS")

	got, err := newDirectory(t, h).BillingProfile(context.Background(), created.Id, contracts.BillingProfileOptions{})
	if err != nil {
		t.Fatalf("BillingProfile: %v", err)
	}
	if got.PeppolID != "" {
		t.Errorf("PeppolID = %q, want empty: a malformed legacy legal id derives nothing", got.PeppolID)
	}

	r := putBillingProfile(t, c, created.Id, map[string]any{"invoiceDelivery": "ehf"})
	if r.Status != http.StatusOK {
		t.Fatalf("status %d body %s, want 200", r.Status, r.Body)
	}
	var profile billingProfileJSON
	r.JSON(&profile)
	if !hasWarning(profile.Warnings, "ehf_without_recipient") {
		t.Errorf("warnings = %v, want ehf_without_recipient (the malformed legacy id gives no recipient either)", profile.Warnings)
	}
}

// TestDirectory_BillingProfile_NullLegalTypeLegacyRow_BothFunctionsAgree pins
// I1's other legacy shape: legal_country/legal_id set but legal_type left
// NULL (a row from before legal_type was populated consistently — identity.Type
// decodes as "" for it, identityFromRow, customers.go). derivedPeppolID reads
// the customer's own type, never identity.Type, so both the directory's
// derived PeppolID and PUT .../billing-profile's own ehf_without_recipient
// warning agree: before this fix, resolveBillingProfile already ignored
// identity.Type here but billingWarnings required it, so this exact row made
// the two disagree.
func TestDirectory_BillingProfile_NullLegalTypeLegacyRow_BothFunctionsAgree(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	c := authenticatedClient(t, h)
	created := createCustomer(t, c, "Legacy Null Type AS")
	setCustomerType(t, h, created.Id, "business")
	h.Exec(t, `UPDATE customers.customers SET legal_country = $2, legal_id = $3, legal_name = $4, legal_source = 'manual', legal_type = NULL WHERE id = $1`,
		created.Id, "no", "974760673", "Legacy Null Type AS")

	got, err := newDirectory(t, h).BillingProfile(context.Background(), created.Id, contracts.BillingProfileOptions{})
	if err != nil {
		t.Fatalf("BillingProfile: %v", err)
	}
	if got.PeppolID != "0192:974760673" {
		t.Errorf("PeppolID = %q, want the derived 0192:974760673 (legal_type NULL must not block derivation)", got.PeppolID)
	}

	r := putBillingProfile(t, c, created.Id, map[string]any{"invoiceDelivery": "ehf"})
	if r.Status != http.StatusOK {
		t.Fatalf("status %d body %s, want 200", r.Status, r.Body)
	}
	var profile billingProfileJSON
	r.JSON(&profile)
	if hasWarning(profile.Warnings, "ehf_without_recipient") {
		t.Errorf("warnings = %v, want no ehf_without_recipient (the directory can derive a recipient for this same row)", profile.Warnings)
	}
}

// TestDirectory_BillingProfileAndCustomersSeeTheGroup is design D4 through the
// real queries: the directory resolves an unset payment term from the group's
// default, and CustomerEntry names the group so Products phase 4 can resolve a
// group price without reading a billing profile for it.
func TestDirectory_BillingProfileAndCustomersSeeTheGroup(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	c := authenticatedClient(t, h)
	retail := createGroup(t, c, map[string]any{"name": "Retail", "defaultPaymentTermsDays": 30})
	inherits := createCustomer(t, c, "Inherits AS")
	decides := createCustomer(t, c, "Decides AS")
	for _, id := range []int32{inherits.Id, decides.Id} {
		if r := putCustomerGroup(t, c, id, map[string]any{"groupId": retail.Id}); r.Status != http.StatusOK {
			t.Fatalf("group customer %d: status %d body %s", id, r.Status, r.Body)
		}
	}
	if r := c.Do(http.MethodPut, fmt.Sprintf("/api/v1/customers/%d/billing-profile", decides.Id),
		map[string]any{"paymentTermsDays": 14}); r.Status != http.StatusOK {
		t.Fatalf("set own terms: status %d body %s", r.Status, r.Body)
	}

	dir := newDirectory(t, h)
	profile, err := dir.BillingProfile(context.Background(), inherits.Id, contracts.BillingProfileOptions{})
	if err != nil || profile == nil {
		t.Fatalf("BillingProfile(%d) = %v, %v", inherits.Id, profile, err)
	}
	if profile.PaymentTermsDays == nil || *profile.PaymentTermsDays != 30 {
		t.Errorf("PaymentTermsDays = %v, want 30 from the group", profile.PaymentTermsDays)
	}
	own, err := dir.BillingProfile(context.Background(), decides.Id, contracts.BillingProfileOptions{})
	if err != nil || own == nil {
		t.Fatalf("BillingProfile(%d) = %v, %v", decides.Id, own, err)
	}
	if own.PaymentTermsDays == nil || *own.PaymentTermsDays != 14 {
		t.Errorf("PaymentTermsDays = %v, want 14: the customer's own value wins", own.PaymentTermsDays)
	}

	entry, err := dir.Customer(context.Background(), inherits.Id)
	if err != nil || entry == nil {
		t.Fatalf("Customer(%d) = %v, %v", inherits.Id, entry, err)
	}
	if entry.Group == nil || entry.Group.Name != "Retail" || entry.Group.ID.String() != retail.Id {
		t.Fatalf("Customer(…).Group = %+v, want Retail (%s)", entry.Group, retail.Id)
	}
	entries, err := dir.Customers(context.Background(), []int32{inherits.Id, decides.Id})
	if err != nil || len(entries) != 2 {
		t.Fatalf("Customers(…) = %v, %v", entries, err)
	}
	for _, e := range entries {
		if e.Group == nil || e.Group.ID != entry.Group.ID || e.Group.Name != "Retail" {
			t.Errorf("Customers(…) entry %d group = %+v, want the same group the single lookup answered", e.ID, e.Group)
		}
	}
}
