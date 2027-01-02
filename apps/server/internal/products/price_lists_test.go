package products_test

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/vantigo-io/vantigo/server/internal/contracts"
	"github.com/vantigo-io/vantigo/server/internal/modtest"
)

// This file is the price lists over HTTP (pricing and units design PU2-PU7,
// PU32, PU35): their lifecycle and refusals, whom they are for, their rows, and
// who may read and write them.

const priceListsPath = "/api/v1/products/price-lists"

// The customers and groups of fakeCustomers.
var (
	resellers = uuid.MustParse("018f0000-0000-7000-8000-000000000001")
	schools   = uuid.MustParse("018f0000-0000-7000-8000-000000000002")
)

const (
	customerNordlys  = int32(7001) // a reseller
	customerBakeri   = int32(7002) // a reseller
	customerPlain    = int32(7003) // in no group
	customerArchived = int32(7004)
	customerMerged   = int32(7005) // merged into Nordlys
)

// fakeCustomers is the customer directory as Products reads it: the embedded
// interface is nil, so a call to any other method panics the test.
type fakeCustomers struct{ contracts.CustomerDirectory }

func (fakeCustomers) entries() map[int32]contracts.CustomerEntry {
	reseller := &contracts.CustomerGroupEntry{ID: resellers, Name: "Resellers"}
	nordlys := customerNordlys
	return map[int32]contracts.CustomerEntry{
		customerNordlys:  {ID: customerNordlys, Name: "Nordlys AS", Group: reseller},
		customerBakeri:   {ID: customerBakeri, Name: "Bakeriet AS", Group: reseller},
		customerPlain:    {ID: customerPlain, Name: "Plain AS"},
		customerArchived: {ID: customerArchived, Name: "Archived AS", Archived: true},
		customerMerged:   {ID: customerMerged, Name: "Nordlys Norge", Archived: true, MergedInto: &nordlys},
	}
}

func (f fakeCustomers) Customer(_ context.Context, id int32) (*contracts.CustomerEntry, error) {
	if e, ok := f.entries()[id]; ok {
		return &e, nil
	}
	return nil, nil
}

func (f fakeCustomers) Customers(_ context.Context, ids []int32) ([]contracts.CustomerEntry, error) {
	out := []contracts.CustomerEntry{}
	for _, id := range ids {
		if e, ok := f.entries()[id]; ok {
			out = append(out, e)
		}
	}
	return out, nil
}

func (fakeCustomers) Groups(_ context.Context, ids []uuid.UUID) ([]contracts.CustomerGroupEntry, error) {
	out := []contracts.CustomerGroupEntry{}
	for id, name := range map[uuid.UUID]string{resellers: "Resellers", schools: "Schools"} {
		if slices.Contains(ids, id) {
			out = append(out, contracts.CustomerGroupEntry{ID: id, Name: name})
		}
	}
	return out, nil
}

// priceListKeys are what a caller who keeps price lists holds; customersView
// is the customers module's own.
var priceListKeys = []string{"products:price-lists-view", "products:price-lists-manage", "products:pricing-view"}

const customersView = "customers:view"

// priceListHarness is products beside the customer directory above.
func priceListHarness(t *testing.T, opts ...modtest.Option) (*modtest.Harness, *modtest.Client) {
	t.Helper()
	h := newHarness(t, append([]modtest.Option{modtest.WithDirectory(fakeCustomers{})}, opts...)...)
	return h, h.SignIn(t, append([]string{customersView}, priceListKeys...)...)
}

type priceListJSON struct {
	Id               int32  `json:"id"`
	Name             string `json:"name"`
	Currency         string `json:"currency"`
	Audience         string `json:"audience"`
	PricesIncludeVat bool   `json:"pricesIncludeVat"`
	Archived         bool   `json:"archived"`
	Revision         int32  `json:"revision"`
	RowCount         int32  `json:"rowCount"`
	GroupCount       int32  `json:"groupCount"`
	CustomerCount    int32  `json:"customerCount"`
	Groups           *[]struct {
		Id   uuid.UUID `json:"id"`
		Name *string   `json:"name"`
	} `json:"groups"`
	Customers *[]struct {
		Id       int32   `json:"id"`
		Name     *string `json:"name"`
		Archived bool    `json:"archived"`
	} `json:"customers"`
}

type priceRowJSON struct {
	Id           int32    `json:"id"`
	PriceListId  int32    `json:"priceListId"`
	Target       string   `json:"target"`
	VariantId    *int32   `json:"variantId"`
	Sku          *string  `json:"sku"`
	ProductName  *string  `json:"productName"`
	Unit         *string  `json:"unit"`
	CategoryId   *int32   `json:"categoryId"`
	CategoryName *string  `json:"categoryName"`
	MinQuantity  float64  `json:"minQuantity"`
	Amount       *float64 `json:"amount"`
	Percent      *float64 `json:"percent"`
	ValidFrom    *string  `json:"validFrom"`
	ValidTo      *string  `json:"validTo"`
	ListPrice    *float64 `json:"listPrice"`
	Revision     int32    `json:"revision"`
}

// call makes a request, requires the status and decodes the answer into out.
func call(t *testing.T, c *modtest.Client, method, path string, body any, status int, out any) *modtest.Response {
	t.Helper()
	r := c.Do(method, path, body)
	if r.Status != status {
		t.Fatalf("%s %s: status %d body %s, want %d", method, path, r.Status, r.Body, status)
	}
	if out != nil {
		r.JSON(out)
	}
	return r
}

// refuse makes a request and requires the status and the problem's code.
func refuse(t *testing.T, c *modtest.Client, method, path string, body any, status int, code string) {
	t.Helper()
	r := c.Do(method, path, body)
	var problem struct {
		Code string `json:"code"`
	}
	r.JSON(&problem)
	// The access layer's refusals carry their code in an envelope of their own.
	if r.Status != status || (problem.Code != code && r.Code() != code) {
		t.Errorf("%s %s: status %d body %s, want %d %s", method, path, r.Status, r.Body, status, code)
	}
}

