package ehfin

import (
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
	// What a float would lose is kept.
	if got, _ := parseDecimal("0.33333333333333333333", maxNumberDecimals); got.Cmp(rat("0.33333333333333333333")) != 0 {
		t.Errorf("0.33333333333333333333 = %v", got)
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
			[]Check{CheckVATTaxable, CheckVATTaxable}},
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
