package ehfin

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func fixture(t testing.TB, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// with is the minimal invoice with old replaced, once, by new.
func with(t testing.TB, old, new string) string {
	t.Helper()
	doc := fixture(t, "invoice-minimal.xml")
	if !strings.Contains(doc, old) {
		t.Fatalf("the fixture has no %q", old)
	}
	return strings.Replace(doc, old, new, 1)
}

func mustRead(t *testing.T, doc string) Document {
	t.Helper()
	d, err := Read(t.Context(), []byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func refusal(t *testing.T, err error) Refusal {
	t.Helper()
	var r *Refusal
	if !errors.As(err, &r) {
		t.Fatalf("err = %v, want a *Refusal", err)
	}
	return *r
}

func wantRefusal(t *testing.T, err error, reason Reason, rule Rule) Refusal {
	t.Helper()
	r := refusal(t, err)
	if r.Reason != reason || r.Rule != rule {
		t.Errorf("refused as %v, want %s: %s", &r, reason, rule)
	}
	return r
}

// Every document that is not read says why, by a reason and a rule.
func TestRead_Refuses(t *testing.T) {
	t.Parallel()
	const (
		customization = "<cbc:CustomizationID>urn:cen.eu:en16931:2017#compliant#urn:fdc:peppol.eu:2017:poacc:billing:3.0</cbc:CustomizationID>"
		payable       = `<cbc:PayableAmount currencyID="NOK">125.00</cbc:PayableAmount>`
		number        = "<cbc:ID>1001</cbc:ID>"
		header        = `<?xml version="1.0" encoding="UTF-8"?>`
		line          = "  <cac:InvoiceLine>"
	)
	minimal := fixture(t, "invoice-minimal.xml")
	cases := map[string]struct {
		doc    string
		reason Reason
		rule   Rule
	}{
		"empty":                      {"", Unreadable, RuleSyntax},
		"not XML":                    {"%PDF-1.4", Unreadable, RuleSyntax},
		"cut short":                  {minimal[:len(minimal)/2], Unreadable, RuleSyntax},
		"wrong end":                  {with(t, "1001</cbc:ID>", "1001</cbc:Id>"), Unreadable, RuleSyntax},
		"text after the document":    {minimal + "x", Unreadable, RuleSyntax},
		"two documents":              {minimal + `<Invoice xmlns="` + nsInvoice + `"/>`, Unreadable, RuleSyntax},
		"undefined entity":           {with(t, "Skruer", "&skruer;"), Unreadable, RuleSyntax},
		"NUL":                        {with(t, "Skruer", "&#0;"), Unreadable, RuleSyntax},
		"attribute twice":            {with(t, `<cbc:PayableAmount currencyID="NOK"`, `<cbc:PayableAmount currencyID="NOK" currencyID="EUR"`), Unreadable, RuleSyntax},
		"XML 1.1":                    {with(t, `version="1.0"`, `version="1.1"`), Unreadable, RuleSyntax},
		"DOCTYPE":                    {with(t, header, header+`<!DOCTYPE Invoice>`), Unreadable, RuleDeclaration},
		"external entity":            {with(t, header, header+`<!DOCTYPE i [<!ENTITY x SYSTEM "file:///etc/passwd">]>`), Unreadable, RuleDeclaration},
		"DOCTYPE inside":             {with(t, number, `<!DOCTYPE i>`+number), Unreadable, RuleDeclaration},
		"entity bomb":                {with(t, header, header+bomb()), Unreadable, RuleDeclaration},
		"Latin-1 declared":           {with(t, "UTF-8", "ISO-8859-1"), Unreadable, RuleEncoding},
		"Latin-1 bytes":              {with(t, "Skruer", "M\xf8bler"), Unreadable, RuleEncoding},
		"UTF-16":                     {utf16(minimal), Unreadable, RuleEncoding},
		"undeclared prefix":          {with(t, number, "<cbd:ID>1001</cbd:ID>"), Unreadable, RuleNamespace},
		"prefix out of scope":        {with(t, "<cbc:ID>1001", `<e:X xmlns:e="myerp"/><e:Y/><cbc:ID>1001`), Unreadable, RuleNamespace},
		"undeclared attribute":       {with(t, number, `<cbc:ID q:a="1">1001</cbc:ID>`), Unreadable, RuleNamespace},
		"another document":           {`<Order xmlns="urn:oasis:names:specification:ubl:schema:xsd:Order-2"/>`, Unsupported, RuleRoot},
		"no namespace":               {`<Invoice/>`, Unsupported, RuleRoot},
		"credit note as an Invoice":  {with(t, nsInvoice, nsCreditNote), Unsupported, RuleRoot},
		"self-billing":               {with(t, "poacc:billing:3.0", "poacc:selfbilling:3.0"), Unsupported, RuleCustomization},
		"no customization":           {with(t, customization, ""), Unsupported, RuleCustomization},
		"self-billed type":           {with(t, ">380<", ">389<"), Unsupported, RuleType},
		"credit type on an invoice":  {with(t, ">380<", ">381<"), Unsupported, RuleType},
		"type is not a code":         {with(t, ">380<", ">commercial<"), Unsupported, RuleType},
		"no type":                    {with(t, "<cbc:InvoiceTypeCode>380</cbc:InvoiceTypeCode>", ""), Unreadable, RuleMissing},
		"no number":                  {with(t, number, ""), Unreadable, RuleMissing},
		"blank number":               {with(t, number, "<cbc:ID> </cbc:ID>"), Unreadable, RuleMissing},
		"invisible number":           {with(t, number, "<cbc:ID>\u200b</cbc:ID>"), Unreadable, RuleMissing},
		"no amount due":              {with(t, payable, ""), Unreadable, RuleMissing},
		"rate missing":               {with(t, "<cbc:Percent>25</cbc:Percent>", ""), Unreadable, RuleMissing},
		"no line":                    {minimal[:strings.Index(minimal, line)] + "</Invoice>", Unreadable, RuleMissing},
		"credit note lines":          {strings.NewReplacer("cac:InvoiceLine", "cac:CreditNoteLine").Replace(minimal), Unreadable, RuleMissing},
		"two numbers":                {with(t, number, number+number), Unreadable, RuleRepeated},
		"two amounts due":            {with(t, payable, payable+payable), Unreadable, RuleRepeated},
		"two blocks of totals":       {with(t, "  <cac:LegalMonetaryTotal>", "<cac:LegalMonetaryTotal/><cac:LegalMonetaryTotal>"), Unreadable, RuleRepeated},
		"two VAT totals":             {with(t, "  <cac:TaxTotal>", `<cac:TaxTotal><cbc:TaxAmount currencyID="NOK">1</cbc:TaxAmount></cac:TaxTotal><cac:TaxTotal>`), Unreadable, RuleRepeated},
		"elements in a value":        {with(t, number, "<cbc:ID>10<cbc:Note>x</cbc:Note>01</cbc:ID>"), Unreadable, RuleContent},
		"only elements in a value":   {with(t, number, "<cbc:ID><cbc:Note>1001</cbc:Note></cbc:ID>"), Unreadable, RuleContent},
		"text among elements":        {with(t, "<cac:LegalMonetaryTotal>", "<cac:LegalMonetaryTotal>125"), Unreadable, RuleContent},
		"amount with a comma":        {with(t, payable, strings.Replace(payable, "125.00", "125,00", 1)), Unreadable, RuleNumber},
		"amount with an exponent":    {with(t, payable, strings.Replace(payable, "125.00", "1e9", 1)), Unreadable, RuleNumber},
		"absurd amount":              {with(t, payable, strings.Replace(payable, "125.00", "1234567890123", 1)), Unreadable, RuleNumber},
		"amount of three decimals":   {with(t, payable, strings.Replace(payable, "125.00", "125.001", 1)), Unreadable, RuleNumber},
		"rate above 100":             {with(t, ">25</cbc:Percent>", ">101</cbc:Percent>"), Unreadable, RuleNumber},
		"rate below 0":               {with(t, ">25</cbc:Percent>", ">-25</cbc:Percent>"), Unreadable, RuleNumber},
		"price for no units":         {with(t, ">100</cbc:PriceAmount>", ">100</cbc:PriceAmount><cbc:BaseQuantity>0</cbc:BaseQuantity>"), Unreadable, RuleNumber},
		"date that is no day":        {with(t, "2027-01-02", "2027-02-30"), Unreadable, RuleDate},
		"date with a time zone":      {with(t, "2027-01-02", "2027-01-02Z"), Unreadable, RuleDate},
		"Norwegian date":             {with(t, "2027-01-02", "02.01.2027"), Unreadable, RuleDate},
		"year 0":                     {with(t, "2027-01-02", "0000-01-02"), Unreadable, RuleDate},
		"amount in another currency": {with(t, payable, strings.Replace(payable, "NOK", "EUR", 1)), Unreadable, RuleCurrency},
		"amount in no currency":      {with(t, payable, strings.Replace(payable, ` currencyID="NOK"`, "", 1)), Unreadable, RuleCurrency},
		"not a currency":             {with(t, ">NOK</cbc:DocumentCurrencyCode>", ">kr</cbc:DocumentCurrencyCode>"), Unreadable, RuleCurrency},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := Read(t.Context(), []byte(c.doc))
			wantRefusal(t, err, c.reason, c.rule)
		})
	}
}

// bomb is the billion laughs.
func bomb() string {
	var b strings.Builder
	b.WriteString(`<!DOCTYPE lolz [<!ENTITY a0 "lol">`)
	for i := 1; i < 10; i++ {
		fmt.Fprintf(&b, `<!ENTITY a%d "%s">`, i, strings.Repeat(fmt.Sprintf("&a%d;", i-1), 10))
	}
	return b.String() + "]>"
}

func utf16(s string) string {
	out := []byte{0xff, 0xfe}
	for _, r := range s {
		out = append(out, byte(r), byte(r>>8))
	}
	return string(out)
}

// A refusal points at the element, and repeats nothing the document says.
func TestRefusal_NamesThePlaceNotTheContent(t *testing.T) {
	t.Parallel()
	_, err := Read(t.Context(), []byte(with(t, ">125.00</cbc:PayableAmount>", ">secret</cbc:PayableAmount>")))
	r := wantRefusal(t, err, Unreadable, RuleNumber)
	if r.Element != "cbc:PayableAmount" || r.Line != 39 {
		t.Errorf("at %q, line %d; want cbc:PayableAmount, line 39", r.Element, r.Line)
	}
	_, syntax := Read(t.Context(), []byte(with(t, "</cbc:ID>", "</secret>")))
	for _, err := range []error{err, syntax} {
		if strings.Contains(err.Error(), "secret") {
			t.Errorf("%q repeats the document", err)
		}
	}
}

// Each limit holds one past it and not at it.
func TestRead_Limits(t *testing.T) {
	t.Parallel()
	doc := fixture(t, "invoice-minimal.xml")
	elements := strings.Count(doc, "<c") + 1
	one := func(f func(*limits)) limits { l := defaultLimits; f(&l); return l }
	deep := with(t, "<cbc:ID>1001</cbc:ID>", "<cbc:ID>1001</cbc:ID>"+strings.Repeat("<cac:Party>", 31)+strings.Repeat("</cac:Party>", 31))
	deeper := with(t, "<cbc:ID>1001</cbc:ID>", "<cbc:ID>1001</cbc:ID>"+strings.Repeat("<cac:Party>", 32)+strings.Repeat("</cac:Party>", 32))
	note := func(n int) string {
		return with(t, "  <cbc:DocumentCurrencyCode>", "<cbc:Note>"+strings.Repeat("a", n)+"</cbc:Note><cbc:DocumentCurrencyCode>")
	}
	attributes := func(n int) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, ` a%d="="`, i)
		}
		return with(t, "<cbc:ID>", "<cbc:ID"+b.String()+">")
	}
	// Dropped elements are held to the same limits as those that are read.
	unknown := func(n int) string {
		return with(t, "<cbc:ID>", `<e:E xmlns:e="urn:example:e">`+strings.Repeat("a", n)+"</e:E><cbc:ID>")
	}
	terms := func(n int) string {
		return with(t, "  <cac:TaxTotal>", strings.Repeat("<cac:PaymentTerms/>", n)+"<cac:TaxTotal>")
	}
	start := strings.Index(doc, "  <cac:InvoiceLine>")
	end := strings.Index(doc, "</Invoice>")
	lines := func(n int) string { return doc[:start] + strings.Repeat(doc[start:end], n) + "</Invoice>" }

	cases := map[string]struct {
		lim      limits
		ok, over string
		rule     Rule
	}{
		"bytes":             {one(func(l *limits) { l.bytes = len(doc) }), doc, doc + "\n", RuleBytes},
		"depth":             {defaultLimits, deep, deeper, RuleDepth},
		"elements":          {one(func(l *limits) { l.elements = elements }), doc, terms(1), RuleElements},
		"attributes":        {defaultLimits, attributes(64), attributes(65), RuleAttributes},
		"text":              {defaultLimits, note(64 << 10), note(64<<10 + 1), RuleText},
		"text in pieces":    {defaultLimits, note(1), with(t, "<cbc:ID>", "<cbc:Note>"+strings.Repeat("a<!---->", 64<<10+1)+"</cbc:Note><cbc:ID>"), RuleText},
		"text not read":     {defaultLimits, unknown(64 << 10), unknown(64<<10 + 1), RuleText},
		"text of attribute": {defaultLimits, doc, with(t, `<cbc:ID>`, `<cbc:ID schemeID="`+strings.Repeat("a", 64<<10)+`">`), RuleText},
		"lines":             {defaultLimits, lines(10_000), lines(10_001), RuleLines},
		"repeats":           {defaultLimits, terms(1000), terms(1001), RuleRepeats},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if _, err := read(t.Context(), []byte(c.ok), c.lim); err != nil {
				t.Errorf("at the limit: %v", err)
			}
			_, err := read(t.Context(), []byte(c.over), c.lim)
			wantRefusal(t, err, TooLarge, c.rule)
		})
	}
}