// refuseField makes a request and requires a 400 with an error on the field.
func refuseField(t *testing.T, c *modtest.Client, method, path string, body any, field string) {
	t.Helper()
	r := c.Do(method, path, body)
	var problem struct {
		Errors map[string][]string `json:"errors"`
	}
	r.JSON(&problem)
	if r.Status != http.StatusBadRequest || len(problem.Errors[field]) == 0 {
		t.Errorf("%s %s %v: status %d body %s, want a 400 on %s", method, path, body, r.Status, r.Body, field)
	}
}

func createList(t *testing.T, c *modtest.Client, name, currency, audience string, includeVAT bool) priceListJSON {
	t.Helper()
	var out priceListJSON
	call(t, c, http.MethodPost, priceListsPath, map[string]any{"name": name, "currency": currency, "audience": audience, "pricesIncludeVat": includeVAT}, http.StatusCreated, &out)
	return out
}

func listPath(id int32, more ...string) string {
	return strings.Join(append([]string{fmt.Sprintf("%s/%d", priceListsPath, id)}, more...), "/")
}

func setCustomers(t *testing.T, c *modtest.Client, l priceListJSON, ids ...int32) priceListJSON {
	t.Helper()
	var out priceListJSON
	call(t, c, http.MethodPut, listPath(l.Id, "customers"), map[string]any{"customerIds": append([]int32{}, ids...), "expectedRevision": l.Revision}, http.StatusOK, &out)
	return out
}

func setGroups(t *testing.T, c *modtest.Client, l priceListJSON, ids ...uuid.UUID) priceListJSON {
	t.Helper()
	var out priceListJSON
	call(t, c, http.MethodPut, listPath(l.Id, "groups"), map[string]any{"groupIds": append([]uuid.UUID{}, ids...), "expectedRevision": l.Revision}, http.StatusOK, &out)
	return out
}

func addRow(t *testing.T, c *modtest.Client, listID int32, body map[string]any) priceRowJSON {
	t.Helper()
	var out priceRowJSON
	call(t, c, http.MethodPost, listPath(listID, "rows"), body, http.StatusCreated, &out)
	return out
}

// pricedVariant is a product with one variant, in a category when one is given,
// with an undated list price in each currency.
type pricedVariant struct{ productID, variantID int32 }

func insertVariant(t *testing.T, h *modtest.Harness, name string, categoryID *int32, prices map[string]string) pricedVariant {
	t.Helper()
	tax := insertTaxCategory(t, h, "Tax "+sku(t, "tax"), 0.25)
	var v pricedVariant
	v.productID = modtest.One[int32](t, h, `
		INSERT INTO products.products (name, category_id, type, status, tax_category_id, created_at, updated_at)
		VALUES ($1, $2, 'Goods', 'Active', $3, $4, $4) RETURNING id`, name, categoryID, tax, h.Now())
	v.variantID = modtest.One[int32](t, h, `
		INSERT INTO products.product_variants (product_id, sku, unit, option_values, created_at, updated_at)
		VALUES ($1, $2, 'stk', '{}', $3, $3) RETURNING id`, v.productID, sku(t, "variant"), h.Now())
	for currency, amount := range prices {
		h.Exec(t, `INSERT INTO products.product_prices (variant_id, currency, amount) VALUES ($1, $2, $3::text::numeric)`, v.variantID, currency, amount)
	}
	return v
}

func TestPriceLists_Lifecycle(t *testing.T) {
	t.Parallel()
	h, c := priceListHarness(t)

	l := createList(t, c, "  Forhandler ", "nok", "selected", false)
	if l.Name != "Forhandler" || l.Currency != "NOK" || l.Audience != "selected" || l.Revision != 1 || l.Archived || l.PricesIncludeVat {
		t.Errorf("created %+v", l)
	}
	refuse(t, c, http.MethodPost, priceListsPath, map[string]any{"name": "FORHANDLER", "currency": "EUR", "audience": "everyone"}, http.StatusConflict, "price_list_name_taken")

	var updated priceListJSON
	call(t, c, http.MethodPut, listPath(l.Id), map[string]any{"name": "Forhandlere", "currency": "EUR", "pricesIncludeVat": true, "expectedRevision": 1}, http.StatusOK, &updated)
	if updated.Name != "Forhandlere" || updated.Currency != "EUR" || !updated.PricesIncludeVat || updated.Revision != 2 {
		t.Errorf("updated %+v", updated)
	}
	refuse(t, c, http.MethodPut, listPath(l.Id), map[string]any{"name": "X", "currency": "EUR", "pricesIncludeVat": true, "expectedRevision": 1}, http.StatusConflict, "revision_conflict")

	// The currency and the VAT mode are fixed once there is a row; the name is not.
	row := addRow(t, c, l.Id, map[string]any{"target": "all", "percent": 10})
	refuse(t, c, http.MethodPut, listPath(l.Id), map[string]any{"name": "Forhandlere", "currency": "NOK", "pricesIncludeVat": true, "expectedRevision": 2}, http.StatusConflict, "price_list_has_rows")
	refuse(t, c, http.MethodPut, listPath(l.Id), map[string]any{"name": "Forhandlere", "currency": "EUR", "pricesIncludeVat": false, "expectedRevision": 2}, http.StatusConflict, "price_list_has_rows")
	refuse(t, c, http.MethodDelete, listPath(l.Id), nil, http.StatusConflict, "price_list_has_rows")
	call(t, c, http.MethodPut, listPath(l.Id), map[string]any{"name": "Grossist", "currency": "EUR", "pricesIncludeVat": true, "expectedRevision": 2}, http.StatusOK, &updated)

	// Archived, its name is free; restored while another has it, it is refused.
	refuse(t, c, http.MethodPost, listPath(l.Id, "archive"), map[string]any{"expectedRevision": 2}, http.StatusConflict, "revision_conflict")
	call(t, c, http.MethodPost, listPath(l.Id, "archive"), map[string]any{"expectedRevision": 3}, http.StatusOK, &updated)
	if !updated.Archived || updated.Revision != 4 || updated.RowCount != 1 {
		t.Errorf("archived %+v", updated)
	}
	call(t, c, http.MethodPost, listPath(l.Id, "archive"), map[string]any{"expectedRevision": 4}, http.StatusOK, &updated)
	if updated.Revision != 4 {
		t.Errorf("archiving an archived list wrote it: %+v", updated)
	}
	other := createList(t, c, "grossist", "NOK", "everyone", false)
	refuse(t, c, http.MethodPost, listPath(l.Id, "restore"), map[string]any{"expectedRevision": 4}, http.StatusConflict, "price_list_name_taken")
	call(t, c, http.MethodDelete, listPath(other.Id), nil, http.StatusNoContent, nil)
	call(t, c, http.MethodPost, listPath(l.Id, "restore"), map[string]any{"expectedRevision": 4}, http.StatusOK, &updated)
	if updated.Archived || updated.Revision != 5 {
		t.Errorf("restored %+v", updated)
	}

	// Empty, it can be deleted, its groups and customers with it.
	setCustomers(t, c, updated, customerNordlys)
	call(t, c, http.MethodDelete, listPath(l.Id, "rows", fmt.Sprint(row.Id)), nil, http.StatusNoContent, nil)
	call(t, c, http.MethodDelete, listPath(l.Id), nil, http.StatusNoContent, nil)
	call(t, c, http.MethodGet, listPath(l.Id), nil, http.StatusNotFound, nil)
	if n := h.Count(t, `SELECT count(*) FROM products.price_list_customers`); n != 0 {
		t.Errorf("%d customers left of a deleted list", n)
	}
}

