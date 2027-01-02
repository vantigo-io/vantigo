package integration_test

import (
	"encoding/json"
	"math/big"
	"os"
	"path/filepath"
	"testing"

	"github.com/vantigo-io/vantigo/server/internal/accounting/ehfin"
	"github.com/vantigo-io/vantigo/server/internal/invoices/ehf"
)

// Accounting's reader of incoming EHF on what Invoices renders (incoming EHF
// design §15). The two packages share no code, so each checks the other.

func decimalOf(t *testing.T, s string) *big.Rat {
	t.Helper()
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		t.Fatalf("not a decimal: %s", s)
	}
	return r
}

// readBack renders d and compares what Accounting reads with want, as JSON:
// exact decimals are written by their value.
func readBack(t *testing.T, d ehf.Document, want ehfin.Document) {
	t.Helper()
	doc, err := ehf.Render(d)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ehfin.Read(t.Context(), doc)
	if err != nil {
		t.Fatal(err)
	}
	gotJSON, err := json.MarshalIndent(got, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	wantJSON, err := json.MarshalIndent(want, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	if string(gotJSON) != string(wantJSON) {
		t.Errorf("read back as %s\nwant %s", gotJSON, wantJSON)
	}
	if m := got.Mismatches(); len(m) != 0 {
		t.Errorf("mismatches %+v, want none", m)
	}
}

func TestEhfin_ReadsBackWhatInvoicesRenders(t *testing.T) {
	t.Parallel()
	n := func(s string) *big.Rat { return decimalOf(t, s) }
	pdf := []byte("%PDF-1.4\n%%EOF\n")
	sent := ehf.Document{
		Kind: ehf.KindInvoice, Language: "nb", Number: "10046", IssueDate: "2026-10-01", DueDate: "2026-10-15",
		Currency: "EUR", TaxCurrencyCode: "NOK", VATTotalNOK: n("30166.13"),
		BuyerReference: "Ola Nordmann", OrderReference: "PO-4471", ProjectReference: "P-6",
		Deducted:      []ehf.DocumentReference{{Number: "10040", IssueDate: "2026-09-15"}},
		DeliveryDate:  "2026-09-30",
		DeliveryPlace: &ehf.Address{Line1: "Lagerveien 2", PostalCode: "0581", City: "Oslo", Country: "NO"},
		Seller: ehf.Seller{
			PeppolID: "0192:923456783", Name: "Oppdiktet Selger & Sønn AS",
			Address:            ehf.Address{Line1: "Storgata 1", Line2: "3. etasje", PostalCode: "0155", City: "Oslo", Country: "NO"},
			OrganisationNumber: "923456783", VATRegistered: true, Foretaksregisteret: true, Email: "faktura@selger.example",
		},
		Buyer: ehf.Buyer{
			PeppolID: "0192:987654325", Name: "Oppdiktet Kjøper AS",
			Address:            ehf.Address{Line1: "Industriveien 12", PostalCode: "7080", City: "Heimdal", Region: "Trøndelag", Country: "NO"},
			OrganisationNumber: "987654325", VATRegistered: true,
		},
		Payment: ehf.Payment{BankAccount: "86011117947", IBAN: "NO9386011117947", BIC: "DNBANOKKXXX", KID: "1234567897", KIDAlgorithm: "mod10"},
		Lines: []ehf.Line{
			{
				ID: "1", Description: "Kontorstoler", Unit: "stk", Quantity: n("4"), UnitPrice: n("2499"), DiscountPercent: n("10"),
				Gross: n("9996"), Allowance: n("999.60"), Net: n("8996.40"), Category: "S", Rate: n("25"),
			},
			{
				ID: "2", Description: "Strøm", Unit: "kWh", Quantity: n("1234.567"), UnitPrice: n("1.05300001"), DiscountPercent: n("0"),
				Gross: n("1300"), Allowance: n("0"), Net: n("1300"), Category: "S", Rate: n("25"),
				Properties: []ehf.ItemProperty{{Name: ehf.MeteringPointProperty, Value: "707057500012345678"}},
			},
			{
				ID: "3", Description: "Utleie", Unit: "mnd", Quantity: n("1"), UnitPrice: n("100"), DiscountPercent: n("0"),
				Gross: n("100"), Allowance: n("0"), Net: n("100"), Category: "E", Rate: n("0"),
			},
		},
		VAT: []ehf.VATRow{
			{Category: "S", Rate: n("25"), Taxable: n("10296.40"), Amount: n("2574.10")},
			{Category: "E", Rate: n("0"), Taxable: n("100"), Amount: n("0"), ExemptionReason: "Unntatt fra merverdiavgift"},
		},
		NetTotal: n("10396.40"), VATTotal: n("2574.10"), GrossTotal: n("12970.50"),
		PDF: pdf, PDFName: "faktura-10046.pdf",
	}
	zero, one := new(big.Rat), big.NewRat(1, 1)
	want := ehfin.Document{
		Kind: ehfin.KindInvoice, TypeCode: "380", Number: "10046", IssueDate: "2026-10-01", DueDate: "2026-10-15",
		Currency: "EUR", TaxCurrency: "NOK", BuyerReference: "Ola Nordmann", OrderReference: "PO-4471", ProjectReference: "P-6",
		PaymentTerms: "Forfall 15.10.2026", Credited: []ehfin.Reference{{Number: "10040", IssueDate: "2026-09-15"}},
		Seller: ehfin.Party{
			Endpoint: ehfin.ID{Scheme: "0192", Value: "923456783"}, Name: "Oppdiktet Selger & Sønn AS", TradingName: "Oppdiktet Selger & Sønn AS",
			LegalID: ehfin.ID{Scheme: "0192", Value: "923456783"}, VATNumber: "NO923456783MVA", TaxRegistration: "Foretaksregisteret",
			Address: ehfin.Address{Line1: "Storgata 1", Line2: "3. etasje", PostalCode: "0155", City: "Oslo", Country: "NO"},
			Email:   "faktura@selger.example",
		},
		Buyer: ehfin.Party{
			Endpoint: ehfin.ID{Scheme: "0192", Value: "987654325"}, Name: "Oppdiktet Kjøper AS",
			LegalID: ehfin.ID{Scheme: "0192", Value: "987654325"}, VATNumber: "NO987654325MVA",
			Address: ehfin.Address{Line1: "Industriveien 12", PostalCode: "7080", City: "Heimdal", Region: "Trøndelag", Country: "NO"},
		},
		Delivery: &ehfin.Delivery{Date: "2026-09-30", Address: ehfin.Address{Line1: "Lagerveien 2", PostalCode: "0581", City: "Oslo", Country: "NO"}},
		Payments: []ehfin.Payment{{Code: "30", Reference: "1234567897", Account: "NO9386011117947", BIC: "DNBANOKKXXX"}},
		VAT: []ehfin.VAT{
			{Category: "S", Rate: n("25"), Taxable: n("10296.40"), Amount: n("2574.10")},
			{Category: "E", Rate: zero, Taxable: n("100"), Amount: zero, Reason: "Unntatt fra merverdiavgift"},
		},
		Totals: ehfin.Totals{
			Lines: n("10396.40"), Allowances: zero, Charges: zero, Net: n("10396.40"), VAT: n("2574.10"), Gross: n("12970.50"),
			Prepaid: zero, Rounding: zero, Payable: n("12970.50"), VATInTaxCurrency: n("30166.13"),
		},
		Lines: []ehfin.Line{
			{
				ID: "1", Name: "Kontorstoler", Quantity: n("4"), Unit: ehf.UnitCode("stk"), Net: n("8996.40"), Price: n("2499"), PriceQuantity: one,
				VATCategory: "S", VATRate: n("25"),
				Allowances: []ehfin.Allowance{{ReasonCode: "95", Reason: "Rabatt", Amount: n("999.60"), Base: n("9996"), Percent: n("10")}},
			},
			{
				ID: "2", Name: "Strøm", Quantity: n("1234.567"), Unit: ehf.UnitCode("kWh"), Net: n("1300"), Price: n("1.05300001"), PriceQuantity: one,
				VATCategory: "S", VATRate: n("25"), Properties: []ehfin.Property{{Name: ehf.MeteringPointProperty, Value: "707057500012345678"}},
			},
			{
				ID: "3", Name: "Utleie", Quantity: one, Unit: ehf.UnitCode("mnd"), Net: n("100"), Price: n("100"), PriceQuantity: one,
				VATCategory: "E", VATRate: zero,
			},
		},
		Attachments: []ehfin.Attachment{{
			Position: 1, ID: "10046", Description: "Faktura (PDF)", Embedded: true, FileName: "faktura-10046.pdf",
			ContentType: "application/pdf", Content: pdf,
		}},
	}
	readBack(t, sent, want)

	// The same as a credit note: no due date and no payment, the invoice it
	// credits, and the project in an additional reference.
	sent.Kind, sent.DueDate, sent.Deducted = ehf.KindCreditNote, "", nil
	sent.Original = &ehf.DocumentReference{Number: "10040", IssueDate: "2026-09-15"}
	want.Kind, want.TypeCode, want.DueDate, want.Payments = ehfin.KindCreditNote, "381", "", nil
	want.PaymentTerms, want.Attachments[0].Description = "Kreditnota – beløpet godskrives", "Kreditnota (PDF)"
	readBack(t, sent, want)
}

// Every golden of the sender is read, and adds up.
func TestEhfin_ReadsEveryGolden(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob(filepath.Join("..", "invoices", "ehf", "testdata", "golden", "*.xml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no goldens: %v", err)
	}
	for _, f := range files {
		doc, err := os.ReadFile(f) //nolint:gosec // the repository's own goldens
		if err != nil {
			t.Fatal(err)
		}
		d, err := ehfin.Read(t.Context(), doc)
		if err != nil {
			t.Errorf("%s: %v", filepath.Base(f), err)
			continue
		}
		if m := d.Mismatches(); len(m) != 0 {
			t.Errorf("%s: mismatches %+v", filepath.Base(f), m)
		}
		if len(d.Attachments) != 1 || d.Attachments[0].Skipped != "" {
			t.Errorf("%s: attachments %+v, want its PDF", filepath.Base(f), d.Attachments)
		}
	}
}