// What is well-formed but unusual is read as XML says it is.
func TestRead_AcceptsUnusualXML(t *testing.T) {
	t.Parallel()
	want := mustRead(t, fixture(t, "invoice-minimal.xml"))
	for name, doc := range map[string]string{
		"byte order mark":             "\xef\xbb\xbf" + fixture(t, "invoice-minimal.xml"),
		"no declaration":              with(t, `<?xml version="1.0" encoding="UTF-8"?>`, ""),
		"CDATA":                       with(t, ">1001<", "><![CDATA[1001]]><"),
		"comment in a value":          with(t, ">1001<", ">10<!-- <cbc:ID> -->01<"),
		"white space":                 with(t, ">1001<", ">\n  1001\n  <"),
		"> in an attribute":           with(t, "<cbc:ID>", "<cbc:ID schemeName='a > b'>"),
		"processing":                  with(t, "<Invoice", `<?xml-stylesheet href="a.xsl"?><Invoice`),
		"an unknown element":          with(t, "<cbc:ID>1001", `<e:X xmlns:e="urn:example:e"><cbc:ID>9</cbc:ID></e:X><cbc:ID>1001`),
		"a namespace without a colon": with(t, "<cbc:ID>1001", `<e:X xmlns:e="myerp" e:a="1"><e:Y/></e:X><cbc:ID>1001`),
		"such a default namespace":    with(t, "<cbc:ID>1001", `<X xmlns="myerp"><Y/></X><cbc:ID>1001`),
		"prefixes swapped":            strings.NewReplacer("cac", "cbc", "cbc", "cac").Replace(fixture(t, "invoice-minimal.xml")),
		"amounts without .00":         strings.ReplaceAll(fixture(t, "invoice-minimal.xml"), ".00<", "<"),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			equal(t, mustRead(t, doc), want)
		})
	}
}

