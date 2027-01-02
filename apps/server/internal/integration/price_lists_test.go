package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/google/uuid"
)

// TestPriceLists_AcrossTheRealCustomersModule is the price lists' side of
// Customers, against the real one (pricing and units design PU16, PU34): a list
// names a real group and real customers through the real directory; the price
// check finds the customer's group; a merge of two customers who are both on a
// list leaves the survivor on it once, and on the list only the duplicate was
// on; and a person's export and anonymisation reach the lists.
func TestPriceLists_AcrossTheRealCustomersModule(t *testing.T) {
	t.Parallel()
	h := newInstallation(t, modCustomers, modProducts)
	admin, adminID := h.SignInUser(t,
		"customers:view", "customers:create", "customers:update", "customers:delete", "customers:merge", "customers:personal-data",
		"products:price-lists-view", "products:price-lists-manage", "products:pricing-view",
	)
	type created struct {
		Id       int32 `json:"id"`
		Revision int32 `json:"revision"`
	}
	customer := func(name, kind string) int32 {
		t.Helper()
		var c created
		okJSON(t, admin, http.MethodPost, "/api/v1/customers", map[string]any{"name": name, "type": kind}, &c)
		return c.Id
	}
	survivor, absorbed, person := customer("Nordlys AS", "business"), customer("Nordlys Norge AS", "business"), customer("Kari Nordmann", "person")
	group := uuid.New()
	h.Exec(t, `INSERT INTO customers.customer_groups (id, name, created_at, updated_at) VALUES ($1, 'Resellers', now(), now())`, group)
	h.Exec(t, `UPDATE customers.customers SET group_id = $1 WHERE id = $2`, group, survivor)

	h.Exec(t, `INSERT INTO products.tax_categories (name, kind, rate, created_at, updated_at) VALUES ('Standard', 'Standard', 0.25, now(), now())`)
	h.Exec(t, `INSERT INTO products.products (name, type, status, tax_category_id, created_at, updated_at) SELECT 'Kaffe', 'Goods', 'Active', id, now(), now() FROM products.tax_categories`)
	h.Exec(t, `INSERT INTO products.product_variants (product_id, sku, unit, option_values, created_at, updated_at) SELECT id, 'KAFFE', 'stk', '{}', now(), now() FROM products.products`)
	variant := int32(h.Count(t, `SELECT id FROM products.product_variants`))
	h.Exec(t, `INSERT INTO products.product_prices (variant_id, currency, amount) VALUES ($1, 'NOK', 100)`, variant)

	const lists = "/api/v1/products/price-lists"
	list := func(name string, amount int, groups []uuid.UUID, customers []int32) int32 {
		t.Helper()
		var l created
		okJSON(t, admin, http.MethodPost, lists, map[string]any{"name": name, "currency": "NOK", "audience": "selected"}, &l)
		okJSON(t, admin, http.MethodPut, fmt.Sprintf("%s/%d/groups", lists, l.Id), map[string]any{"groupIds": groups, "expectedRevision": l.Revision}, &l)
		okJSON(t, admin, http.MethodPut, fmt.Sprintf("%s/%d/customers", lists, l.Id), map[string]any{"customerIds": customers, "expectedRevision": l.Revision}, &l)
		okJSON(t, admin, http.MethodPost, fmt.Sprintf("%s/%d/rows", lists, l.Id), map[string]any{"target": "variant", "variantId": variant, "amount": amount}, nil)
		return l.Id
	}
	list("Forhandler", 90, []uuid.UUID{group}, []int32{})
	price := func(customerID int32) string {
		t.Helper()
		var checked struct {
			Price struct {
				Net           float64 `json:"net"`
				PriceListName string  `json:"priceListName"`
			} `json:"price"`
		}
		okJSON(t, admin, http.MethodGet, fmt.Sprintf("/api/v1/products/price-check?variantId=%d&currency=NOK&customerId=%d", variant, customerID), nil, &checked)
		return fmt.Sprintf("%v %s", checked.Price.Net, checked.Price.PriceListName)
	}
	if got := price(survivor); got != "90 Forhandler" {
		t.Errorf("the reseller pays %s, want its real group's 90 Forhandler", got)
	}

	both := list("Begge", 88, []uuid.UUID{}, []int32{survivor, absorbed, person})
	only := list("Duplikat", 86, []uuid.UUID{}, []int32{absorbed})

	var merged struct {
		Moved []struct {
			Kind  string `json:"kind"`
			Count int64  `json:"count"`
		} `json:"moved"`
	}
	okJSON(t, admin, http.MethodPost, fmt.Sprintf("/api/v1/customers/%d/merge", survivor), map[string]any{"sourceId": absorbed}, &merged)
	moved := int64(-1)
	for _, m := range merged.Moved {
		if m.Kind == "products.priceLists" {
			moved = m.Count
		}
	}
	if moved != 2 {
		t.Errorf("moved %+v, want products.priceLists 2", merged.Moved)
	}
	type named struct {
		Id   int32  `json:"id"`
		Name string `json:"name"`
	}
	on := func(id int32) []named {
		t.Helper()
		var l struct {
			Customers []named `json:"customers"`
		}
		okJSON(t, admin, http.MethodGet, fmt.Sprintf("%s/%d", lists, id), nil, &l)
		return l.Customers
	}
	if got, want := on(both), []named{{person, "Kari Nordmann"}, {survivor, "Nordlys AS"}}; !slices.Equal(got, want) {
		t.Errorf("the list both were on is for %v, want %v", got, want)
	}
	if got, want := on(only), []named{{survivor, "Nordlys AS"}}; !slices.Equal(got, want) {
		t.Errorf("the duplicate's list is for %v, want %v", got, want)
	}
	if got := price(survivor); got != "86 Duplikat" {
		t.Errorf("the survivor pays %s, want the lower of the two agreements, 86 Duplikat", got)
	}

	// The person: the export names the list, the anonymisation takes them off.
	var file struct {
		Modules map[string]json.RawMessage `json:"modules"`
	}
	okJSON(t, admin, http.MethodGet, fmt.Sprintf("/api/v1/customers/%d/personal-data", person), nil, &file)
	var section struct {
		PriceLists []named `json:"priceLists"`
	}
	if err := json.Unmarshal(file.Modules["products"], &section); err != nil || len(section.PriceLists) != 1 || section.PriceLists[0].Name != "Begge" {
		t.Errorf("modules.products = %s, want the one list", file.Modules["products"])
	}
	if r := admin.Do(http.MethodDelete, fmt.Sprintf("/api/v1/customers/%d", person), nil); r.Status != http.StatusNoContent {
		t.Fatalf("archive: status %d body %s", r.Status, r.Body)
	}
	okJSON(t, admin, http.MethodPut, fmt.Sprintf("/api/v1/customers/%d/anonymisation", person), map[string]any{"anonymiseOn": h.Now().UTC().Format("2006-01-02")}, nil)
	if ran, err := anonymisationWorker(t, h, modCustomers, modProducts).RunCycle(context.Background()); err != nil || !ran {
		t.Fatalf("RunCycle = %v, %v", ran, err)
	}
	if got, want := on(both), []named{{survivor, "Nordlys AS"}}; !slices.Equal(got, want) {
		t.Errorf("after the anonymisation the list is for %v, want %v", got, want)
	}
	if by := h.Count(t, `SELECT count(*) FROM products.price_lists WHERE created_by = $1`, adminID); by != 3 {
		t.Errorf("%d lists made by the signed-in user, want 3", by)
	}
}
