package products_test

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/vantigo-io/vantigo/server/internal/contracts"
	"github.com/vantigo-io/vantigo/server/internal/modtest"
	"github.com/vantigo-io/vantigo/server/internal/products"
)

// This file is the resolver on PostgreSQL: the worked examples of the pricing
// and units design, section 4.1, through the price check and through the
// catalog's ResolvePrices, the day a period is read on, and the number of
// queries a long document takes.

type priceStepJSON struct {
	Tier          string   `json:"tier"`
	PriceListId   *int32   `json:"priceListId"`
	PriceListName *string  `json:"priceListName"`
	Net           float64  `json:"net"`
	MinQuantity   *float64 `json:"minQuantity"`
	Percent       *float64 `json:"percent"`
}

func (s *priceStepJSON) String() string {
	if s == nil {
		return "none"
	}
	out := fmt.Sprintf("%v %s", s.Net, s.Tier)
	if s.PriceListName != nil {
		out += fmt.Sprintf(" %s from %v", *s.PriceListName, *s.MinQuantity)
	}
	return out
}

type priceCheckJSON struct {
	Quantity          float64         `json:"quantity"`
	Day               string          `json:"day"`
	VatRatePercent    *float64        `json:"vatRatePercent"`
	Price             *priceStepJSON  `json:"price"`
	Lower             *priceStepJSON  `json:"lower"`
	Steps             []priceStepJSON `json:"steps"`
	SkippedPriceLists []string        `json:"skippedPriceLists"`
}

// fakeSalesTax answers one rate for every tax category, or maps none.
type fakeSalesTax struct {
	contracts.SalesTax
	rate string
}

func (f fakeSalesTax) ForTaxCategories(_ context.Context, ids []int32, _ time.Time) (map[int32]contracts.VATCodeEntry, error) {
	out := map[int32]contracts.VATCodeEntry{}
	for _, id := range ids {
		if f.rate != "" {
			out[id] = contracts.VATCodeEntry{RatePercent: f.rate}
		}
	}
	return out, nil
}

// worked is section 4.1's installation: coffee at 100.00 NOK and its three
// lists.
func worked(t *testing.T, h *modtest.Harness, c *modtest.Client) pricedVariant {
	t.Helper()
	v := insertVariant(t, h, "Kaffe", nil, map[string]string{"NOK": "100"})
	spring := createList(t, c, "Vår", "NOK", "everyone", false)
	addRow(t, c, spring.Id, map[string]any{"target": "variant", "variantId": v.variantID, "amount": 80, "validFrom": "2027-03-01", "validTo": "2027-03-31"})
	dealer := setGroups(t, c, createList(t, c, "Forhandler", "NOK", "selected", false), resellers)
	addRow(t, c, dealer.Id, map[string]any{"target": "variant", "variantId": v.variantID, "amount": 90})
	addRow(t, c, dealer.Id, map[string]any{"target": "variant", "variantId": v.variantID, "amount": 85, "minQuantity": 10})
	nordlys := setCustomers(t, c, createList(t, c, "Nordlys", "NOK", "selected", false), customerNordlys)
	addRow(t, c, nordlys.Id, map[string]any{"target": "variant", "variantId": v.variantID, "amount": 88})
	return v
}

