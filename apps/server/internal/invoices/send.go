package invoices

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	netmail "net/mail"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/vantigo-io/vantigo/server/internal/contracts"
	"github.com/vantigo-io/vantigo/server/internal/db"
	"github.com/vantigo-io/vantigo/server/internal/holidays"
	"github.com/vantigo-io/vantigo/server/internal/invoices/gen"
	"github.com/vantigo-io/vantigo/server/internal/invoices/store"
	"github.com/vantigo-io/vantigo/server/internal/mail"
	"github.com/vantigo-io/vantigo/server/internal/usage"
)

// This file is the send (payments and delivery design D4): an issued
// document's stored PDF, e-mailed now to the customer's current invoice
// address or an override, with the seller as Reply-To, a personal message
// when the sender wrote one (invoices phase 6 design I6) and the document's
// logo inline in the HTML body (I5), and logged once in invoices.deliveries. Nothing here runs under a lock: the reads are plain,
// the send goes through the contract-call seam, and the log row is one
// insert whose trigger — after its wait on the document — blanks the
// recipient of a customer anonymised meanwhile (D6).

// The codes, titles and warnings of the send.
const (
	codeCustomerAnonymised = "customer_anonymised"
	codeNoInvoiceEmail     = "no_invoice_email"
	codeMailUnavailable    = "mail_unavailable"
	codeMailFailed         = "mail_failed"

	cannotSendTitle  = "The document cannot be sent"
	invalidSendTitle = "Invalid send"

	warningDeliveryPreferenceEHF          = "delivery_preference_ehf"
	warningDeliveryPreferenceOther        = "delivery_preference_other"
	warningBuyerNorwegianBusiness         = "buyer_norwegian_business"
	warningBuyerNorwegianBusinessRequired = "buyer_norwegian_business_required"
)

// b2bDutyFrom is the day the B2B e-invoicing duty starts (Lov 19. juni 2026
// nr. 39): from it a PDF by e-mail to a Norwegian business is not a lawful
// e-invoice. A day as holidays.DayIn answers one, judged against today's
// business day.
var b2bDutyFrom = time.Date(2027, time.January, 1, 0, 0, 0, 0, time.UTC)

// sendTimeout bounds the SMTP send alone: communications' send timeout.
const sendTimeout = 30 * time.Second

// deliveryRowTimeout bounds the delivery row, on a context of its own: a send
// the server accepted at the 29th second must still be logged. It includes
// the insert trigger's FOR SHARE wait on the document behind an erase that
// holds it (D6). The response after the row is rendered on a timeout of the
// same length.
const deliveryRowTimeout = 5 * time.Second

// maxSendMessage is the most characters a personal message holds (I6), as
// invoices.deliveries.message does.
const maxSendMessage = 2000

// sendMessage is the request's personal message as the mail carries it and
// the delivery stores it: its line breaks — \r\n and a lone \r — as "\n",
// trimmed, "" for none. It answers the refusal instead when the message is
// longer than maxSendMessage characters or carries a C0 control character
// other than a line break or a tab, which no mail body should hold.
func sendMessage(raw *string) (string, string) {
	if raw == nil {
		return "", ""
	}
	message := strings.TrimSpace(strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(*raw))
	for _, r := range message {
		if (r < 0x20 && r != '\n' && r != '\t') || r == 0x7f {
			return "", "A message holds no control characters but line breaks and tabs"
		}
	}
	if utf8.RuneCountInString(message) > maxSendMessage {
		return "", fmt.Sprintf("A message holds at most %d characters", maxSendMessage)
	}
	return message, ""
}

// messageIDDomain is the right-hand side of every Message-ID this module
// mints: communications' domain.
const messageIDDomain = "vantigo.invalid"

// beforeDeliveryWrite, when a test sets it (export_test.go), is called right
// before the delivery row is written, on an uncancellable context, so a race
// test can hold a send between its directory read and its row. nil in
// production.
var beforeDeliveryWrite func(ctx context.Context, invoiceID int64)

