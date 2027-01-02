package ehfin

import (
	"math/big"
	"reflect"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

func rat(s string) *big.Rat {
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		panic("not a decimal: " + s)
	}
	return r
}

// equal compares two values field by field, numbers by what they are.
func equal(t *testing.T, got, want any) {
	t.Helper()
	compare(t, "", reflect.ValueOf(got), reflect.ValueOf(want))
}

func compare(t *testing.T, path string, got, want reflect.Value) {
	t.Helper()
	if g, ok := got.Interface().(*big.Rat); ok {
		w := want.Interface().(*big.Rat)
		if (g == nil) != (w == nil) || g != nil && g.Cmp(w) != 0 {
			t.Errorf("%s = %v, want %v", path, g, w)
		}
		return
	}
	switch got.Kind() {
	case reflect.Struct:
		for i := range got.NumField() {
			compare(t, path+"."+got.Type().Field(i).Name, got.Field(i), want.Field(i))
		}
	case reflect.Slice:
		if got.Len() != want.Len() {
			t.Errorf("%s has %d, want %d", path, got.Len(), want.Len())
			return
		}
		for i := range got.Len() {
			compare(t, path, got.Index(i), want.Index(i))
		}
	case reflect.Pointer:
		if got.IsNil() || want.IsNil() {
			if got.IsNil() != want.IsNil() {
				t.Errorf("%s = %v, want %v", path, got, want)
			}
			return
		}
		compare(t, path, got.Elem(), want.Elem())
	default:
		if !got.Equal(want) {
			t.Errorf("%s = %q, want %q", path, got, want)
		}
	}
}

func TestRead_EveryField(t *testing.T) {
	t.Parallel()
	got := mustRead(t, fixture(t, "invoice-full.xml"))
	org := func(n string) ID { return ID{"0192", n} }
	equal(t, got, Document{
		Kind: KindInvoice, TypeCode: "380", Number: "F-2026/881", IssueDate: "2026-12-15", DueDate: "2027-01-14",
		TaxDate: "2026-12-14", Currency: "EUR", TaxCurrency: "NOK", Note: "Takk for handelen.\nRing oss gjerne.",
		AccountingCost: "4300:AVD2", BuyerReference: "Ref. Prøve Person", OrderReference: "PO-4471", SalesOrder: "SO-9",
		ContractReference: "K-4", ProjectReference: "P-6", TenderReference: "AN-3", DespatchReference: "PS-1",
		ReceivingReference: "VM-2", Object: ID{"AWV", "OBJ-5"}, PaymentTerms: "30 dager netto",
		Period:   Period{"2026-12-01", "2026-12-14"},
		Credited: []Reference{{"F-2026/700", "2026-11-01"}, {Number: "F-2026/701"}},
		Seller: Party{
			Endpoint: org("923456783"), IDs: []ID{{"0088", "7080000000012"}, {"", "L-77"}}, Name: "Prøveverksted & Sønn AS",
			TradingName: "Prøveverksted", LegalID: org("923456783"), LegalForm: "AS", VATNumber: "NO923456783MVA",
			TaxRegistration: "Foretaksregisteret",
			Address:         Address{"Oppdiktet vei 1", "Bakgården", "Port 3", "0155", "Oslo", "Oslo fylke", "NO"},
			ContactName:     "Test Selger", Phone: "+47 00 00 00 00", Email: "faktura@leverandor.example",
		},
		Buyer:             Party{Endpoint: org("987654325"), Name: "Prøvekunde AS", LegalID: org("987654325"), Address: Address{City: "Heimdal", Country: "NO"}},
		Payee:             &Party{Name: "Oppdiktet Factoring AS", LegalID: org("876543214")},
		TaxRepresentative: &Party{Name: "Oppdiktet Representant AS", VATNumber: "NO876543214MVA"},
		Delivery:          &Delivery{Date: "2026-12-13", Place: ID{"0088", "7080000000029"}, Name: "Lageret", Address: Address{Line1: "Lagerveien 2", Country: "NO"}},
		Payments: []Payment{
			{Code: "30", CodeName: "Credit transfer", Reference: "1234567897", Account: "NO9386011117947", AccountName: "Driftskonto", BIC: "DNBANOKKXXX"},
			{Code: "48", CardNumber: "1234", CardHolder: "Test Kjøper"},
			{Code: "59", Mandate: "M-1", DebitedAccount: "12345678903"},
		},
		Allowances: []Allowance{
			{ReasonCode: "95", Reason: "Rabatt", Amount: rat("30"), Base: rat("300"), Percent: rat("10"), VATCategory: "S", VATRate: rat("25")},
			{Charge: true, Reason: "Frakt", Amount: rat("10"), VATCategory: "S", VATRate: rat("25")},
		},
		VAT: []VAT{
			{Category: "S", Rate: rat("25"), Taxable: rat("280.05"), Amount: rat("70.01")},
			{Category: "E", Rate: rat("0"), Taxable: rat("50"), Amount: rat("0"), ReasonCode: "VATEX-EU-132", Reason: "Unntatt"},
		},
		Totals: Totals{
			Lines: rat("350.05"), Allowances: rat("30"), Charges: rat("10"), Net: rat("330.05"), VAT: rat("70.01"), Gross: rat("400.06"),
			Prepaid: rat("100"), Rounding: rat("-0.06"), Payable: rat("300"), VATInTaxCurrency: rat("820.52"),
		},
		Lines: []Line{
			{
				ID: "1", Note: "Hastelevering", Name: "Spiker", Description: "Galvaniserte", Quantity: rat("12.345"), Unit: "KGM",
				Net: rat("300.05"), Price: rat("2468.5297691373025"), PriceQuantity: rat("100"), PriceUnit: "KGM",
				VATCategory: "S", VATRate: rat("25"), Allowances: []Allowance{{Reason: "Kvantum", Amount: rat("4.69")}},
				AccountingCost: "4300", Period: Period{"2026-12-02", "2026-12-03"}, OrderLine: "7", Object: ID{"AWV", "MÅL-1"},
				SellerItem: "DERES-1", BuyerItem: "VÅR-1", StandardItem: ID{"0160", "07080000000012"},
				Classes: []ID{{"STI", "31162000"}}, OriginCountry: "SE", Properties: []Property{{"Farge", "Sølv"}},
			},
			{
				ID: "2", Name: "Kurs", Quantity: rat("0.5"), Unit: "HUR", Net: rat("50"), Price: rat("100"), PriceQuantity: rat("1"),
				VATCategory: "E", VATRate: rat("0"),
			},
		},
		Attachments: []Attachment{
			{Position: 1, ID: "Faktura", Description: "Visning", Embedded: true, FileName: "faktura 881.pdf", ContentType: "application/pdf", Content: []byte("%PDF-1.4\n%%EOF\n")},
			{Position: 2, ID: "Timer", Embedded: true, FileName: "timer.csv", ContentType: "text/csv", Content: []byte("dato;timer\n2026-12-01;4\n")},
			{Position: 3, ID: "Vilkår", Link: "https://leverandor.example/vilkar?a=1&b=2"},
		},
	})
	if m := got.Mismatches(); len(m) != 0 {
		t.Errorf("mismatches %+v, want none", m)
	}
}