func TestPriceLists_Validation(t *testing.T) {
	t.Parallel()
	_, c := priceListHarness(t)
	valid := func(change map[string]any) map[string]any {
		body := map[string]any{"name": "Liste", "currency": "NOK", "audience": "everyone"}
		for k, v := range change {
			body[k] = v
		}
		return body
	}
	refuseField(t, c, http.MethodPost, priceListsPath, valid(map[string]any{"name": "  "}), "name")
	refuseField(t, c, http.MethodPost, priceListsPath, valid(map[string]any{"name": strings.Repeat("å", 101)}), "name")
	refuseField(t, c, http.MethodPost, priceListsPath, valid(map[string]any{"currency": "KRONER"}), "currency")
	createList(t, c, strings.Repeat("å", 100), "NOK", "everyone", false)
	refuseField(t, c, http.MethodGet, priceListsPath+"?page=0", nil, "page")
	refuseField(t, c, http.MethodGet, priceListsPath+"?pageSize=101", nil, "pageSize")
	call(t, c, http.MethodGet, listPath(999), nil, http.StatusNotFound, nil)
	call(t, c, http.MethodGet, listPath(999, "rows"), nil, http.StatusNotFound, nil)
	call(t, c, http.MethodDelete, listPath(999), nil, http.StatusNotFound, nil)
	call(t, c, http.MethodPost, listPath(999, "archive"), map[string]any{"expectedRevision": 1}, http.StatusNotFound, nil)
	call(t, c, http.MethodPost, listPath(999, "restore"), map[string]any{"expectedRevision": 1}, http.StatusNotFound, nil)
	call(t, c, http.MethodPut, listPath(999, "groups"), map[string]any{"groupIds": []string{}, "expectedRevision": 1}, http.StatusNotFound, nil)
	call(t, c, http.MethodPut, listPath(999, "customers"), map[string]any{"customerIds": []int32{}, "expectedRevision": 1}, http.StatusNotFound, nil)
	call(t, c, http.MethodPost, listPath(999, "rows"), map[string]any{"target": "all", "percent": 1}, http.StatusNotFound, nil)
}

