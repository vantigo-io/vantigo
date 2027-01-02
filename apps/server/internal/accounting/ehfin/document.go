package ehfin

import (
	"context"
	"math/big"
	"slices"
	"strings"
	"unicode"
)

// customizationID is Peppol BIS Billing 3.0's, which EHF Billing 3.0 is.
// Self-billing has one of its own.
const customizationID = "urn:cen.eu:en16931:2017#compliant#urn:fdc:peppol.eu:2017:poacc:billing:3.0"

// The two kinds of document, by the root element.
const (
	KindInvoice    = "invoice"
	KindCreditNote = "credit_note"
)

// creditTypes are the UNCL1001 codes of a credit note; every other code is an
// invoice's. The self-billed ones (389 and 261) are neither here: the seller
// did not write them.
var creditTypes = []string{"81", "83", "296", "308", "381", "396", "420", "458", "532"}

var selfBilledTypes = []string{"261", "389"}

// Document is an incoming invoice or credit note, as its sender states it.
// The amounts keep the signs they have in the document, a negative invoice's
// too. An empty string, a nil number and a nil pointer are absent; a number
// is nil only where its comment says so. Days are YYYY-MM-DD. BT and BG are
// the business terms of Peppol BIS Billing 3.0.
type Document struct {
	Kind        string // KindInvoice or KindCreditNote
	TypeCode    string // BT-3
	Number      string // BT-1
	IssueDate   string // BT-2
	DueDate     string // BT-9
	TaxDate     string // BT-7
	Currency    string // BT-5
	TaxCurrency string // BT-6

	Note               string // BT-22
	AccountingCost     string // BT-19
	BuyerReference     string // BT-10
	OrderReference     string // BT-13
	SalesOrder         string // BT-14
	ContractReference  string // BT-12
	ProjectReference   string // BT-11
	TenderReference    string // BT-17
	DespatchReference  string // BT-16
	ReceivingReference string // BT-15
	Object             ID     // BT-18
	PaymentTerms       string // BT-20
	Period             Period // BG-14
	// Credited are the preceding invoices (BG-3).
	Credited []Reference

	Seller            Party  // BG-4
	Buyer             Party  // BG-7
	Payee             *Party // BG-10, when it is not the seller
	TaxRepresentative *Party // BG-11
	Delivery          *Delivery

	Payments   []Payment   // BG-16
	Allowances []Allowance // BG-20 and BG-21, in the document's order
	VAT        []VAT       // BG-23
	Totals     Totals      // BG-22
	Lines      []Line      // BG-25, one at least

	Attachments []Attachment // BG-24
}

// ID is an identifier and the scheme it is one of, if stated.
type ID struct{ Scheme, Value string }

// Period is a first and a last day, either of them alone at times.
type Period struct{ From, To string }

// Reference is another document.
type Reference struct{ Number, IssueDate string }

// Address is a postal address; Country is a code of two letters.
type Address struct {
	Line1, Line2, Line3, PostalCode, City, Region, Country string
}

// Party is someone in the document.
type Party struct {
	Endpoint        ID // the Peppol id: 0192 is a Norwegian organisation number
	IDs             []ID
	Name            string // the registered name, or the only one there is
	TradingName     string
	LegalID         ID
	LegalForm       string
	VATNumber       string // such as NO923456783MVA
	TaxRegistration string // BT-32: a Norwegian seller's "Foretaksregisteret"
	Address         Address
	ContactName     string
	Phone, Email    string
}

// Delivery is where and when (BG-13).
type Delivery struct {
	Date    string
	Place   ID
	Name    string
	Address Address
}

// Payment is one way to pay (BG-16).
type Payment struct {
	Code      string // BT-81, UNCL4461
	CodeName  string // BT-82
	Reference string // BT-83, where a KID is
	// The account to pay to: a Norwegian number or an IBAN, as it is written.
	Account, AccountName, BIC string
	CardNumber, CardHolder    string
	// Direct debit: the mandate, and the account that is drawn on.
	Mandate, DebitedAccount string
}

// Allowance is an allowance, or a Charge. VATCategory and VATRate are a
// document's; on a line they are the line's own.
type Allowance struct {
	Charge             bool
	ReasonCode, Reason string
	Amount             *big.Rat
	Base, Percent      *big.Rat // nil when not stated
	VATCategory        string
	VATRate            *big.Rat // percent; nil when not stated, as for category O
}

