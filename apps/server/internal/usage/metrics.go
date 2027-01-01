// Package usage counts what an installation uses, for the operator who bills
// for it (Kubernetes readiness design KR31–KR43): the counters per UTC day in
// platform.usage_counters, the people active per day in
// platform.usage_active_users, and the reader GET /management/usage answers
// from. Nothing else writes those tables (migration 00222).
//
// A count reaches its row by one of three paths (KR32):
//
//   - a domain event, counted by EventHandler in the delivery's transaction,
//     on the day the event occurred;
//   - Count, in the transaction of the change it counts, for a business action
//     with no event;
//   - Meter.Add, buffered in process and flushed every 30 seconds, for what is
//     too frequent or has no transaction.
//
// None is derived from the business tables: retention and erasure delete rows
// a bill was already based on. Where a count cannot be exact it is low, never
// high.
//
// It is a platform package: it imports no business module.
package usage

// The metric names (KR33). They are a contract with whoever bills by them,
// listed with unit and source in docs/src/content/docs/en/reference/usage-metrics.md:
// a name is only ever added. What a metric counts never changes either; a
// changed meaning is a new name, and the old one stops growing.
const (
	// SeatsMax is the day's highest number of seats: people who can sign in.
	SeatsMax = "seats.max"
	// UsersActive is the day's distinct active people. It has no row in
	// usage_counters: Read counts usage_active_users.
	UsersActive = "users.active"

	// The AI metrics are followed by the model's name (Meter.AI).
	aiTokensInput  = "ai.tokens.input."
	aiTokensOutput = "ai.tokens.output."
	aiRequests     = "ai.requests."

	// The invoices sent, one metric per channel.
	InvoicesSentEmail    = "invoices.sent.email"
	InvoicesSentEHF      = "invoices.sent.ehf"
	InvoicesSentEfaktura = "invoices.sent.efaktura"
	InvoicesSentPrint    = "invoices.sent.print"

	InvoicesIssued           = "invoices.issued"
	OrdersConfirmed          = "orders.confirmed"
	PurchasingOrdersSent     = "purchasing.orders.sent"
	MailSent                 = "mail.sent"
	APIRequests              = "api.requests"
	MCPRequests              = "mcp.requests"
	WebhooksDelivered        = "webhooks.delivered"
	AccountingVouchersPosted = "accounting.vouchers.posted"
)
