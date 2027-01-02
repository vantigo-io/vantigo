package ehfin

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"io"
	"strings"
	"unicode/utf8"
)

// The namespaces of a UBL 2.1 document.
const (
	nsInvoice    = "urn:oasis:names:specification:ubl:schema:xsd:Invoice-2"
	nsCreditNote = "urn:oasis:names:specification:ubl:schema:xsd:CreditNote-2"
	nsCAC        = "urn:oasis:names:specification:ubl:schema:xsd:CommonAggregateComponents-2"
	nsCBC        = "urn:oasis:names:specification:ubl:schema:xsd:CommonBasicComponents-2"
)

const embeddedObject = "cbc:EmbeddedDocumentBinaryObject"

// names are the elements the package reads, under the prefixes it writes them
// with itself: a document's own prefixes say nothing. Every other element is
// counted against the limits and dropped with all it holds.
var names = func() map[xml.Name]string {
	out := map[xml.Name]string{}
	for space, list := range map[string]string{
		nsCAC: `AccountingCustomerParty AccountingSupplierParty AdditionalDocumentReference AdditionalItemProperty
			AllowanceCharge Attachment BillingReference BuyersItemIdentification CardAccount ClassifiedTaxCategory
			CommodityClassification Contact ContractDocumentReference Country CreditNoteLine Delivery DeliveryLocation
			DeliveryParty DespatchDocumentReference DocumentReference ExternalReference FinancialInstitutionBranch
			InvoiceDocumentReference InvoiceLine InvoicePeriod Item LegalMonetaryTotal OrderLineReference OrderReference
			OriginCountry OriginatorDocumentReference Party PartyIdentification PartyLegalEntity PartyName PartyTaxScheme
			PayeeFinancialAccount PayeeParty PayerFinancialAccount PaymentMandate PaymentMeans PaymentTerms PostalAddress
			Address AddressLine Price ProjectReference ReceiptDocumentReference SellersItemIdentification
			StandardItemIdentification TaxCategory TaxRepresentativeParty TaxScheme TaxSubtotal TaxTotal`,
		nsCBC: `AccountingCost ActualDeliveryDate AdditionalStreetName AllowanceChargeReason AllowanceChargeReasonCode
			AllowanceTotalAmount Amount BaseAmount BaseQuantity BuyerReference ChargeIndicator ChargeTotalAmount CityName
			CompanyID CompanyLegalForm CountrySubentity CreditNoteTypeCode CreditedQuantity CustomizationID Description
			DocumentCurrencyCode DocumentDescription DocumentTypeCode DueDate ElectronicMail EmbeddedDocumentBinaryObject
			EndDate EndpointID ID IdentificationCode InvoiceTypeCode InvoicedQuantity IssueDate ItemClassificationCode
			Line LineExtensionAmount LineID MultiplierFactorNumeric Name Note PayableAmount PayableRoundingAmount
			PaymentDueDate PaymentID PaymentMeansCode Percent HolderName PostalZone PrepaidAmount PriceAmount PrimaryAccountNumberID
			RegistrationName SalesOrderID StartDate StreetName TaxAmount TaxCurrencyCode TaxExclusiveAmount
			TaxExemptionReason TaxExemptionReasonCode TaxInclusiveAmount TaxPointDate TaxableAmount Telephone URI Value`,
	} {
		prefix := "cac:"
		if space == nsCBC {
			prefix = "cbc:"
		}
		for _, local := range strings.Fields(list) {
			out[xml.Name{Space: space, Local: local}] = prefix + local
		}
	}
	return out
}()

// node is an element the package reads.
type node struct {
	name     string
	line     int
	attrs    []attribute
	children []*node
	// text is the element's own text as written, and empty for one with
	// elements within it. An embedded document's is in embedded instead, its
	// white space removed.
	text     string
	embedded []byte
	elements bool // whether it holds elements, those dropped included
}

// attribute is one the package reads, which are all without a namespace.
type attribute struct{ name, value string }

func (n *node) attr(name string) string {
	for _, a := range n.attrs {
		if a.name == name {
			return a.value
		}
	}
	return ""
}

// Read reads an incoming EHF. It answers a *Refusal for a document it does
// not read, which no second try changes; ErrTimeout when its own Timeout runs
// out; and ctx's error when ctx ends first.
func Read(ctx context.Context, data []byte) (Document, error) {
	limited, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	d, err := guarded(func() (Document, error) { return read(limited, data, defaultLimits) })
	return d, ended(ctx, err)
}