func TestPriceCheck_WorkedExamples(t *testing.T) {
	t.Parallel()
	h, c := priceListHarness(t, modtest.WithSalesTax(fakeSalesTax{rate: "25.00"}))
	v := worked(t, h, c)
	shop := createList(t, c, "Butikk", "SEK", "everyone", true)
	addRow(t, c, shop.Id, map[string]any{"target": "variant", "variantId": v.variantID, "amount": 249})
	category := insertCategory(t, h, "Drikke", nil)
	sub := insertCategory(t, h, "Te", &category)
	tea := insertVariant(t, h, "Te", &sub, map[string]string{"NOK": "101.10"})
	tenOff := setGroups(t, c, createList(t, c, "Drikkerabatt", "NOK", "selected", false), resellers)
	addRow(t, c, tenOff.Id, map[string]any{"target": "category", "categoryId": category, "percent": 15})

	february, march := "2027-02-15", "2027-03-10"
	for _, x := range []struct {
		name                string
		variant, customer   int32
		currency, day       string
		quantity            string
		price, lower, steps string
	}{
		{"row 1", v.variantID, customerPlain, "NOK", february, "5", "100 list", "none", "100 list"},
		{"row 2", v.variantID, customerPlain, "NOK", march, "5", "80 everyone Vår from 0", "none", "80 everyone Vår from 0; 100 list"},
		{"row 3", v.variantID, customerBakeri, "NOK", february, "5", "90 group Forhandler from 0", "none", "90 group Forhandler from 0; 100 list"},
		{"row 4", v.variantID, customerBakeri, "NOK", february, "10", "85 group Forhandler from 10", "none", "85 group Forhandler from 10; 100 list"},
		{"row 5", v.variantID, customerBakeri, "NOK", march, "5", "90 group Forhandler from 0", "80 everyone Vår from 0", "90 group Forhandler from 0; 80 everyone Vår from 0; 100 list"},
		{"row 6", v.variantID, customerNordlys, "NOK", february, "10", "88 customer Nordlys from 0", "85 group Forhandler from 10", "88 customer Nordlys from 0; 85 group Forhandler from 10; 100 list"},
		{"row 7", v.variantID, customerBakeri, "EUR", february, "5", "none", "none", ""},
		{"row 8", tea.variantID, customerBakeri, "NOK", february, "3", "85.935 group Drikkerabatt from 0", "none", "85.935 group Drikkerabatt from 0; 101.1 list"},
		{"row 9", v.variantID, 0, "SEK", february, "1", "199.2 everyone Butikk from 0", "none", "199.2 everyone Butikk from 0"},
	} {
		path := fmt.Sprintf("/api/v1/products/price-check?variantId=%d&currency=%s&day=%s&quantity=%s", x.variant, x.currency, x.day, x.quantity)
		if x.customer != 0 {
			path += fmt.Sprintf("&customerId=%d", x.customer)
		}
		var got priceCheckJSON
		call(t, c, http.MethodGet, path, nil, http.StatusOK, &got)
		var steps []string
		for i := range got.Steps {
			steps = append(steps, got.Steps[i].String())
		}
		if got.Price.String() != x.price || got.Lower.String() != x.lower || strings.Join(steps, "; ") != x.steps || got.Day != x.day {
			t.Errorf("%s: %s, price %s, lower %s, steps %v; want %s, price %s, lower %s, steps %s", x.name, got.Day, got.Price, got.Lower, steps, x.day, x.price, x.lower, x.steps)
		}
		if got.VatRatePercent == nil || *got.VatRatePercent != 25 {
			t.Errorf("%s: VAT rate %v, want 25", x.name, got.VatRatePercent)
		}
	}
}