// sendWarnings are what the person sending is told and never refused for
// (D4): the customer's delivery preference when it is not e-mail — EHF, which
// an e-mailed PDF does not satisfy, or efaktura and paper — and a buyer with
// a Norwegian organisation number, whom the B2B e-invoicing duty covers from
// 2027-01-01: buyer_norwegian_business before that day and
// buyer_norwegian_business_required from it. The server judges the date on
// today, the business day of its own clock — the browser has neither.
// profile is the customer's current billing profile, nil when the directory
// knows none. canSendEhf is whether this document can go as EHF — the caller
// may send as EHF on this installation (meta's capability) and the document's
// ehf block names nothing blocking it: then a customer expecting EHF is told
// ehf_preferred — send it as EHF instead — in place of
// delivery_preference_ehf (EHF and KID design D10, reading 14). canSendEfaktura
// is the same for eFaktura (invoices phase 6 plan D6): a customer preferring
// it is told efaktura_preferred in place of delivery_preference_other.
func sendWarnings(inv store.InvoicesInvoice, profile *contracts.CustomerBillingProfile, today time.Time, canSendEhf, canSendEfaktura bool) []string {
	warnings := []string{}
	if profile != nil {
		switch profile.InvoiceDelivery {
		case "ehf":
			if canSendEhf {
				warnings = append(warnings, warningEhfPreferred)
			} else {
				warnings = append(warnings, warningDeliveryPreferenceEHF)
			}
		case "efaktura":
			if canSendEfaktura {
				warnings = append(warnings, warningEfakturaPreferred)
			} else {
				warnings = append(warnings, warningDeliveryPreferenceOther)
			}
		case "paper":
			warnings = append(warnings, warningDeliveryPreferenceOther)
		}
	}
	if inv.BuyerOrganisationNumber != nil && *inv.BuyerOrganisationNumber != "" {
		if today.Before(b2bDutyFrom) {
			warnings = append(warnings, warningBuyerNorwegianBusiness)
		} else {
			warnings = append(warnings, warningBuyerNorwegianBusinessRequired)
		}
	}
	return warnings
}

// validRecipient is an override held to the rule the settings hold the
// seller's e-mail to (settings.go): trimmed, a bare address that parses to
// itself, at most 254 characters — so "Name <a@b>" is refused — and, unlike
// the settings' optional field, never empty.
func validRecipient(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 254 {
		return s, false
	}
	a, err := netmail.ParseAddress(s)
	return s, err == nil && a.Address == s
}

// withSendDefaults sets resp.SendDefaults for a caller who may send (D4):
// canIssue — invoices:issue, which the handler asked once for the whole
// response — on an installation that can send, on an issued document only,
// and never for a customer this module has anonymised: a send to one is
// refused, so there is nothing to open the dialog with — the response says
// customerAnonymised instead, so the app offers no send. profile is the
// billing profile when the caller has read it already, nil to read it here.
// The directory read is best effort: a directory that fails leaves
// sendDefaults out and says so at warn, never failing a read of bookkeeping
// material.
//
// With ehfPreference — GET /invoices/{id} — the same read also sets the ehf
// block's preference and buyerPeppolId (EHF and KID design D10, reading 15),
// on an installation that can send as EHF as well as on one that can mail:
// an EHF-only installation has no SMTP. today is the business day the
// warnings are judged on.
func (s *server) withSendDefaults(ctx context.Context, q *store.Queries, inv store.InvoicesInvoice, profile *contracts.CustomerBillingProfile, canIssue, ehfPreference bool, today time.Time, resp *gen.InvoicesInvoiceResponse) error {
	if inv.Status != statusIssued || !canIssue {
		return nil
	}
	settings, err := q.GetSettings(ctx)
	if err != nil {
		return fmt.Errorf("invoices: read the settings: %w", err)
	}
	canSendEhf, _, err := s.ehfAvailable(ctx, q, settings)
	if err != nil {
		return err
	}
	mail := s.mailAvailable(ctx)
	ehfPreference = ehfPreference && resp.Ehf != nil
	if !mail && (!ehfPreference || !canSendEhf) {
		return nil
	}
	erased, err := q.CustomerErased(ctx, inv.CustomerID)
	if err != nil {
		return fmt.Errorf("invoices: read whether customer %d was erased: %w", inv.CustomerID, err)
	}
	if erased {
		if mail {
			resp.CustomerAnonymised = ptr(true)
		}
		return nil
	}
	if profile == nil {
		var err error
		if profile, err = s.customerProfile(ctx, inv.CustomerID); err != nil {
			s.deps.Logger.WarnContext(ctx, "invoices: the billing profile could not be read; the document is answered without its send defaults",
				"invoice_id", inv.ID, "customer_id", inv.CustomerID, "error", err.Error())
			return nil
		}
	}
	if ehfPreference && profile != nil {
		if profile.InvoiceDelivery != "" {
			resp.Ehf.Preference = ptr(profile.InvoiceDelivery)
		}
		if profile.PeppolID != "" {
			resp.Ehf.BuyerPeppolId = ptr(profile.PeppolID)
		}
	}
	if !mail {
		return nil
	}
	// ehf_preferred only for a document that can go: one blocked — no
	// Peppol id in its snapshot, no reference, already sent — keeps the
	// warning that an e-mailed PDF does not meet the duty.
	documentCanGo := canSendEhf && resp.Ehf != nil && resp.Ehf.BlockedBy == nil
	efakturaCanGo := resp.Efaktura != nil && resp.Efaktura.CanSend
	defaults := gen.InvoicesSendDefaults{Warnings: sendWarnings(inv, profile, today, documentCanGo, efakturaCanGo)}
	if profile != nil && profile.InvoiceEmail != "" {
		defaults.Recipient = ptr(profile.InvoiceEmail)
	}
	if profile != nil && profile.InvoiceDelivery != "" {
		defaults.Preference = ptr(profile.InvoiceDelivery)
	}
	resp.SendDefaults = &defaults
	return nil
}