// A credit note names its project in an additional reference, and its due
// date, if it has one, with the payment means.
func TestRead_CreditNote(t *testing.T) {
	t.Parallel()
	d := mustRead(t, fixture(t, "credit-note.xml"))
	if d.Kind != KindCreditNote || d.TypeCode != "381" || d.Number != "K-12" || d.DueDate != "2027-02-01" || d.ProjectReference != "P-6" {
		t.Errorf("read as %+v", d)
	}
	equal(t, d.Credited, []Reference{{"1001", "2027-01-02"}})
	if len(d.Attachments) != 0 || len(d.Lines) != 1 || len(d.Mismatches()) != 0 {
		t.Errorf("%d attachments, %d lines, mismatches %+v", len(d.Attachments), len(d.Lines), d.Mismatches())
	}
}

// A negative invoice keeps its signs: turning it round is the draft's.
func TestRead_NegativeInvoice(t *testing.T) {
	t.Parallel()
	doc := strings.NewReplacer(">100.00<", ">-100.00<", ">25.00<", ">-25.00<", ">125.00<", ">-125.00<", `"C62">1<`, `"C62">-1<`).
		Replace(fixture(t, "invoice-minimal.xml"))
	d := mustRead(t, doc)
	if d.Kind != KindInvoice || d.Totals.Payable.Cmp(rat("-125")) != 0 || d.Lines[0].Quantity.Cmp(rat("-1")) != 0 || len(d.Mismatches()) != 0 {
		t.Errorf("read as %+v", d)
	}
}

// Every default-ignorable code point of Unicode (DerivedCoreProperties.txt)
// goes: a reader sees none of them.
func TestClean_DefaultIgnorable(t *testing.T) {
	t.Parallel()
	for _, r := range [][2]rune{
		{0xad, 0xad}, {0x34f, 0x34f}, {0x61c, 0x61c}, {0x115f, 0x1160}, {0x17b4, 0x17b5}, {0x180b, 0x180f}, {0x200b, 0x200f},
		{0x202a, 0x202e}, {0x2060, 0x206f}, {0x3164, 0x3164}, {0xfe00, 0xfe0f}, {0xfeff, 0xfeff}, {0xffa0, 0xffa0},
		{0xfff0, 0xfff8}, {0x1bca0, 0x1bca3}, {0x1d173, 0x1d17a}, {0xe0000, 0xe0fff},
	} {
		for c := r[0]; c <= r[1]; c++ {
			if got := clean("10" + string(c) + "01"); got != "1001" {
				t.Errorf("U+%04X survives in %q", c, got)
			}
		}
	}
}