// VAT is one category and rate of the VAT breakdown.
type VAT struct {
	Category           string
	Rate               *big.Rat // percent; nil when not stated, as for category O
	Taxable, Amount    *big.Rat
	ReasonCode, Reason string // why there is no VAT
}

// Totals are the document's. Those that may be left out are zero then.
type Totals struct {
	Lines      *big.Rat // BT-106
	Allowances *big.Rat // BT-107
	Charges    *big.Rat // BT-108
	Net        *big.Rat // BT-109, without VAT
	VAT        *big.Rat // BT-110
	Gross      *big.Rat // BT-112, with VAT
	Prepaid    *big.Rat // BT-113
	Rounding   *big.Rat // BT-114
	Payable    *big.Rat // BT-115
	// VATInTaxCurrency is the VAT in TaxCurrency (BT-111); nil without one.
	VATInTaxCurrency *big.Rat
}

// Line is an invoice line.
type Line struct {
	ID             string
	Note           string
	Name           string // BT-153
	Description    string // BT-154
	Quantity       *big.Rat
	Unit           string // UN/ECE Recommendation 20 and 21
	Net            *big.Rat
	Price          *big.Rat // BT-146, for PriceQuantity units
	PriceQuantity  *big.Rat // BT-149; 1 when not stated, never zero or less
	PriceUnit      string   // BT-150
	VATCategory    string
	VATRate        *big.Rat // percent; nil when not stated, as for category O
	Allowances     []Allowance
	AccountingCost string // BT-133
	Period         Period
	OrderLine      string // BT-132
	Object         ID     // BT-128
	SellerItem     string // BT-155
	BuyerItem      string // BT-156
	StandardItem   ID     // BT-157: 0160 is a GTIN
	Classes        []ID   // BT-158
	OriginCountry  string // BT-159
	Properties     []Property
}

// Property is a name and a value (BG-32).
type Property struct{ Name, Value string }

// Attachment is a supporting document (BG-24): named, linked to or embedded.
type Attachment struct {
	Position    int // in the document, from 1
	ID          string
	Description string
	// Link is where the sender says the document is (BT-124). It is text:
	// never fetch it, and never show it as a link.
	Link string

	// An embedded document's. Skipped says why Content is nil.
	Embedded    bool
	FileName    string
	ContentType string // one of the six types; empty for any other
	Content     []byte
	Skipped     SkipReason
}

// extract reads a tree into values. The first refusal sticks, and everything
// read after it is worthless: who uses one checks err before it answers.
type extract struct {
	lim      limits
	currency string
	err      error
}

func (x *extract) refuse(reason Reason, rule Rule, n *node, element string) {
	if x.err == nil {
		r := &Refusal{Reason: reason, Rule: rule, Element: element}
		if n != nil {
			r.Line = n.line
		}
		x.err = r
	}
}

// one is the element the path reaches, nil when there is none. Each step may
// be there once: of two amounts due, neither can be believed.
func (x *extract) one(n *node, path ...string) *node {
	for _, step := range path {
		if n == nil {
			return nil
		}
		var found *node
		for _, c := range n.children {
			if c.name != step {
				continue
			}
			if found != nil {
				x.refuse(Unreadable, RuleRepeated, c, n.name+"/"+step)
				return nil
			}
			found = c
		}
		n = found
	}
	return n
}

// all are n's elements called name, refused past limit.
func (x *extract) all(n *node, name string, limit int, rule Rule) []*node {
	if n == nil {
		return nil
	}
	var out []*node
	for _, c := range n.children {
		if c.name != name {
			continue
		}
		if len(out) == limit {
			x.refuse(TooLarge, rule, c, n.name+"/"+name)
			return nil
		}
		out = append(out, c)
	}
	return out
}

func (x *extract) groups(n *node, name string) []*node {
	return x.all(n, name, x.lim.repeats, RuleRepeats)
}

// value is the one element the path reaches as it is written, with the
// element, which is nil when it is absent or empty. Elements within it are
// refused.
func (x *extract) value(n *node, path ...string) (string, *node) {
	v := x.one(n, path...)
	if v == nil {
		return "", nil
	}
	if v.elements {
		x.refuse(Unreadable, RuleContent, v, strings.Join(path, "/"))
		return "", nil
	}
	if strings.Trim(v.text, " \t\r\n") == "" {
		return "", nil
	}
	return v.text, v
}

