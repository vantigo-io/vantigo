package products_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/vantigo-io/vantigo/server/internal/contracts"
	"github.com/vantigo-io/vantigo/server/internal/modtest"
	"github.com/vantigo-io/vantigo/server/internal/products"
)

// This file is the price lists' part of a customer merge and of a person's
// export and anonymisation (pricing and units design PU34), each run inside a
// transaction the test owns, as the customers module does.

func inCallersTx(t *testing.T, h *modtest.Harness, commit bool, fn func(tx pgx.Tx)) {
	t.Helper()
	ctx := context.Background()
	tx, err := h.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	fn(tx)
	if commit {
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
	}
}

func repoint(t *testing.T, h *modtest.Harness, from, into int32, commit bool) []contracts.RepointedReferences {
	t.Helper()
	var moved []contracts.RepointedReferences
	inCallersTx(t, h, commit, func(tx pgx.Tx) {
		var err error
		if moved, err = products.Module().CustomerReferences(h.Deps()).RepointCustomer(context.Background(), tx, from, into); err != nil {
			t.Fatalf("RepointCustomer: %v", err)
		}
	})
	return moved
}

func customersOf(t *testing.T, h *modtest.Harness, listID int32) []int32 {
	t.Helper()
	return modtest.One[[]int32](t, h, `SELECT COALESCE(array_agg(customer_id ORDER BY customer_id), '{}') FROM products.price_list_customers WHERE price_list_id = $1`, listID)
}

// TestCustomerReferences_MovesPriceLists is a merge: the survivor is on every
// list the absorbed customer was on, once on the list both were on, and a page
// opened before it is stale.
func TestCustomerReferences_MovesPriceLists(t *testing.T) {
	t.Parallel()
	h, c := priceListHarness(t)
	absorbed, survivor, other := customerBakeri, customerNordlys, customerPlain
	onlyAbsorbed := setCustomers(t, c, createList(t, c, "Bakeriet", "NOK", "selected", false), absorbed)
	both := setCustomers(t, c, createList(t, c, "Begge", "NOK", "selected", false), absorbed, survivor, other)
	onlySurvivor := setCustomers(t, c, createList(t, c, "Nordlys", "NOK", "selected", false), survivor)

	want := []contracts.RepointedReferences{{Kind: "products.priceLists", Count: 2}}
	if moved := repoint(t, h, absorbed, survivor, false); !slices.Equal(moved, want) {
		t.Errorf("moved %+v, want %+v", moved, want)
	}
	if got := customersOf(t, h, both.Id); !slices.Equal(got, []int32{survivor, absorbed, other}) {
		t.Errorf("after a rollback the list is for %v, want all three still", got)
	}

	if moved := repoint(t, h, absorbed, survivor, true); !slices.Equal(moved, want) {
		t.Errorf("moved %+v, want %+v", moved, want)
	}
	for list, customers := range map[int32][]int32{onlyAbsorbed.Id: {survivor}, both.Id: {survivor, other}, onlySurvivor.Id: {survivor}} {
		if got := customersOf(t, h, list); !slices.Equal(got, customers) {
			t.Errorf("list %d is for %v, want %v", list, got, customers)
		}
	}
	refuse(t, c, http.MethodPut, listPath(both.Id, "customers"), map[string]any{"customerIds": []int32{absorbed, survivor}, "expectedRevision": both.Revision}, http.StatusConflict, "revision_conflict")
	if got := modtest.One[int32](t, h, `SELECT revision FROM products.price_lists WHERE id = $1`, onlySurvivor.Id); got != onlySurvivor.Revision {
		t.Errorf("the survivor's own list was written: revision %d, was %d", got, onlySurvivor.Revision)
	}

	// Run again there is nothing left, and a customer merged into itself keeps
	// its lists.
	none := []contracts.RepointedReferences{{Kind: "products.priceLists"}}
	if moved := repoint(t, h, absorbed, survivor, true); !slices.Equal(moved, none) {
		t.Errorf("a second merge moved %+v", moved)
	}
	if moved := repoint(t, h, survivor, survivor, true); !slices.Equal(moved, none) {
		t.Errorf("a merge into itself moved %+v", moved)
	}
	if got := customersOf(t, h, onlySurvivor.Id); !slices.Equal(got, []int32{survivor}) {
		t.Errorf("after a merge into itself the list is for %v", got)
	}
}

