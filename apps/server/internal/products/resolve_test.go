package products

import (
	"fmt"
	"math/big"
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"github.com/vantigo-io/vantigo/server/internal/contracts"
)

// This file is the one order a price is resolved in (pricing and units design
// PU7-PU12 and its worked examples, section 4.1), without a database.

func rat(text string) *big.Rat {
	r, ok := new(big.Rat).SetString(text)
	if !ok {
		panic("not a decimal: " + text)
	}
	return r
}

func ratOrNil(text string) *big.Rat {
	if text == "" {
		return nil
	}
	return rat(text)
}

func testDay(text string) time.Time {
	d, err := time.Parse(time.DateOnly, text)
	if err != nil {
		panic(err)
	}
	return d
}

func testDayPtr(text string) *time.Time {
	if text == "" {
		return nil
	}
	d := testDay(text)
	return &d
}

const (
	coffee  = int32(1)
	drinks  = int32(20) // the product's category
	food    = int32(10) // the category above it
	weekday = "2027-02-15"
)

// amountRow and percentRow are a row of the variant coffee.
func amountRow(id, list int32, minQuantity, amount, from, to string) resolverRow {
	return resolverRow{ID: id, ListID: list, Target: targetVariant, VariantID: coffee, MinQuantity: rat(minQuantity), Amount: rat(amount), From: testDayPtr(from), To: testDayPtr(to)}
}

func percentRow(id, list int32, minQuantity, percent, from, to string) resolverRow {
	return resolverRow{ID: id, ListID: list, Target: targetVariant, VariantID: coffee, MinQuantity: rat(minQuantity), Percent: rat(percent), From: testDayPtr(from), To: testDayPtr(to)}
}

func onCategory(r resolverRow, id int32) resolverRow {
	r.Target, r.VariantID, r.CategoryID = targetCategory, 0, id
	return r
}

func onEverything(r resolverRow) resolverRow {
	r.Target, r.VariantID = targetAll, 0
	return r
}

type resolveCase struct {
	name                                    string
	lists                                   []resolverList
	rows                                    []resolverRow
	day, quantity, listPrice, rate          string
	net, tier, listName, minQty, percentOff string
	lower, lowerList                        string
	skipped                                 []string
}

func (c resolveCase) resolve(rows []resolverRow) resolution {
	day := c.day
	if day == "" {
		day = weekday
	}
	quantity := c.quantity
	if quantity == "" {
		quantity = "5"
	}
	return newPriceIndex(c.lists, rows, testDay(day)).resolve(resolverLine{
		VariantID: coffee, Categories: []int32{drinks, food}, Quantity: rat(quantity), ListPrice: ratOrNil(c.listPrice), VATRate: ratOrNil(c.rate),
	})
}

func describe(r resolution) string {
	p := resolvedPrice(r)
	out := "no price"
	if p.Net != nil {
		percent := ""
		if p.Percent != nil {
			percent = *p.Percent
		}
		out = fmt.Sprintf("%s %s %q from %q percent %q", *p.Net, p.Tier, p.ListName, p.MinQuantity, percent)
	}
	if p.Lower != nil {
		out += fmt.Sprintf(" lower %s %q", p.Lower.Net, p.Lower.ListName)
	}
	return out + fmt.Sprintf(" skipped %v", r.Skipped)
}

func (c resolveCase) want() string {
	out := "no price"
	if c.net != "" {
		out = fmt.Sprintf("%s %s %q from %q percent %q", c.net, c.tier, c.listName, c.minQty, c.percentOff)
	}
	if c.lower != "" {
		out += fmt.Sprintf(" lower %s %q", c.lower, c.lowerList)
	}
	return out + fmt.Sprintf(" skipped %v", c.skipped)
}

func customerList(id int32, name string) resolverList {
	return resolverList{ID: id, Name: name, Tier: contracts.PriceTierCustomer}
}

func groupList(id int32, name string) resolverList {
	return resolverList{ID: id, Name: name, Tier: contracts.PriceTierGroup}
}

func everyoneList(id int32, name string) resolverList {
	return resolverList{ID: id, Name: name, Tier: contracts.PriceTierEveryone}
}