func (x *extract) text(n *node, path ...string) string {
	text, _ := x.value(n, path...)
	return clean(text)
}

func (x *extract) id(n *node, path ...string) ID {
	text, v := x.value(n, path...)
	if v == nil {
		return ID{}
	}
	return ID{Scheme: clean(v.attr("schemeID")), Value: clean(text)}
}

// paragraphs are all the elements called name, one to a line: free text that
// some senders split.
func (x *extract) paragraphs(n *node, name string) string {
	var out []string
	for _, c := range x.groups(n, name) {
		if c.elements {
			x.refuse(Unreadable, RuleContent, c, name)
		}
		if s := cleanLines(c.text); s != "" {
			out = append(out, s)
		}
	}
	return strings.Join(out, "\n")
}

func (x *extract) missing(n *node, path ...string) {
	x.refuse(Unreadable, RuleMissing, n, strings.Join(path, "/"))
}

func (x *extract) requiredText(n *node, path ...string) string {
	s := x.text(n, path...)
	if s == "" {
		x.missing(n, path...)
	}
	return s
}

func (x *extract) day(n *node, path ...string) string {
	text, v := x.value(n, path...)
	if v == nil {
		return ""
	}
	day, ok := parseDay(text)
	if !ok {
		x.refuse(Unreadable, RuleDate, v, strings.Join(path, "/"))
	}
	return day
}

func (x *extract) period(n *node) Period {
	p := x.one(n, "cac:InvoicePeriod")
	return Period{From: x.day(p, "cbc:StartDate"), To: x.day(p, "cbc:EndDate")}
}

// number is an exact decimal, nil when it is not stated.
func (x *extract) number(n *node, path ...string) *big.Rat {
	r, _ := x.decimal(n, maxNumberDecimals, path...)
	return r
}

func (x *extract) decimal(n *node, decimals int, path ...string) (*big.Rat, *node) {
	text, v := x.value(n, path...)
	if v == nil {
		return nil, nil
	}
	r, ok := parseDecimal(text, decimals)
	if !ok {
		x.refuse(Unreadable, RuleNumber, v, strings.Join(path, "/"))
		return nil, nil
	}
	return r, v
}

// amount is an amount in the document's currency, nil when it is not stated.
func (x *extract) amount(n *node, path ...string) *big.Rat {
	return x.money(n, maxAmountDecimals, x.currency, path...)
}

func (x *extract) money(n *node, decimals int, currency string, path ...string) *big.Rat {
	r, v := x.decimal(n, decimals, path...)
	if v != nil && clean(v.attr("currencyID")) != currency {
		x.refuse(Unreadable, RuleCurrency, v, strings.Join(path, "/"))
	}
	return r
}

func (x *extract) requiredAmount(n *node, path ...string) *big.Rat {
	r := x.amount(n, path...)
	if r == nil {
		x.missing(n, path...)
	}
	return r
}

// total is a total that is zero when it is left out.
func (x *extract) total(n *node, path ...string) *big.Rat {
	if r := x.amount(n, path...); r != nil {
		return r
	}
	return new(big.Rat)
}

func (x *extract) currencyCode(n *node, path ...string) string {
	text, v := x.value(n, path...)
	if v == nil {
		return ""
	}
	code := clean(text)
	if len(code) != 3 || strings.Trim(code, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") != "" {
		x.refuse(Unreadable, RuleCurrency, v, strings.Join(path, "/"))
	}
	return code
}

// category is a VAT category and its rate, 0 to 100 percent. Only category O
// has none (BR-O-05).
func (x *extract) category(n *node, name string) (string, *big.Rat) {
	c := x.one(n, name)
	if c == nil {
		x.missing(n, name)
		return "", nil
	}
	code, rate := x.requiredText(c, "cbc:ID"), x.number(c, "cbc:Percent")
	switch {
	case rate == nil && code != "O":
		x.missing(c, name, "cbc:Percent")
	case rate != nil && (rate.Sign() < 0 || rate.Cmp(big.NewRat(100, 1)) > 0):
		x.refuse(Unreadable, RuleNumber, c, name+"/cbc:Percent")
	}
	return code, rate
}