// withoutRecipient is msg with every occurrence of recipient, in any case,
// replaced by "<recipient>".
func withoutRecipient(msg, recipient string) string {
	if recipient == "" {
		return msg
	}
	return regexp.MustCompile("(?i)"+regexp.QuoteMeta(recipient)).ReplaceAllLiteralString(msg, "<recipient>")
}

// mailFailed is the 502 a send answers when the mail server did not take the
// mail, and mailUnavailable the 503 of an installation that cannot send.
func mailFailed() gen.InvoicesConflictProblem {
	c := conflict(codeMailFailed, "The e-mail could not be sent",
		"The mail server did not confirm the e-mail. Nothing was recorded. It may still have been delivered if the server timed out; check before sending again.")
	c.Status = ptr(int32(http.StatusBadGateway))
	return c
}

// sendingDisabled is the sentence of a send refused, and of a letter failed,
// because Invoice settings choose no channel to send from or the chosen one
// cannot send (integrations design T6).
const sendingDisabled = "Sending is disabled in Invoice settings, or the chosen channel cannot send."

func mailUnavailable() gen.InvoicesConflictProblem {
	c := conflict(codeMailUnavailable, "E-mail is unavailable", sendingDisabled)
	c.Status = ptr(int32(http.StatusServiceUnavailable))
	return c
}

// sendRefusal is why a send's core sent nothing, in the terms its handler
// answers with and the invoices-send worker records: status is the HTTP
// status — 400 with fields, 404, 500 for a stored document broken, and 409,
// 502 or 503 with problem, which carries the code.
type sendRefusal struct {
	status  int
	problem gen.InvoicesConflictProblem
	fields  map[string][]string
}

// The codes a send job records for the refusals that carry none.
const (
	codeSendDocumentGone = "invoice_not_found"
	codeStoredPDFBroken  = "stored_document_broken"
)

// code is the refusal's code, as a send job records it.
func (r sendRefusal) code() string {
	switch r.status {
	case http.StatusBadRequest:
		return codeInvalidRequest
	case http.StatusNotFound:
		return codeSendDocumentGone
	case http.StatusInternalServerError:
		return codeStoredPDFBroken
	}
	return problemCode(r.problem)
}

// detail is the refusal's sentence, as a send job records it.
func (r sendRefusal) detail() string {
	switch r.status {
	case http.StatusBadRequest:
		return fieldErrorsDetail(r.fields)
	case http.StatusNotFound:
		return "The document no longer exists."
	case http.StatusInternalServerError:
		return "The document's stored PDF is missing or does not match what was stored; the operator has been told."
	}
	return problemDetail(r.problem)
}

