package products

import (
	"context"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/vantigo-io/vantigo/server/internal/contracts"
	"github.com/vantigo-io/vantigo/server/internal/products/store"
)

// This file reads what resolve.go resolves from, in one round of batch queries
// whatever the number of lines (pricing and units design PU13), and answers
// the catalog's ResolvePrices with it.

// priceQuery is who buys, in what currency and when. Day is the business
// calendar day At falls on: a list's rows are judged on the day, the list
// price at the instant.
type priceQuery struct {
	CustomerID *int32
	GroupID    *uuid.UUID
	Currency   string
	At         time.Time
	Day        time.Time
}

// pricedLine is one line of a priceQuery.
type pricedLine struct {
	VariantID int32
	Quantity  *big.Rat
	VATRate   *big.Rat
}

// resolveLines answers every line's resolution, in order.
func resolveLines(ctx context.Context, q *store.Queries, pq priceQuery, lines []pricedLine) ([]resolution, error) {
	out := make([]resolution, len(lines))
	if len(lines) == 0 {
		return out, nil
	}
	currency := strings.ToUpper(strings.TrimSpace(pq.Currency))
	seen := map[int32]bool{}
	variantIDs := make([]int32, 0, len(lines))
	for _, l := range lines {
		if !seen[l.VariantID] {
			seen[l.VariantID] = true
			variantIDs = append(variantIDs, l.VariantID)
		}
	}

	priceRows, err := q.ListPricesByVariantIDs(ctx, variantIDs)
	if err != nil {
		return nil, fmt.Errorf("products: resolve prices: list prices: %w", err)
	}
	pricesByVariant := map[int32][]store.ProductsProductPrice{}
	for _, r := range priceRows {
		pricesByVariant[r.VariantID] = append(pricesByVariant[r.VariantID], r)
	}
	listPrices := make(map[int32]*big.Rat, len(variantIDs))
	for id, rows := range pricesByVariant {
		if row := effectivePriceRow(rows, currency, pq.At); row != nil {
			listPrices[id] = ratFromNumeric(row.Amount)
		}
	}

	listRows, err := q.ResolverLists(ctx, store.ResolverListsParams{CustomerID: pq.CustomerID, GroupID: pq.GroupID, Currency: currency})
	if err != nil {
		return nil, fmt.Errorf("products: resolve prices: lists: %w", err)
	}
	var index priceIndex
	paths := map[int32][]int32{}
	if len(listRows) > 0 {
		if index, paths, err = readPriceIndex(ctx, q, listRows, variantIDs, pq.Day); err != nil {
			return nil, err
		}
	}
	for i, l := range lines {
		out[i] = index.resolve(resolverLine{
			VariantID: l.VariantID, Categories: paths[l.VariantID], Quantity: l.Quantity,
			VATRate: l.VATRate, ListPrice: listPrices[l.VariantID],
		})
	}
	return out, nil
}

// readPriceIndex reads the lists' rows that may price the variants on day, and
// each variant's path of categories.
func readPriceIndex(ctx context.Context, q *store.Queries, listRows []store.ResolverListsRow, variantIDs []int32, day time.Time) (priceIndex, map[int32][]int32, error) {
	lists := make([]resolverList, len(listRows))
	listIDs := make([]int32, len(listRows))
	for i, l := range listRows {
		lists[i] = resolverList{ID: l.ID, Name: l.Name, Tier: l.Tier, IncludesVAT: l.PricesIncludeVat}
		listIDs[i] = l.ID
	}
	variants, err := q.ResolverVariants(ctx, variantIDs)
	if err != nil {
		return priceIndex{}, nil, fmt.Errorf("products: resolve prices: variants: %w", err)
	}
	categories, err := q.ListCategoryParents(ctx)
	if err != nil {
		return priceIndex{}, nil, fmt.Errorf("products: resolve prices: categories: %w", err)
	}
	parents := make(map[int32]*int32, len(categories))
	for _, c := range categories {
		parents[c.ID] = c.ParentID
	}
	paths := make(map[int32][]int32, len(variants))
	categorySet := map[int32]bool{}
	var categoryIDs []int32
	for _, v := range variants {
		paths[v.ID] = categoryPath(v.CategoryID, parents)
		for _, id := range paths[v.ID] {
			if !categorySet[id] {
				categorySet[id] = true
				categoryIDs = append(categoryIDs, id)
			}
		}
	}
	rows, err := q.ResolverRows(ctx, store.ResolverRowsParams{ListIds: listIDs, VariantIds: variantIDs, CategoryIds: categoryIDs, Day: pgtype.Date{Time: day, Valid: true}})
	if err != nil {
		return priceIndex{}, nil, fmt.Errorf("products: resolve prices: rows: %w", err)
	}
	out := make([]resolverRow, len(rows))
	for i, r := range rows {
		out[i] = resolverRow{
			ID: r.ID, ListID: r.PriceListID, Target: r.Target, MinQuantity: ratFromNumeric(r.MinQuantity),
			Amount: ratPtrFromNumeric(r.Amount), Percent: ratPtrFromNumeric(r.Percent), From: dayPtr(r.ValidFrom), To: dayPtr(r.ValidTo),
		}
		if r.VariantID != nil {
			out[i].VariantID = *r.VariantID
		}
		if r.CategoryID != nil {
			out[i].CategoryID = *r.CategoryID
		}
	}
	return newPriceIndex(lists, out, day), paths, nil
}

