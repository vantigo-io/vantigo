// Package ehfin reads an incoming EHF (incoming EHF design E12): the bytes of
// a Peppol BIS Billing 3.0 UBL 2.1 invoice or credit note in, a Document or a
// *Refusal out. The bytes come from a stranger, so every limit is the
// package's own and nothing in a document can lift one.
//
// The package reads no day or time, no network, no database and no file, and
// imports nothing of Vantigo's; its one timer bounds its own work (Timeout).
// It does not reuse invoices/ehf, which is another module's and reads only
// what Vantigo itself rendered.
//
// What a Document says is the sender's unchecked claim. The package promises
// its shape: amounts are exact decimals of bounded size, dates are days, text
// holds no control or invisible characters, and nothing that is allowed once
// was there twice. It does not run the official rules (the Schematron), and
// Document.Mismatches says whether the totals add up.
//
// Whatever the document, Read allocates at most 640 MiB in all, and what it
// holds on to of that is at most 192 MiB. A caller that reads several documents
// at once multiplies that.
package ehfin

import (
	"errors"
	"fmt"
	"time"
)

// Timeout is the longest Read works on one document.
const Timeout = 10 * time.Second

// ErrTimeout is Read giving up after Timeout. It says nothing of the document,
// which a busy machine may read on another try: retry it, and do not refuse it.
var ErrTimeout = errors.New("ehfin: not read in time")

// limits bound what is read. Only tests read with others than defaultLimits.
type limits struct {
	bytes           int // the document
	depth           int // elements within each other
	elements        int // in the document
	attributes      int // on one element, its namespace declarations included
	text            int // bytes of one element's text or of one tag, an embedded document's content apart
	lines           int // invoice lines
	repeats         int // any other group that may repeat, in one place
	attachments     int // embedded documents taken out
	attachmentBytes int // of them, decoded, together
}

var defaultLimits = limits{
	bytes: 20 << 20, depth: 32, elements: 500_000, attributes: 64, text: 64 << 10,
	lines: 10_000, repeats: 1_000, attachments: 50, attachmentBytes: 20_000_000,
}

// Reason is why a document is refused, as the received invoice records it.
type Reason string

// The reasons.
const (
	TooLarge    Reason = "too_large"
	Unreadable  Reason = "unreadable"
	Unsupported Reason = "unsupported_document"
)

// Rule is the rule a refused document broke.
type Rule string

// The rules, by their reason.
const (
	// TooLarge.
	RuleBytes      Rule = "bytes"
	RuleDepth      Rule = "depth"
	RuleElements   Rule = "elements"
	RuleAttributes Rule = "attributes"
	RuleText       Rule = "text"
	RuleLines      Rule = "lines"
	RuleRepeats    Rule = "repeats"

	// Unreadable: the XML.
	RuleSyntax      Rule = "syntax"
	RuleDeclaration Rule = "declaration" // a DOCTYPE, an entity or any other
	RuleEncoding    Rule = "encoding"    // not UTF-8
	RuleNamespace   Rule = "namespace"   // a prefix nobody declared
	RulePanic       Rule = "panic"
	// Unreadable: what it says.
	RuleMissing  Rule = "missing"
	RuleRepeated Rule = "repeated" // there twice, allowed once
	RuleContent  Rule = "content"  // elements where a value belongs, or the reverse
	RuleNumber   Rule = "number"
	RuleDate     Rule = "date"
	RuleCurrency Rule = "currency"

	// Unsupported.
	RuleRoot          Rule = "root"
	RuleCustomization Rule = "customization"
	RuleType          Rule = "type"
)

// Refusal is a document that is not read. It holds nothing the document says
// — Element is one of the package's own names — so it can be logged.
type Refusal struct {
	Reason  Reason
	Rule    Rule
	Element string // such as "cac:Price/cbc:PriceAmount"; empty when there is none
	Line    int    // in the file, from 1; 0 when unknown
}

func (r *Refusal) Error() string {
	s := fmt.Sprintf("ehfin: %s: %s", r.Reason, r.Rule)
	if r.Element != "" {
		s += " at " + r.Element
	}
	if r.Line > 0 {
		s += fmt.Sprintf(" (line %d)", r.Line)
	}
	return s
}