// The reader stops when its caller does, and by itself when its time is out.
func TestRead_Stops(t *testing.T) {
	t.Parallel()
	doc := []byte(fixture(t, "invoice-minimal.xml"))
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Read(canceled, doc); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want the caller's own", err)
	}
	expired, cancel := context.WithDeadline(t.Context(), time.Unix(0, 0))
	defer cancel()
	if _, err := read(expired, doc, defaultLimits); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v, want the deadline", err)
	}
	// Its own time is no fault in the document, so it is no refusal.
	err := ended(t.Context(), context.DeadlineExceeded)
	var r *Refusal
	if !errors.Is(err, ErrTimeout) || errors.As(err, &r) {
		t.Errorf("err = %v, want ErrTimeout and no refusal", err)
	}
}

// A panic is a refusal, and not the process's end.
func TestGuarded(t *testing.T) {
	t.Parallel()
	_, err := guarded(func() (Document, error) { panic("a parser's fault") })
	wantRefusal(t, err, Unreadable, RulePanic)
}

// Whatever the document, Read allocates at most maxAllocated in all and holds
// on to at most maxHeld: the worst documents the limits let through, and those
// they stop. It is not parallel, for it measures the process, and reads
// without Read's deadline, which would depend on the machine. The cases that
// cost the same for each byte are shorter than they could be, since the race
// detector makes them slow.
func TestRead_MemoryIsBounded(t *testing.T) {
	const mib = 1 << 20
	// doc.go and the reference page say these.
	const maxAllocated, maxHeld = 640 * mib, 192 * mib
	minimal := fixture(t, "invoice-minimal.xml")
	at := strings.Index(minimal, "  <cac:AccountingSupplierParty>")
	fill := func(size int, before, unit, after string) []byte {
		n := (size - len(minimal) - len(before) - len(after)) / len(unit)
		return []byte(minimal[:at] + before + strings.Repeat(unit, n) + after + minimal[at:])
	}
	// As many elements as are allowed, each as large as the bytes allow: with
	// attributes that are kept, and with those that cost the decoder most.
	elements := defaultLimits.elements - strings.Count(minimal, "<c") - 1
	kept := minimal[:at] + strings.Repeat(`<cbc:URI name="" filename="" listID=""/>`, elements) + minimal[at:]
	dropped := minimal[:at] + strings.Repeat(`<cbc:URI a="" b="" c="" d="" e="" />`, elements) + minimal[at:]
	// As many lines as are allowed, full of what is read and kept.
	start, end := strings.Index(minimal, "  <cac:InvoiceLine>"), strings.Index(minimal, "</Invoice>")
	property := "<cac:AdditionalItemProperty><cbc:Name>a</cbc:Name><cbc:Value>b</cbc:Value></cac:AdditionalItemProperty>"
	line := strings.Replace(minimal[start:end], "</cac:Item>", strings.Repeat(property, 11)+"</cac:Item>", 1)
	lines := minimal[:start] + strings.Repeat(line, 10_000) + minimal[end:]

	full := defaultLimits.bytes
	for name, c := range map[string]struct {
		doc  []byte
		most uint64
		rule Rule // empty when it is read
	}{
		"most elements, attributes dropped": {[]byte(dropped), maxAllocated, ""},
		"most lines":                        {[]byte(lines), maxAllocated, ""},
		"one attachment": {fill(full, `<cac:AdditionalDocumentReference><cbc:ID>1</cbc:ID><cac:Attachment><cbc:EmbeddedDocumentBinaryObject mimeCode="text/csv" filename="a.csv">`,
			"QUJD", "</cbc:EmbeddedDocumentBinaryObject></cac:Attachment></cac:AdditionalDocumentReference>"), 192 * mib, ""},
		"elements":          {fill(full, "", "<cbc:ID/>", ""), 32 * mib, RuleElements},
		"attributes":        {fill(full, "<cbc:Note ", `a="" `, "/>"), 32 * mib, RuleAttributes},
		"open tags":         {fill(2*mib, "", "<cac:Party>", ""), 32 * mib, RuleDepth},
		"no end of a tag":   {fill(full, "<", "a", ""), 32 * mib, RuleText},
		"no end of comment": {fill(full, "<!--", "a", ""), 32 * mib, RuleSyntax},
		"comments":          {fill(2*mib, "", "<!---->", ""), 64 * mib, ""},
		"comments in text":  {fill(2*mib, "<cbc:Note>", "<!---->", "</cbc:Note>"), 64 * mib, ""},
		"white space":       {fill(2*mib, "", " ", ""), 32 * mib, ""},
	} {
		t.Run(name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			start := time.Now()
			_, err := read(t.Context(), c.doc, defaultLimits)
			took := time.Since(start)
			runtime.ReadMemStats(&after)
			allocated := after.TotalAlloc - before.TotalAlloc
			t.Logf("%d MiB in %v, %d MiB allocated, err %v", len(c.doc)/mib, took.Round(time.Millisecond), allocated/mib, err)
			if c.rule == "" && err != nil {
				t.Errorf("refused: %v", err)
			}
			if c.rule != "" {
				if r := refusal(t, err); r.Rule != c.rule {
					t.Errorf("refused as %v, want %s", err, c.rule)
				}
			}
			if allocated > c.most {
				t.Errorf("%d MiB allocated, want at most %d", allocated/mib, c.most/mib)
			}
		})
	}

	t.Run("most elements held", func(t *testing.T) {
		data := []byte(kept)
		heap := func() uint64 {
			runtime.GC()
			var m runtime.MemStats
			runtime.ReadMemStats(&m)
			return m.HeapAlloc
		}
		before := heap()
		root, err := parse(t.Context(), data, defaultLimits)
		if err != nil {
			t.Fatal(err)
		}
		held := int64(heap()) - int64(before) //nolint:gosec // a heap is far from 2^63 bytes
		runtime.KeepAlive(root)
		runtime.KeepAlive(data)
		t.Logf("%d MiB held", held/mib)
		if held > maxHeld || held < mib {
			t.Errorf("%d MiB held, want at most %d, and something", held/mib, maxHeld/mib)
		}
	})
}

// No input makes the reader panic — read is called without Read's guard — and
// whatever it accepts keeps the promises the package makes.
func FuzzRead(f *testing.F) {
	for _, name := range []string{"invoice-minimal.xml", "invoice-full.xml", "credit-note.xml"} {
		f.Add([]byte(fixture(f, name)))
	}
	f.Add([]byte(with(f, "UTF-8", "ISO-8859-1")))
	f.Add([]byte(with(f, `<?xml version="1.0" encoding="UTF-8"?>`, bomb())))
	f.Add([]byte(with(f, ">100</cbc:PriceAmount>", ">-.5</cbc:PriceAmount>")))
	f.Fuzz(func(t *testing.T, data []byte) {
		original := bytes.Clone(data)
		d, err := read(context.Background(), data, defaultLimits)
		if !bytes.Equal(data, original) {
			t.Fatal("the original was changed")
		}
		if err != nil {
			if r := refusal(t, err); r.Reason == "" || r.Rule == "" {
				t.Fatalf("a refusal without a reason: %+v", r)
			}
			return
		}
		checkPromises(t, d)
		d.Mismatches()
	})
}
