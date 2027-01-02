package products

import (
	"cmp"
	"math/big"
	"slices"
	"strings"
	"time"

	"github.com/vantigo-io/vantigo/server/internal/contracts"
)

// This file is the one order a line's price is resolved in (pricing and units
// design PU7-PU12, section 4), as pure functions over values already read:
// resolve_read.go reads them, and the catalog's ResolvePrices and the price
// check answer from the same result. Every amount is a big.Rat. Nothing here
// depends on the order the lists or the rows are given in.

// The targets of a price list row, as stored.
const (
	targetVariant  = "variant"
	targetCategory = "category"
	targetAll      = "all"
)

// The decimals of the values the resolver rounds (section 6.1), half away from
// zero, which is big.Rat's FloatString.
const (
	percentageNetPlaces = 4 // a percentage of the list price
	includingNetPlaces  = 8 // net from a list including VAT
)

var hundred = big.NewRat(100, 1)

// tierOrder is the order the tiers are tried in; the first with an answer wins.
var tierOrder = []string{contracts.PriceTierCustomer, contracts.PriceTierGroup, contracts.PriceTierEveryone, contracts.PriceTierList}

// resolverList is a price list that applies to the customer, at the most
// specific tier it does.
type resolverList struct {
	ID          int32
	Name        string
	Tier        string
	IncludesVAT bool
}

// resolverRow is a row of such a list. Exactly one of Amount and Percent is
// set. From and To are calendar days at midnight UTC, both inclusive.
type resolverRow struct {
	ID, ListID  int32
	Target      string
	VariantID   int32 // with targetVariant
	CategoryID  int32 // with targetCategory
	MinQuantity *big.Rat
	Amount      *big.Rat
	Percent     *big.Rat
	From, To    *time.Time
}

func (r resolverRow) dated() bool { return r.From != nil || r.To != nil }

// appliesOn reports whether day is within the row's period, both ends included.
func (r resolverRow) appliesOn(day time.Time) bool {
	return (r.From == nil || !day.Before(*r.From)) && (r.To == nil || !day.After(*r.To))
}

// resolverLine is one line to price.
type resolverLine struct {
	VariantID int32
	// Categories are the product's category and those above it, the nearest
	// first.
	Categories []int32
	Quantity   *big.Rat
	// VATRate is the line's rate in percent, nil when unknown.
	VATRate *big.Rat
	// ListPrice is the variant's list price at the moment, nil without one.
	ListPrice *big.Rat
}

// priceAnswer is what one list, or the list price, answers for a line. ListID
// is 0, and MinQuantity nil, for the list price.
type priceAnswer struct {
	Tier        string
	ListID      int32
	ListName    string
	RowID       int32
	MinQuantity *big.Rat
	Percent     *big.Rat
	Net         *big.Rat
}

// resolution is a line's answers, every applicable list's and the list
// price's, in the order they are tried: the first is the price.
type resolution struct {
	Answers []priceAnswer
	// Skipped are the names of the lists left out because they include VAT
	// and the line's rate is unknown, in the order they would be tried.
	Skipped []string
}

// winner is the price that applies, nil when the line has none.
func (r resolution) winner() *priceAnswer {
	if len(r.Answers) == 0 {
		return nil
	}
	return &r.Answers[0]
}

// lower is the lowest price of the other tiers when it is lower than the one
// that applies (PU10), nil otherwise. Among equals the more specific tier, then
// the order within a tier, decides.
func (r resolution) lower() *priceAnswer {
	w := r.winner()
	if w == nil {
		return nil
	}
	var low *priceAnswer
	for i := range r.Answers {
		a := &r.Answers[i]
		if a.Tier == w.Tier || a.Net.Cmp(w.Net) >= 0 {
			continue
		}
		if low == nil || a.Net.Cmp(low.Net) < 0 {
			low = a
		}
	}
	return low
}

// stepKey is a step of one list (PU7): a target and a from-quantity.
type stepKey struct {
	listID, variantID, categoryID int32
	target                        string
	minQuantity                   string
}

// priceIndex is the rows in force on a day, found by what they price, so a
// line looks at its own and no others.
type priceIndex struct {
	lists      map[int32]resolverList
	byVariant  map[int32][]resolverRow
	byCategory map[int32][]resolverRow
	all        []resolverRow
}

// newPriceIndex keeps, of every step, the one row in force on day: a dated row
// beats the undated one. A step has at most one of each (409 price_overlap),
// and the lowest id decides were that ever broken.
func newPriceIndex(lists []resolverList, rows []resolverRow, day time.Time) priceIndex {
	ix := priceIndex{lists: make(map[int32]resolverList, len(lists)), byVariant: map[int32][]resolverRow{}, byCategory: map[int32][]resolverRow{}}
	for _, l := range lists {
		ix.lists[l.ID] = l
	}
	inForce := map[stepKey]resolverRow{}
	for _, r := range rows {
		if _, ok := ix.lists[r.ListID]; !ok || !r.appliesOn(day) {
			continue
		}
		key := stepKey{listID: r.ListID, variantID: r.VariantID, categoryID: r.CategoryID, target: r.Target, minQuantity: r.MinQuantity.RatString()}
		held, ok := inForce[key]
		if !ok || (r.dated() && !held.dated()) || (r.dated() == held.dated() && r.ID < held.ID) {
			inForce[key] = r
		}
	}
	for _, r := range inForce {
		switch r.Target {
		case targetVariant:
			ix.byVariant[r.VariantID] = append(ix.byVariant[r.VariantID], r)
		case targetCategory:
			ix.byCategory[r.CategoryID] = append(ix.byCategory[r.CategoryID], r)
		case targetAll:
			ix.all = append(ix.all, r)
		}
	}
	return ix
}