func includingVAT(l resolverList) resolverList {
	l.IncludesVAT = true
	return l
}

func TestResolve(t *testing.T) {
	t.Parallel()
	var (
		everyone, group, customer = contracts.PriceTierEveryone, contracts.PriceTierGroup, contracts.PriceTierCustomer
		list                      = contracts.PriceTierList

		var1     = everyoneList(1, "Vår")
		dealer   = groupList(2, "Forhandler")
		nordlys  = customerList(3, "Nordlys")
		examples = []resolverRow{
			amountRow(11, 1, "0", "80", "2027-03-01", "2027-03-31"),
			amountRow(12, 2, "0", "90", "", ""),
			amountRow(13, 2, "10", "85", "", ""),
			amountRow(14, 3, "0", "88", "", ""),
		}
		nobody     = []resolverList{var1}
		reseller   = []resolverList{var1, dealer}
		isNordlys  = []resolverList{var1, dealer, nordlys}
		spring     = "2027-03-10"
		twoGroups  = []resolverList{groupList(5, "B"), groupList(4, "A")}
		oneGroup   = []resolverList{groupList(4, "A")}
		withVAT    = []resolverList{includingVAT(everyoneList(1, "Butikk"))}
		withVATTwo = []resolverList{includingVAT(groupList(4, "Inkl")), everyoneList(1, "Ekskl")}
	)
	cases := []resolveCase{
		// Section 4.1, row by row.
		{name: "4.1 row 1: no group, outside the campaign", lists: nobody, rows: examples, listPrice: "100", net: "100.00", tier: list},
		{name: "4.1 row 2: no group, in the campaign", lists: nobody, rows: examples, day: spring, listPrice: "100", net: "80.00", tier: everyone, listName: "Vår", minQty: "0.000"},
		{name: "4.1 row 3: a reseller", lists: reseller, rows: examples, listPrice: "100", net: "90.00", tier: group, listName: "Forhandler", minQty: "0.000"},
		{name: "4.1 row 4: a reseller, from 10", lists: reseller, rows: examples, quantity: "10", listPrice: "100", net: "85.00", tier: group, listName: "Forhandler", minQty: "10.000"},
		{name: "4.1 row 5: the group's price in a cheaper campaign", lists: reseller, rows: examples, day: spring, listPrice: "100", net: "90.00", tier: group, listName: "Forhandler", minQty: "0.000", lower: "80.00", lowerList: "Vår"},
		{name: "4.1 row 6: the customer's price over its group's lower one", lists: isNordlys, rows: examples, quantity: "10", listPrice: "100", net: "88.00", tier: customer, listName: "Nordlys", minQty: "0.000", lower: "85.00", lowerList: "Forhandler"},
		{name: "4.1 row 7: no list in the currency, a list price", listPrice: "9.50", net: "9.50", tier: list},
		{name: "4.1 row 7: no list and no list price in the currency"},
		{name: "4.1 row 8: a percentage keeps four decimals", lists: oneGroup, rows: []resolverRow{onCategory(percentRow(1, 4, "0", "15", "", ""), drinks)}, listPrice: "101.10", net: "85.935", tier: group, listName: "A", minQty: "0.000", percentOff: "15.00"},
		{name: "4.1 row 9: a price including VAT", lists: withVAT, rows: []resolverRow{amountRow(1, 1, "0", "249", "", "")}, rate: "25", net: "199.20", tier: everyone, listName: "Butikk", minQty: "0.000"},

		// Each tier against the next, the dearer one being the more specific.
		{name: "customer before everyone", lists: []resolverList{var1, nordlys}, rows: examples, day: spring, listPrice: "100", net: "88.00", tier: customer, listName: "Nordlys", minQty: "0.000", lower: "80.00", lowerList: "Vår"},
		{name: "a list dearer than the list price still wins", lists: nobody, rows: []resolverRow{amountRow(1, 1, "0", "120", "", "")}, listPrice: "100", net: "120.00", tier: everyone, listName: "Vår", minQty: "0.000", lower: "100.00"},
		{name: "a tier without a row for the line is passed over", lists: isNordlys, rows: examples[:3], listPrice: "100", net: "90.00", tier: group, listName: "Forhandler", minQty: "0.000"},
		{name: "an equal price of another tier is not lower", lists: reseller, rows: []resolverRow{amountRow(1, 1, "0", "90", "", ""), amountRow(2, 2, "0", "90", "", "")}, listPrice: "90", net: "90.00", tier: group, listName: "Forhandler", minQty: "0.000"},

		// Each kind of row against the next within one list, the dearer one
		// being the more exact.
		{name: "a price of the variant before its percentage", lists: oneGroup, rows: []resolverRow{amountRow(1, 4, "0", "95", "", ""), percentRow(2, 4, "1", "50", "", "")}, listPrice: "100", net: "95.00", tier: group, listName: "A", minQty: "0.000"},
		{name: "the variant's percentage before its category's", lists: oneGroup, rows: []resolverRow{percentRow(1, 4, "0", "5", "", ""), onCategory(percentRow(2, 4, "0", "50", "", ""), drinks)}, listPrice: "100", net: "95.00", tier: group, listName: "A", minQty: "0.000", percentOff: "5.00"},
		{name: "the nearest category before the one above", lists: oneGroup, rows: []resolverRow{onCategory(percentRow(1, 4, "0", "5", "", ""), drinks), onCategory(percentRow(2, 4, "0", "50", "", ""), food)}, listPrice: "100", net: "95.00", tier: group, listName: "A", minQty: "0.000", percentOff: "5.00"},
		{name: "a category above before the whole catalog", lists: oneGroup, rows: []resolverRow{onCategory(percentRow(1, 4, "0", "5", "", ""), food), onEverything(percentRow(2, 4, "0", "50", "", ""))}, listPrice: "100", net: "95.00", tier: group, listName: "A", minQty: "0.000", percentOff: "5.00"},
		{name: "the whole catalog", lists: oneGroup, rows: []resolverRow{onEverything(percentRow(2, 4, "0", "50", "", ""))}, listPrice: "100", net: "50.00", tier: group, listName: "A", minQty: "0.000", percentOff: "50.00"},
		{name: "the nearest category's row not in force yields to the one above", lists: oneGroup, rows: []resolverRow{onCategory(percentRow(1, 4, "0", "5", "2027-03-01", ""), drinks), onCategory(percentRow(2, 4, "0", "50", "", ""), food)}, listPrice: "100", net: "50.00", tier: group, listName: "A", minQty: "0.000", percentOff: "50.00"},
		{name: "a more exact kind that needs more than the line has yields", lists: oneGroup, rows: []resolverRow{amountRow(1, 4, "6", "70", "", ""), percentRow(2, 4, "0", "10", "", "")}, listPrice: "100", net: "90.00", tier: group, listName: "A", minQty: "0.000", percentOff: "10.00"},
		{name: "another category's row prices nothing", lists: oneGroup, rows: []resolverRow{onCategory(percentRow(1, 4, "0", "5", "", ""), 99)}, listPrice: "100", net: "100.00", tier: list},

		// Quantity.
		{name: "a from-quantity exactly met", lists: reseller, rows: examples, quantity: "10.000", listPrice: "100", net: "85.00", tier: group, listName: "Forhandler", minQty: "10.000"},
		{name: "a from-quantity missed by a thousandth", lists: reseller, rows: examples, quantity: "9.999", listPrice: "100", net: "90.00", tier: group, listName: "Forhandler", minQty: "0.000"},
		{name: "a dearer higher step does not beat a lower one", lists: oneGroup, rows: []resolverRow{amountRow(1, 4, "0", "80", "", ""), amountRow(2, 4, "3", "85", "", "")}, listPrice: "100", net: "80.00", tier: group, listName: "A", minQty: "0.000"},

		// Periods: both ends included, dated before undated.
		{name: "the day before the first", lists: nobody, rows: examples, day: "2027-02-28", listPrice: "100", net: "100.00", tier: list},
		{name: "the first day", lists: nobody, rows: examples, day: "2027-03-01", listPrice: "100", net: "80.00", tier: everyone, listName: "Vår", minQty: "0.000"},
		{name: "the last day", lists: nobody, rows: examples, day: "2027-03-31", listPrice: "100", net: "80.00", tier: everyone, listName: "Vår", minQty: "0.000"},
		{name: "the day after the last", lists: nobody, rows: examples, day: "2027-04-01", listPrice: "100", net: "100.00", tier: list},
		{name: "a dated row over the undated one of its step, though dearer", lists: oneGroup, rows: []resolverRow{amountRow(1, 4, "0", "80", "", ""), amountRow(2, 4, "0", "95", "2027-02-01", "")}, listPrice: "100", net: "95.00", tier: group, listName: "A", minQty: "0.000"},
		{name: "a dated percentage over the undated price of its step", lists: oneGroup, rows: []resolverRow{amountRow(1, 4, "0", "80", "", ""), percentRow(2, 4, "0", "10", "", "2027-02-15")}, listPrice: "100", net: "90.00", tier: group, listName: "A", minQty: "0.000", percentOff: "10.00"},
		{name: "a dated row leaves another step's undated one alone", lists: oneGroup, rows: []resolverRow{amountRow(1, 4, "2", "80", "", ""), amountRow(2, 4, "0", "95", "2027-02-01", "")}, listPrice: "100", net: "80.00", tier: group, listName: "A", minQty: "2.000"},

		// Ties between lists of a tier.
		{name: "the lowest of two lists of a tier", lists: twoGroups, rows: []resolverRow{amountRow(1, 4, "0", "90", "", ""), amountRow(2, 5, "0", "89.9999", "", "")}, listPrice: "100", net: "89.9999", tier: group, listName: "B", minQty: "0.000"},
		{name: "a percentage in one list against a price in another", lists: twoGroups, rows: []resolverRow{amountRow(1, 4, "0", "90", "", ""), onEverything(percentRow(2, 5, "0", "12.5", "", ""))}, listPrice: "100", net: "87.50", tier: group, listName: "B", minQty: "0.000", percentOff: "12.50"},
		{name: "a tie goes to the lowest list id", lists: twoGroups, rows: []resolverRow{amountRow(1, 5, "3", "90", "", ""), amountRow(2, 4, "0", "90", "", "")}, listPrice: "100", net: "90.00", tier: group, listName: "A", minQty: "0.000"},
		{name: "then to the highest from-quantity", lists: oneGroup, rows: []resolverRow{amountRow(1, 4, "0", "90", "", ""), amountRow(2, 4, "3", "90", "", "")}, listPrice: "100", net: "90.00", tier: group, listName: "A", minQty: "3.000"},

		// Percentages and the list price.
		{name: "a percentage without a list price gives nothing", lists: reseller, rows: []resolverRow{onEverything(percentRow(1, 2, "0", "10", "", "")), amountRow(2, 1, "0", "70", "", "")}, net: "70.00", tier: everyone, listName: "Vår", minQty: "0.000"},
		{name: "only a percentage and no list price is no price", lists: reseller, rows: []resolverRow{onEverything(percentRow(1, 2, "0", "10", "", ""))}},
		{name: "a percentage rounds half away from zero at four decimals", lists: oneGroup, rows: []resolverRow{percentRow(1, 4, "0", "0.05", "", "")}, listPrice: "0.90", net: "0.8996", tier: group, listName: "A", minQty: "0.000", percentOff: "0.05"},
		{name: "one hundred percent off is free, not unpriced", lists: oneGroup, rows: []resolverRow{percentRow(1, 4, "0", "100", "", "")}, listPrice: "100", net: "0.00", tier: group, listName: "A", minQty: "0.000", percentOff: "100.00"},
		{name: "a price of 0 is a price", lists: oneGroup, rows: []resolverRow{amountRow(1, 4, "0", "0", "", "")}, listPrice: "100", net: "0.00", tier: group, listName: "A", minQty: "0.000"},

		// VAT.
		{name: "net from including VAT has eight decimals", lists: withVAT, rows: []resolverRow{amountRow(1, 1, "0", "100", "", "")}, rate: "15", net: "86.95652174", tier: everyone, listName: "Butikk", minQty: "0.000"},
		{name: "a rate of 0 leaves the amount", lists: withVAT, rows: []resolverRow{amountRow(1, 1, "0", "100", "", "")}, rate: "0", net: "100.00", tier: everyone, listName: "Butikk", minQty: "0.000"},
		{name: "a percentage in a list including VAT is off the net list price", lists: withVAT, rows: []resolverRow{percentRow(1, 1, "0", "10", "", "")}, rate: "25", listPrice: "100", net: "90.00", tier: everyone, listName: "Butikk", minQty: "0.000", percentOff: "10.00"},
		{name: "an unknown rate leaves the list out, and says so", lists: withVATTwo, rows: []resolverRow{amountRow(1, 4, "0", "100", "", ""), amountRow(2, 1, "0", "95", "", "")}, listPrice: "110", net: "95.00", tier: everyone, listName: "Ekskl", minQty: "0.000", skipped: []string{"Inkl"}},
		{name: "a list that would not have priced the line is not skipped", lists: withVATTwo, rows: []resolverRow{amountRow(1, 4, "50", "100", "", "")}, listPrice: "110", net: "110.00", tier: list},
		{name: "the lower of a net and a price including VAT, compared net", lists: []resolverList{groupList(4, "Ekskl"), includingVAT(groupList(5, "Inkl"))}, rows: []resolverRow{amountRow(1, 4, "0", "81", "", ""), amountRow(2, 5, "0", "100", "", "")}, rate: "25", net: "80.00", tier: group, listName: "Inkl", minQty: "0.000"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if got := describe(c.resolve(c.rows)); got != c.want() {
				t.Errorf("resolved %s\nwant     %s", got, c.want())
			}
			// The same rows and lists in another order never answer otherwise.
			rng := rand.New(rand.NewPCG(1, 2))
			rows, lists := slices.Clone(c.rows), slices.Clone(c.lists)
			for range 20 {
				rng.Shuffle(len(rows), func(i, j int) { rows[i], rows[j] = rows[j], rows[i] })
				rng.Shuffle(len(lists), func(i, j int) { lists[i], lists[j] = lists[j], lists[i] })
				shuffled := c
				shuffled.lists = lists
				if got := describe(shuffled.resolve(rows)); got != c.want() {
					t.Fatalf("shuffled, resolved %s\nwant %s", got, c.want())
				}
			}
		})
	}
}