func document(ctx context.Context, root *node, lim limits) (Document, error) {
	x := &extract{lim: lim}
	d := Document{Kind: KindInvoice}
	typeName, lineName, quantityName := "cbc:InvoiceTypeCode", "cac:InvoiceLine", "cbc:InvoicedQuantity"
	if root.name == "CreditNote" {
		d.Kind = KindCreditNote
		typeName, lineName, quantityName = "cbc:CreditNoteTypeCode", "cac:CreditNoteLine", "cbc:CreditedQuantity"
	}

	// Whether it is a document for us comes first: another format is refused
	// as that, not for what it lacks.
	if x.text(root, "cbc:CustomizationID") != customizationID {
		x.refuse(Unsupported, RuleCustomization, x.one(root, "cbc:CustomizationID"), "cbc:CustomizationID")
	}
	d.TypeCode = x.requiredText(root, typeName)
	if strings.Trim(d.TypeCode, "0123456789") != "" || slices.Contains(selfBilledTypes, d.TypeCode) || slices.Contains(creditTypes, d.TypeCode) != (d.Kind == KindCreditNote) {
		x.refuse(Unsupported, RuleType, x.one(root, typeName), typeName)
	}
	if x.err != nil {
		return Document{}, x.err
	}

	x.header(&d, root)
	x.parties(&d, root)
	x.payments(&d, root)
	x.totals(&d, root)
	x.attachments(&d, root)
	for i, n := range x.all(root, lineName, lim.lines, RuleLines) {
		if i%256 == 0 && ctx.Err() != nil {
			return Document{}, ctx.Err()
		}
		if x.err != nil {
			break
		}
		d.Lines = append(d.Lines, x.line(n, quantityName))
	}
	if len(d.Lines) == 0 {
		x.missing(root, lineName)
	}
	if x.err != nil {
		return Document{}, x.err
	}
	return d, nil
}

func (x *extract) header(d *Document, root *node) {
	d.Number = x.requiredText(root, "cbc:ID")
	d.IssueDate = x.day(root, "cbc:IssueDate")
	if d.IssueDate == "" {
		x.missing(root, "cbc:IssueDate")
	}
	d.DueDate = x.day(root, "cbc:DueDate")
	d.TaxDate = x.day(root, "cbc:TaxPointDate")
	d.Currency = x.currencyCode(root, "cbc:DocumentCurrencyCode")
	if d.Currency == "" {
		x.missing(root, "cbc:DocumentCurrencyCode")
	}
	x.currency = d.Currency
	d.TaxCurrency = x.currencyCode(root, "cbc:TaxCurrencyCode")
	d.Note = x.paragraphs(root, "cbc:Note")
	d.AccountingCost = x.text(root, "cbc:AccountingCost")
	d.BuyerReference = x.text(root, "cbc:BuyerReference")
	d.OrderReference = x.text(root, "cac:OrderReference", "cbc:ID")
	d.SalesOrder = x.text(root, "cac:OrderReference", "cbc:SalesOrderID")
	d.ContractReference = x.text(root, "cac:ContractDocumentReference", "cbc:ID")
	d.ProjectReference = x.text(root, "cac:ProjectReference", "cbc:ID")
	d.TenderReference = x.text(root, "cac:OriginatorDocumentReference", "cbc:ID")
	d.DespatchReference = x.text(root, "cac:DespatchDocumentReference", "cbc:ID")
	d.ReceivingReference = x.text(root, "cac:ReceiptDocumentReference", "cbc:ID")
	d.Period = x.period(root)
	for _, n := range x.groups(root, "cac:BillingReference") {
		d.Credited = append(d.Credited, Reference{
			Number:    x.requiredText(n, "cac:InvoiceDocumentReference", "cbc:ID"),
			IssueDate: x.day(n, "cac:InvoiceDocumentReference", "cbc:IssueDate"),
		})
	}
	var terms []string
	for _, n := range x.groups(root, "cac:PaymentTerms") {
		if s := x.paragraphs(n, "cbc:Note"); s != "" {
			terms = append(terms, s)
		}
	}
	d.PaymentTerms = strings.Join(terms, "\n")
}