func refusedWith(status int, problem gen.InvoicesConflictProblem) *sendRefusal {
	return &sendRefusal{status: status, problem: problem}
}

// pdfRefusal is a loadStoredPDF problem as a send's refusal; err is anything
// else, the server's.
func pdfRefusal(problem *pdfProblem) (*sendRefusal, error) {
	switch {
	case problem.unavailable != nil:
		return refusedWith(http.StatusServiceUnavailable, *problem.unavailable), nil
	case problem.broken:
		return &sendRefusal{status: http.StatusInternalServerError}, nil
	}
	return nil, problem.err
}

// sendOutcome is what a send's core did: refused, or sent — the document as
// the core last read it, the business time zone it read, the billing profile
// it read (nil when it read none), and the delivery or the transmission it
// made. claim is the eFaktura's AvtaleGiro decision.
type sendOutcome struct {
	refusal        *sendRefusal
	inv            store.InvoicesInvoice
	loc            *time.Location
	profile        *contracts.CustomerBillingProfile
	pdfStored      bool
	deliveryID     int64
	transmissionID int64
	claim          claimPlan
}

func refusedOutcome(r *sendRefusal) sendOutcome { return sendOutcome{refusal: r} }

// sendAllKey marks a context the invoices-send worker runs a core under.
type sendAllKey struct{}

// withSendAll marks ctx as send all's: each core then refuses, under the
// document's lock, a document delivered on any channel meanwhile.
func withSendAll(ctx context.Context) context.Context {
	return context.WithValue(ctx, sendAllKey{}, true)
}

// fromSendAll is whether ctx is send all's.
func fromSendAll(ctx context.Context) bool {
	v, _ := ctx.Value(sendAllKey{}).(bool)
	return v
}

// deliveredUnderLock is send all's re-check inside a core's locked
// transaction, on the document's lock: a delivery on any channel, a send
// job left for print, or one that may have mailed it is a refusal
// already_delivered. Outside send all it answers nil: a person may send a
// document a second way.
func deliveredUnderLock(ctx context.Context, txq *store.Queries, invoiceID int64) (*gen.InvoicesConflictProblem, error) {
	if !fromSendAll(ctx) {
		return nil, nil
	}
	delivered, err := txq.DeliveredDocuments(ctx, []int64{invoiceID})
	if err != nil {
		return nil, fmt.Errorf("invoices: read whether document %d is delivered: %w", invoiceID, err)
	}
	uncertain, err := txq.UncertainDocuments(ctx, []int64{invoiceID})
	if err != nil {
		return nil, fmt.Errorf("invoices: read whether document %d may have been mailed: %w", invoiceID, err)
	}
	if len(delivered) == 0 && len(uncertain) == 0 {
		return nil, nil
	}
	return ptr(conflict(codeAlreadyDelivered, cannotSendTitle,
		"The document was delivered another way meanwhile. Send it another way from the document itself.")), nil
}

// cmpErr is err when there is one, else fallback.
func cmpErr(err, fallback error) error {
	if err != nil {
		return err
	}
	return fallback
}

// sendInput is the e-mail send's choices: an override of the recipient and a
// personal message, nil for none.
type sendInput struct {
	recipient, message *string
}

// errMailedNotLogged is a send the mail server took whose delivery row could
// not be written: the document went, and nothing says so. The invoices-send
// worker records such a job uncertain, and never mails it again (plan reading
// E4).
var errMailedNotLogged = errors.New("invoices: the document was mailed but its delivery was not logged")

