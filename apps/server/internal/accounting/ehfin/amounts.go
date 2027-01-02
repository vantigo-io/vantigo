package ehfin

import (
	"math/big"
	"strings"
	"time"
)

// The digits a number may have. An amount fits accounting's numeric(14,2).
// Peppol allows an amount two decimals and sets no limit to a quantity, a
// price or a rate, where decimal arithmetic leaves 28 and more: only the
// length of what is written bounds those.
const (
	maxWholeDigits     = 12
	maxAmountDecimals  = 2
	maxNumberCharacter = 64
	maxNumberDecimals  = maxNumberCharacter
)

// parseDecimal is text as an exact decimal, as XML Schema writes one: a sign,
// digits and a point, no exponent, fraction or separator. Zeros that say
// nothing do not count against the digits.
func parseDecimal(text string, decimals int) (*big.Rat, bool) {
	text = strings.Trim(text, " \t\r\n")
	if len(text) > maxNumberCharacter {
		return nil, false
	}
	negative := strings.HasPrefix(text, "-")
	if negative || strings.HasPrefix(text, "+") {
		text = text[1:]
	}
	whole, fraction, _ := strings.Cut(text, ".")
	if whole+fraction == "" || strings.Trim(whole+fraction, "0123456789") != "" {
		return nil, false
	}
	whole, fraction = strings.TrimLeft(whole, "0"), strings.TrimRight(fraction, "0")
	if len(whole) > maxWholeDigits || len(fraction) > decimals {
		return nil, false
	}
	r, ok := new(big.Rat).SetString("0" + whole + "." + fraction + "0")
	if !ok {
		return nil, false
	}
	if negative {
		r.Neg(r)
	}
	return r, true
}

// parseDay is text as a day, YYYY-MM-DD and nothing else, from 1900 on.
func parseDay(text string) (string, bool) {
	text = strings.Trim(text, " \t\r\n")
	t, err := time.Parse(time.DateOnly, text)
	if err != nil || t.Year() < 1900 {
		return "", false
	}
	return text, true
}

// Check names what Mismatches compares.
type Check string

// The checks.
const (
	CheckLines      Check = "lines"       // the lines' nets make the sum of lines (BT-106)
	CheckAllowances Check = "allowances"  // the document's allowances make their sum (BT-107)
	CheckCharges    Check = "charges"     // and its charges theirs (BT-108)
	CheckNet        Check = "net"         // lines, allowances and charges make the total without VAT (BT-109)
	CheckVAT        Check = "vat"         // the VAT breakdown makes the VAT (BT-110)
	CheckGross      Check = "gross"       // with the VAT, the total with it (BT-112)
	CheckPayable    Check = "payable"     // less what is paid, and rounded, the amount due (BT-115)
	CheckVATAmount  Check = "vat_amount"  // a category's VAT is its taxable amount at its rate (BT-117)
	CheckLineNet    Check = "line_net"    // a line's net is its quantity at its price, with its allowances and charges (BT-131)
	CheckVATTaxable Check = "vat_taxable" // what a category's lines, allowances and charges make (BT-116)
)

// Mismatch is a total that is not what its parts make.
type Mismatch struct {
	Check            Check
	Category         string   // CheckVATTaxable's and CheckVATAmount's
	Rate             *big.Rat // the same
	Line             int      // CheckLineNet's: its place in Lines, from 1
	Stated, Computed *big.Rat
}

