package ehfin

import (
	"math/big"
	"strings"
	"testing"
)

func TestParseDecimal(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"0": "0", "-0.00": "0", "12.30": "12.3", "+1.5": "1.5", ".5": "0.5", "5.": "5", "-.05": "-0.05", " \n7 ": "7",
		"000000000000000000001": "1", "999999999999.99": "999999999999.99", "1.100000000000000000000000": "1.1",
	} {
		if got, ok := parseDecimal(in, 2); !ok || got.Cmp(rat(want)) != 0 {
			t.Errorf("%q = %v, %v; want %s", in, got, ok, want)
		}
	}
	for _, in := range []string{
		"", " ", "-", ".", "+-1", "--1", "1e3", "1E3", "0x10", "1/3", "1_000", "1 000", "1,5", "1.2.3", "NaN", "INF", "٣",
		"1\u00a0000", "1000000000000", "0.001", strings.Repeat("0", 65),
	} {
		if got, ok := parseDecimal(in, 2); ok {
			t.Errorf("%q = %v, want it refused", in, got)
		}
	}
	// Peppol sets no limit to these, and decimal arithmetic of 28 digits makes
	// them; the 64 characters are the bound.
	long := "33." + strings.Repeat("3", 61)
	if got, ok := parseDecimal(long, maxNumberDecimals); !ok || got.Cmp(rat(long)) != 0 {
		t.Errorf("%s = %v, %v", long, got, ok)
	}
	if got, ok := parseDecimal(long+"3", maxNumberDecimals); ok {
		t.Errorf("65 characters = %v, want it refused", got)
	}
	// What a float would lose is kept.
	if got, _ := parseDecimal("0.33333333333333333333", maxNumberDecimals); got.Cmp(rat("0.33333333333333333333")) != 0 {
		t.Errorf("0.33333333333333333333 = %v", got)
	}
}

// Numbers of 28 digits are read, and reckoned with exactly.
func TestRead_LongDecimals(t *testing.T) {
	t.Parallel()
	const price, rate = "33.333333333333333333333333333", "25.0000000000000000000000000000"
	doc := strings.NewReplacer(`"C62">1<`, `"C62">3<`, ">100</cbc:PriceAmount>", ">"+price+"</cbc:PriceAmount>", ">25</cbc:Percent>", ">"+rate+"</cbc:Percent>").
		Replace(fixture(t, "invoice-minimal.xml"))
	d := mustRead(t, doc)
	if d.Lines[0].Price.Cmp(rat(price)) != 0 || d.Lines[0].VATRate.Cmp(rat("25")) != 0 || len(d.Mismatches()) != 0 {
		t.Errorf("read as %+v, mismatches %+v", d.Lines[0], d.Mismatches())
	}
	d = mustRead(t, with(t, `"C62">1<`, `"C62">0.9999999999999999999999999999<`))
	if d.Lines[0].Quantity.Cmp(rat("0.9999999999999999999999999999")) != 0 || len(d.Mismatches()) != 0 {
		t.Errorf("read as %+v, mismatches %+v", d.Lines[0], d.Mismatches())
	}
}