func (x *extract) parties(d *Document, root *node) {
	d.Seller = x.party(x.one(root, "cac:AccountingSupplierParty", "cac:Party"))
	if d.Seller.Name == "" {
		x.missing(root, "cac:AccountingSupplierParty")
	}
	d.Buyer = x.party(x.one(root, "cac:AccountingCustomerParty", "cac:Party"))
	if d.Buyer.Name == "" {
		x.missing(root, "cac:AccountingCustomerParty")
	}
	if n := x.one(root, "cac:PayeeParty"); n != nil {
		p := x.party(n)
		d.Payee = &p
	}
	if n := x.one(root, "cac:TaxRepresentativeParty"); n != nil {
		p := x.party(n)
		d.TaxRepresentative = &p
	}
	if n := x.one(root, "cac:Delivery"); n != nil {
		place := x.one(n, "cac:DeliveryLocation")
		d.Delivery = &Delivery{
			Date: x.day(n, "cbc:ActualDeliveryDate"), Place: x.id(place, "cbc:ID"),
			Name: x.text(n, "cac:DeliveryParty", "cac:PartyName", "cbc:Name"), Address: x.address(x.one(place, "cac:Address")),
		}
	}
}

func (x *extract) party(n *node) Party {
	legal, contact := x.one(n, "cac:PartyLegalEntity"), x.one(n, "cac:Contact")
	p := Party{
		Endpoint: x.id(n, "cbc:EndpointID"), TradingName: x.text(n, "cac:PartyName", "cbc:Name"),
		Name: x.text(legal, "cbc:RegistrationName"), LegalID: x.id(legal, "cbc:CompanyID"),
		LegalForm: x.text(legal, "cbc:CompanyLegalForm"), Address: x.address(x.one(n, "cac:PostalAddress")),
		ContactName: x.text(contact, "cbc:Name"), Phone: x.text(contact, "cbc:Telephone"),
		Email: x.text(contact, "cbc:ElectronicMail"),
	}
	if p.Name == "" {
		p.Name, p.TradingName = p.TradingName, ""
	}
	for _, i := range x.groups(n, "cac:PartyIdentification") {
		if id := x.id(i, "cbc:ID"); id.Value != "" {
			p.IDs = append(p.IDs, id)
		}
	}
	for _, t := range x.groups(n, "cac:PartyTaxScheme") {
		number, to := x.text(t, "cbc:CompanyID"), &p.TaxRegistration
		if strings.EqualFold(x.text(t, "cac:TaxScheme", "cbc:ID"), "VAT") {
			to = &p.VATNumber
		}
		if *to != "" && number != "" {
			x.refuse(Unreadable, RuleRepeated, t, n.name+"/cac:PartyTaxScheme")
		}
		if number != "" {
			*to = number
		}
	}
	return p
}

func (x *extract) address(n *node) Address {
	return Address{
		Line1: x.text(n, "cbc:StreetName"), Line2: x.text(n, "cbc:AdditionalStreetName"),
		Line3: x.text(n, "cac:AddressLine", "cbc:Line"), PostalCode: x.text(n, "cbc:PostalZone"),
		City: x.text(n, "cbc:CityName"), Region: x.text(n, "cbc:CountrySubentity"),
		Country: x.text(n, "cac:Country", "cbc:IdentificationCode"),
	}
}

func (x *extract) payments(d *Document, root *node) {
	for _, n := range x.groups(root, "cac:PaymentMeans") {
		code := x.one(n, "cbc:PaymentMeansCode")
		p := Payment{
			Code: x.requiredText(n, "cbc:PaymentMeansCode"), Reference: x.text(n, "cbc:PaymentID"),
			Account:        x.text(n, "cac:PayeeFinancialAccount", "cbc:ID"),
			AccountName:    x.text(n, "cac:PayeeFinancialAccount", "cbc:Name"),
			BIC:            x.text(n, "cac:PayeeFinancialAccount", "cac:FinancialInstitutionBranch", "cbc:ID"),
			CardNumber:     x.text(n, "cac:CardAccount", "cbc:PrimaryAccountNumberID"),
			CardHolder:     x.text(n, "cac:CardAccount", "cbc:HolderName"),
			Mandate:        x.text(n, "cac:PaymentMandate", "cbc:ID"),
			DebitedAccount: x.text(n, "cac:PaymentMandate", "cac:PayerFinancialAccount", "cbc:ID"),
		}
		if code != nil {
			p.CodeName = clean(code.attr("name"))
		}
		// UBL has no due date on a credit note itself, but here.
		if due := x.day(n, "cbc:PaymentDueDate"); d.DueDate == "" {
			d.DueDate = due
		}
		d.Payments = append(d.Payments, p)
	}
}