// ended tells the caller's ctx ending from Read's own time running out.
func ended(ctx context.Context, err error) error {
	if !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled) {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return ErrTimeout
}

// guarded turns a panic into a refusal: one document never takes down what
// reads the next.
func guarded(f func() (Document, error)) (d Document, err error) {
	defer func() {
		if recover() != nil {
			d, err = Document{}, &Refusal{Reason: Unreadable, Rule: RulePanic}
		}
	}()
	return f()
}

func read(ctx context.Context, data []byte, lim limits) (Document, error) {
	root, err := parse(ctx, data, lim)
	if err != nil {
		return Document{}, err
	}
	return document(ctx, root, lim)
}

// scan walks the tags without decoding them, before the decoder runs: the
// decoder takes in a whole tag, however many attributes it has, before it can
// be stopped, and is far slower to count elements. It refuses every
// declaration, so none reaches the decoder.
func scan(data []byte, lim limits) error {
	line, counted, elements := 1, 0, 0
	at := func(i int) int {
		line += bytes.Count(data[counted:i], []byte("\n"))
		counted = i
		return line
	}
	for i := 0; ; {
		next := bytes.IndexByte(data[i:], '<')
		if next < 0 {
			return nil
		}
		i += next
		rest := data[i:]
		end := ""
		switch {
		case bytes.HasPrefix(rest, []byte("<!--")):
			end, rest = "-->", rest[4:]
		case bytes.HasPrefix(rest, []byte("<![CDATA[")):
			end = "]]>"
		case bytes.HasPrefix(rest, []byte("<?")):
			end = "?>"
		case bytes.HasPrefix(rest, []byte("<!")):
			return &Refusal{Reason: Unreadable, Rule: RuleDeclaration, Line: at(i)}
		}
		if end != "" {
			n := bytes.Index(rest, []byte(end))
			if n < 0 {
				return &Refusal{Reason: Unreadable, Rule: RuleSyntax, Line: at(i)}
			}
			i = len(data) - len(rest) + n + len(end)
			continue
		}
		if !bytes.HasPrefix(rest, []byte("</")) {
			if elements++; elements > lim.elements {
				return &Refusal{Reason: TooLarge, Rule: RuleElements, Line: at(i)}
			}
		}
		attributes, quote, n := 0, byte(0), 1
	tag:
		for ; ; n++ {
			if n > lim.text {
				return &Refusal{Reason: TooLarge, Rule: RuleText, Line: at(i)}
			}
			if n == len(rest) {
				return &Refusal{Reason: Unreadable, Rule: RuleSyntax, Line: at(i)}
			}
			switch c := rest[n]; {
			case quote != 0:
				if c == quote {
					quote = 0
				}
			case c == '"' || c == '\'':
				quote = c
			case c == '=':
				if attributes++; attributes > lim.attributes {
					return &Refusal{Reason: TooLarge, Rule: RuleAttributes, Line: at(i)}
				}
			case c == '>':
				break tag
			}
		}
		i += n + 1
	}
}

// frame is an open element; node is nil for one that is dropped, and
// namespaces are those it declares whose names could be a prefix.
type frame struct {
	node       *node
	namespaces []string
	text       []byte
	size       int
}