// TestPriceText pins how a net price is written: exact, two decimals at least
// and eight at most.
func TestPriceText(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"0": "0.00", "80": "80.00", "199.2": "199.20", "85.935": "85.935", "86.95652174": "86.95652174", "1000": "1000.00", "9999999999.9999": "9999999999.9999",
	} {
		if got := priceText(rat(in)); got != want {
			t.Errorf("priceText(%s) = %s, want %s", in, got, want)
		}
	}
}

func TestNonNegativeDecimal(t *testing.T) {
	t.Parallel()
	for _, bad := range []string{"", "-1", "1/3", "1e3", "1,5", "abc", ".", "1.2.3", " 1", "+1"} {
		if r, err := nonNegativeDecimal(bad); err == nil {
			t.Errorf("nonNegativeDecimal(%q) = %v, want an error", bad, r)
		}
	}
	if r, err := nonNegativeDecimal("12.500"); err != nil || r.Cmp(rat("12.5")) != 0 {
		t.Errorf("nonNegativeDecimal(12.500) = %v, %v", r, err)
	}
}

// A cycle among the categories, which their writes refuse, ends the walk.
func TestCategoryPath(t *testing.T) {
	t.Parallel()
	one, two, three := int32(1), int32(2), int32(3)
	parents := map[int32]*int32{1: nil, 2: &one, 3: &two}
	if got := categoryPath(&three, parents); !slices.Equal(got, []int32{3, 2, 1}) {
		t.Errorf("categoryPath(3) = %v, want 3, 2, 1", got)
	}
	parents[1] = &three
	if got := categoryPath(&three, parents); !slices.Equal(got, []int32{3, 2, 1}) {
		t.Errorf("categoryPath(3) in a cycle = %v, want 3, 2, 1", got)
	}
	if got := categoryPath(nil, parents); len(got) != 0 {
		t.Errorf("categoryPath(nil) = %v, want none", got)
	}
}