// sendEmailCore is the send by e-mail (D4) up to its delivery row, callable
// without a request: the handler and the invoices-send worker both run it,
// the worker under the batch's requester as principal. Nothing here runs
// under a lock.
func (s *server) sendEmailCore(ctx context.Context, invoiceID int64, in sendInput) (sendOutcome, error) {
	// 1. Sending that is disabled, or whose channel cannot send, reads
	// nothing (integrations design T6). The channel is read once and is the
	// one the send goes out on.
	channel, ok := s.sendingChannel(ctx)
	if !ok {
		return refusedOutcome(refusedWith(http.StatusServiceUnavailable, mailUnavailable())), nil
	}

	// 1a. The personal message, judged before anything is read (I6).
	message, refusal := sendMessage(in.message)
	if refusal != "" {
		return refusedOutcome(&sendRefusal{status: http.StatusBadRequest, fields: fieldError("message", refusal)}), nil
	}

	// 2. The document.
	q := store.New(s.deps.Pool)
	inv, err := q.GetInvoice(ctx, invoiceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return refusedOutcome(&sendRefusal{status: http.StatusNotFound}), nil
	}
	if err != nil {
		return sendOutcome{}, fmt.Errorf("invoices: read document %d: %w", invoiceID, err)
	}
	if inv.Status != statusIssued {
		return refusedOutcome(refusedWith(http.StatusConflict, conflict(codeInvoiceDraft, cannotSendTitle,
			"A draft is not a sales document: issue it before sending it."))), nil
	}

	// 3. A person this module has anonymised is not written to again.
	erased, err := q.CustomerErased(ctx, inv.CustomerID)
	if err != nil {
		return sendOutcome{}, fmt.Errorf("invoices: read whether customer %d was erased: %w", inv.CustomerID, err)
	}
	if erased {
		return refusedOutcome(refusedWith(http.StatusConflict, conflict(codeCustomerAnonymised, cannotSendTitle,
			"This document's customer has been anonymised, and is not written to again."))), nil
	}

	// 4. The recipient: the override, else today's invoice e-mail — a credit
	// note's too, for the person's address changes and the document does not.
	var recipient string
	var profile *contracts.CustomerBillingProfile
	if in.recipient != nil {
		var ok bool
		if recipient, ok = validRecipient(*in.recipient); !ok {
			return refusedOutcome(&sendRefusal{status: http.StatusBadRequest,
				fields: fieldError("recipient", "This is not an e-mail address")}), nil
		}
	} else {
		if profile, err = s.customerProfile(ctx, inv.CustomerID); err != nil {
			return sendOutcome{}, fmt.Errorf("invoices: read customer %d's billing profile: %w", inv.CustomerID, err)
		}
		if profile != nil {
			recipient = profile.InvoiceEmail
		}
		if recipient == "" {
			return refusedOutcome(refusedWith(http.StatusConflict, conflict(codeNoInvoiceEmail, cannotSendTitle,
				"The customer has no invoice e-mail. Add one to the customer, or send to another address."))), nil
		}
	}

	// The business time zone the response's days are judged in, read once
	// and before any transaction of the send's.
	loc, err := s.businessZone(ctx)
	if err != nil {
		return sendOutcome{}, err
	}

	// 4a. A pay link, made now in a transaction of its own when pay links
	// are available and the invoice has none (D15, I5), so the cover text
	// carries it — a quick invoice's, or one issued before pay links.
	if err := s.payLinkOnDemand(ctx, q, inv); err != nil {
		return sendOutcome{}, err
	}

	// 5. The stored PDF, stored first when it never was.
	pdf, problem := s.loadStoredPDF(ctx, q, inv)
	if problem != nil {
		r, err := pdfRefusal(problem)
		return refusedOutcome(r), err
	}

	// 6. The envelope: the seller as the PDF names it, replies to today's
	// mailbox, the text and the HTML in the buyer's language, the logo the
	// document was issued with inline.
	out, err := s.envelope(ctx, q, inv, recipient, pdf.body, message)
	if errors.Is(err, errObjectStore) {
		return refusedOutcome(refusedWith(http.StatusServiceUnavailable, storageUnavailable(
			"The document's logo could not be read from the store. Nothing was sent; try again."))), nil
	}
	if err != nil {
		return sendOutcome{}, err
	}

	// 6a. Send all's own re-check (plan E3, the review's cross-channel race):
	// under the document's lock, no delivery on another channel since the
	// worker judged it. The lock is not held across the send — nothing that
	// leaves the process runs under one — so this narrows the window to the
	// SMTP call; the transmission cores close it under their own lock.
	if fromSendAll(ctx) {
		var refusal *gen.InvoicesConflictProblem
		err := s.withLockedTx(ctx, func(ctx context.Context, _ pgx.Tx, txq *store.Queries) error {
			if _, err := lockInvoice(ctx, txq, inv.ID); err != nil {
				return fmt.Errorf("invoices: lock document %d: %w", inv.ID, err)
			}
			r, err := deliveredUnderLock(ctx, txq, inv.ID)
			refusal = r
			return err
		})
		if err != nil {
			return sendOutcome{}, err
		}
		if refusal != nil {
			return refusedOutcome(refusedWith(http.StatusConflict, *refusal)), nil
		}
	}

	// 7. The send, on a context the request's cancellation does not reach: a
	// browser that goes away must not abort a transfer the mail server may
	// already have accepted. The 30 seconds are the send's alone.
	uncancelled := context.WithoutCancel(ctx)
	sendCtx, cancelSend := context.WithTimeout(uncancelled, sendTimeout)
	err = s.outboundSend(sendCtx, channel, out)
	cancelSend()
	if err != nil {
		// The error with the address taken out: a mail server's refusal
		// often quotes it, and it may be a person's whom an erase is about
		// to anonymise — the log would keep it.
		s.deps.Logger.WarnContext(ctx, "invoices: a document could not be sent", "invoice_id", inv.ID,
			"error", withoutRecipient(err.Error(), recipient))
		return refusedOutcome(refusedWith(http.StatusBadGateway, mailFailed())), nil
	}

	// 8. The row that is the send's evidence, uncancellable too and on a
	// short timeout of its own, never the send's remaining budget.
	if beforeDeliveryWrite != nil {
		beforeDeliveryWrite(uncancelled, inv.ID)
	}
	rowCtx, cancelRow := context.WithTimeout(uncancelled, deliveryRowTimeout)
	defer cancelRow()
	var row store.InvoicesDelivery
	err = db.WithTx(rowCtx, s.deps.Pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		sentAt := s.deps.Clock()
		var err error
		if row, err = store.New(tx).InsertDelivery(rowCtx, store.InsertDeliveryParams{
			InvoiceID: inv.ID, Recipient: recipient, Subject: out.Subject, MessageID: out.MessageID,
			PdfSha256: pdf.sha256, SentAt: sentAt, SentByUserID: callerID(ctx), Message: message,
		}); err != nil {
			return err
		}
		return usage.Count(rowCtx, tx, usage.InvoicesSentEmail, 1, sentAt)
	})
	if err != nil {
		// The document id only, never the address: it may be a person's
		// whom an erase is anonymising at this very moment.
		s.deps.Logger.ErrorContext(ctx, "invoices: a document was sent but its delivery could not be logged",
			"invoice_id", inv.ID, "error", err.Error())
		return sendOutcome{}, fmt.Errorf("invoices: log the send of document %d: %w: %w", inv.ID, errMailedNotLogged, err)
	}
	return sendOutcome{inv: inv, loc: loc, profile: profile, pdfStored: pdf.body != nil, deliveryID: row.ID}, nil
}