func TestPriceLists_ListFiltersAndPages(t *testing.T) {
	t.Parallel()
	_, c := priceListHarness(t)
	a := createList(t, c, "Alfa", "NOK", "everyone", false)
	createList(t, c, "beta 100%", "EUR", "selected", false)
	gamma := createList(t, c, "Gamma", "NOK", "selected", false)
	call(t, c, http.MethodPost, listPath(gamma.Id, "archive"), map[string]any{"expectedRevision": 1}, http.StatusOK, nil)
	addRow(t, c, a.Id, map[string]any{"target": "all", "percent": 5})

	for query, want := range map[string][]string{
		"":                                   {"Alfa", "beta 100%"},
		"?status=all":                        {"Alfa", "beta 100%", "Gamma"},
		"?status=archived":                   {"Gamma"},
		"?currency=nok&status=all":           {"Alfa", "Gamma"},
		"?audience=selected":                 {"beta 100%"},
		"?search=0%25":                       {"beta 100%"},
		"?search=%25%25":                     {},
		"?status=all&page=2&pageSize=2":      {"Gamma"},
		"?status=all&page=2147483647":        {},
		"?status=active&audience=everyone":   {"Alfa"},
		"?status=all&search=AM&currency=NOK": {"Gamma"},
	} {
		var page struct {
			Data []priceListJSON `json:"data"`
		}
		call(t, c, http.MethodGet, priceListsPath+query, nil, http.StatusOK, &page)
		got := []string{}
		for _, l := range page.Data {
			got = append(got, l.Name)
			if l.Customers != nil || l.Groups != nil {
				t.Errorf("%s: %s carries its audience in the list", query, l.Name)
			}
			if l.Name == "Alfa" && l.RowCount != 1 {
				t.Errorf("%s: rowCount %d, want 1", query, l.RowCount)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%q answers %v, want %v", query, got, want)
		}
	}
}

// There can be at most 500 lists, archived ones included.
func TestPriceLists_AtMostFiveHundred(t *testing.T) {
	t.Parallel()
	h, c := priceListHarness(t)
	h.Exec(t, `INSERT INTO products.price_lists (name, currency, audience, archived_at, created_at, created_by, updated_at, updated_by)
		SELECT 'Liste ' || n, 'NOK', 'everyone', CASE WHEN n > 250 THEN now() END, now(), $1, now(), $1 FROM generate_series(1, 499) n`, uuid.New())
	last := createList(t, c, "Den siste", "NOK", "everyone", false)
	refuse(t, c, http.MethodPost, priceListsPath, map[string]any{"name": "En til", "currency": "NOK", "audience": "everyone"}, http.StatusConflict, "too_many_price_lists")
	h.Exec(t, `INSERT INTO products.price_list_rows (price_list_id, target, min_quantity, percent, updated_at, updated_by)
		SELECT $1, 'all', n, 1, now(), $2 FROM generate_series(1, 20000) n`, last.Id, uuid.New())
	refuse(t, c, http.MethodPost, listPath(last.Id, "rows"), map[string]any{"target": "all", "percent": 1}, http.StatusConflict, "too_many_price_list_rows")
}

func TestPriceLists_Audience(t *testing.T) {
	t.Parallel()
	h, c := priceListHarness(t)
	l := createList(t, c, "Avtale", "NOK", "selected", false)
	l = setCustomers(t, c, l, customerPlain, customerNordlys, customerPlain)
	l = setGroups(t, c, l, schools, resellers)
	if l.Revision != 3 || l.CustomerCount != 2 || l.GroupCount != 2 {
		t.Errorf("list %+v, want revision 3, two customers and two groups", l)
	}
	var names []string
	for _, x := range *l.Customers {
		names = append(names, *x.Name)
	}
	for _, x := range *l.Groups {
		names = append(names, *x.Name)
	}
	if want := []string{"Nordlys AS", "Plain AS", "Resellers", "Schools"}; !slices.Equal(names, want) {
		t.Errorf("names %v, want %v by name", names, want)
	}

	// Each id added must be someone a list can be for.
	for _, id := range []int32{999, customerArchived, customerMerged} {
		refuseField(t, c, http.MethodPut, listPath(l.Id, "customers"), map[string]any{"customerIds": []int32{customerNordlys, id}, "expectedRevision": 3}, "customerIds")
	}
	refuseField(t, c, http.MethodPut, listPath(l.Id, "groups"), map[string]any{"groupIds": []uuid.UUID{uuid.New()}, "expectedRevision": 3}, "groupIds")
	refuse(t, c, http.MethodPut, listPath(l.Id, "customers"), map[string]any{"customerIds": []int32{}, "expectedRevision": 2}, http.StatusConflict, "revision_conflict")
	refuse(t, c, http.MethodPut, listPath(l.Id, "groups"), map[string]any{"groupIds": []uuid.UUID{}, "expectedRevision": 2}, http.StatusConflict, "revision_conflict")

	// A set left out is not an empty one.
	refuseField(t, c, http.MethodPut, listPath(l.Id, "customers"), map[string]any{"expectedRevision": 3}, "customerIds")
	refuseField(t, c, http.MethodPut, listPath(l.Id, "groups"), map[string]any{"expectedRevision": 3}, "groupIds")

	// A list names at most 1,000 customers, a repeated one counted once.
	many := make([]int32, 1001)
	for i := range many {
		many[i] = int32(i + 1)
	}
	refuseField(t, c, http.MethodPut, listPath(l.Id, "customers"), map[string]any{"customerIds": many, "expectedRevision": 3}, "customerIds")
	h.Exec(t, `INSERT INTO products.price_list_customers (price_list_id, customer_id) SELECT $1, n FROM generate_series(1, 999) n`, l.Id)
	full := append(slices.Clone(many[:999]), customerNordlys)
	l = setCustomers(t, c, l, full...)
	if l.CustomerCount != 1000 {
		t.Errorf("%d customers, want 1000 accepted", l.CustomerCount)
	}
	l = setCustomers(t, c, l, customerNordlys)

	// What the list already has may stay though it was archived or deleted since
	// (PU35), and can be taken off.
	gone := uuid.New()
	h.Exec(t, `INSERT INTO products.price_list_groups (price_list_id, group_id) VALUES ($1, $2)`, l.Id, gone)
	h.Exec(t, `INSERT INTO products.price_list_customers (price_list_id, customer_id) VALUES ($1, $2)`, l.Id, customerArchived)
	l = setGroups(t, c, l, resellers, gone)
	if last := (*l.Groups)[1]; last.Id != gone || last.Name != nil {
		t.Errorf("the deleted group answers %+v, want its id, no name, last", last)
	}
	l = setCustomers(t, c, l, customerArchived)
	if x := (*l.Customers)[0]; x.Id != customerArchived || !x.Archived {
		t.Errorf("customers %+v, want the archived one, marked", *l.Customers)
	}
	l = setGroups(t, c, l)
	l = setCustomers(t, c, l)
	if l.GroupCount != 0 || l.CustomerCount != 0 || l.Groups == nil || l.Customers == nil {
		t.Errorf("emptied list %+v, want two empty sets", l)
	}

	// A list for everyone has no sets.
	all := createList(t, c, "Alle", "NOK", "everyone", false)
	refuse(t, c, http.MethodPut, listPath(all.Id, "customers"), map[string]any{"customerIds": []int32{customerNordlys}, "expectedRevision": 1}, http.StatusConflict, "price_list_for_everyone")
	refuse(t, c, http.MethodPut, listPath(all.Id, "groups"), map[string]any{"groupIds": []uuid.UUID{resellers}, "expectedRevision": 1}, http.StatusConflict, "price_list_for_everyone")
}

// TestPriceLists_Permissions is who may read and write price lists (PU32):
// pricing-view does not open them, and which customers one is for takes
// customers:view too.
func TestPriceLists_Permissions(t *testing.T) {
	t.Parallel()
	h, c := priceListHarness(t)
	v := insertVariant(t, h, "Kaffe", nil, map[string]string{"NOK": "100"})
	l := setGroups(t, c, setCustomers(t, c, createList(t, c, "Avtale", "NOK", "selected", false), customerNordlys), resellers)
	row := addRow(t, c, l.Id, map[string]any{"target": "variant", "variantId": v.variantID, "amount": 88})

	check := fmt.Sprintf("/api/v1/products/price-check?variantId=%d&currency=NOK", v.variantID)
	checkCustomer := check + fmt.Sprintf("&customerId=%d", customerNordlys)
	variantRows := fmt.Sprintf("/api/v1/products/%d/variants/%d/price-list-rows", v.productID, v.variantID)
	rowPath := listPath(l.Id, "rows", fmt.Sprint(row.Id))
	revision := map[string]any{"expectedRevision": l.Revision}
	reads := []string{priceListsPath, listPath(l.Id), listPath(l.Id, "rows"), variantRows}
	writes := []struct {
		method, path string
		body         any
	}{
		{http.MethodPost, priceListsPath, map[string]any{"name": "Ny", "currency": "NOK", "audience": "everyone"}},
		{http.MethodPut, listPath(l.Id), map[string]any{"name": "Ny", "currency": "NOK", "pricesIncludeVat": false, "expectedRevision": l.Revision}},
		{http.MethodDelete, listPath(l.Id), nil},
		{http.MethodPost, listPath(l.Id, "archive"), revision},
		{http.MethodPost, listPath(l.Id, "restore"), revision},
		{http.MethodPut, listPath(l.Id, "customers"), map[string]any{"customerIds": []int32{}, "expectedRevision": l.Revision}},
		{http.MethodPut, listPath(l.Id, "groups"), map[string]any{"groupIds": []uuid.UUID{}, "expectedRevision": l.Revision}},
		{http.MethodPost, listPath(l.Id, "rows"), map[string]any{"target": "all", "percent": 1}},
		{http.MethodPut, rowPath, map[string]any{"amount": 1, "expectedRevision": 1}},
		{http.MethodDelete, rowPath, nil},
	}

	// Every other key of the catalog, list prices included, opens nothing.
	outsider := h.SignIn(t, "products:products-view", "products:products-manage", "products:variants-view", "products:variants-manage",
		"products:pricing-view", "products:pricing-manage", customersView)
	for _, path := range append(slices.Clone(reads), check, checkCustomer) {
		refuse(t, outsider, http.MethodGet, path, nil, http.StatusForbidden, "forbidden")
	}
	viewer := h.SignIn(t, "products:price-lists-view", customersView)
	managerOnly := h.SignIn(t, "products:price-lists-manage", customersView)
	for _, w := range writes {
		refuse(t, outsider, w.method, w.path, w.body, http.StatusForbidden, "forbidden")
		refuse(t, viewer, w.method, w.path, w.body, http.StatusForbidden, "forbidden")
		refuse(t, managerOnly, w.method, w.path, w.body, http.StatusForbidden, "forbidden")
	}
	for _, path := range reads {
		call(t, viewer, http.MethodGet, path, nil, http.StatusOK, nil)
	}
	// The price check explains the list price as well, so it needs both.
	refuse(t, viewer, http.MethodGet, check, nil, http.StatusForbidden, "forbidden")
	var page struct {
		Data []priceRowJSON `json:"data"`
	}
	call(t, viewer, http.MethodGet, listPath(l.Id, "rows"), nil, http.StatusOK, &page)
	if page.Data[0].ListPrice != nil {
		t.Errorf("a caller without pricing-view sees the list price %v", *page.Data[0].ListPrice)
	}
	call(t, c, http.MethodGet, listPath(l.Id, "rows"), nil, http.StatusOK, &page)
	if p := page.Data[0].ListPrice; p == nil || *p != 100 {
		t.Errorf("list price %v, want 100 with pricing-view", p)
	}

	// Without customers:view: how many customers, never which.
	blind := h.SignIn(t, priceListKeys...)
	r := call(t, blind, http.MethodGet, listPath(l.Id), nil, http.StatusOK, nil)
	var seen priceListJSON
	r.JSON(&seen)
	if seen.Groups != nil || seen.GroupCount != 1 || strings.Contains(string(r.Body), resellers.String()) || strings.Contains(string(r.Body), "Resellers") {
		t.Errorf("without customers:view the list answers its groups: %s", r.Body)
	}
	if seen.Customers != nil || seen.CustomerCount != 1 || strings.Contains(string(r.Body), "Nordlys") || strings.Contains(string(r.Body), fmt.Sprint(customerNordlys)) {
		t.Errorf("without customers:view the list answers %s", r.Body)
	}
	refuse(t, blind, http.MethodPut, listPath(l.Id, "customers"), map[string]any{"customerIds": []int32{}, "expectedRevision": l.Revision}, http.StatusForbidden, "forbidden")
	refuse(t, blind, http.MethodGet, checkCustomer, nil, http.StatusForbidden, "forbidden")
	call(t, blind, http.MethodGet, check, nil, http.StatusOK, nil)
	if n := h.Count(t, `SELECT count(*) FROM products.price_list_customers WHERE price_list_id = $1`, l.Id); n != 1 {
		t.Errorf("%d customers on the list after the refusals, want 1", n)
	}
	refuse(t, blind, http.MethodPut, listPath(l.Id, "groups"), map[string]any{"groupIds": []uuid.UUID{}, "expectedRevision": l.Revision}, http.StatusForbidden, "forbidden")
	if n := h.Count(t, `SELECT count(*) FROM products.price_list_groups WHERE price_list_id = $1`, l.Id); n != 1 {
		t.Errorf("%d groups on the list after the refusal, want 1", n)
	}
	// Every other write answers the list under the same rule.
	call(t, blind, http.MethodPut, listPath(l.Id), map[string]any{"name": "Ny", "currency": "NOK", "pricesIncludeVat": false, "expectedRevision": l.Revision}, http.StatusOK, &seen)
	if seen.Groups != nil || seen.Customers != nil {
		t.Errorf("an update answers %+v, want neither groups nor customers", seen)
	}
}

// TestPriceLists_WithoutCustomers is the customers module turned off (design
// section 11): lists for everyone work, a selected one is kept and read with
// ids for names, and changing its audience is 503.
func TestPriceLists_WithoutCustomers(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	c := h.SignIn(t, priceListKeys...)
	v := insertVariant(t, h, "Kaffe", nil, map[string]string{"NOK": "100"})
	all := createList(t, c, "Alle", "NOK", "everyone", false)
	addRow(t, c, all.Id, map[string]any{"target": "variant", "variantId": v.variantID, "amount": 80})
	l := createList(t, c, "Avtale", "NOK", "selected", false)
	h.Exec(t, `INSERT INTO products.price_list_customers (price_list_id, customer_id) VALUES ($1, $2)`, l.Id, customerNordlys)
	h.Exec(t, `INSERT INTO products.price_list_groups (price_list_id, group_id) VALUES ($1, $2)`, l.Id, resellers)

	call(t, c, http.MethodGet, listPath(l.Id), nil, http.StatusOK, &l)
	if x := *l.Customers; len(x) != 1 || x[0].Id != customerNordlys || x[0].Name != nil {
		t.Errorf("customers %+v, want the id without a name", x)
	}
	if x := *l.Groups; len(x) != 1 || x[0].Id != resellers || x[0].Name != nil {
		t.Errorf("groups %+v, want the id without a name", x)
	}
	refuse(t, c, http.MethodPut, listPath(l.Id, "customers"), map[string]any{"customerIds": []int32{}, "expectedRevision": 1}, http.StatusServiceUnavailable, "dependency_unavailable")
	refuse(t, c, http.MethodPut, listPath(l.Id, "groups"), map[string]any{"groupIds": []uuid.UUID{}, "expectedRevision": 1}, http.StatusServiceUnavailable, "dependency_unavailable")

	var checked priceCheckJSON
	check := fmt.Sprintf("/api/v1/products/price-check?variantId=%d&currency=NOK", v.variantID)
	call(t, c, http.MethodGet, check, nil, http.StatusOK, &checked)
	if checked.Price == nil || checked.Price.Net != 80 || checked.Price.Tier != "everyone" {
		t.Errorf("price %+v, want everyone's 80", checked.Price)
	}
	refuse(t, c, http.MethodGet, check+fmt.Sprintf("&customerId=%d", customerNordlys), nil, http.StatusServiceUnavailable, "dependency_unavailable")
}

func TestPriceListRows(t *testing.T) {
	t.Parallel()
	h, c := priceListHarness(t)
	category := insertCategory(t, h, "Drikke", nil)
	v := insertVariant(t, h, "Kaffe", &category, map[string]string{"NOK": "101.10"})
	l := createList(t, c, "Alle", "NOK", "everyone", false)

	price := addRow(t, c, l.Id, map[string]any{"target": "variant", "variantId": v.variantID, "amount": 9999999999.9999, "minQuantity": 0.001, "validFrom": "2027-03-01", "validTo": "2027-03-31"})
	if *price.Amount != 9999999999.9999 || price.MinQuantity != 0.001 || *price.ValidFrom != "2027-03-01" || *price.ValidTo != "2027-03-31" ||
		*price.ProductName != "Kaffe" || *price.Unit != "stk" || price.Sku == nil || *price.ListPrice != 101.1 || price.Revision != 1 {
		t.Errorf("row %+v", price)
	}
	if got := modtest.One[string](t, h, `SELECT amount::text FROM products.price_list_rows WHERE id = $1`, price.Id); got != "9999999999.9999" {
		t.Errorf("stored amount %s, want it exact", got)
	}
	onCategory := addRow(t, c, l.Id, map[string]any{"target": "category", "categoryId": category, "percent": 12.25})
	if *onCategory.CategoryName != "Drikke" || *onCategory.Percent != 12.25 || onCategory.ListPrice != nil {
		t.Errorf("row %+v", onCategory)
	}
	addRow(t, c, l.Id, map[string]any{"target": "all", "percent": 5})

	rows := func(query string) []priceRowJSON {
		t.Helper()
		var page struct {
			Data []priceRowJSON `json:"data"`
		}
		call(t, c, http.MethodGet, listPath(l.Id, "rows")+query, nil, http.StatusOK, &page)
		return page.Data
	}
	targets := func(rows []priceRowJSON) string {
		var out []string
		for _, r := range rows {
			out = append(out, r.Target)
		}
		return strings.Join(out, " ")
	}
	for query, want := range map[string]string{"": "all category variant", "?target=variant": "variant", "?search=kaff": "variant", "?search=drikk": "category", "?search=" + *price.Sku: "variant", "?page=2&pageSize=2": "variant", "?search=ingenting": ""} {
		if got := targets(rows(query)); got != want {
			t.Errorf("rows%s answers %q, want %q", query, got, want)
		}
	}

	// An update replaces everything but the target, against the row's revision.
	path := listPath(l.Id, "rows", fmt.Sprint(price.Id))
	var updated priceRowJSON
	call(t, c, http.MethodPut, path, map[string]any{"amount": 99.5, "expectedRevision": 1}, http.StatusOK, &updated)
	if *updated.Amount != 99.5 || updated.MinQuantity != 0 || updated.ValidFrom != nil || updated.ValidTo != nil || updated.Revision != 2 || *updated.VariantId != v.variantID {
		t.Errorf("updated %+v", updated)
	}
	refuse(t, c, http.MethodPut, path, map[string]any{"amount": 1, "expectedRevision": 1}, http.StatusConflict, "revision_conflict")
	// The list's own revision is the list's, so two people edit two rows.
	var list priceListJSON
	if call(t, c, http.MethodGet, listPath(l.Id), nil, http.StatusOK, &list); list.Revision != 1 || list.RowCount != 3 {
		t.Errorf("list %+v, want revision 1 and three rows", list)
	}

	// The variant's own rows across lists.
	archived := createList(t, c, "Arkivert", "NOK", "everyone", false)
	addRow(t, c, archived.Id, map[string]any{"target": "variant", "variantId": v.variantID, "amount": 1})
	call(t, c, http.MethodPost, listPath(archived.Id, "archive"), map[string]any{"expectedRevision": 1}, http.StatusOK, nil)
	euro := createList(t, c, "Euro", "EUR", "everyone", true)
	addRow(t, c, euro.Id, map[string]any{"target": "variant", "variantId": v.variantID, "amount": 9})
	var across []struct {
		PriceListName string       `json:"priceListName"`
		Currency      string       `json:"currency"`
		Row           priceRowJSON `json:"row"`
	}
	call(t, c, http.MethodGet, fmt.Sprintf("/api/v1/products/%d/variants/%d/price-list-rows", v.productID, v.variantID), nil, http.StatusOK, &across)
	if len(across) != 2 || across[0].PriceListName != "Alle" || *across[0].Row.ListPrice != 101.1 || across[1].PriceListName != "Euro" || across[1].Row.ListPrice != nil {
		t.Errorf("the variant's rows %+v, want Alle's with the NOK list price and Euro's without one", across)
	}
	call(t, c, http.MethodGet, fmt.Sprintf("/api/v1/products/%d/variants/%d/price-list-rows", v.productID+1, v.variantID), nil, http.StatusNotFound, nil)

	// A row of another list is not this one's.
	refuseOther := listPath(euro.Id, "rows", fmt.Sprint(price.Id))
	call(t, c, http.MethodPut, refuseOther, map[string]any{"amount": 1, "expectedRevision": 2}, http.StatusNotFound, nil)
	call(t, c, http.MethodDelete, refuseOther, nil, http.StatusNotFound, nil)
	call(t, c, http.MethodDelete, path, nil, http.StatusNoContent, nil)
	call(t, c, http.MethodDelete, path, nil, http.StatusNotFound, nil)
}

func TestPriceListRows_Validation(t *testing.T) {
	t.Parallel()
	h, c := priceListHarness(t)
	category := insertCategory(t, h, "Drikke", nil)
	v := insertVariant(t, h, "Kaffe", &category, nil)
	l := createList(t, c, "Alle", "NOK", "everyone", false)
	path := listPath(l.Id, "rows")
	for _, x := range []struct {
		field string
		body  map[string]any
	}{
		{"variantId", map[string]any{"target": "variant", "amount": 1}},
		{"variantId", map[string]any{"target": "variant", "variantId": 999999, "amount": 1}},
		{"variantId", map[string]any{"target": "all", "variantId": v.variantID, "percent": 1}},
		{"categoryId", map[string]any{"target": "category", "percent": 1}},
		{"categoryId", map[string]any{"target": "category", "categoryId": 999999, "percent": 1}},
		{"categoryId", map[string]any{"target": "variant", "variantId": v.variantID, "categoryId": category, "amount": 1}},
		{"amount", map[string]any{"target": "variant", "variantId": v.variantID}},
		{"amount", map[string]any{"target": "variant", "variantId": v.variantID, "amount": 1, "percent": 1}},
		{"amount", map[string]any{"target": "category", "categoryId": category, "amount": 1}},
		{"amount", map[string]any{"target": "all", "amount": 1}},
		{"amount", map[string]any{"target": "variant", "variantId": v.variantID, "amount": -0.01}},
		{"amount", map[string]any{"target": "variant", "variantId": v.variantID, "amount": 1.00001}},
		{"amount", map[string]any{"target": "variant", "variantId": v.variantID, "amount": 10000000000}},
		{"percent", map[string]any{"target": "all", "percent": 100.01}},
		{"percent", map[string]any{"target": "all", "percent": -1}},
		{"percent", map[string]any{"target": "all", "percent": 1.005}},
		{"minQuantity", map[string]any{"target": "all", "percent": 1, "minQuantity": 1.0001}},
		{"minQuantity", map[string]any{"target": "all", "percent": 1, "minQuantity": -1}},
		{"validTo", map[string]any{"target": "all", "percent": 1, "validFrom": "2027-03-02", "validTo": "2027-03-01"}},
	} {
		refuseField(t, c, http.MethodPost, path, x.body, x.field)
	}
	if n := h.Count(t, `SELECT count(*) FROM products.price_list_rows`); n != 0 {
		t.Errorf("%d rows after refusals only", n)
	}
	row := addRow(t, c, l.Id, map[string]any{"target": "category", "categoryId": category, "percent": 1})
	refuseField(t, c, http.MethodPut, listPath(l.Id, "rows", fmt.Sprint(row.Id)), map[string]any{"amount": 1, "expectedRevision": 1}, "amount")
}

// TestPriceListRows_Overlap is a step (PU7): one undated row, and dated rows
// that share no day, both ends included.
func TestPriceListRows_Overlap(t *testing.T) {
	t.Parallel()
	h, c := priceListHarness(t)
	v := insertVariant(t, h, "Kaffe", nil, nil)
	l := createList(t, c, "Alle", "NOK", "everyone", false)
	path := listPath(l.Id, "rows")
	row := func(from, to string, more ...any) map[string]any {
		body := map[string]any{"target": "variant", "variantId": v.variantID, "amount": 10}
		if from != "" {
			body["validFrom"] = from
		}
		if to != "" {
			body["validTo"] = to
		}
		for i := 0; i < len(more); i += 2 {
			body[more[i].(string)] = more[i+1]
		}
		return body
	}
	addRow(t, c, l.Id, row("", ""))
	march := addRow(t, c, l.Id, row("2027-03-01", "2027-03-31"))
	refuse(t, c, http.MethodPost, path, row("", ""), http.StatusConflict, "price_overlap")
	for _, period := range [][2]string{{"2027-03-31", "2027-04-30"}, {"2027-02-01", "2027-03-01"}, {"2027-03-10", "2027-03-10"}, {"2027-01-01", ""}, {"", "2027-03-01"}, {"", "2030-01-01"}} {
		refuse(t, c, http.MethodPost, path, row(period[0], period[1]), http.StatusConflict, "price_overlap")
	}
	// A percentage in the same step is the same step.
	refuse(t, c, http.MethodPost, path, map[string]any{"target": "variant", "variantId": v.variantID, "percent": 10}, http.StatusConflict, "price_overlap")
	// The days on either side, another from-quantity and another target are free.
	addRow(t, c, l.Id, row("2027-04-01", ""))
	addRow(t, c, l.Id, row("", "2027-02-28"))
	addRow(t, c, l.Id, row("2027-03-01", "2027-03-31", "minQuantity", 10))
	addRow(t, c, l.Id, map[string]any{"target": "all", "percent": 10})
	addRow(t, c, l.Id, map[string]any{"target": "all", "percent": 20, "validFrom": "2027-03-01"})
	// An update is checked against the others and not against itself.
	marchPath := listPath(l.Id, "rows", fmt.Sprint(march.Id))
	refuse(t, c, http.MethodPut, marchPath, map[string]any{"amount": 9, "validFrom": "2027-03-01", "validTo": "2027-04-01", "expectedRevision": 1}, http.StatusConflict, "price_overlap")
	refuse(t, c, http.MethodPut, marchPath, map[string]any{"amount": 9, "expectedRevision": 1}, http.StatusConflict, "price_overlap")
	call(t, c, http.MethodPut, marchPath, map[string]any{"amount": 9, "validFrom": "2027-03-05", "validTo": "2027-03-31", "expectedRevision": 1}, http.StatusOK, nil)
}

// Two writers of one step: the second waits for the first on the list's row and
// then sees its row, so exactly one is written.
func TestPriceListRows_TwoWritersOfOneStep(t *testing.T) {
	h, c := priceListHarness(t)
	l := createList(t, c, "Alle", "NOK", "everyone", false)
	ctx := context.Background()
	gate, err := h.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = gate.Rollback(ctx) })
	if _, err := gate.Exec(ctx, `SELECT id FROM products.price_lists WHERE id = $1 FOR UPDATE`, l.Id); err != nil {
		t.Fatal(err)
	}
	write := func() *modtest.Response {
		return c.Do(http.MethodPost, listPath(l.Id, "rows"), map[string]any{"target": "all", "percent": 10})
	}
	done, finished := make(chan []*modtest.Response, 1), make(chan struct{})
	go func() {
		done <- race(write, write)
		close(finished)
	}()
	awaitLockWaiters(t, h, 2, finished)
	if err := gate.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	responses := <-done
	statuses := []int{responses[0].Status, responses[1].Status}
	slices.Sort(statuses)
	if !slices.Equal(statuses, []int{http.StatusCreated, http.StatusConflict}) {
		t.Errorf("statuses %v, want one 201 and one 409", statuses)
	}
	if n := h.Count(t, `SELECT count(*) FROM products.price_list_rows`); n != 1 {
		t.Errorf("%d rows, want 1", n)
	}
}

