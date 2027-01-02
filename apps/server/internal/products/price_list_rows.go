package products

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/vantigo-io/vantigo/server/internal/apicommon"
	"github.com/vantigo-io/vantigo/server/internal/db"
	"github.com/vantigo-io/vantigo/server/internal/products/gen"
	"github.com/vantigo-io/vantigo/server/internal/products/store"
)

// This file is a price list's rows (pricing and units design PU5-PU7): a price
// of a variant, or a percentage off the list price for a variant, a category
// with its subcategories or the whole catalog, each from a quantity and in a
// period of whole days.
//
// Rows of one list, target and from-quantity are a step: at most one undated
// row, and dated rows that share no day. Every write checks that and writes
// under the list's row lock, which every other write of the list takes too, so
// two writers cannot both find the step free.

// The decimals of a row's values, refused beyond (PU5).
const (
	amountPlaces  = 4 // numeric(18,4)
	percentPlaces = 2 // numeric(5,2)

	invalidPriceListRowTitle = "Invalid price list row"
)

// maxRowAmount is the largest amount a row takes: fourteen digits, which a JSON
// number carries exactly.
var maxRowAmount, _ = new(big.Rat).SetString("9999999999.9999")

// The foreign keys a row's insert can find broken: what it prices was deleted
// after it was looked up.
const (
	rowVariantKey  = "price_list_rows_variant_id_fkey"
	rowCategoryKey = "price_list_rows_category_id_fkey"
)

// parsedRow is a validated row without its target.
type parsedRow struct {
	minQuantity, amount, percent pgtype.Numeric
	validFrom, validTo           pgtype.Date
}

// exactDecimal is a JSON number as the exact decimal it was written as — its
// shortest round-tripping text read by big.Rat — or why it cannot be one: below
// 0, above the largest, or with more decimals than the column keeps, which are
// refused and never rounded.
func exactDecimal(field string, v float64, places int, largest *big.Rat) (*big.Rat, string) {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return nil, fmt.Sprintf("'%s' must be a number.", field)
	}
	text := strconv.FormatFloat(v, 'f', -1, 64)
	if _, decimals, ok := strings.Cut(text, "."); ok && len(decimals) > places {
		return nil, fmt.Sprintf("'%s' must have at most %d decimals.", field, places)
	}
	r, ok := new(big.Rat).SetString(text)
	if !ok {
		return nil, fmt.Sprintf("'%s' must be a number.", field)
	}
	if r.Sign() < 0 {
		return nil, fmt.Sprintf("'%s' must be 0 or more.", field)
	}
	if r.Cmp(largest) > 0 {
		return nil, fmt.Sprintf("'%s' must be at most %s.", field, strings.TrimSuffix(strings.TrimRight(largest.FloatString(places), "0"), "."))
	}
	return r, ""
}

// numericFromDecimal is an exact decimal as a column's value.
func numericFromDecimal(v *big.Rat, places int) (pgtype.Numeric, error) {
	var n pgtype.Numeric
	if err := n.Scan(v.FloatString(places)); err != nil {
		return pgtype.Numeric{}, fmt.Errorf("products: %s is not a storable decimal: %w", v.FloatString(places), err)
	}
	return n, nil
}

// parseRow validates what a create and an update of a row share, writing field
// errors into errs.
func parseRow(target string, minQuantity, amount, percent *float64, from, to *openapi_types.Date, errs map[string][]string) (parsedRow, error) {
	var out parsedRow
	quantity := new(big.Rat)
	values := []struct {
		field   string
		v       *float64
		places  int
		largest *big.Rat
		dst     *pgtype.Numeric
	}{
		{"amount", amount, amountPlaces, maxRowAmount, &out.amount},
		{"percent", percent, percentPlaces, hundred, &out.percent},
	}
	if minQuantity != nil {
		r, msg := exactDecimal("minQuantity", *minQuantity, packagingQuantityPlaces, maxPackagingQuantity)
		if msg != "" {
			errs["minQuantity"] = []string{msg}
		} else {
			quantity = r
		}
	}
	var err error
	if out.minQuantity, err = numericFromDecimal(quantity, packagingQuantityPlaces); err != nil {
		return out, err
	}
	for _, f := range values {
		if f.v == nil {
			continue
		}
		r, msg := exactDecimal(f.field, *f.v, f.places, f.largest)
		if msg != "" {
			errs[f.field] = []string{msg}
			continue
		}
		if *f.dst, err = numericFromDecimal(r, f.places); err != nil {
			return out, err
		}
	}
	switch {
	case (amount == nil) == (percent == nil):
		errs["amount"] = []string{"Give either 'amount' or 'percent'."}
	case amount != nil && target != targetVariant:
		errs["amount"] = []string{"Only a variant has an 'amount'. Give a 'percent' for a category or the whole catalog."}
	}
	out.validFrom, out.validTo = pgDay(from), pgDay(to)
	if from != nil && to != nil && to.Before(from.Time) {
		errs["validTo"] = []string{"'validTo' must be the same day as 'validFrom' or later."}
	}
	return out, nil
}

