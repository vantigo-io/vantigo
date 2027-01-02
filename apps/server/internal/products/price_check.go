package products

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/vantigo-io/vantigo/server/internal/apicommon"
	"github.com/vantigo-io/vantigo/server/internal/products/gen"
	"github.com/vantigo-io/vantigo/server/internal/products/store"
)

// checkedHour is the hour of a day other than today the price check judges
// the list price at, in the business time zone. Price list rows are judged on
// the day itself. Noon, because midnight does not exist on every day of every
// zone.
const checkedHour = 12

// GetProductsPriceCheck Check what a variant costs a customer, a quantity and a day
// (GET /api/v1/products/price-check)
//
// It answers by the resolver the catalog's ResolvePrices answers by, with every
// list's answer beside the one that applies. The VAT rate of a list including
// VAT is Invoices' for the product's tax category that day; with Invoices off,
// or the category unmapped, such lists are left out and named.
func (s *server) GetProductsPriceCheck(ctx context.Context, req gen.GetProductsPriceCheckRequestObject) (gen.GetProductsPriceCheckResponseObject, error) {
	p := req.Params
	errs := map[string][]string{}
	currency, msg := validateCurrency(p.Currency)
	if msg != "" {
		errs["currency"] = []string{msg}
	}
	quantity := big.NewRat(1, 1)
	if p.Quantity != nil {
		r, msg := exactDecimal("quantity", *p.Quantity, packagingQuantityPlaces, maxPackagingQuantity)
		if msg != "" {
			errs["quantity"] = []string{msg}
		} else {
			quantity = r
		}
	}
	if len(errs) > 0 {
		return gen.GetProductsPriceCheck400ApplicationProblemPlusJSONResponse(apicommon.ValidationProblem("Invalid query parameters", errs)), nil
	}

	// What a named customer pays says whom an agreement is with.
	var groupID *uuid.UUID
	if p.CustomerId != nil {
		if s.deps.Directory == nil {
			return gen.GetProductsPriceCheck503ApplicationProblemPlusJSONResponse(*customersUnavailable().problem), nil
		}
		if !s.maySeeCustomers(ctx) {
			return gen.GetProductsPriceCheck403JSONResponse(apicommon.ForbiddenBody()), nil
		}
		customer, err := s.deps.Directory.Customer(ctx, *p.CustomerId)
		if err != nil {
			return nil, fmt.Errorf("products: price check: customer: %w", err)
		}
		if customer == nil {
			return gen.GetProductsPriceCheck400ApplicationProblemPlusJSONResponse(apicommon.ValidationProblem("Invalid query parameters",
				map[string][]string{"customerId": {fmt.Sprintf("Customer %d does not exist.", *p.CustomerId)}})), nil
		}
		if customer.Group != nil {
			groupID = &customer.Group.ID
		}
	}

	q := store.New(s.deps.Pool)
	variant, err := q.CatalogVariant(ctx, p.VariantId)
	if errors.Is(err, pgx.ErrNoRows) {
		return gen.GetProductsPriceCheck404Response{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("products: price check: variant: %w", err)
	}
	at, day, err := s.checkedMoment(ctx, p.Day)
	if err != nil {
		return nil, err
	}
	rate, err := s.vatRate(ctx, variant.TaxCategoryID, at)
	if err != nil {
		return nil, err
	}
	resolved, err := resolveLines(ctx, q, priceQuery{CustomerID: p.CustomerId, GroupID: groupID, Currency: currency, At: at, Day: day},
		[]pricedLine{{VariantID: p.VariantId, Quantity: quantity, VATRate: rate}})
	if err != nil {
		return nil, err
	}

	r := resolved[0]
	out := gen.GetProductsPriceCheck200JSONResponse{
		VariantId: p.VariantId, Currency: currency, Quantity: wireDecimal(quantity, packagingQuantityPlaces), Day: openapi_types.Date{Time: day},
		Price: priceCheckStep(r.winner()), Lower: priceCheckStep(r.lower()),
		Steps: make([]gen.PriceCheckStep, 0, len(r.Answers)), SkippedPriceLists: append([]string{}, r.Skipped...),
	}
	if rate != nil {
		v := wireDecimal(rate, percentPlaces)
		out.VatRatePercent = &v
	}
	for i := range r.Answers {
		out.Steps = append(out.Steps, *priceCheckStep(&r.Answers[i]))
	}
	return out, nil
}

// checkedMoment is the moment and the business calendar day a price is checked
// on: now when day is left out or today, otherwise the day at checkedHour.
func (s *server) checkedMoment(ctx context.Context, day *openapi_types.Date) (time.Time, time.Time, error) {
	now := s.deps.Clock()
	today, err := s.deps.Calendar.Today(ctx, now)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("products: price check: today: %w", err)
	}
	if day == nil || day.Equal(today) {
		return now, today, nil
	}
	zone, err := s.deps.Calendar.Zone(ctx)
	if err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("products: price check: time zone: %w", err)
	}
	y, m, d := day.Date()
	return time.Date(y, m, d, checkedHour, 0, 0, 0, zone), time.Date(y, m, d, 0, 0, 0, 0, time.UTC), nil
}

// vatRate is the rate Invoices invoices the tax category at, nil when Invoices
// is off or maps the category to no code valid then.
func (s *server) vatRate(ctx context.Context, taxCategoryID int32, at time.Time) (*big.Rat, error) {
	if s.deps.SalesTax == nil {
		return nil, nil
	}
	codes, err := s.deps.SalesTax.ForTaxCategories(ctx, []int32{taxCategoryID}, at)
	if err != nil {
		return nil, fmt.Errorf("products: price check: VAT rate: %w", err)
	}
	code, ok := codes[taxCategoryID]
	if !ok {
		return nil, nil
	}
	rate, err := nonNegativeDecimal(code.RatePercent)
	if err != nil {
		return nil, fmt.Errorf("products: price check: VAT rate: %w", err)
	}
	return rate, nil
}

// priceCheckStep is an answer on the wire, nil for none.
func priceCheckStep(a *priceAnswer) *gen.PriceCheckStep {
	if a == nil {
		return nil
	}
	out := gen.PriceCheckStep{Tier: gen.PriceCheckStepTier(a.Tier), Net: wireDecimal(a.Net, includingNetPlaces), PriceListId: listIDPtr(a)}
	if a.ListID != 0 {
		out.PriceListName = &a.ListName
	}
	if a.MinQuantity != nil {
		v := wireDecimal(a.MinQuantity, packagingQuantityPlaces)
		out.MinQuantity = &v
	}
	if a.Percent != nil {
		v := wireDecimal(a.Percent, percentPlaces)
		out.Percent = &v
	}
	return &out
}

// wireDecimal is an exact decimal as the JSON number a response carries.
func wireDecimal(v *big.Rat, places int) float64 {
	f, _ := strconv.ParseFloat(v.FloatString(places), 64)
	return f
}