// parse reads the document into the elements the package reads, in order, and
// holds the whole of it to the limits.
func parse(ctx context.Context, data []byte, lim limits) (*node, error) {
	if len(data) > lim.bytes {
		return nil, &Refusal{Reason: TooLarge, Rule: RuleBytes}
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	if !utf8.Valid(data) {
		return nil, &Refusal{Reason: Unreadable, Rule: RuleEncoding}
	}
	if err := scan(data, lim); err != nil {
		return nil, err
	}
	encodingRefused := false
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = true
	dec.CharsetReader = func(string, io.Reader) (io.Reader, error) {
		encodingRefused = true
		return nil, errors.New("not UTF-8")
	}
	var root *node
	var stack []frame
	scope := map[string]int{} // the open frames' namespaces
	refuse := func(reason Reason, rule Rule) error {
		line, _ := dec.InputPos()
		r := &Refusal{Reason: reason, Rule: rule, Line: line}
		if len(stack) > 0 && stack[len(stack)-1].node != nil {
			r.Element = stack[len(stack)-1].node.name
		}
		return r
	}
	for tokens := 0; ; tokens++ {
		if tokens%1024 == 0 && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if encodingRefused {
			return nil, refuse(Unreadable, RuleEncoding)
		}
		if err != nil {
			return nil, refuse(Unreadable, RuleSyntax)
		}
		switch t := tok.(type) {
		case xml.Directive:
			return nil, refuse(Unreadable, RuleDeclaration)
		case xml.StartElement:
			if len(stack) >= lim.depth {
				return nil, refuse(TooLarge, RuleDepth)
			}
			namespaces := declared(t)
			for _, s := range namespaces {
				scope[s]++
			}
			if rule := checkNames(t, scope); rule != "" {
				return nil, refuse(Unreadable, rule)
			}
			var n *node
			if len(stack) == 0 {
				if root != nil {
					return nil, refuse(Unreadable, RuleSyntax)
				}
				switch t.Name {
				case xml.Name{Space: nsInvoice, Local: "Invoice"}, xml.Name{Space: nsCreditNote, Local: "CreditNote"}:
				default:
					return nil, refuse(Unsupported, RuleRoot)
				}
				root = &node{name: strings.Clone(t.Name.Local)}
				n = root
			} else if parent := stack[len(stack)-1].node; parent != nil {
				parent.elements = true
				if name, ok := names[t.Name]; ok {
					n = &node{name: name}
					parent.children = append(parent.children, n)
				}
			}
			if n != nil {
				n.line, _ = dec.InputPos()
				for _, a := range t.Attr {
					if a.Name.Space != "" {
						continue
					}
					switch a.Name.Local {
					case "currencyID", "filename", "listID", "mimeCode", "name", "schemeID", "unitCode":
						n.attrs = append(n.attrs, attribute{a.Name.Local, a.Value})
					}
				}
			}
			stack = append(stack, frame{node: n, namespaces: namespaces})
		case xml.CharData:
			blank := len(bytes.TrimLeft(t, " \t\r\n")) == 0
			if len(stack) == 0 {
				if !blank {
					return nil, refuse(Unreadable, RuleSyntax)
				}
				continue
			}
			f := &stack[len(stack)-1]
			if blank && f.size == 0 {
				continue
			}
			f.size += len(t)
			if len(stack) > 1 && f.node != nil && f.node.name == embeddedObject && stack[len(stack)-2].node.name == "cac:Attachment" {
				f.node.embedded = appendPacked(f.node.embedded, t)
				continue
			}
			if f.size > lim.text {
				return nil, refuse(TooLarge, RuleText)
			}
			if f.node != nil {
				f.text = append(f.text, t...)
			}
		case xml.EndElement:
			f := stack[len(stack)-1]
			if f.node != nil {
				if f.node.elements && f.size > 0 {
					return nil, refuse(Unreadable, RuleContent)
				}
				f.node.text = string(f.text)
			}
			for _, s := range f.namespaces {
				scope[s]--
			}
			stack = stack[:len(stack)-1]
		}
	}
	if root == nil {
		return nil, &Refusal{Reason: Unreadable, Rule: RuleSyntax}
	}
	return root, nil
}

// declared are the namespaces an element declares that have no colon. They are
// relative references, deprecated but allowed, and some systems' extensions
// have them.
func declared(t xml.StartElement) []string {
	var out []string
	for _, a := range t.Attr {
		if (a.Name.Space == "xmlns" || a.Name.Space == "" && a.Name.Local == "xmlns") && !strings.Contains(a.Value, ":") {
			out = append(out, a.Value)
		}
	}
	return out
}

// checkNames refuses what encoding/xml lets through though it is not
// well-formed: a prefix nobody declared, which it leaves in the namespace's
// place, and the same attribute twice. A prefix holds no colon, so a name
// without one in that place is a prefix unless scope has such a namespace. A
// prefix that is undeclared and spelled as one in scope passes, and does no
// harm: it is none of the namespaces that are read.
func checkNames(t xml.StartElement, scope map[string]int) Rule {
	undeclared := func(space string) bool {
		return space != "" && !strings.Contains(space, ":") && scope[space] == 0
	}
	if undeclared(t.Name.Space) {
		return RuleNamespace
	}
	for i, a := range t.Attr {
		if a.Name.Space != "xmlns" && undeclared(a.Name.Space) {
			return RuleNamespace
		}
		for _, b := range t.Attr[:i] {
			if a.Name == b.Name {
				return RuleSyntax
			}
		}
	}
	return ""
}

// appendPacked appends text without its white space.
func appendPacked(to, text []byte) []byte {
	if to == nil {
		to = make([]byte, 0, len(text))
	}
	for len(text) > 0 {
		n := bytes.IndexAny(text, " \t\r\n")
		if n < 0 {
			return append(to, text...)
		}
		to = append(to, text[:n]...)
		text = text[n+1:]
	}
	return to
}