func (x *extract) allowances(n *node, onLine bool) []Allowance {
	var out []Allowance
	for _, c := range x.groups(n, "cac:AllowanceCharge") {
		a := Allowance{
			ReasonCode: x.text(c, "cbc:AllowanceChargeReasonCode"), Reason: x.paragraphs(c, "cbc:AllowanceChargeReason"),
			Amount: x.requiredAmount(c, "cbc:Amount"), Base: x.amount(c, "cbc:BaseAmount"),
			Percent: x.number(c, "cbc:MultiplierFactorNumeric"),
		}
		switch x.text(c, "cbc:ChargeIndicator") {
		case "true", "1":
			a.Charge = true
		case "false", "0":
		default:
			x.refuse(Unreadable, RuleContent, c, "cac:AllowanceCharge/cbc:ChargeIndicator")
		}
		if !onLine {
			a.VATCategory, a.VATRate = x.category(c, "cac:TaxCategory")
		}
		out = append(out, a)
	}
	return out
}

func (x *extract) totals(d *Document, root *node) {
	d.Allowances = x.allowances(root, false)
	for _, n := range x.groups(root, "cac:TaxTotal") {
		// One total is the document's. Another, in the currency VAT is
		// reported in, is told by its currency and has no breakdown.
		amount := x.one(n, "cbc:TaxAmount")
		if amount != nil && d.TaxCurrency != "" && d.TaxCurrency != d.Currency && clean(amount.attr("currencyID")) == d.TaxCurrency {
			if d.Totals.VATInTaxCurrency != nil {
				x.refuse(Unreadable, RuleRepeated, n, "cac:TaxTotal")
			}
			d.Totals.VATInTaxCurrency = x.money(n, maxAmountDecimals, d.TaxCurrency, "cbc:TaxAmount")
			continue
		}
		if d.Totals.VAT != nil {
			x.refuse(Unreadable, RuleRepeated, n, "cac:TaxTotal")
		}
		d.Totals.VAT = x.requiredAmount(n, "cbc:TaxAmount")
		for _, s := range x.groups(n, "cac:TaxSubtotal") {
			v := VAT{Taxable: x.requiredAmount(s, "cbc:TaxableAmount"), Amount: x.requiredAmount(s, "cbc:TaxAmount")}
			v.Category, v.Rate = x.category(s, "cac:TaxCategory")
			category := x.one(s, "cac:TaxCategory")
			v.ReasonCode = x.text(category, "cbc:TaxExemptionReasonCode")
			if category != nil {
				v.Reason = x.paragraphs(category, "cbc:TaxExemptionReason")
			}
			d.VAT = append(d.VAT, v)
		}
	}
	if d.Totals.VAT == nil {
		x.missing(root, "cac:TaxTotal")
	}
	n := x.one(root, "cac:LegalMonetaryTotal")
	d.Totals.Lines = x.requiredAmount(n, "cbc:LineExtensionAmount")
	d.Totals.Net = x.requiredAmount(n, "cbc:TaxExclusiveAmount")
	d.Totals.Gross = x.requiredAmount(n, "cbc:TaxInclusiveAmount")
	d.Totals.Payable = x.requiredAmount(n, "cbc:PayableAmount")
	d.Totals.Allowances = x.total(n, "cbc:AllowanceTotalAmount")
	d.Totals.Charges = x.total(n, "cbc:ChargeTotalAmount")
	d.Totals.Prepaid = x.total(n, "cbc:PrepaidAmount")
	d.Totals.Rounding = x.total(n, "cbc:PayableRoundingAmount")
}