// PostInvoicesByIdSend Send an issued document by e-mail
// (POST /api/v1/invoices/{id}/send)
func (s *server) PostInvoicesByIdSend(ctx context.Context, req gen.PostInvoicesByIdSendRequestObject) (gen.PostInvoicesByIdSendResponseObject, error) {
	sent, err := s.sendEmailCore(ctx, req.Id, sendInput{recipient: req.Body.Recipient, message: req.Body.Message})
	if err != nil {
		return nil, err
	}
	if r := sent.refusal; r != nil {
		switch r.status {
		case http.StatusBadRequest:
			return gen.PostInvoicesByIdSend400ApplicationProblemPlusJSONResponse(invalid(invalidSendTitle, r.fields)), nil
		case http.StatusNotFound:
			return gen.PostInvoicesByIdSend404Response{}, nil
		case http.StatusInternalServerError:
			return gen.PostInvoicesByIdSend500ApplicationProblemPlusJSONResponse(storedDocumentBroken()), nil
		case http.StatusBadGateway:
			return gen.PostInvoicesByIdSend502ApplicationProblemPlusJSONResponse(r.problem), nil
		case http.StatusServiceUnavailable:
			return gen.PostInvoicesByIdSend503ApplicationProblemPlusJSONResponse(r.problem), nil
		}
		return gen.PostInvoicesByIdSend409ApplicationProblemPlusJSONResponse(r.problem), nil
	}
	inv, q := sent.inv, store.New(s.deps.Pool)

	// 9. The document, its deliveries now holding the row — read again when
	// step 5 stored its PDF, so it says so. Uncancellable as well, and on a
	// short timeout of its own, so the re-read, the render and the
	// best-effort directory read are bounded: a caller who went away is owed
	// no error for a send that succeeded.
	renderCtx, cancelRender := context.WithTimeout(context.WithoutCancel(ctx), deliveryRowTimeout)
	defer cancelRender()
	if sent.pdfStored && inv.PdfSha256 == nil {
		if inv, err = q.GetInvoice(renderCtx, inv.ID); err != nil {
			return nil, fmt.Errorf("invoices: re-read document %d: %w", req.Id, err)
		}
	}
	// has() asks Access with the request itself, whose context a disconnect
	// cancels: a caller who went away gets the response without sendDefaults
	// and the deliveries' recipients — it fails closed, and nobody reads it.
	canIssue := s.has(ctx, "invoices:issue")
	resp, err := s.renderInvoice(renderCtx, q, inv, nil, nil, &canIssue, sent.loc)
	if err != nil {
		return nil, err
	}
	if err := s.withSendDefaults(renderCtx, q, inv, sent.profile, canIssue, false, holidays.DayIn(s.deps.Clock(), sent.loc), &resp); err != nil {
		return nil, err
	}
	return gen.PostInvoicesByIdSend200JSONResponse(resp), nil
}