// The tolerances are the official rules', at their edges.
func TestMismatches_Tolerances(t *testing.T) {
	t.Parallel()
	one := func(category, rate, taxable, vat, net, quantity, price, base string, allowances ...Allowance) Document {
		tax, sum := rat(vat), rat(net)
		return Document{
			VAT: []VAT{{Category: category, Rate: rat(rate), Taxable: rat(taxable), Amount: tax}},
			Lines: []Line{{VATCategory: category, VATRate: rat(rate), Net: sum, Quantity: rat(quantity), Price: rat(price),
				PriceQuantity: rat(base), Allowances: allowances}},
			Totals: Totals{Lines: sum, Allowances: rat("0"), Charges: rat("0"), Net: sum, VAT: tax, Gross: new(big.Rat).Add(sum, tax),
				Prepaid: rat("0"), Rounding: rat("0"), Payable: new(big.Rat).Add(sum, tax)},
		}
	}
	// taxed is a line of 100 whose category states taxable and vat.
	taxed := func(category, rate, taxable, vat string) Document {
		return one(category, rate, taxable, vat, "100", "1", "100", "1")
	}
	line := func(net, quantity, price, base string, allowances ...Allowance) Document {
		return one("Z", "0", net, "0", net, quantity, price, base, allowances...)
	}
	less, more := Allowance{Amount: rat("10")}, Allowance{Charge: true, Amount: rat("4")}
	for name, c := range map[string]struct {
		d    Document
		want Check // empty for none
	}{
		"VAT of 5000 on 100":        {taxed("S", "25", "100", "5000"), CheckVATAmount},
		"VAT less than 1 over":      {taxed("S", "25", "100", "25.99"), ""},
		"VAT 1 over":                {taxed("S", "25", "100", "26"), CheckVATAmount},
		"VAT 1 under":               {taxed("S", "25", "100", "24"), CheckVATAmount},
		"VAT of the wrong sign":     {taxed("S", "25", "100", "-25"), CheckVATAmount},
		"VAT rounded first":         {taxed("S", "25.005", "100", "26"), ""},
		"Canary Islands, less than": {taxed("L", "7", "100", "7.99"), ""},
		"Ceuta, 1 over":             {taxed("M", "4", "100", "5"), CheckVATAmount},
		"zero rated with an øre":    {taxed("Z", "0", "100", "0.01"), CheckVATAmount},
		"reverse charge with VAT":   {taxed("AE", "25", "100", "25"), CheckVATAmount},
		"taxable, S, less than 1":   {taxed("S", "25", "100.99", "25"), ""},
		"taxable, S, 1":             {taxed("S", "25", "101", "25"), CheckVATTaxable},
		"taxable, L, less than 1":   {taxed("L", "7", "99.01", "7"), ""},
		"taxable, M, less than 1":   {taxed("M", "4", "99.01", "4"), ""},
		"taxable, Z, an øre":        {taxed("Z", "0", "100.01", "0"), CheckVATTaxable},
		"taxable, E, an øre":        {taxed("E", "0", "100.01", "0"), CheckVATTaxable},
		"taxable, O, an øre":        {taxed("O", "0", "99.99", "0"), CheckVATTaxable},
		"taxable, AE, an øre":       {taxed("AE", "0", "100.01", "0"), CheckVATTaxable},
		"taxable, K, an øre":        {taxed("K", "0", "100.01", "0"), CheckVATTaxable},
		"taxable, G, an øre":        {taxed("G", "0", "100.01", "0"), CheckVATTaxable},
		"line, 0.02 over":           {line("100.02", "1", "100", "1"), ""},
		"line, 0.03 over":           {line("100.03", "1", "100", "1"), CheckLineNet},
		"line, 0.02 under":          {line("99.98", "1", "100", "1"), ""},
		"line, 0.03 under":          {line("99.97", "1", "100", "1"), CheckLineNet},
		"line, a price for 100":     {line("30", "150", "20", "100"), ""},
		"line, allowance, charge":   {line("94", "1", "100", "1", less, more), ""},
		"line, allowance left out":  {line("100", "1", "100", "1", less), CheckLineNet},
		"line, a credited quantity": {line("-100", "-1", "100", "1"), ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := c.d.Mismatches()
			if c.want == "" && len(m) != 0 || c.want != "" && (len(m) != 1 || m[0].Check != c.want) {
				t.Fatalf("mismatches %+v, want %q", m, c.want)
			}
			if c.want == CheckLineNet && m[0].Line != 1 {
				t.Errorf("line %d, want the first", m[0].Line)
			}
		})
	}
	// Less than 1 under a rate no row of the breakdown has is still a mismatch.
	d := taxed("S", "25", "100", "25")
	d.Lines = append(d.Lines, Line{VATCategory: "S", VATRate: rat("15"), Net: rat("0.50"), Quantity: rat("1"), Price: rat("0.50"), PriceQuantity: rat("1")})
	d.Totals.Lines, d.Totals.Net = rat("100.50"), rat("100.50")
	d.Totals.Gross, d.Totals.Payable = rat("125.50"), rat("125.50")
	if m := d.Mismatches(); len(m) != 1 || m[0].Check != CheckVATTaxable {
		t.Errorf("mismatches %+v, want the rate without a row", m)
	}
}

func TestMismatches(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		file, old, new string
		want           []Check
	}{
		"line sum":              {"invoice-full.xml", ">350.05<", ">350.04<", []Check{CheckLines, CheckNet}},
		"allowances":            {"invoice-full.xml", `<AllowanceTotalAmount currencyID="EUR">30.00</AllowanceTotalAmount>`, "", []Check{CheckAllowances, CheckNet}},
		"charges":               {"invoice-full.xml", `<ChargeTotalAmount currencyID="EUR">10.00`, `<ChargeTotalAmount currencyID="EUR">11.00`, []Check{CheckCharges, CheckNet}},
		"VAT":                   {"invoice-full.xml", `<TaxAmount currencyID="EUR">70.01</TaxAmount>`, `<TaxAmount currencyID="EUR">70.02</TaxAmount>`, []Check{CheckVAT, CheckGross}},
		"payable":               {"invoice-full.xml", `<PayableAmount currencyID="EUR">300.00`, `<PayableAmount currencyID="EUR">3000.00`, []Check{CheckPayable}},
		"prepaid":               {"invoice-full.xml", `<PrepaidAmount currencyID="EUR">100.00</PrepaidAmount>`, "", []Check{CheckPayable}},
		"øre off, a category":   {"invoice-full.xml", `<TaxableAmount currencyID="EUR">280.05`, `<TaxableAmount currencyID="EUR">279.06`, nil},
		"krone off, a category": {"invoice-full.xml", `<TaxableAmount currencyID="EUR">280.05`, `<TaxableAmount currencyID="EUR">279.05`, []Check{CheckVATTaxable}},
		"no breakdown for the line's rate": {"invoice-minimal.xml", "<cbc:Percent>25</cbc:Percent>", "<cbc:Percent>15</cbc:Percent>",
			[]Check{CheckVATAmount, CheckVATTaxable, CheckVATTaxable}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			doc := fixture(t, c.file)
			if !strings.Contains(doc, c.old) {
				t.Fatalf("the fixture has no %q", c.old)
			}
			d := mustRead(t, strings.Replace(doc, c.old, c.new, 1))
			var got []Check
			for _, m := range d.Mismatches() {
				got = append(got, m.Check)
			}
			if len(got) != len(c.want) {
				t.Fatalf("mismatches %v, want %v", got, c.want)
			}
			for i := range got {
				if got[i] != c.want[i] {
					t.Fatalf("mismatches %v, want %v", got, c.want)
				}
			}
		})
	}
}

func TestMismatch_SaysHowMuch(t *testing.T) {
	t.Parallel()
	d := mustRead(t, with(t, ">125.00</cbc:PayableAmount>", ">126.50</cbc:PayableAmount>"))
	m := d.Mismatches()
	if len(m) != 1 || m[0].Stated.Cmp(rat("126.50")) != 0 || m[0].Computed.Cmp(rat("125")) != 0 {
		t.Errorf("mismatches %+v, want 126.50 stated and 125 computed", m)
	}
}