// attachments reads the document references. Two are not supporting
// documents, by their type code: 130 is what is invoiced, and 50 the project
// of a credit note, which has no element of its own for it.
func (x *extract) attachments(d *Document, root *node) {
	var taken extracted
	for _, n := range x.groups(root, "cac:AdditionalDocumentReference") {
		if x.err != nil {
			return
		}
		switch x.text(n, "cbc:DocumentTypeCode") {
		case "130":
			if d.Object.Value != "" {
				x.refuse(Unreadable, RuleRepeated, n, "cac:AdditionalDocumentReference")
			}
			d.Object = x.id(n, "cbc:ID")
			continue
		case "50":
			if d.Kind == KindCreditNote && d.ProjectReference == "" {
				d.ProjectReference = x.text(n, "cbc:ID")
				continue
			}
		}
		a := Attachment{
			Position: len(d.Attachments) + 1, ID: x.text(n, "cbc:ID"), Description: x.paragraphs(n, "cbc:DocumentDescription"),
			Link: x.text(n, "cac:Attachment", "cac:ExternalReference", "cbc:URI"),
		}
		if e := x.one(n, "cac:Attachment", embeddedObject); e != nil {
			if e.elements {
				x.refuse(Unreadable, RuleContent, e, embeddedObject)
				return
			}
			a.extract(e, &taken, x.lim)
		}
		d.Attachments = append(d.Attachments, a)
	}
}

func (x *extract) line(n *node, quantityName string) Line {
	item, price := x.one(n, "cac:Item"), x.one(n, "cac:Price")
	l := Line{
		ID: x.requiredText(n, "cbc:ID"), Note: x.paragraphs(n, "cbc:Note"),
		Quantity: x.number(n, quantityName), Unit: x.unit(n, quantityName),
		Net:            x.requiredAmount(n, "cbc:LineExtensionAmount"),
		AccountingCost: x.text(n, "cbc:AccountingCost"), Period: x.period(n),
		OrderLine: x.text(n, "cac:OrderLineReference", "cbc:LineID"), Object: x.id(n, "cac:DocumentReference", "cbc:ID"),
		Allowances: x.allowances(n, true),

		Name: x.requiredText(item, "cbc:Name"), Description: x.paragraphs(item, "cbc:Description"),
		SellerItem:    x.text(item, "cac:SellersItemIdentification", "cbc:ID"),
		BuyerItem:     x.text(item, "cac:BuyersItemIdentification", "cbc:ID"),
		StandardItem:  x.id(item, "cac:StandardItemIdentification", "cbc:ID"),
		OriginCountry: x.text(item, "cac:OriginCountry", "cbc:IdentificationCode"),

		Price:         x.money(price, maxNumberDecimals, x.currency, "cbc:PriceAmount"),
		PriceQuantity: x.number(price, "cbc:BaseQuantity"), PriceUnit: x.unit(price, "cbc:BaseQuantity"),
	}
	l.VATCategory, l.VATRate = x.category(item, "cac:ClassifiedTaxCategory")
	if l.Quantity == nil {
		x.missing(n, quantityName)
	}
	if l.Price == nil {
		x.missing(n, "cac:Price", "cbc:PriceAmount")
	}
	if l.PriceQuantity == nil {
		l.PriceQuantity = big.NewRat(1, 1)
	} else if l.PriceQuantity.Sign() <= 0 {
		x.refuse(Unreadable, RuleNumber, price, "cac:Price/cbc:BaseQuantity")
	}
	for _, c := range x.groups(item, "cac:CommodityClassification") {
		text, v := x.value(c, "cbc:ItemClassificationCode")
		if v != nil {
			l.Classes = append(l.Classes, ID{Scheme: clean(v.attr("listID")), Value: clean(text)})
		}
	}
	for _, p := range x.groups(item, "cac:AdditionalItemProperty") {
		l.Properties = append(l.Properties, Property{Name: x.text(p, "cbc:Name"), Value: x.text(p, "cbc:Value")})
	}
	return l
}

func (x *extract) unit(n *node, name string) string {
	if v := x.one(n, name); v != nil {
		return clean(v.attr("unitCode"))
	}
	return ""
}

// clean is text on one line, each run of white space one space, without what
// a reader would not see: control characters, and every format or other
// default-ignorable character, which turn text around, hide in an account
// number or carry text nobody is shown.
func clean(s string) string {
	return strings.Join(strings.Fields(strings.Map(visible, s)), " ")
}

// cleanLines is clean for free text, which keeps its lines.
func cleanLines(s string) string {
	s = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\u2028", "\n", "\u2029", "\n", "\u0085", "\n").Replace(s)
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = clean(lines[i])
	}
	return strings.Trim(strings.Join(lines, "\n"), "\n")
}

func visible(r rune) rune {
	switch {
	case unicode.IsSpace(r):
		return ' '
	case unicode.In(r, unicode.Cc, unicode.Cf, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector):
		return -1
	}
	return r
}