// effectivePriceRow is the variant's list price row in currency at a moment,
// by pricing.go's rule, nil when none applies.
func effectivePriceRow(rows []store.ProductsProductPrice, currency string, at time.Time) *store.ProductsProductPrice {
	prices := make([]productPrice, len(rows))
	for i, r := range rows {
		prices[i] = domainPriceFromRow(r)
	}
	price, ok := getEffectivePrice(prices, currency, at)
	if !ok {
		return nil
	}
	for i := range rows {
		if rows[i].ID == price.ID {
			return &rows[i]
		}
	}
	return nil
}

// ratPtrFromNumeric is ratFromNumeric with NULL as nil.
func ratPtrFromNumeric(n pgtype.Numeric) *big.Rat {
	if !n.Valid {
		return nil
	}
	return ratFromNumeric(n)
}

// dayPtr is a date column as a day at midnight UTC, NULL as nil.
func dayPtr(d pgtype.Date) *time.Time {
	if !d.Valid {
		return nil
	}
	day := d.Time
	return &day
}

// ResolvePrices prices a document's lines (contracts.ProductCatalog). The
// business calendar is read first, and everything runs on the pool.
func (c *catalog) ResolvePrices(ctx context.Context, req contracts.PriceRequest) ([]contracts.ResolvedPrice, error) {
	if len(req.Lines) == 0 {
		return []contracts.ResolvedPrice{}, nil
	}
	lines := make([]pricedLine, len(req.Lines))
	for i, l := range req.Lines {
		quantity, err := nonNegativeDecimal(l.Quantity)
		if err != nil {
			return nil, fmt.Errorf("products: resolve prices: line %d's quantity: %w", i, err)
		}
		lines[i] = pricedLine{VariantID: l.VariantID, Quantity: quantity}
		if l.VATRatePercent != nil {
			if lines[i].VATRate, err = nonNegativeDecimal(*l.VATRatePercent); err != nil {
				return nil, fmt.Errorf("products: resolve prices: line %d's VAT rate: %w", i, err)
			}
		}
	}
	day, err := c.calendar.Day(ctx, req.At)
	if err != nil {
		return nil, fmt.Errorf("products: resolve prices: business day: %w", err)
	}
	resolved, err := resolveLines(ctx, c.q, priceQuery{CustomerID: req.CustomerID, GroupID: req.GroupID, Currency: req.Currency, At: req.At, Day: day}, lines)
	if err != nil {
		return nil, err
	}
	out := make([]contracts.ResolvedPrice, len(resolved))
	for i, r := range resolved {
		out[i] = resolvedPrice(r)
	}
	return out, nil
}

// resolvedPrice is a resolution as the contract carries it.
func resolvedPrice(r resolution) contracts.ResolvedPrice {
	out := contracts.ResolvedPrice{Per: "1"}
	if len(r.Skipped) > 0 {
		out.Skipped = contracts.PriceSkippedVATRateUnknown
	}
	w := r.winner()
	if w == nil {
		return out
	}
	net := priceText(w.Net)
	out.Net, out.Tier, out.ListName, out.ListID = &net, w.Tier, w.ListName, listIDPtr(w)
	if w.MinQuantity != nil {
		out.MinQuantity = w.MinQuantity.FloatString(packagingQuantityPlaces)
	}
	if w.Percent != nil {
		percent := w.Percent.FloatString(percentPlaces)
		out.Percent = &percent
	}
	if low := r.lower(); low != nil {
		out.Lower = &contracts.LowerPrice{Net: priceText(low.Net), Tier: low.Tier, ListID: listIDPtr(low), ListName: low.ListName}
	}
	return out
}

// listIDPtr is the list an answer came from, nil for the list price.
func listIDPtr(a *priceAnswer) *int32 {
	if a.ListID == 0 {
		return nil
	}
	id := a.ListID
	return &id
}

// nonNegativeDecimal reads plain decimal text of 0 or more; big.Rat alone
// would take a fraction or an exponent as well.
func nonNegativeDecimal(text string) (*big.Rat, error) {
	if text == "" || strings.Trim(text, "0123456789.") != "" {
		return nil, fmt.Errorf("%q is not a decimal of 0 or more", text)
	}
	r, ok := new(big.Rat).SetString(text)
	if !ok {
		return nil, fmt.Errorf("%q is not a decimal of 0 or more", text)
	}
	return r, nil
}