// resolve prices one line (PU9).
func (ix priceIndex) resolve(line resolverLine) resolution {
	// The kinds of row, the most exact first: the variant's prices, its
	// percentages, those of each category upwards, those of the whole catalog.
	var prices, percentages []resolverRow
	for _, r := range ix.byVariant[line.VariantID] {
		if r.Amount != nil {
			prices = append(prices, r)
		} else {
			percentages = append(percentages, r)
		}
	}
	kinds := [][]resolverRow{prices, percentages}
	for _, id := range line.Categories {
		kinds = append(kinds, ix.byCategory[id])
	}
	kinds = append(kinds, ix.all)

	// Within one list the first kind with a row that applies answers, and of
	// its steps the lowest price.
	best := map[int32]priceAnswer{}
	skipped := map[int32]bool{}
	for _, kind := range kinds {
		found := map[int32]priceAnswer{}
		for _, r := range kind {
			if _, done := best[r.ListID]; done || r.MinQuantity.Cmp(line.Quantity) > 0 {
				continue
			}
			list := ix.lists[r.ListID]
			net := rowNet(r, list, line)
			if net == nil {
				continue // a percentage without a list price gives nothing (PU11)
			}
			if list.IncludesVAT && line.VATRate == nil {
				skipped[list.ID] = true
				continue
			}
			a := priceAnswer{Tier: list.Tier, ListID: list.ID, ListName: list.Name, RowID: r.ID, MinQuantity: r.MinQuantity, Percent: r.Percent, Net: net}
			if held, ok := found[r.ListID]; !ok || compareAnswers(a, held) < 0 {
				found[r.ListID] = a
			}
		}
		for id, a := range found {
			best[id] = a
		}
	}

	var out resolution
	for _, a := range best {
		out.Answers = append(out.Answers, a)
	}
	if line.ListPrice != nil {
		out.Answers = append(out.Answers, priceAnswer{Tier: contracts.PriceTierList, Net: line.ListPrice})
	}
	slices.SortFunc(out.Answers, compareAnswers)
	left := make([]resolverList, 0, len(skipped))
	for id := range skipped {
		left = append(left, ix.lists[id])
	}
	slices.SortFunc(left, func(a, b resolverList) int {
		return cmp.Or(tierRank(a.Tier)-tierRank(b.Tier), cmp.Compare(a.ID, b.ID))
	})
	for _, l := range left {
		out.Skipped = append(out.Skipped, l.Name)
	}
	return out
}

// rowNet is the net price a row gives a line, nil when it gives none: its
// amount — divided by one plus the rate in a list including VAT, at eight
// decimals — or the list price less its percentage, at four. Without the rate
// the amount itself is answered, for a caller that leaves the list out anyway.
func rowNet(r resolverRow, list resolverList, line resolverLine) *big.Rat {
	if r.Percent != nil {
		if line.ListPrice == nil {
			return nil
		}
		factor := new(big.Rat).Quo(new(big.Rat).Sub(hundred, r.Percent), hundred)
		return roundRat(new(big.Rat).Mul(line.ListPrice, factor), percentageNetPlaces)
	}
	if !list.IncludesVAT || line.VATRate == nil {
		return r.Amount
	}
	factor := new(big.Rat).Quo(new(big.Rat).Add(hundred, line.VATRate), hundred)
	return roundRat(new(big.Rat).Quo(r.Amount, factor), includingNetPlaces)
}

// compareAnswers orders answers as they are tried: the tier, then the lowest
// net price, the lowest list id, the highest from-quantity and the lowest row
// id (PU9 4).
func compareAnswers(a, b priceAnswer) int {
	if c := tierRank(a.Tier) - tierRank(b.Tier); c != 0 {
		return c
	}
	if c := a.Net.Cmp(b.Net); c != 0 {
		return c
	}
	if c := cmp.Compare(a.ListID, b.ListID); c != 0 {
		return c
	}
	if a.MinQuantity != nil && b.MinQuantity != nil {
		if c := b.MinQuantity.Cmp(a.MinQuantity); c != 0 {
			return c
		}
	}
	return cmp.Compare(a.RowID, b.RowID)
}

func tierRank(tier string) int { return slices.Index(tierOrder, tier) }

// roundRat is v at places decimals, half away from zero.
func roundRat(v *big.Rat, places int) *big.Rat {
	r, _ := new(big.Rat).SetString(v.FloatString(places))
	return r
}

// priceText is a net price as exact decimal text: two decimals, and up to
// eight when it has them.
func priceText(v *big.Rat) string {
	text := v.FloatString(includingNetPlaces)
	trimmed := strings.TrimRight(text, "0")
	if point := strings.IndexByte(text, '.'); len(trimmed) < point+3 {
		return text[:point+3]
	}
	return trimmed
}

// categoryPath is a category and those above it, the nearest first. The
// visited check ends a cycle, which the category's own writes refuse.
func categoryPath(id *int32, parents map[int32]*int32) []int32 {
	var path []int32
	for id != nil && !slices.Contains(path, *id) {
		path = append(path, *id)
		id = parents[*id]
	}
	return path
}