// Mismatches are the totals that do not add up, none when all do. Each is
// held to the stated totals it is made of, so one wrong total is not reported
// as three. They are exact where the official rules are, and have the rules'
// tolerance where those have one: see vatOf, taxableMayDiffer and lineSlack.
func (d *Document) Mismatches() []Mismatch {
	var out []Mismatch
	check := func(c Check, stated, computed *big.Rat) {
		if stated.Cmp(computed) != 0 {
			out = append(out, Mismatch{Check: c, Stated: stated, Computed: computed})
		}
	}
	type group struct{ category, rate string }
	groups := map[group]*big.Rat{}
	into := func(category string, rate, amount *big.Rat) {
		k := group{category, rateKey(rate)}
		if groups[k] == nil {
			groups[k] = new(big.Rat)
		}
		groups[k].Add(groups[k], amount)
	}
	t := d.Totals
	lines, allowances, charges, vat := new(big.Rat), new(big.Rat), new(big.Rat), new(big.Rat)
	for i, l := range d.Lines {
		if computed := l.net(); new(big.Rat).Abs(new(big.Rat).Sub(l.Net, computed)).Cmp(lineSlack) > 0 {
			out = append(out, Mismatch{Check: CheckLineNet, Line: i + 1, Stated: l.Net, Computed: computed})
		}
		lines.Add(lines, l.Net)
		into(l.VATCategory, l.VATRate, l.Net)
	}
	for _, a := range d.Allowances {
		if a.Charge {
			charges.Add(charges, a.Amount)
			into(a.VATCategory, a.VATRate, a.Amount)
		} else {
			allowances.Add(allowances, a.Amount)
			into(a.VATCategory, a.VATRate, new(big.Rat).Neg(a.Amount))
		}
	}
	check(CheckLines, t.Lines, lines)
	check(CheckAllowances, t.Allowances, allowances)
	check(CheckCharges, t.Charges, charges)
	net := new(big.Rat).Sub(t.Lines, t.Allowances)
	check(CheckNet, t.Net, net.Add(net, t.Charges))
	for _, v := range d.VAT {
		vat.Add(vat, v.Amount)
		if computed, within := v.vatOf(); !within {
			out = append(out, Mismatch{Check: CheckVATAmount, Category: v.Category, Rate: v.Rate, Stated: v.Amount, Computed: computed})
		}
	}
	check(CheckVAT, t.VAT, vat)
	check(CheckGross, t.Gross, new(big.Rat).Add(t.Net, t.VAT))
	payable := new(big.Rat).Sub(t.Gross, t.Prepaid)
	check(CheckPayable, t.Payable, payable.Add(payable, t.Rounding))

	taxable := func(category string, rate, stated, computed *big.Rat, tolerant bool) {
		if stated.Cmp(computed) != 0 && (!tolerant || !lessThanOneApart(stated, computed)) {
			out = append(out, Mismatch{Check: CheckVATTaxable, Category: category, Rate: rate, Stated: stated, Computed: computed})
		}
	}
	seen := map[group]bool{}
	for _, v := range d.VAT {
		k := group{v.Category, rateKey(v.Rate)}
		computed := groups[k]
		if computed == nil || seen[k] {
			// Nothing at this rate, or the same category and rate once more.
			computed = new(big.Rat)
		}
		seen[k] = true
		taxable(v.Category, v.Rate, v.Taxable, computed, taxableMayDiffer(v.Category))
	}
	// What no row of the breakdown covers, in the document's order.
	uncovered := func(category string, rate *big.Rat) {
		k := group{category, rateKey(rate)}
		if !seen[k] {
			seen[k] = true
			taxable(category, rate, new(big.Rat), groups[k], false)
		}
	}
	for _, l := range d.Lines {
		uncovered(l.VATCategory, l.VATRate)
	}
	for _, a := range d.Allowances {
		uncovered(a.VATCategory, a.VATRate)
	}
	return out
}

// lineSlack is how far a line's net may be from what makes it
// (PEPPOL-EN16931-R120), itself included.
var lineSlack = big.NewRat(2, 100)

// net is what a line's quantity, price, allowances and charges make.
func (l *Line) net() *big.Rat {
	net := new(big.Rat).Mul(l.Quantity, l.Price)
	net.Quo(net, l.PriceQuantity)
	for _, a := range l.Allowances {
		if a.Charge {
			net.Add(net, a.Amount)
		} else {
			net.Sub(net, a.Amount)
		}
	}
	return net
}

// vatOf is the VAT on the category's taxable amount, and whether the stated
// VAT is within the rules of it: nothing at all for the categories without VAT
// (BR-Z-09, BR-E-09, BR-AE-09, BR-IC-09, BR-G-09, BR-O-09), and less than one
// from the rounded product for the others (BR-S-09, BR-IG-09, BR-IP-09, and
// BR-CO-17 for any). The rules compare without the signs; here a VAT of the
// wrong sign does not pass.
func (v *VAT) vatOf() (*big.Rat, bool) {
	switch v.Category {
	case "Z", "E", "AE", "K", "G", "O":
		return new(big.Rat), v.Amount.Sign() == 0
	}
	vat := new(big.Rat)
	if v.Rate != nil {
		vat.Mul(v.Taxable, v.Rate)
		vat.Quo(vat, big.NewRat(100, 1))
		vat.SetString(vat.FloatString(2)) // the half away from zero
	}
	return vat, lessThanOneApart(v.Amount, vat)
}

// taxableMayDiffer says whether a category's taxable amount may be less than
// one from what its lines, allowances and charges make (BR-S-08, BR-IG-08,
// BR-IP-08). The rules of the others are exact.
func taxableMayDiffer(category string) bool {
	return category == "S" || category == "L" || category == "M"
}

func lessThanOneApart(a, b *big.Rat) bool {
	diff := new(big.Rat).Sub(a, b)
	return diff.Abs(diff).Cmp(big.NewRat(1, 1)) < 0
}

// rateKey compares rates, one that is not stated (category O) as zero.
func rateKey(r *big.Rat) string {
	if r == nil {
		return "0"
	}
	return r.RatString()
}