// A category on a price list cannot be deleted, and says why; a variant can,
// its rows with it.
func TestPriceListRows_WhatTheyPriceIsDeleted(t *testing.T) {
	t.Parallel()
	h, c := priceListHarness(t)
	admin := authenticatedClient(t, h)
	category := insertCategory(t, h, "Drikke", nil)
	v := insertVariant(t, h, "Kaffe", nil, nil)
	h.Exec(t, `INSERT INTO products.product_variants (product_id, sku, unit, option_values, created_at, updated_at) VALUES ($1, $2, 'stk', '{}', now(), now())`, v.productID, sku(t, "second"))
	l := createList(t, c, "Alle", "NOK", "everyone", false)
	addRow(t, c, l.Id, map[string]any{"target": "category", "categoryId": category, "percent": 1})
	addRow(t, c, l.Id, map[string]any{"target": "variant", "variantId": v.variantID, "amount": 1})

	r := admin.Do(http.MethodDelete, fmt.Sprintf("/api/v1/products/categories/%d", category), nil)
	if r.Status != http.StatusConflict || !strings.Contains(string(r.Body), "Category has price list rows") {
		t.Errorf("status %d body %s, want 409 Category has price list rows", r.Status, r.Body)
	}
	if !strings.Contains(string(r.Body), "archived") {
		t.Errorf("the refusal %s does not say the list may be archived", r.Body)
	}
	call(t, admin, http.MethodDelete, fmt.Sprintf("/api/v1/products/%d/variants/%d", v.productID, v.variantID), nil, http.StatusNoContent, nil)
	if n := h.Count(t, `SELECT count(*) FROM products.price_list_rows WHERE target = 'variant'`); n != 0 {
		t.Errorf("%d rows left of the deleted variant", n)
	}
}