func pgDay(d *openapi_types.Date) pgtype.Date {
	if d == nil {
		return pgtype.Date{}
	}
	return pgtype.Date{Time: d.Time, Valid: true}
}

func wireDay(d pgtype.Date) *openapi_types.Date {
	if !d.Valid {
		return nil
	}
	return &openapi_types.Date{Time: d.Time}
}

// rowTarget is what a row prices, for the overlap check.
type rowTarget struct {
	listID                int32
	target                string
	variantID, categoryID *int32
	exceptID              int32
}

// checkStep refuses a row that another of its step shares a day with.
func checkStep(ctx context.Context, txq *store.Queries, t rowTarget, row parsedRow) error {
	overlaps, err := txq.PriceListRowOverlaps(ctx, store.PriceListRowOverlapsParams{
		PriceListID: t.listID, Target: t.target, VariantID: t.variantID, CategoryID: t.categoryID,
		MinQuantity: row.minQuantity, ExceptID: t.exceptID, ValidFrom: row.validFrom, ValidTo: row.validTo,
	})
	if err != nil {
		return fmt.Errorf("products: check price list row: %w", err)
	}
	if overlaps {
		return priceListConflict(codePriceOverlap, "Overlapping price",
			"The list already has a row for this from the same quantity in the same period. Change that one, or choose other dates.")
	}
	return nil
}

// rowFilter is which rows priceListRowResponses reads.
type rowFilter struct {
	params    store.ListPriceListRowsParams
	currency  string
	listPrice bool
}

// priceListRowResponses is a page of a list's rows on the wire, each variant's
// with its list price now when the caller may see list prices.
func (s *server) priceListRowResponses(ctx context.Context, q *store.Queries, f rowFilter) ([]gen.PriceListRowResponse, error) {
	rows, err := q.ListPriceListRows(ctx, f.params)
	if err != nil {
		return nil, fmt.Errorf("products: list price list rows: %w", err)
	}
	out := make([]gen.PriceListRowResponse, 0, len(rows))
	for _, r := range rows {
		out = append(out, priceListRowResponse(r.ProductsPriceListRow, r.Sku, r.Unit, r.ProductID, r.ProductName, r.CategoryName))
	}
	if !f.listPrice {
		return out, nil
	}
	return out, s.fillListPrices(ctx, q, out, func(int) string { return f.currency })
}