// Two customers with an agreement each: after the merge the survivor has both
// and pays the lower (PU34).
func TestCustomerReferences_TheSurvivorPaysTheLowerAgreement(t *testing.T) {
	t.Parallel()
	h, c := priceListHarness(t)
	v := insertVariant(t, h, "Kaffe", nil, map[string]string{"NOK": "100"})
	for customer, amount := range map[int32]int{customerNordlys: 88, customerBakeri: 84} {
		l := setCustomers(t, c, createList(t, c, map[int32]string{customerNordlys: "Nordlys", customerBakeri: "Bakeriet"}[customer], "NOK", "selected", false), customer)
		addRow(t, c, l.Id, map[string]any{"target": "variant", "variantId": v.variantID, "amount": amount})
	}
	price := func() string {
		t.Helper()
		id := customerNordlys
		got, err := products.Module().Products(h.Deps()).ResolvePrices(context.Background(), contracts.PriceRequest{
			CustomerID: &id, Currency: "NOK", At: h.Now(), Lines: []contracts.PriceLine{{VariantID: v.variantID, Quantity: "1"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return *got[0].Net + " " + got[0].ListName
	}
	if got := price(); got != "88.00 Nordlys" {
		t.Errorf("before the merge %s", got)
	}
	repoint(t, h, customerBakeri, customerNordlys, true)
	if got := price(); got != "84.00 Bakeriet" {
		t.Errorf("after the merge %s, want 84.00 Bakeriet", got)
	}
}

// setCustomersAsync replaces a list's customers in the background.
func setCustomersAsync(c *modtest.Client, l priceListJSON, ids ...int32) (<-chan *modtest.Response, <-chan struct{}) {
	out, finished := make(chan *modtest.Response, 1), make(chan struct{})
	go func() {
		defer close(finished)
		out <- c.Do(http.MethodPut, listPath(l.Id, "customers"), map[string]any{"customerIds": ids, "expectedRevision": l.Revision})
	}()
	return out, finished
}

// TestPriceListCustomers_AddedWhileMerged_MergeFirst is a customer put on a
// list while its merge is under way: the directory still says it exists, the
// write waits for the merge, and then refuses the customer — or, the merge
// rolled back, takes it.
func TestPriceListCustomers_AddedWhileMerged_MergeFirst(t *testing.T) {
	t.Parallel()
	for name, commits := range map[string]bool{"committed": true, "rolled back": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h, c := priceListHarness(t)
			l := createList(t, c, "Avtale", "NOK", "selected", false)
			var answer <-chan *modtest.Response
			inCallersTx(t, h, commits, func(tx pgx.Tx) {
				if _, err := products.Module().CustomerReferences(h.Deps()).RepointCustomer(context.Background(), tx, customerBakeri, customerNordlys); err != nil {
					t.Fatal(err)
				}
				var finished <-chan struct{}
				answer, finished = setCustomersAsync(c, l, customerPlain, customerBakeri)
				awaitLockWaiters(t, h, 1, finished)
			})
			r := <-answer
			if !commits {
				if r.Status != http.StatusOK {
					t.Errorf("after a merge rolled back: status %d body %s, want 200", r.Status, r.Body)
				}
				return
			}
			var problem struct {
				Errors map[string][]string `json:"errors"`
			}
			r.JSON(&problem)
			if r.Status != http.StatusBadRequest || len(problem.Errors["customerIds"]) != 1 {
				t.Errorf("status %d body %s, want a 400 on customerIds", r.Status, r.Body)
			}
			if got := customersOf(t, h, l.Id); len(got) != 0 {
				t.Errorf("the list is for %v after the refusal, want nobody", got)
			}
		})
	}
}

// TestPriceListCustomers_AddedWhileMerged_WriteFirst is the other order: the
// write has begun when the merge comes, so the merge waits for it and then
// moves the customer it added.
func TestPriceListCustomers_AddedWhileMerged_WriteFirst(t *testing.T) {
	t.Parallel()
	h, c := priceListHarness(t)
	l := createList(t, c, "Avtale", "NOK", "selected", false)
	ctx := context.Background()
	gate, err := h.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = gate.Rollback(ctx) }()
	if _, err := gate.Exec(ctx, `SELECT id FROM products.price_lists WHERE id = $1 FOR UPDATE`, l.Id); err != nil {
		t.Fatal(err)
	}
	answer, finished := setCustomersAsync(c, l, customerBakeri)
	awaitLockWaiters(t, h, 1, finished) // the write waits for the list

	type merge struct {
		moved []contracts.RepointedReferences
		err   error
	}
	merged, mergeDone := make(chan merge, 1), make(chan struct{})
	go func() {
		defer close(mergeDone)
		var m merge
		m.err = pgx.BeginFunc(ctx, h.Pool(), func(tx pgx.Tx) error {
			var err error
			m.moved, err = products.Module().CustomerReferences(h.Deps()).RepointCustomer(ctx, tx, customerBakeri, customerNordlys)
			return err
		})
		merged <- m
	}()
	awaitLockWaiters(t, h, 2, mergeDone) // and the merge for the write
	if err := gate.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if r := <-answer; r.Status != http.StatusOK {
		t.Errorf("the write: status %d body %s, want 200", r.Status, r.Body)
	}
	m := <-merged
	if m.err != nil || !slices.Equal(m.moved, []contracts.RepointedReferences{{Kind: "products.priceLists", Count: 1}}) {
		t.Errorf("the merge moved %+v, %v; want the list just written", m.moved, m.err)
	}
	if got := customersOf(t, h, l.Id); !slices.Equal(got, []int32{customerNordlys}) {
		t.Errorf("the list is for %v, want the survivor", got)
	}
}

func TestCustomerPersonalData_PriceLists(t *testing.T) {
	t.Parallel()
	h, c := priceListHarness(t)
	person, other := customerPlain, customerNordlys
	mine := setCustomers(t, c, createList(t, c, "Avtale", "NOK", "selected", true), person, other)
	old := setCustomers(t, c, createList(t, c, "Gammel", "EUR", "selected", false), person)
	call(t, c, http.MethodPost, listPath(old.Id, "archive"), map[string]any{"expectedRevision": old.Revision}, http.StatusOK, nil)
	createList(t, c, "Alle", "NOK", "everyone", false)
	data := products.Module().CustomerPersonalData(h.Deps())

	section, err := data.ExportCustomerData(context.Background(), person)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(section)
	if want := `{"priceLists":[{"name":"Avtale","currency":"NOK","pricesIncludeVat":true,"archived":false},{"name":"Gammel","currency":"EUR","pricesIncludeVat":false,"archived":true}]}`; string(body) != want {
		t.Errorf("section %s, want %s", body, want)
	}
	if none, err := data.ExportCustomerData(context.Background(), customerBakeri); err != nil || none != nil {
		t.Errorf("a customer on no list = %v, %v; want nil, nil", none, err)
	}

	erase := func(want int64) {
		t.Helper()
		inCallersTx(t, h, true, func(tx pgx.Tx) {
			erased, err := data.EraseCustomerData(context.Background(), tx, person)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(erased, []contracts.ErasedData{{Kind: "products.priceLists", Count: want}}) {
				t.Errorf("erased %+v, want products.priceLists %d", erased, want)
			}
		})
	}
	erase(2)
	if got := customersOf(t, h, mine.Id); !slices.Equal(got, []int32{other}) {
		t.Errorf("the list is for %v, want the other customer only", got)
	}
	if got := modtest.One[int32](t, h, `SELECT revision FROM products.price_lists WHERE id = $1`, mine.Id); got != mine.Revision+1 {
		t.Errorf("revision %d, want one on from %d", got, mine.Revision)
	}
	erase(0)
}