// envelope is one send's mail.Outbound: From the chosen channel's address
// (which Communications sets) under the seller snapshot's legal name, Reply-To the current settings' e-mail when there is one, the
// cover mail in the document's language as text and as HTML, with message
// above the standard text, a fresh bare Message-ID, the PDF attached under
// the download's own name, and the logo of the document's snapshot as the
// HTML body's inline part (I5) — never the settings' current one, so the
// mail shows what the PDF prints.
func (s *server) envelope(ctx context.Context, q *store.Queries, inv store.InvoicesInvoice, recipient string, pdf []byte, message string) (mail.Outbound, error) {
	settings, err := q.GetSettings(ctx)
	if err != nil {
		return mail.Outbound{}, fmt.Errorf("invoices: read the settings: %w", err)
	}
	var original *store.InvoicesInvoice
	var open *big.Rat
	if inv.CreditsInvoiceID != nil {
		o, err := q.GetInvoice(ctx, *inv.CreditsInvoiceID)
		if err != nil {
			return mail.Outbound{}, fmt.Errorf("invoices: read credit note %d's original: %w", inv.ID, err)
		}
		original = &o
	}
	if inv.Kind == kindInvoice {
		if open, err = openOf(ctx, q, inv); err != nil {
			return mail.Outbound{}, err
		}
	}
	payURL, err := s.printablePayLink(ctx, q, inv)
	if err != nil {
		return mail.Outbound{}, err
	}
	logo, logoType, err := s.documentLogo(ctx, inv)
	if err != nil {
		return mail.Outbound{}, err
	}
	text, err := coverMail(inv, original, open, payURL, message, logo != nil)
	if err != nil {
		return mail.Outbound{}, err
	}
	out := mail.Outbound{
		To: []string{recipient}, Subject: text.subject, ReplyTo: settings.Email, TextBody: text.body, HTMLBody: text.html,
		MessageID:   uuid.NewString() + "@" + messageIDDomain,
		Attachments: []mail.Attachment{{FileName: fileName(inv), ContentType: "application/pdf", Content: pdf}},
	}
	if logo != nil {
		out.Attachments = append(out.Attachments, logoAttachment(logo, logoType))
	}
	if inv.SellerLegalName != nil {
		out.DisplayName = *inv.SellerLegalName
	}
	return out, nil
}