// fillListPrices sets the list price now of every variant row, each in its own
// list's currency, in one query.
func (s *server) fillListPrices(ctx context.Context, q *store.Queries, rows []gen.PriceListRowResponse, currency func(i int) string) error {
	var ids []int32
	for _, r := range rows {
		if r.VariantId != nil {
			ids = append(ids, *r.VariantId)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	prices, err := q.ListPricesByVariantIDs(ctx, addedIDs(ids, nil))
	if err != nil {
		return fmt.Errorf("products: list prices: %w", err)
	}
	byVariant := map[int32][]store.ProductsProductPrice{}
	for _, p := range prices {
		byVariant[p.VariantID] = append(byVariant[p.VariantID], p)
	}
	now := s.deps.Clock()
	for i := range rows {
		if rows[i].VariantId == nil {
			continue
		}
		if p := effectivePriceRow(byVariant[*rows[i].VariantId], currency(i), now); p != nil {
			rows[i].ListPrice = floatPtrFromNumeric(p.Amount)
		}
	}
	return nil
}

func priceListRowResponse(r store.ProductsPriceListRow, sku, unit *string, productID *int32, productName, categoryName *string) gen.PriceListRowResponse {
	return gen.PriceListRowResponse{
		Id: r.ID, PriceListId: r.PriceListID, Target: gen.PriceListRowResponseTarget(r.Target),
		VariantId: r.VariantID, ProductId: productID, ProductName: productName, Sku: sku, Unit: unit,
		CategoryId: r.CategoryID, CategoryName: categoryName, MinQuantity: floatFromNumeric(r.MinQuantity),
		Amount: floatPtrFromNumeric(r.Amount), Percent: floatPtrFromNumeric(r.Percent),
		ValidFrom: wireDay(r.ValidFrom), ValidTo: wireDay(r.ValidTo), Revision: r.Revision, UpdatedAt: r.UpdatedAt,
	}
}

// oneRow is a row just written, as its list shows it.
func (s *server) oneRow(ctx context.Context, list store.ProductsPriceList, rowID int32) (gen.PriceListRowResponse, error) {
	rows, err := s.priceListRowResponses(ctx, store.New(s.deps.Pool), rowFilter{
		params: store.ListPriceListRowsParams{PriceListID: list.ID, RowID: &rowID, PageSize: 1}, currency: list.Currency, listPrice: s.hasPermission(ctx, pricingView),
	})
	if err != nil {
		return gen.PriceListRowResponse{}, err
	}
	if len(rows) == 0 {
		return gen.PriceListRowResponse{}, fmt.Errorf("products: price list row %d is gone after it was written", rowID)
	}
	return rows[0], nil
}

// GetProductsPriceListsByIdRows List a price list's rows
// (GET /api/v1/products/price-lists/{id}/rows)
func (s *server) GetProductsPriceListsByIdRows(ctx context.Context, req gen.GetProductsPriceListsByIdRowsRequestObject) (gen.GetProductsPriceListsByIdRowsResponseObject, error) {
	errs := map[string][]string{}
	page, size, offset := priceListPage(req.Params.Page, req.Params.PageSize, errs)
	params := store.ListPriceListRowsParams{PriceListID: req.Id, PageSize: size, RowOffset: offset}
	params.SearchPattern, params.SearchExact = searchPatterns(req.Params.Search)
	if req.Params.Target != nil {
		target := string(*req.Params.Target)
		if !req.Params.Target.Valid() {
			errs["target"] = []string{"'target' must be 'variant', 'category' or 'all'."}
		}
		params.Target = &target
	}
	if len(errs) > 0 {
		return gen.GetProductsPriceListsByIdRows400ApplicationProblemPlusJSONResponse(apicommon.ValidationProblem("Invalid query parameters", errs)), nil
	}
	q := store.New(s.deps.Pool)
	list, err := q.GetPriceList(ctx, req.Id)
	if errors.Is(err, pgx.ErrNoRows) {
		return gen.GetProductsPriceListsByIdRows404Response{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("products: get price list: %w", err)
	}
	total, err := q.CountPriceListRowsMatching(ctx, store.CountPriceListRowsMatchingParams{
		PriceListID: req.Id, Target: params.Target, SearchPattern: params.SearchPattern, SearchExact: params.SearchExact,
	})
	if err != nil {
		return nil, fmt.Errorf("products: count price list rows: %w", err)
	}
	data, err := s.priceListRowResponses(ctx, q, rowFilter{params: params, currency: list.Currency, listPrice: s.hasPermission(ctx, pricingView)})
	if err != nil {
		return nil, err
	}
	return gen.GetProductsPriceListsByIdRows200JSONResponse{Data: data, Pagination: apicommon.Pagination(page, size, int32(total))}, nil
}

// validateRowTarget checks that the id the target names, and no other, is
// given.
func validateRowTarget(body gen.PriceListRowRequest, errs map[string][]string) {
	if !body.Target.Valid() {
		errs["target"] = []string{fmt.Sprintf("'target' must be 'variant', 'category' or 'all', but was '%s'.", body.Target)}
		return
	}
	for _, f := range []struct {
		field, target string
		id            *int32
	}{{"variantId", targetVariant, body.VariantId}, {"categoryId", targetCategory, body.CategoryId}} {
		switch given, wanted := f.id != nil, string(body.Target) == f.target; {
		case wanted && !given:
			errs[f.field] = []string{fmt.Sprintf("'%s' is required with target '%s'.", f.field, f.target)}
		case given && !wanted:
			errs[f.field] = []string{fmt.Sprintf("'%s' goes with target '%s' only.", f.field, f.target)}
		}
	}
}

// PostProductsPriceListsByIdRows Add a row to a price list
// (POST /api/v1/products/price-lists/{id}/rows)
func (s *server) PostProductsPriceListsByIdRows(ctx context.Context, req gen.PostProductsPriceListsByIdRowsRequestObject) (gen.PostProductsPriceListsByIdRowsResponseObject, error) {
	body := *req.Body
	errs := map[string][]string{}
	validateRowTarget(body, errs)
	row, err := parseRow(string(body.Target), body.MinQuantity, body.Amount, body.Percent, body.ValidFrom, body.ValidTo, errs)
	if err != nil {
		return nil, err
	}
	if len(errs) > 0 {
		return gen.PostProductsPriceListsByIdRows400ApplicationProblemPlusJSONResponse(apicommon.ValidationProblem(invalidPriceListRowTitle, errs)), nil
	}

	w := s.priceListWriter(ctx)
	var list store.ProductsPriceList
	var rowID int32
	err = db.WithTx(ctx, s.deps.Pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		txq := store.New(tx)
		var err error
		if list, err = lockPriceList(ctx, txq, req.Id); err != nil {
			return err
		}
		count, err := txq.CountPriceListRows(ctx, list.ID)
		if err != nil {
			return fmt.Errorf("products: count price list rows: %w", err)
		}
		if count >= maxPriceListRows {
			return priceListConflict(codeTooManyPriceListRows, "Too many rows", fmt.Sprintf("A price list has at most %d rows.", maxPriceListRows))
		}
		target := rowTarget{listID: list.ID, target: string(body.Target), variantID: body.VariantId, categoryID: body.CategoryId}
		if err := checkStep(ctx, txq, target, row); err != nil {
			return err
		}
		rowID, err = txq.InsertPriceListRow(ctx, store.InsertPriceListRowParams{
			PriceListID: list.ID, Target: string(body.Target), VariantID: body.VariantId, CategoryID: body.CategoryId,
			MinQuantity: row.minQuantity, Amount: row.amount, Percent: row.percent, ValidFrom: row.validFrom, ValidTo: row.validTo,
			Now: w.now, By: w.by,
		})
		switch {
		case db.IsForeignKeyViolation(err, rowVariantKey):
			return invalidPriceList("variantId", fmt.Sprintf("Variant %d does not exist.", *body.VariantId))
		case db.IsForeignKeyViolation(err, rowCategoryKey):
			return invalidPriceList("categoryId", fmt.Sprintf("Category %d does not exist.", *body.CategoryId))
		case err != nil:
			return fmt.Errorf("products: add price list row: %w", err)
		}
		return nil
	})
	refused, err := refusalOf(err)
	switch {
	case err != nil:
		return nil, err
	case refused == nil:
	case refused.notFound:
		return gen.PostProductsPriceListsByIdRows404Response{}, nil
	case refused.errs != nil:
		return gen.PostProductsPriceListsByIdRows400ApplicationProblemPlusJSONResponse(apicommon.ValidationProblem(invalidPriceListRowTitle, refused.errs)), nil
	default:
		return gen.PostProductsPriceListsByIdRows409ApplicationProblemPlusJSONResponse(*refused.problem), nil
	}
	out, err := s.oneRow(ctx, list, rowID)
	if err != nil {
		return nil, err
	}
	return gen.PostProductsPriceListsByIdRows201JSONResponse(out), nil
}

// PutProductsPriceListsByIdRowsByRowId Update a row of a price list
// (PUT /api/v1/products/price-lists/{id}/rows/{rowId})
//
// Everything but what the row prices is replaced; a row for something else is
// another row.
func (s *server) PutProductsPriceListsByIdRowsByRowId(ctx context.Context, req gen.PutProductsPriceListsByIdRowsByRowIdRequestObject) (gen.PutProductsPriceListsByIdRowsByRowIdResponseObject, error) {
	body := *req.Body
	w := s.priceListWriter(ctx)
	var list store.ProductsPriceList
	err := db.WithTx(ctx, s.deps.Pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		txq := store.New(tx)
		var err error
		if list, err = lockPriceList(ctx, txq, req.Id); err != nil {
			return err
		}
		current, err := txq.GetPriceListRow(ctx, store.GetPriceListRowParams{ID: req.RowId, PriceListID: list.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return errPriceListNotFound
		}
		if err != nil {
			return fmt.Errorf("products: get price list row: %w", err)
		}
		errs := map[string][]string{}
		row, err := parseRow(current.Target, body.MinQuantity, body.Amount, body.Percent, body.ValidFrom, body.ValidTo, errs)
		if err != nil {
			return err
		}
		if len(errs) > 0 {
			return &priceListRefusal{errs: errs}
		}
		if body.ExpectedRevision != current.Revision {
			return revisionConflict()
		}
		target := rowTarget{listID: list.ID, target: current.Target, variantID: current.VariantID, categoryID: current.CategoryID, exceptID: current.ID}
		if err := checkStep(ctx, txq, target, row); err != nil {
			return err
		}
		if err := txq.UpdatePriceListRow(ctx, store.UpdatePriceListRowParams{
			ID: current.ID, MinQuantity: row.minQuantity, Amount: row.amount, Percent: row.percent,
			ValidFrom: row.validFrom, ValidTo: row.validTo, Now: w.now, By: w.by,
		}); err != nil {
			return fmt.Errorf("products: update price list row: %w", err)
		}
		return nil
	})
	refused, err := refusalOf(err)
	switch {
	case err != nil:
		return nil, err
	case refused == nil:
	case refused.notFound:
		return gen.PutProductsPriceListsByIdRowsByRowId404Response{}, nil
	case refused.errs != nil:
		return gen.PutProductsPriceListsByIdRowsByRowId400ApplicationProblemPlusJSONResponse(apicommon.ValidationProblem(invalidPriceListRowTitle, refused.errs)), nil
	default:
		return gen.PutProductsPriceListsByIdRowsByRowId409ApplicationProblemPlusJSONResponse(*refused.problem), nil
	}
	out, err := s.oneRow(ctx, list, req.RowId)
	if err != nil {
		return nil, err
	}
	return gen.PutProductsPriceListsByIdRowsByRowId200JSONResponse(out), nil
}

// DeleteProductsPriceListsByIdRowsByRowId Remove a row from a price list
// (DELETE /api/v1/products/price-lists/{id}/rows/{rowId})
func (s *server) DeleteProductsPriceListsByIdRowsByRowId(ctx context.Context, req gen.DeleteProductsPriceListsByIdRowsByRowIdRequestObject) (gen.DeleteProductsPriceListsByIdRowsByRowIdResponseObject, error) {
	err := db.WithTx(ctx, s.deps.Pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		txq := store.New(tx)
		if _, err := lockPriceList(ctx, txq, req.Id); err != nil {
			return err
		}
		deleted, err := txq.DeletePriceListRow(ctx, store.DeletePriceListRowParams{ID: req.RowId, PriceListID: req.Id})
		if err != nil {
			return fmt.Errorf("products: delete price list row: %w", err)
		}
		if deleted == 0 {
			return errPriceListNotFound
		}
		return nil
	})
	refused, err := refusalOf(err)
	if err != nil {
		return nil, err
	}
	if refused != nil {
		return gen.DeleteProductsPriceListsByIdRowsByRowId404Response{}, nil
	}
	return gen.DeleteProductsPriceListsByIdRowsByRowId204Response{}, nil
}

// GetProductsByIdVariantsByVariantIdPriceListRows List a variant's own rows across price lists
// (GET /api/v1/products/{id}/variants/{variantId}/price-list-rows)
func (s *server) GetProductsByIdVariantsByVariantIdPriceListRows(ctx context.Context, req gen.GetProductsByIdVariantsByVariantIdPriceListRowsRequestObject) (gen.GetProductsByIdVariantsByVariantIdPriceListRowsResponseObject, error) {
	q := store.New(s.deps.Pool)
	if _, err := q.GetVariantByProductAndID(ctx, store.GetVariantByProductAndIDParams{ID: req.VariantId, ProductID: req.Id}); errors.Is(err, pgx.ErrNoRows) {
		return gen.GetProductsByIdVariantsByVariantIdPriceListRows404Response{}, nil
	} else if err != nil {
		return nil, fmt.Errorf("products: get variant: %w", err)
	}
	found, err := q.ListVariantPriceListRows(ctx, req.VariantId)
	if err != nil {
		return nil, fmt.Errorf("products: list a variant's price list rows: %w", err)
	}
	rows := make([]gen.PriceListRowResponse, len(found))
	for i, r := range found {
		rows[i] = priceListRowResponse(r.ProductsPriceListRow, &r.Sku, &r.Unit, &r.ProductID, &r.ProductName, nil)
	}
	if s.hasPermission(ctx, pricingView) {
		if err := s.fillListPrices(ctx, q, rows, func(i int) string { return found[i].ProductsPriceList.Currency }); err != nil {
			return nil, err
		}
	}
	out := make(gen.GetProductsByIdVariantsByVariantIdPriceListRows200JSONResponse, 0, len(found))
	for i, r := range found {
		l := r.ProductsPriceList
		out = append(out, gen.VariantPriceListRowResponse{
			PriceListId: l.ID, PriceListName: l.Name, Currency: l.Currency, Audience: gen.VariantPriceListRowResponseAudience(l.Audience),
			PricesIncludeVat: l.PricesIncludeVat, Row: rows[i],
		})
	}
	return out, nil
}