// The catalog answers the same, as exact decimal text, in the lines' order.
func TestCatalogResolvePrices_WorkedExamples(t *testing.T) {
	t.Parallel()
	h, c := priceListHarness(t)
	v := worked(t, h, c)
	catalog := products.Module().Products(h.Deps())
	nordlys, group := customerNordlys, resellers
	at := time.Date(2027, 2, 15, 10, 0, 0, 0, time.UTC)

	got, err := catalog.ResolvePrices(context.Background(), contracts.PriceRequest{
		CustomerID: &nordlys, GroupID: &group, Currency: "nok", At: at,
		Lines: []contracts.PriceLine{{VariantID: v.variantID, Quantity: "10"}, {VariantID: 999999, Quantity: "1"}, {VariantID: v.variantID, Quantity: "0.5"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("%d answers, want 3", len(got))
	}
	first := got[0]
	if *first.Net != "88.00" || first.Per != "1" || first.Tier != contracts.PriceTierCustomer || first.ListName != "Nordlys" || first.ListID == nil ||
		first.MinQuantity != "0.000" || first.Percent != nil || first.Skipped != "" || first.Lower == nil || first.Lower.Net != "85.00" || first.Lower.ListName != "Forhandler" || first.Lower.Tier != contracts.PriceTierGroup {
		t.Errorf("first line %+v, lower %+v", first, first.Lower)
	}
	if got[1].Net != nil || got[1].Tier != "" {
		t.Errorf("an unknown variant answers %+v, want no price", got[1])
	}
	if *got[2].Net != "88.00" || got[2].Lower != nil {
		t.Errorf("third line %+v, want 88.00 with nothing lower", got[2])
	}

	// Without a customer, the list price; ListPrice is untouched by any list.
	got, err = catalog.ResolvePrices(context.Background(), contracts.PriceRequest{Currency: "NOK", At: at, Lines: []contracts.PriceLine{{VariantID: v.variantID, Quantity: "10"}}})
	if err != nil || *got[0].Net != "100.00" || got[0].Tier != contracts.PriceTierList || got[0].ListID != nil || got[0].MinQuantity != "" {
		t.Errorf("without a customer %+v, %v; want the list price", got, err)
	}
	if p, err := catalog.ListPrice(context.Background(), v.variantID, "NOK", time.Date(2027, 3, 10, 10, 0, 0, 0, time.UTC)); err != nil || p == nil || p.Amount != "100.00" {
		t.Errorf("ListPrice in the campaign = %+v, %v; want 100.00", p, err)
	}
	if got, err := catalog.ResolvePrices(context.Background(), contracts.PriceRequest{Currency: "NOK", At: at}); err != nil || len(got) != 0 {
		t.Errorf("no lines = %v, %v", got, err)
	}
	for _, bad := range []contracts.PriceLine{{VariantID: v.variantID, Quantity: ""}, {VariantID: v.variantID, Quantity: "-1"}, {VariantID: v.variantID, Quantity: "1", VATRatePercent: new("x")}} {
		if _, err := catalog.ResolvePrices(context.Background(), contracts.PriceRequest{Currency: "NOK", At: at, Lines: []contracts.PriceLine{bad}}); err == nil {
			t.Errorf("line %+v is priced, want an error", bad)
		}
	}
}

// TestResolvePrices_PeriodsAreBusinessDays is the time zone a period is read in
// (PU6): the business calendar's, whatever zone the instant is written in, both
// sides of midnight.
func TestResolvePrices_PeriodsAreBusinessDays(t *testing.T) {
	t.Parallel()
	h, c := priceListHarness(t)
	v := worked(t, h, c)
	catalog := products.Module().Products(h.Deps())
	for _, x := range []struct{ zone, at, want string }{
		// Vår is 1-31 March. Oslo is an hour ahead of UTC on the 1st and, after
		// the change on the 28th, two hours on the 31st.
		{"Europe/Oslo", "2027-02-28T22:59:59Z", "100.00"},
		{"Europe/Oslo", "2027-02-28T23:00:00Z", "80.00"},
		{"Europe/Oslo", "2027-03-31T21:59:59Z", "80.00"},
		{"Europe/Oslo", "2027-03-31T22:00:00Z", "100.00"},
		{"Europe/Oslo", "2027-03-01T00:30:00+01:00", "80.00"},
		{"America/New_York", "2027-03-01T04:59:59Z", "100.00"},
		{"America/New_York", "2027-03-01T05:00:00Z", "80.00"},
		{"America/New_York", "2027-04-01T03:59:59Z", "80.00"},
		{"America/New_York", "2027-04-01T04:00:00Z", "100.00"},
	} {
		h.SetBusinessTimeZone(t, x.zone)
		at, err := time.Parse(time.RFC3339, x.at)
		if err != nil {
			t.Fatal(err)
		}
		got, err := catalog.ResolvePrices(context.Background(), contracts.PriceRequest{Currency: "NOK", At: at, Lines: []contracts.PriceLine{{VariantID: v.variantID, Quantity: "1"}}})
		if err != nil || *got[0].Net != x.want {
			t.Errorf("%s in %s = %v, %v; want %s", x.at, x.zone, *got[0].Net, err, x.want)
		}
	}
}

// A percentage follows the list price at the instant, its campaign included.
func TestResolvePrices_PercentageOfTheCampaignPrice(t *testing.T) {
	t.Parallel()
	h, c := priceListHarness(t)
	v := insertVariant(t, h, "Kaffe", nil, map[string]string{"NOK": "100"})
	start := time.Date(2027, 2, 15, 12, 0, 0, 0, time.UTC)
	h.Exec(t, `INSERT INTO products.product_prices (variant_id, currency, amount, valid_from) VALUES ($1, 'NOK', 50, $2)`, v.variantID, start)
	l := createList(t, c, "Alle", "NOK", "everyone", false)
	addRow(t, c, l.Id, map[string]any{"target": "all", "percent": 10})
	catalog := products.Module().Products(h.Deps())
	for at, want := range map[time.Time]string{start.Add(-time.Second): "90.00", start: "45.00"} {
		got, err := catalog.ResolvePrices(context.Background(), contracts.PriceRequest{Currency: "NOK", At: at, Lines: []contracts.PriceLine{{VariantID: v.variantID, Quantity: "1"}}})
		if err != nil || *got[0].Net != want || *got[0].Percent != "10.00" {
			t.Errorf("at %s: %+v, %v; want %s", at, got, err, want)
		}
	}
}

// A rate that is unknown — Invoices off, or the tax category unmapped — leaves
// lists including VAT out; an archived list and a row with a packaging, which
// a later release writes, price nothing.
func TestResolvePrices_WhatIsLeftOut(t *testing.T) {
	t.Parallel()
	for name, opts := range map[string][]modtest.Option{"Invoices off": nil, "no VAT code": {modtest.WithSalesTax(fakeSalesTax{})}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h, c := priceListHarness(t, opts...)
			v := insertVariant(t, h, "Kaffe", nil, map[string]string{"NOK": "100"})
			shop := createList(t, c, "Butikk", "NOK", "everyone", true)
			addRow(t, c, shop.Id, map[string]any{"target": "variant", "variantId": v.variantID, "amount": 50})
			archived := createList(t, c, "Arkivert", "NOK", "everyone", false)
			addRow(t, c, archived.Id, map[string]any{"target": "variant", "variantId": v.variantID, "amount": 1})
			call(t, c, http.MethodPost, listPath(archived.Id, "archive"), map[string]any{"expectedRevision": 1}, http.StatusOK, nil)
			boxes := createList(t, c, "Esker", "NOK", "everyone", false)
			packaging := modtest.One[int32](t, h, `INSERT INTO products.variant_packagings (variant_id, name, kind, quantity, sort_order, created_at, updated_at)
				VALUES ($1, 'Eske', 'case', 15, 0, now(), now()) RETURNING id`, v.variantID)
			h.Exec(t, `INSERT INTO products.price_list_rows (price_list_id, target, variant_id, packaging_id, amount, updated_at, updated_by)
				VALUES ($1, 'variant', $2, $3, 2, now(), $4)`, boxes.Id, v.variantID, packaging, uuid.New())

			var got priceCheckJSON
			call(t, c, http.MethodGet, fmt.Sprintf("/api/v1/products/price-check?variantId=%d&currency=NOK", v.variantID), nil, http.StatusOK, &got)
			if got.Price.String() != "100 list" || !slices.Equal(got.SkippedPriceLists, []string{"Butikk"}) || got.VatRatePercent != nil || got.Quantity != 1 {
				t.Errorf("price %s, skipped %v, rate %v; want the list price with Butikk skipped", got.Price, got.SkippedPriceLists, got.VatRatePercent)
			}
			rate := "25"
			answers, err := products.Module().Products(h.Deps()).ResolvePrices(context.Background(), contracts.PriceRequest{Currency: "NOK", At: h.Now(),
				Lines: []contracts.PriceLine{{VariantID: v.variantID, Quantity: "1"}, {VariantID: v.variantID, Quantity: "1", VATRatePercent: &rate}}})
			if err != nil || answers[0].Skipped != contracts.PriceSkippedVATRateUnknown || *answers[0].Net != "100.00" || answers[1].Skipped != "" || *answers[1].Net != "40.00" {
				t.Errorf("answers %+v, %v; want the first skipped and the second 40.00", answers, err)
			}
			var page struct {
				Data []priceRowJSON `json:"data"`
			}
			if call(t, c, http.MethodGet, listPath(boxes.Id, "rows"), nil, http.StatusOK, &page); len(page.Data) != 0 {
				t.Errorf("the packaging's row is listed: %+v", page.Data)
			}
		})
	}
}

// The price check judges today as now, another day at noon, in the business
// time zone.
func TestPriceCheck_Day(t *testing.T) {
	t.Parallel()
	h, c := priceListHarness(t)
	h.SetBusinessTimeZone(t, "Pacific/Auckland")
	v := insertVariant(t, h, "Kaffe", nil, map[string]string{"NOK": "100"})
	today := h.Now().In(mustZone(t, "Pacific/Auckland")).Format(time.DateOnly)
	// A campaign that began this second: now is in it, and so is every later
	// noon.
	h.Exec(t, `INSERT INTO products.product_prices (variant_id, currency, amount, valid_from) VALUES ($1, 'NOK', 50, $2)`, v.variantID, h.Now())
	path := fmt.Sprintf("/api/v1/products/price-check?variantId=%d&currency=NOK", v.variantID)
	yesterday := h.Now().In(mustZone(t, "Pacific/Auckland")).AddDate(0, 0, -1).Format(time.DateOnly)
	for query, want := range map[string][2]string{"": {today, "50 list"}, "&day=" + today: {today, "50 list"}, "&day=" + yesterday: {yesterday, "100 list"}, "&day=2099-06-01": {"2099-06-01", "50 list"}} {
		var got priceCheckJSON
		call(t, c, http.MethodGet, path+query, nil, http.StatusOK, &got)
		if got.Day != want[0] || got.Price.String() != want[1] {
			t.Errorf("%q: %s on %s, want %s on %s", query, got.Price, got.Day, want[1], want[0])
		}
	}
	refuseField(t, c, http.MethodGet, path+"&quantity=-1", nil, "quantity")
	refuseField(t, c, http.MethodGet, path+"&quantity=1.0001", nil, "quantity")
	refuseField(t, c, http.MethodGet, path+"&customerId=999", nil, "customerId")
	refuseField(t, c, http.MethodGet, fmt.Sprintf("/api/v1/products/price-check?variantId=%d&currency=x", v.variantID), nil, "currency")
	call(t, c, http.MethodGet, "/api/v1/products/price-check?variantId=999999&currency=NOK", nil, http.StatusNotFound, nil)
}

func mustZone(t *testing.T, name string) *time.Location {
	t.Helper()
	zone, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return zone
}

// A document of 500 lines takes the queries one line does (PU13).
func TestResolvePrices_FixedNumberOfQueries(t *testing.T) {
	t.Parallel()
	spans := tracetest.NewSpanRecorder()
	h, c := priceListHarness(t, modtest.WithSpanRecorder(spans))
	category := insertCategory(t, h, "Drikke", nil)
	l := createList(t, c, "Alle", "NOK", "everyone", false)
	addRow(t, c, l.Id, map[string]any{"target": "category", "categoryId": category, "percent": 10})
	product := insertVariant(t, h, "Kaffe", &category, nil)
	h.Exec(t, `INSERT INTO products.product_variants (product_id, sku, unit, option_values, created_at, updated_at)
		SELECT $1, 'MANY-' || n, 'stk', '{}', now(), now() FROM generate_series(1, 500) n`, product.productID)
	h.Exec(t, `INSERT INTO products.product_prices (variant_id, currency, amount) SELECT id, 'NOK', 100 FROM products.product_variants WHERE sku LIKE 'MANY-%'`)
	first := modtest.One[int32](t, h, `SELECT min(id) FROM products.product_variants WHERE sku LIKE 'MANY-%'`)

	// A query is traced only under a span.
	tracer := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans)).Tracer("test")
	catalog := products.Module().Products(h.Deps())
	queries := func(lines int) int {
		t.Helper()
		req := contracts.PriceRequest{Currency: "NOK", At: h.Now()}
		for i := range lines {
			req.Lines = append(req.Lines, contracts.PriceLine{VariantID: first + int32(i), Quantity: "1"})
		}
		before := countQueries(spans.Ended())
		ctx, span := tracer.Start(context.Background(), "document")
		got, err := catalog.ResolvePrices(ctx, req)
		span.End()
		if err != nil {
			t.Fatal(err)
		}
		for i, p := range got {
			if p.Net == nil || *p.Net != "90.00" {
				t.Fatalf("line %d of %d: %+v, want 90.00", i, lines, p)
			}
		}
		return countQueries(spans.Ended()) - before
	}
	queries(1) // the first prepares its statements
	one, many := queries(1), queries(500)
	if one == 0 || one != many {
		t.Errorf("%d queries for one line and %d for 500, want the same and more than none", one, many)
	}
}