func TestClean(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"  a\t b\r\n c ":          "a b c",
		"8601\u200b11\u206017947": "86011117947",
		"\u202e74971111068\u202c": "74971111068",
		"a\u0007\u009bb":          "ab",
		"a\U000e0041b":            "ab",
		// The default-ignorable characters that are no format characters.
		"10\u034f01": "1001", "10\u316401": "1001", "10\ufe0f01": "1001", "10\u115f\u1160\u17b4\u17b5\uffa001": "1001",
		"10\u180b\u180f\u2065\ufff0\U000e0100\U000e0fff01": "1001",
		"a\u00a0b":       "a b",
		"Blåbærsyltetøy": "Blåbærsyltetøy",
	} {
		if got := clean(in); got != want {
			t.Errorf("clean(%q) = %q, want %q", in, got, want)
		}
	}
	if got := cleanLines("\r\n a \r\n\r\n b\u2028c\n"); got != "a\n\nb\nc" {
		t.Errorf("cleanLines = %q", got)
	}
}

// checkPromises holds a document to what the package says of every one.
func checkPromises(t *testing.T, d Document) {
	t.Helper()
	if d.Kind != KindInvoice && d.Kind != KindCreditNote || d.Number == "" || d.IssueDate == "" || len(d.Currency) != 3 ||
		d.Seller.Name == "" || d.Buyer.Name == "" || len(d.Lines) == 0 || len(d.Lines) > defaultLimits.lines {
		t.Fatalf("accepted without what every document has: %+v", d)
	}
	for _, r := range []*big.Rat{d.Totals.Lines, d.Totals.Allowances, d.Totals.Charges, d.Totals.Net, d.Totals.VAT, d.Totals.Gross,
		d.Totals.Prepaid, d.Totals.Rounding, d.Totals.Payable} {
		amount(t, r)
	}
	for _, v := range d.VAT {
		amount(t, v.Taxable)
		amount(t, v.Amount)
	}
	for _, a := range d.Allowances {
		amount(t, a.Amount)
	}
	for _, l := range d.Lines {
		amount(t, l.Net)
		if l.Quantity == nil || l.Price == nil || l.PriceQuantity.Sign() <= 0 || l.Name == "" || l.VATCategory == "" {
			t.Fatalf("a line without what every line has: %+v", l)
		}
	}
	files, size := 0, 0
	for _, a := range d.Attachments {
		if strings.ContainsAny(a.FileName, `/\`) || a.Embedded && a.FileName == "" {
			t.Fatalf("a file called %q", a.FileName)
		}
		if a.Embedded && (len(a.Content) > 0) == (a.Skipped != "") {
			t.Fatalf("%q is both taken out and skipped, or neither", a.FileName)
		}
		if len(a.Content) > 0 {
			files, size = files+1, size+len(a.Content)
		}
	}
	if files > defaultLimits.attachments || size > defaultLimits.attachmentBytes {
		t.Fatalf("%d files of %d bytes taken out", files, size)
	}
	texts(t, reflect.ValueOf(d))
}

func amount(t *testing.T, r *big.Rat) {
	t.Helper()
	if r == nil || !new(big.Rat).Mul(r, big.NewRat(100, 1)).IsInt() || new(big.Rat).Abs(r).Cmp(big.NewRat(1_000_000_000_000, 1)) >= 0 {
		t.Fatalf("the amount %v does not fit numeric(14,2)", r)
	}
}

// texts checks every string in v: valid, and nothing in it unseen.
func texts(t *testing.T, v reflect.Value) {
	t.Helper()
	switch v.Kind() {
	case reflect.String:
		s := v.String()
		if !utf8.ValidString(s) || strings.ContainsFunc(s, func(r rune) bool {
			return r != '\n' && unicode.In(r, unicode.Cc, unicode.Cf, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector)
		}) {
			t.Fatalf("the text %q", s)
		}
	case reflect.Struct:
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				texts(t, v.Field(i))
			}
		}
	case reflect.Slice:
		if v.Type().Elem().Kind() != reflect.Uint8 {
			for i := range v.Len() {
				texts(t, v.Index(i))
			}
		}
	case reflect.Pointer:
		if !v.IsNil() {
			texts(t, v.Elem())
		}
	}
}