// countQueries counts the spans of statements run, leaving out the pool's own
// and a statement's first preparation.
func countQueries(spans []sdktrace.ReadOnlySpan) int {
	n := 0
	for _, s := range spans {
		if strings.HasPrefix(s.Name(), "query ") {
			n++
		}
	}
	return n
}

// TestResolverRows_ReadsNoListWhole is the plan of the resolver's rows query as
// the server sends it — the statement pgx prepared, planned for its parameters
// and generically — over three lists of 20,000 rows of other variants: each of
// the query's three ways in has an index, so no list is read whole.
func TestResolverRows_ReadsNoListWhole(t *testing.T) {
	t.Parallel()
	h, c := priceListHarness(t, modtest.WithPoolMaxConns(1))
	category := insertCategory(t, h, "Drikke", nil)
	v := insertVariant(t, h, "Kaffe", &category, map[string]string{"NOK": "100"})
	h.Exec(t, `INSERT INTO products.product_variants (product_id, sku, unit, option_values, created_at, updated_at)
		SELECT $1, 'OTHER-' || n, 'stk', '{}', now(), now() FROM generate_series(1, 20000) n`, v.productID)
	h.Exec(t, `INSERT INTO products.price_lists (name, currency, audience, created_at, created_by, updated_at, updated_by)
		SELECT 'Liste ' || n, 'NOK', 'everyone', now(), $1, now(), $1 FROM generate_series(1, 3) n`, uuid.New())
	for n := range 3 {
		h.Exec(t, `INSERT INTO products.price_list_rows (price_list_id, target, variant_id, amount, updated_at, updated_by)
			SELECT l.id, 'variant', v.id, 90, now(), $1 FROM products.price_lists l CROSS JOIN products.product_variants v
			WHERE l.name = $2 AND v.sku LIKE 'OTHER-%'`, uuid.New(), fmt.Sprintf("Liste %d", n+1))
	}
	h.Exec(t, `ANALYZE products.price_list_rows`)
	h.Exec(t, `ANALYZE products.price_lists`)
	l := createList(t, c, "Prosent", "NOK", "everyone", false)
	addRow(t, c, l.Id, map[string]any{"target": "all", "percent": 10})

	ctx := context.Background()
	got, err := products.Module().Products(h.Deps()).ResolvePrices(ctx, contracts.PriceRequest{Currency: "NOK", At: h.Now(), Lines: []contracts.PriceLine{{VariantID: v.variantID, Quantity: "1"}}})
	if err != nil || *got[0].Net != "90.00" {
		t.Fatalf("%+v, %v; want 90.00", got, err)
	}
	// The pool's one connection holds the statement just run.
	var name string
	if err := h.Pool().QueryRow(ctx, `SELECT name FROM pg_prepared_statements WHERE statement LIKE '-- name: ResolverRows %'`).Scan(&name); err != nil {
		t.Fatalf("the resolver's prepared statement: %v", err)
	}
	listIDs := modtest.One[string](t, h, `SELECT array_agg(id)::text FROM products.price_lists`)
	for _, mode := range []string{"force_custom_plan", "force_generic_plan"} {
		if _, err := h.Pool().Exec(ctx, `SET plan_cache_mode = `+mode); err != nil {
			t.Fatal(err)
		}
		rows, err := h.Pool().Query(ctx, fmt.Sprintf(`EXPLAIN (ANALYZE, BUFFERS) EXECUTE %q('%s', ARRAY[%d], ARRAY[%d], DATE '2027-02-15')`, name, listIDs, v.variantID, category), pgx.QueryExecModeSimpleProtocol)
		if err != nil {
			t.Fatal(err)
		}
		plan, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		text := strings.Join(plan, "\n")
		t.Logf("%s\n%s", mode, text)
		if !strings.Contains(text, "ix_price_list_rows_all") || strings.Contains(text, "ix_price_list_rows_list") || strings.Contains(text, "Seq Scan on price_list_rows") {
			t.Errorf("%s reads whole lists:\n%s", mode, text)
		}
	}
}
