---
title: "Invoices module"
description: "The sales document: the seller record, gap-free numbering, VAT, issue and immutability, credit notes, invoicing work, consumption and orders, billing runs, the PDF, payments, write-offs and recovered payments, sending, the journal, the bank feed a ledger reads, the export and retention."
sources:
  - apps/server/internal/invoices
  - apps/server/internal/db/migrations/00214_invoices_brand.sql
  - apps/server/internal/db/migrations/00215_invoices_brand_source_order.sql
  - apps/invoices/frontend
  - openapi/invoices.yaml
  - apps/server/internal/db/migrations/00078_invoices_energy.sql
  - apps/server/internal/db/migrations/00079_invoices_billing_runs.sql
  - apps/server/internal/db/migrations/00096_invoices_send_channel.sql
  - apps/server/internal/db/migrations/00118_invoices_tax_category_vat_codes.sql
  - apps/server/internal/db/migrations/00122_invoices_order_sources.sql
  - apps/server/internal/db/migrations/00150_invoices_events.sql
  - apps/server/internal/db/migrations/00178_invoices_bank_feed.sql
  - apps/server/internal/db/migrations/00179_invoices_bank_feed_cursor.sql
  - apps/server/internal/db/migrations/00180_invoices_journal.sql
  - apps/server/internal/db/migrations/00182_invoices_write_offs.sql
  - apps/server/internal/db/migrations/00193_invoices_branding.sql
  - apps/server/internal/db/migrations/00197_invoices_credit.sql
  - apps/server/internal/db/migrations/00200_invoices_split.sql
  - apps/server/internal/db/migrations/00201_invoices_efaktura.sql
  - apps/server/internal/db/migrations/00203_invoices_currency.sql
  - apps/server/internal/db/migrations/00205_invoices_send_jobs.sql
  - apps/server/internal/consumerinvoice
  - apps/server/internal/db/migrations/00208_invoices_buyer_vat_registered.sql
  - apps/server/internal/db/migrations/00223_invoices_received_documents.sql
  - apps/server/internal/docmath
---
The Invoices module issues the sales document of Norwegian bookkeeping: a draft
becomes a numbered, immutable invoice or credit note, rendered to a PDF that is stored
once and downloaded as stored, and listed in a journal that proves the number series has
no gaps. Phase 1A built that
([design](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-09-26-invoices-foundation-design.md),
[research](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/research/2026-09-26-invoices-module.md)); phase 1B
([design](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-10-02-invoices-payments-delivery-design.md)) added
payments and the derived state of an invoice, sending a document by e-mail, the
accountant's CSV export and the dashboard's stats; phase 2
([design](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-10-03-invoices-ehf-peppol-kid-design.md))
added the e-invoice — an issued document sent as EHF over the Peppol network through an
access point, followed by two workers to its outcome — and the KID under the seller's
bank agreement; phase 3
([design](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-10-05-invoices-work-to-invoices-design.md))
turned the work other modules record — hours, expenses, billing milestones — into
lines, marked invoiced in their own modules by the issue and released by the credit
note that returns them ([Invoicing work](#invoicing-work)); phase 5
([design](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-10-24-energy-consumption-billing-design.md))
does the same for the electricity a customer used, Energy's settlements becoming lines
([Invoicing consumption](#invoicing-consumption)), for one customer or, in a billing
run, for every customer with consumption due ([Billing runs](#billing-runs)); and Orders'
delivery B ([design](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-11-05-orders-design.md)
O36–O40) invoices confirmed orders, part of a line or several orders on one invoice
([Invoicing orders](#invoicing-orders)). Vantigo stays a sub-ledger: there is
no general ledger and nothing is posted — a payment here is a registration, not a
posting, made by hand or from a bank file's line matched on its KID ([Matching](#matching)).

> **The e-invoicing duties.** Invoicing the public sector has required EHF since 2019
> (FOR-2019-04-01-444), and invoicing Norwegian businesses requires an e-invoice from
> **2027-01-01** (Lov 19. juni 2026 nr. 39). A PDF by e-mail is not an e-invoice; a
> document sent as EHF is ([Sending as EHF](#sending-as-ehf)), on an installation set up
> for it ([E-invoicing](/en/admin/e-invoicing/)). The e-mail send warns where the duty
> applies and EHF is the channel the customer expects.

## The law in one page

Sources: bokføringsforskriften kap. 5
(<https://lovdata.no/dokument/SF/forskrift/2004-12-01-1558/KAPITTEL_5-1>) and EHF
Billing 3.0 Norway (<https://anskaffelser.dev/postaward/g3/spec/current/billing-3.0/norway/>).

- **Numbering (§ 5-1-3).** One machine-assigned series for invoices and credit notes,
  continuous across years, starting at the settings' `seriesStart`. A draft has no
  number; the number is allocated inside the issue transaction from a counter row, not
  a PostgreSQL `SEQUENCE`, so a refused or failed issue gives its number back. The
  start locks at the first issue (409 `series_locked`).
- **Immutability (§ 5-2-9).** An issued document is never changed or deleted — by the
  API (409 `invoice_issued`) and by the database: triggers refuse any change to an
  issued row but the merge's `customer_id` and the PDF columns set once, and any write
  to its lines or VAT summaries (SQLSTATE `P0001`, "invoices: issued document is
  immutable"). The child-row trigger reads the document `FOR SHARE` before it judges
  it, so a line written beside an issue that has not committed yet waits for it and is
  then refused. CHECKs hold the rest of the shape: an issued row carries `issued_at`,
  both parties' names and its rate date, an invoice has a due date exactly when issued,
  a credit note has none and no terms, and a credit note credits an original line at
  most once (`ux_lines_credit_once`).
- **Correction (§ 5-2-7).** A credit note in the same series reverses the original,
  in full or in part.
- **VAT per rate (§ 5-1-5, Peppol BR-CO-17).** VAT is computed per (category, rate) on
  the sum of the lines' nets, never per line, and every 0 % category gets its own row.
- **The issue date (§ 5-1-3 third paragraph).** Today, or the last day of the previous
  month while today's calendar day is 15 or less and the delivery ended on or before
  it. The regulation says "de femten første virkedager"; fifteen working days always
  reach at least the 17th, so **"calendar day ≤ 15" is stricter than the law** and needs
  no holiday calendar. On top of that no document may be dated before the latest issued
  one, so numbers and dates are both monotone — a guard the law does not ask for.
- **Late issue (§ 5-2-2).** More than a month after delivery the issue still succeeds
  and warns `issued_late`: refusing would leave the sale undocumented. It is judged on
  the day the document was actually issued (`issued_at`), not the date it carries: one
  issued on the 14th and dated the last of the previous month is judged on the 14th.
- **Delivery (§ 5-1-1 nr. 4).** A day or a period is required to issue; a place of
  delivery is optional and printed only when it is not the buyer's address. Whether the
  buyer address is enough as the place of delivery for services is **unconfirmed** — no
  Skatteetaten statement was read on it.
- **The parties (§ 5-1-2).** The seller's name and organisation number, followed by
  "MVA" when VAT-registered and "Foretaksregisteret" when registered there. The buyer's
  name and either a complete address or an organisation number (409 `buyer_incomplete`).
- **VAT in NOK (bokføringsforskriften § 5-1-1 første ledd nr. 6: "Merverdiavgift skal
  angis i norske kroner").** NOK is the functional currency; a document may be in a
  currency the settings turn on, and then states its VAT in NOK per rate and in total,
  and its base in NOK as Skatteetaten recommends. The price and the amount to pay stay in
  the currency (nr. 5). The rate is fixed at the invoice date (§ 4-2), see
  [Foreign currency](#foreign-currency).

## The business day

Every day this module judges — today, an issue date and the due date counted from it,
an invoice's state, the overdue list and a reminder's deadline, the latest day a payment
may have arrived or a bank line been booked, a Vipps payment's `paid_on`, the day a
milestone became ready — is a calendar day of the workspace's **business time zone**,
`Europe/Oslo` until an Owner changes it under [Workspace
administration](/en/user/workspace-administration/#workspace-settings)
([time zones design](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-10-19-time-zones-design.md),
D2 and D7). The module keeps no zone of its own. It reads the zone through the
platform's `contracts.BusinessCalendar` (`Deps.Calendar`) once per request — in the
workers once per letter claimed and once per Vipps registration — **before** any of its
transactions opens, since the read takes a pool connection of its own
([module boundaries](/en/contributing/module-boundaries/), rule 7), and keeps it for the
rest of the request, so every rule of one request judges the same day. The day an
instant falls on is `holidays.DayIn(t, zone)`, a date at midnight UTC, the form every
date column is compared at; PostgreSQL's `CURRENT_DATE`, which is UTC in the container,
is never used. The tests hold the read to the lock rule: a calendar read made inside
one of the module's transactions fails the test that made it.

The foundation design's first decision said "this is Norwegian bookkeeping, so there is
no setting". Its reason stands — bookkeeping has one calendar, and Invoices has no
setting of its own — but that calendar is now the installation's rather than Norway's,
which for a Norwegian installation is the same day. What stays Norwegian is the law's:
the public holidays that move an effective due date and a letter's deadline ([The
rules](#the-rules)), and the dates the law names, such as the B2B e-invoicing duty from
2027-01-01.

A changed zone changes what "today" is from the next request on, and which day an
instant read after it falls on. A date already written — an issue date, a due date, a
payment's `paid_on`, a letter's `sent_on` — never moves. Where an instant is told in
words — the earlier import a `bank_file_duplicate` names, a Vipps payment's
registration in the day's CSV — it is told in the business time zone too.

## The model

| Table | What it holds |
| --- | --- |
| `invoices.settings` | One row: the seller record (legal name, organisation number, VAT registration, Foretaksregisteret, address, bank account, IBAN/BIC, e-mail, footer), the default terms and currency, `series_start`, the seller's Peppol id `peppol_id`, the KID agreement `kid_length` and `kid_algorithm` (a pair or both NULL, `ck_settings_kid`), the VAT code each kind of work is invoiced at — `work_vat_code_hours`, `work_vat_code_expenses`, `work_vat_code_milestones`, each a code that exists, all 1 (`3`, 25 %) by default — the two codes an energy line takes by its hint, `energy_vat_code` (1) and `energy_vat_code_exempt` (10 where 5N was seeded, else 5), foreign keys `ON DELETE RESTRICT` ([VAT codes for energy](#vat-codes-for-energy)) — the timesheet's default `timesheet_default` (off) and person label `timesheet_person_label` (`initials`, the default, `number` or `name`) — and `send_channel` (`uuid`, NULL), the id of the Communications channel documents and reminder letters are [sent from](#the-sending-channel), NULL meaning Disabled, with **no foreign key** across schemas (rule 4) — and the seller's `phone` (`''` for none) and logo, `logo_object_key`, `logo_sha256` and `logo_content_type` (`image/png` or `image/jpeg`), all three or none (`ck_settings_logo`; [The logo and the phone](#the-logo-and-the-phone)) — and the rounding `tolerance` (`numeric(5,2)`, NOK, 0 to 100, default 0, `ck_settings_tolerance`; [Small differences](#small-differences)). |
| `invoices.counters` | The one counter row, `documents`; it exists exactly when something has been issued. |
| `invoices.vat_codes` | The tenant's codes: label, name, SAF-T code, UNCL5305 category, exemption reason, active. |
| `invoices.vat_code_rates` | Each code's rates as dated periods that never overlap (an exclusion constraint). A rate change is a new period, not a new code. |
| `invoices.tax_category_vat_codes` | One row per Products tax category that has a VAT code: `tax_category_id`, Products' id with **no foreign key** across schemas (rule 4), and `vat_code_id`, a code here (`ON DELETE RESTRICT`). A category with no row has no VAT code ([Tax categories and VAT codes](#tax-categories-and-vat-codes)). |
| `invoices.invoices` | Drafts and issued documents: kind, status, number, customer, delivery, references, notes, the buyer snapshot and the seller snapshot (written at issue), the totals, the stored PDF's key and SHA-256, an invoice's `kid` with the `kid_algorithm` it was computed with (set at issue, both or neither, never on a credit note), the project its work belongs to — `project_id` and its code `project_reference`, both or neither (`ck_invoices_project`), derived by every save of an invoice draft and copied by a credit note ([The project](#the-project)) — and the `timesheet` flag (off by default). The seller snapshot includes `seller_phone` and the logo, `seller_logo_object_key` and `seller_logo_sha256`, both or neither (`ck_invoices_seller_logo`), NULL on a document issued without one or before phase 6. Every one of them is frozen at issue with the rest of the row. |
| `invoices.lines` | Description, quantity (3 decimals), unit, unit price (8; a request gives at most 4 but on a line billing an energy settlement or a credit note's line), discount (2), VAT code, the computed gross, allowance and net, the credited line on a credit note, the invoice a deduction line deducts (`deducts_invoice_id` — an unconstrained reference, deliberately without a foreign key, whose `FOR KEY SHARE` on the deducted invoice would cycle with the newest-first lock of a customer's documents; the save and the issue accept only an issued invoice of the same customer, and an issued document is never deleted), and the VAT snapshot written at issue. The quantity is above 0, or below 0 on a deduction line or a correction line only (`ck_lines_quantity`); a deduction line carries no discount (`ck_lines_deduction_no_discount`), nor does a correction line (`correction`, set by the module from the line's sources; `ck_lines_correction`, which also keeps its `deducts_invoice_id` NULL). `(id, invoice_id)` is unique, so a child row names its line and its document together and the two never disagree. |
| `invoices.line_sources` | The work a line bills: the source's kind (`time.entry`, `expenses.entry`, `projects.milestone` or `energy.settlement`; the CHECK is a shape, `^[a-z]+\.[a-z_]+$`) and id — opaque, the rows are other modules' — the revision it was taken at, an expense's kind (`source_subkind`, also set on a settlement), the project (NULL exactly for a settlement, `ck_line_sources_project`), the quantity, the source's exact amount (`numeric(22,8)`: an hour's amount carries up to eight decimals), the currency, the work's date, for a settlement its `line_count` and the snapshot `point_gsrn`, `point_address`, `price_area`, `contract_name`, `period_from`, `estimated` ([The lines of a settlement](#the-lines-of-a-settlement)), and the state: `held` from the draft, `invoiced` by the issue, `released` by the credit note that returns its line. Its line and document are one composite key, and the rows go with their line. A source is live — `held` or `invoiced` — on one row at most (`ux_line_sources_live`). A row is written `held`; under a draft its one change is to `invoiced`, under an issued document its one change is from `invoiced` to `released`, once, nothing else changed. A row is deleted only under a draft and only while `held`, so dropping a hold never frees an invoiced source. A trigger refuses the rest (`invoices: a line source is written held`, `invoices: a line source changes only its state`, `invoices: a line source is deleted only while held`, `invoices: issued document is immutable`). Every save of a draft deletes its lines and so its held rows, and inserts the rows it carries anew under the new lines, in one statement ordered by kind and id ([Invoicing work](#invoicing-work)). |
| `invoices.line_releases` | A credit note's release of an original line's source: the credit note, its line and the source, a source released once. Frozen with the credit note at its issue. |
| `invoices.timesheet_rows` | The timesheet as printed, a snapshot: the position, the time entry, the person's label, the date, the hours, the work type and the description — never the entry's note. Written whole while the document's `timesheet` flag is on, pruned by every save to the hours the draft still holds ([The timesheet](#the-timesheet)); frozen with its document at issue, deleted with a deleted draft. |
| `invoices.vat_summaries` | An issued document's VAT per (category, rate) with its SAF-T code and reason. |
| `invoices.payments` | Money received against an issued invoice: the day it arrived, the amount and the currency (the invoice's, copied), `source` (`manual`, `ocr`, `camt054`, `vipps`, `bank_feed` or `credit` — the customer's credit applied, with no bank line or attempt and a registering user, [Customer credit](#customer-credit)), `amount_nok`, the NOK it brought (NOT NULL; every insert of the module passes it — the amount at the invoice's rate, to the øre, the amount itself for NOK; `tr_payments_amount_nok` fills a NOK row's that an insert leaves out and refuses one in another currency, in words; migration 00197 backfilled the amount and stops if a row is not NOK) and the bank line of one a match took from a bank file or a bank feed batch, or the payment attempt (`payment_attempt_id`) of a Vipps capture (`ck_payments_origin`: a line exactly when the source is not `manual`, and a registering user either way), the bank's or the payer's reference, a note (`''` once the customer is anonymised, and on every registration made after), who registered it and when, and — once removed — when, by whom and why. Never deleted; never changed but by the removal, once, and that blanking. |
| `invoices.customer_credits` | The customer's credit ledger ([Customer credit](#customer-credit)): one row per movement — `customer_id`, `currency`, a signed `amount` (never 0) and its `amount_nok`, `kind` (`overpayment`, `credit_note`, `applied`, `refunded`, `reversed`), `credit_day`, a `note` (`''` once the customer is anonymised), the sources by kind (`ck_customer_credits_source`: `invoice_id` with `payment_id` or `bank_transaction_id` for an overpayment, `invoice_id` with `document_id` — the credit note — for a credit note's surplus, `invoice_id` with `payment_id` for credit applied, `refund_id` for a refund, `reverses_id` with the reversed row's invoice for a reversal), who registered it (NULL only on a `credit_note` row, `ck_customer_credits_actor`) and when, and on an `applied` row the `idempotency_key` it was sent with (`ck_customer_credits_idempotency`, `ux_customer_credits_idempotency` per person). One `credit_note` row per credit note (`ux_customer_credits_credit_note`), one `applied` row per payment (`ux_customer_credits_applied`). Never deleted; an UPDATE changes only `customer_id` (a merge) or `note` to `''`. `tr_customer_credits_guard` takes the customer's credit lock, fills `amount_nok` for NOK, blanks a marked customer's note, holds a reversal to the opposite sign of its row — all of it once, but a credit note's surplus, which goes back in parts — and refuses a balance below zero. |
| `invoices.credit_refunds` | Money paid back to a customer outside Vantigo: `customer_id`, `refunded_on`, `amount` (above 0), `currency` (NOK in this version), `amount_nok`, `bank_account` (the 11 digits it left), `reference`, `note`, who and when, and the removal triple (`ck_credit_refunds_removal`). Never deleted; changed only by its removal, once, a merge's `customer_id` and the note to `''`. |
| `invoices.credit_merges` | A balance a customer merge moved: `from_customer_id`, `into_customer_id`, `currency`, `amount` (above 0), `amount_nok`, `merged_at`. Written by the merge after it re-points the movements, never changed; the fact log hears from it that a balance moved customer. |
| `invoices.bank_import_accounts` | One row per receiving account a bank file was imported for: the `format` its files come in (`ocr` or `camt054`), set by its first import, and — once a manager changed it — the `previous_format` with `cutover_through`, the latest booking day of the account's own lines in it; who set it and when. Never deleted; an update changes only those columns ([Bank files](#bank-files-and-the-exception-queue)). |
| `invoices.bank_files` | One imported bank file: its format, the SHA-256 of its bytes and its own identity (each unique), the object key it is stored under, its size, the accounts it names, the first and last booking day of its lines, how many transactions it brought, how many of them were `duplicates` (set once by the import, from `NULL`), how many lines were `ignored` and `ignored_kinds` by kind, who uploaded it and when. Never deleted or changed but by that one write. |
| `invoices.bank_transactions` | One line of a bank file as the bank wrote it — the line reference, the format, the receiving account, the direction, `negative`, the booking, value and ordering days, the amount (above 0, NOK), the KID, the remittance text, `remittance_refs` (every structured remittance reference of a camt.054 line, of any type, in order, at most 20 of `varchar(35)`, `ck_bank_transactions_remittance_refs`; `'{}'` for an OCR or a feed line and for a line from before migration 00200), the debtor's name and account, the archive reference, the bank's code — its `fingerprint` and `ordinal`, `duplicate_of_id` when it repeats a live line, and its state: `status` (`pending`, `matched`, `exception`, `resolved` or `duplicate`), the `reason` it was queued for, the suggested invoice and the resolution. One live line per account and fingerprint (`ux_bank_transactions_fingerprint`). Never deleted; only the state columns change, never back to `pending`, and a reason once set stays. |
| `invoices.bank_transaction_events` | What happened to a line, by whom and when — matched, queued, `auto_split` ([The automatic split](#the-automatic-split)), the queue's actions, and `reversed` on a line whose payment a reversal took back — with a reason and a note. Insert-only, but for its note blanked by an erase. |
| `invoices.deliveries` | One row per e-mail that handed an issued document over: the recipient and the personal `message` (`''` for none; both `''` once the customer is anonymised), the subject, the Message-ID, the SHA-256 of the PDF attached, when and by whom. Never deleted; never changed but by that blanking. |
| `invoices.manual_deliveries` | A delivery recorded by hand ([The delivery fact](#the-delivery-fact)): the invoice, `kind` (`handed_over` or `posted`), `delivered_on`, a note (`''` once the customer is anonymised), who recorded it and when, and — once removed — when, by whom and why. Never deleted; never changed but by the removal, once, and that blanking. |
| `invoices.charge_payments` | Money received against an invoice's charges, never its principal ([Charges](#charges)): the day, the amount and the currency (the invoice's), `source` (`manual`, `ocr` or `camt054`) and the bank line of one taken from a bank file (`ck_charge_payments_origin`: a line exactly when the source is not `manual`), the reference, a note (blanked as the payments' is), who registered it and when, and the removal. Never deleted; never changed but by the removal, once, and that blanking. |
| `invoices.charge_waivers` | A charge a sent letter claimed, released ([Charges](#charges)): the invoice, the letter (`reminder_id`, the same invoice's by a composite foreign key), `kind` (`fee`, `compensation` or `interest`), the amount, `interest_through` (interest only: the letter's sent day), the reason (`objection_upheld`, `claimed_in_error`, `goodwill` or `deadline_met`), a note, who and when. One fee or compensation waiver per letter (`ux_charge_waivers_letter_kind`); interest waivers may follow one another. Insert-only; the erase blanks the note. |
| `invoices.erased_customers` | The customers this module has anonymised, by id, with when: the marker a send and the delivery, payment and transmission triggers read. Never removed. |
| `invoices.access_point_credentials` | One row (`id = 1`): the access point provider (`storecove`), its settings that are not secret (`settings_json`), the API key sealed by the secrets box, `rejected_at` once the provider refused the key, and `updated_at`. Kept off the settings row every issue reads `FOR SHARE`. |
| `invoices.transmissions` | One EHF transmission of an issued document: the provider, the idempotency key, the sender's and receiver's Peppol ids, the document type and process, the submitted UBL's object key and SHA-256 and the PDF's SHA-256, the status (`queued`, `submitted`, `delivered`, `failed`, `unconfirmed`, `cancelled`), the provider's reference, the evidence's key and SHA-256, the attempt counters and the next attempt, the crash marker `submit_attempted_at`, the worker's lease, the last error, the receiver lookup it was queued under, the timestamps of each state, and the resolution of an `unconfirmed` row — a person's, with who and a required note, or the worker's own when the provider answers at last, with a note and no user (`ck_transmissions_resolution`). Every completion of a worker's claim names the status the claim saw, so a row the events worker moved meanwhile is left alone, never refused. Never deleted; only its state columns change, a failed or cancelled row not at all, and a delivered row only its lease, cadence and — once — its evidence. A trigger refuses one under a draft (`invoices: a transmission needs an issued document`) or for an anonymised customer (`invoices: the customer is anonymised`); `ux_transmissions_active` allows one queued, submitted, delivered or unconfirmed transmission per document. |
| `invoices.received_documents` | Events of the access point's queue not recognised as a submission's, kept because acknowledging one deletes it at the provider ([Workers](#workers)): the provider, the queue entry's id, `kind` (`received`, the notice of a received document, or `other`, an event the adapter does not recognise), `provider_ref` — the document the notice names, NULL when it names none — the legal entity the installation was set up with when it read the event, when, and `raw_notice`, the provider's answer byte for byte. Unique by provider and entry; several rows can name one document. Nothing reads the rows yet but the count on `GET /meta`. |
| `invoices.collection_rates` | The statutory rates as dated rows ([Collection rates](#collection-rates)): the kind (`late_interest_percent`, `b2b_compensation_nok`, `inkassosats`), `valid_from` (1 January or 1 July for the two half-yearly kinds), the value, the regulation `source_ref`, who added it (NULL for a release's seed) and when, and `release_value` with `release_source_ref` — what a later release seeded over a user's row, both or neither. One row per kind and day. Append-only: a trigger refuses every change but the release's value set once, and the deletion of a seeded row. |
| `invoices.reminder_settings` | One row (`id = 1`): [the reminder settings](#the-reminder-settings), the 2026 regime's day `inkassolov_2026_from`, the review `regime_reviewed_through` with who moved it and when, and the row's revision, who changed it and when. Never deleted. |
| `invoices.customer_reminder_policies` | One row per customer with [a reminder policy](#a-customers-reminder-policy) other than the default — keyed by the opaque `customer_id`, the mode (`normal`, `no_charges`, `none`), the note and who set it when. No row is `normal`. |
| `invoices.reminder_runs` | One reminder run ([Runs](#runs)): the day, who made it and when, the bank data's `last_booked_on` and `stale_import_acknowledged`, and `letters` and `skipped`, set together once at its end from NULL. Never deleted or changed but by that one write. |
| `invoices.reminders` | One letter of a run ([Letters](#letters)): the invoice, the run, its `sequence` on the invoice (unique per invoice), the level (`reminder` or `collection_notice`), `announces_collection`, the channel (`email` or `paper`), the recipient (`''` for paper and once the customer is anonymised), the language, who made it and when, the status (`queued`, `awaiting_print`, `printed`, `sent`, `withdrawn`, `failed`), and the facts written when it is sent or printed — `sent_on`, the deadline, the regime, the amounts, `credited` (what the invoice's issued credit notes had taken off it then, so the letter renders again as it went whatever is credited later), the interest segments, the charge notes and `pay_link_id`, the pay link it prints ([Pay links](#pay-links)) — with its PDF's key and hash; the worker's columns — `message_id` (set once, while queued), `attempts`, `next_attempt_at`, `first_attempt_at`, the lease (`lease_id`, `lease_until`), `last_error`, `held_reason` (`collection_rates_outdated` or `collection_regime_unreviewed`), `failed_at` — and the withdrawal's. Created without facts; never deleted; its facts change only while it is not sent or withdrawn. |
| `invoices.reminder_print_batches` | One print batch of paper letters ([Paper and posting](#paper-and-posting)): `post_on`, the day its letters' facts were judged for and the only day it may be confirmed posted, who made it and when, and either the posting — `posted_on`, `posted_by_user_id`, `posted_at`, set together once — or `reprinted_at`, set once; never both. Never deleted or changed but by those writes. |
| `invoices.invoice_holds` | An invoice marked disputed ([Holds and the hand-off to collection](#holds-and-the-hand-off-to-collection)): the invoice, `kind` (`disputed`), the note, who placed it and when, and — once lifted — when, by whom, the lift's note and `charges_allowed`, the answer to whether the objection was groundless; the lift's three facts together (`ck_invoice_holds_lift`). One live hold per invoice (`ux_invoice_holds_live`). Never deleted; an update is the lift, once, or the erase's blanking of the notes — and the lift of an anonymised customer's hold keeps no note. |
| `invoices.collection_handoffs` | An invoice's hand-off to a collection agency ([Holds and the hand-off to collection](#holds-and-the-hand-off-to-collection)): the invoice, `handed_on`, the agency, its reference, a note, who recorded it and when, and — once withdrawn — `withdrawn_on`, by whom and why, together (`ck_collection_handoffs_withdrawal`). One live hand-off per invoice (`ux_collection_handoffs_live`). Never deleted; an update is the withdrawal, once, or the erase's blanking of the note. |
| `invoices.payment_provider_credentials` | One row (`id = 1`): the payment provider (`vipps`), its settings that are not secret (`settings_json`, the sales unit's `msn`), the sales unit's three keys sealed together by the secrets box, a webhook registration's id and sealed secret (both or neither), `rejected_at` once Vipps refused the keys or they could not be opened, and `updated_at` ([Credentials and payment settings](#credentials-and-payment-settings)). Kept off every other row: an attempt's create shares it, a credentials change locks it. |
| `invoices.payment_settings` | One row (`id = 1`), inserted by the migration: the installation's `reference_prefix` (six base36 characters, never changed), `pay_links_enabled` with the seller's `terms_url` and `privacy_url` (both required while pay links are on), `on_site_payments_enabled` with the kontantsalg acknowledgement — who and when, both or neither, required while on-site payment is on — and the row's revision, who changed it and when. Never deleted ([Credentials and payment settings](#credentials-and-payment-settings)). |
| `invoices.pay_links` | An issued invoice's pay link ([Pay links](#pay-links)): the invoice, `token_sha256` (the token's SHA-256, unique — never the token), `url_ciphertext` (the whole URL sealed under `invoices/pay-link`), who made it (NULL when the issue did) and when, and — once revoked — when and by whom. One live link per invoice (`ux_pay_links_live`). A trigger refuses one under a draft, a credit note or an anonymised customer's invoice; another refuses a DELETE and every update but the revocation, once. |
| `invoices.payment_attempts` | One Vipps payment of an invoice ([Payment attempts](#payment-attempts)): the invoice, the provider (`vipps`), the sales unit (`msn`) it was made under, `flow` (`pay_link` with its pay link and `return_nonce_sha256`, the return address's nonce hashed; or `on_site`), `reference` (`<prefix>-<invoice number>-<id>`, set by a trigger from the row's own id), `amount` (the open amount when it was made), the idempotency keys (`create_key`, `capture_key`, `cancel_key`), `state`, `release_pending`, Vipps' references, `redirect_url` (the address the payer is sent to — never logged, never answered), the amounts Vipps reported and `reserved_amount` (live while `capturing` or `capture_unknown`), who made it (NULL for the pay page) and when, `expires_at`, the times it was authorized, captured and finished, the payments worker's columns — `registration_failed_at` among them, when it last failed to register money Vipps captured — and an abandonment's. Never deleted; what makes it the attempt it is never changes, and a finished one changes only the worker's bookkeeping, its release and its refund watch — with one exception: a `capture_failed` attempt becomes `captured` when a later read shows its capture landed after all, with what was captured and its payment registered first in the same transaction, its `captured_at` and `finished_at` then the registration's. |

A document's state is not a column: `invoices.document_state(...)` derives it, see
[Payments and the state of an invoice](#payments-and-the-state-of-an-invoice).

Phase 2's schema (`00036_invoices_ehf_kid.sql`, the
[design](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-10-03-invoices-ehf-peppol-kid-design.md))
adds the Peppol id, the KID agreement, the document's KID and the two tables in one
migration; [Sending as EHF](#sending-as-ehf) queues a transmission and its
[workers](#workers) carry it to an outcome.

Phase 3's schema (`00040_invoices_work.sql`, the
[design](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-10-05-invoices-work-to-invoices-design.md))
adds the line sources, the releases, the timesheet rows, the deduction line, the
document's project and timesheet flag and the work settings in one migration. The
wizard adds line sources and every save of a draft carries them and derives its
project from them, the issue invoices them ([Invoicing work](#invoicing-work)), the
work VAT codes and the timesheet's default and person label are on the settings, a
final settlement deducts its a-konto invoices with deduction lines
([A-konto and the final settlement](#a-konto-and-the-final-settlement)), and an invoice
whose flag is on carries its timesheet rows into its PDF
([The timesheet](#the-timesheet)).

The seeded codes, each from 2026-01-01: `3` 25 %, `31` 15 %, `32` 11.11 %, `33` 12 %
(all S), `5` Z, `51` AE, `52` G, `6` **E** (unntatt, mval. kap. 3) and `7` **O** (a seller
outside the VAT register) at 0 %.

**Money.** Amounts arrive as JSON numbers and are read as the decimal text they were
written as, never as a binary float. A line's gross is quantity × unit price rounded to
øre, its allowance the discount of that rounded gross, rounded, and its net the
difference — gross less allowance, as EHF expresses a discount
(PEPPOL-EN16931-R120). VAT is computed per (category, rate) on the sum of the lines'
nets, never per line, and rounded once per row. Every rounding is two decimals, the
half away from zero; there is no øre rounding of the total. A line is at most
999 999 999.99, a document 99 999 999 999.99 gross, and at most 500 lines.

The arithmetic is not Invoices' own code: it lives in the platform package
[`internal/docmath`](/en/contributing/platform-packages/#the-document-arithmetic) —
`docmath.Line` for a line's three amounts, `docmath.Summarize` for the VAT rows and the
four totals, `docmath.Round2` for the rounding — moved there verbatim so that Orders'
quotes and orders compute the same numbers as the invoice they become, by
construction. Invoices' drafts, its issue, its credit notes, its PDF and its EHF
document all call it.

## Tax categories and VAT codes

Products classifies each product by a tax category; Invoices decides the VAT a sale is
invoiced at. `invoices.tax_category_vat_codes` joins the two: each Products tax category
maps to **one** of this module's VAT codes, or to none. **There is no default** — a
category with no mapping has no VAT code, and whatever prices a line in it must say so
rather than guess. Orders, its delivery A, refuses an order line in an unmapped category
at confirm (`vat_code_unmapped`, naming the category) and warns of it on a draft. Today
no invoice line reads the mapping: work and energy lines take their codes from the
settings ([VAT codes for work](#vat-codes-for-work),
[VAT codes for energy](#vat-codes-for-energy)).

Invoices stores Products' category id and nothing else of it — the catalog contract
carries no category names — so it cannot tell whether the id still exists in Products.
The settings page reads the names from the products API and sends the ids.

- `GET /settings/tax-category-vat-codes` (`invoices:access`) answers every mapping as
  `{taxCategoryId, vatCodeId}`; an unmapped category is absent.
- `PUT /settings/tax-category-vat-codes/{taxCategoryId}` (`invoices:manage`) with
  `{vatCodeId}` maps the category, replacing any code it had, and answers the mapping.
  A `taxCategoryId` that is not positive is a 400 on `taxCategoryId`; a code that does
  not exist or is inactive a 400 on `vatCodeId`. The code is held `FOR SHARE` until the
  mapping commits, so a deactivation cannot slip in between. The category's id is not
  checked against Products.
- `DELETE /settings/tax-category-vat-codes/{taxCategoryId}` (`invoices:manage`) removes
  the mapping, 204 — and 204 too when there was none.

Deactivating a code a category maps to is not refused: the mapping stays, but
`contracts.SalesTax.ForTaxCategories` stops answering it, so the category reads as
unmapped until a manager chooses another code. A code with no rate period on the day
asked about is not answered either. A mapped code cannot be deleted while the mapping
holds it (`ON DELETE RESTRICT`); codes are never deleted through the API anyway.

The app's card "Products' tax categories" on the settings page, under the VAT codes,
lists Products' categories with a code each, offers the active codes and a category's own
code marked "(no longer offered)" when it has since been deactivated, saves a choice at
once and removes the mapping when the choice is cleared. Naming the categories needs the
products module on and `products:tax-categories-view`; without them the card says so
and lists the mapped categories by id, and a mapped category Products no longer
answers stays listed, "(no longer in Products)", so its mapping can be removed.

## The logo and the phone

Phase 6 delivery A ([design](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-11-17-invoices-phase6-design.md),
§2, I1–I7) gives the seller record a logo and a phone, printed on every document and
letter issued after them.

**The phone** is `phone` on `PUT /settings`, optional: absent keeps the stored phone,
empty clears it. It is trimmed and held to Customers' rule, copied rather than imported
(rule 1): at most 30 UTF-16 code units, only digits, spaces and `+ - ( ) .`, at least one
digit — else a 400 on `phone` — and stored as typed. The issue snapshots it as
`seller_phone`, NULL for none.

**The logo** is not part of `PUT /settings`'s body; three operations of its own hold it:

- `PUT /settings/logo` (`invoices:manage`) takes one multipart part named `file`: a PNG
  or a JPEG by its own bytes — the name and the type it was sent under are no evidence —
  that `image.DecodeConfig` reads as that same format (the header alone, so a
  decompression bomb costs nothing), of at most **512 KiB**, at most **2,000 pixels** on
  its longer side and at least **16** on its shorter. It is then **normalised**: decoded
  whole and encoded again — a PNG from an 8-bit NRGBA picture, never interlaced and never
  16-bit, a JPEG as baseline at quality 90 — which drops every piece of metadata; and the
  result must load in gofpdf, the renderer under maroto, which refuses some files (an
  interlaced PNG) only at render time and would otherwise print its error into every
  document issued with the logo. The normalised bytes are put **outside any
  transaction** under `branding/logo-<sha256>.<png|jpg>` in the `invoices` scope — the
  key named by the stored content, so the same file twice is one object — and only then
  named on the settings, under the settings lock (`LockSettings`). **The settings'
  revision does not move**: the logo is not a field of the seller form, so an edit in
  progress there is not made stale. It answers 200 with the settings. A refusal is a 400 in `InvoicesConflictProblem`'s shape
  with its code: `logo_unsupported_type` (not a PNG or JPEG, or one that cannot be read
  or encoded again), `logo_too_large`, `logo_too_wide`, `logo_too_small` or `logo_invalid`
  (no part named `file`, two, an empty one, a body that is not a readable multipart form,
  or a normalised file gofpdf will not load);
  nothing is stored. A store that cannot write is 503 `storage_unavailable` with nothing
  recorded. The request stays under the router's default 1 MiB body cap, so the
  operation has no `BodyLimits` entry.
- `DELETE /settings/logo` (`invoices:manage`) clears the three columns under the lock,
  the revision unmoved, and answers 204 — or 404 when no logo is set. **The object is
  never deleted**: an issued document's snapshot may name it, and in this phase no
  object of the module is ever deleted (I1).
- `GET /settings/logo` (`invoices:access`) streams the logo the settings name with its
  type, `ETag` its SHA-256, `Cache-Control: private, max-age=0, must-revalidate` and
  `X-Content-Type-Options: nosniff`; an `If-None-Match` naming the current hash is a bare
  304. No logo, or an object the store does not hold, is a bare 404; a store that cannot
  be read, 503. The settings answer `logo` (`{contentType, sha256, missing?}`, absent
  without one), whose hash the app uses as the image's cache key; `missing` is true when
  the store no longer holds the object, and the settings page then asks for the logo
  again.

**A logo gone from the store.** Before an issue's transaction — the issue's, the quick
invoice's and a billing run's alike — the settings' logo object is asked for
(`ObjectStore.Exists`). One the store does not hold, or a store that cannot say, is not
snapshotted: the document is issued without a logo, never refused for it, and the issue
logs an error naming the key. A document that was snapshotted with a logo whose object
has since gone answers its first render — the download or send that stores its PDF, a
reminder letter, a preview — as the store's failure, a **503 `storage_unavailable` to
retry**, never a 500. Uploading the identical file again restores the object under the
same key, and those documents render as issued.

**The snapshot** (I2). The issue copies `logo_object_key` and `logo_sha256` to
`seller_logo_object_key` and `seller_logo_sha256` with the rest of the seller, under the
same `FOR SHARE` on the settings row, and `refuse_issued_document_change` freezes them
with the row — it compares the whole row, so no trigger changed. A credit note takes them
the same way. Every later render of the document — its PDF's first store, its reminder
letters, the HTML of its mails — reads the object the snapshot names and **checks it
against the snapshot's hash**; bytes that do not match fail the render rather than print
another logo. A document issued before phase 6, or without a logo, has neither and
renders as before. A draft's preview uses the settings' current logo.

The settings change emits no event: the module has no settings event.


Both live on `PUT /settings` (`invoices:manage`), beside the seller record, and are
**required and nullable** on it: a body without `peppolId`, `kidLength` or
`kidAlgorithm` is a 400 on that field, so a client that predates them cannot clear them
by leaving them out; null is a value. The same body carries `workVatCodes`, required
too: the VAT code each kind of work is invoiced at ([VAT codes for
work](#vat-codes-for-work)); and `timesheetDefault` and `timesheetPersonLabel`, required
and never null: whether a new invoice draft carries a timesheet, and how it names each
person ([The timesheet](#the-timesheet)). The app's settings page edits all three on its
card "Work to invoice".

**The seller's Peppol id** is the sender's address on the Peppol network, read when a
document is sent and never part of the seller snapshot. It is a four-digit scheme, a
colon and 1-50 letters, digits or hyphens (`0192:974760673`), as the customers module
validates a buyer's; a `0192` id must be the seller's own organisation number. Null or
empty defaults it to `0192:` and the organisation number when that is set, and to null
without one. The migration backfilled it the same way from a valid organisation number,
so an existing installation is ready without re-saving.

**The KID agreement** is the pair the bank agreed: `kidLength`, 4-25 digits including
the check digit (the OCR giro's rule), and `kidAlgorithm`, `mod10` or `mod11`; both or
neither (400 on the missing one). Saving is refused with a 400 on `kidLength` when the
next number to be issued does not fit in `kidLength − 1` digits — the counter's next
value, or the request's own `seriesStart` before the first issue — judged under the
settings row's lock. The response warns `kid_headroom_low` (on `GET /settings` too) when
fewer than two digits remain to spare, a hundredfold growth. Clearing or changing the
pair is allowed: every issued invoice keeps the KID and the algorithm it was issued
with. The same figure is on every settings answer, `GET` and `PUT` alike, as
`nextNumber`: the number the next issue takes — the counter's next value once anything
is issued, else `seriesStart`.

**The KID** of an invoice issued under the agreement is its number zero-padded to
`kidLength − 1` digits, then the check digit: MOD10 is Luhn (weights 2 and 1 from the
right, each product's digits summed, `(10 − sum mod 10) mod 10`), MOD11 weights 2-7
repeating from the right, `11 − (sum mod 11)`, 0 for a remainder of 0 and **`-` for a
remainder of 1**, as the specification prescribes (`12345678` is `123456782` under MOD10
and `123456785` under MOD11). It is computed after the number is allocated and stored
with its algorithm in the draft→issued update, frozen with the rest of the document. A
credit note never gets one, nor an invoice issued before the agreement. Every render
re-verifies the stored KID against the **stored** algorithm and the number, never the
agreement in force; one that does not verify is a 500 logged at error.

## The access point's credentials

A document travels onto the Peppol network through an access point, a provider Vantigo
hands it to; Storecove is the one provider so far. Its credentials are one row of their
own, `invoices.access_point_credentials`, off the settings row every issue reads `FOR
SHARE`: the provider, its settings that are not secret (`settings_json`, Storecove's
`legalEntityId` — the legal entity documents are sent as) and the API key, sealed by the
secrets box under the purpose `invoices/access-point-credential`. The key is never
answered, logged or sent anywhere but to the provider, as `Authorization: Bearer`.

`PUT /settings/access-point` (`invoices:manage`) takes `{provider, legalEntityId,
apiKey?}`: `provider` is `storecove`, `legalEntityId` a positive integer, and `apiKey`
the key, trimmed — an omitted or null key keeps the stored one, which the PUT opens and
seals again from the row it read `FOR UPDATE` in its own transaction, so a concurrent
PUT's new key is never written back to the old one. The first PUT must carry a key, and
a blank one is a 400. The answer is `{provider, legalEntityId, hasCredentials,
rejectedAt?}`, never the key. A PUT clears `rejectedAt`. `DELETE` removes the row (204,
also when there is none), and a switch to another provider would replace it: both are
refused with 409 `transmissions_active` while any transmission is `queued`, `submitted`
or `unconfirmed`, because the provider still holds what those need. A new key or legal
entity for the same provider is not refused — a refused key must be replaceable while
documents wait for it. `GET /settings/access-point` (`invoices:manage`) answers the same shape, never the key;
with nothing stored it is a 200 with `hasCredentials: false` and neither `provider`
nor `legalEntityId` — an empty setting, not a missing resource, so the settings page
opens an empty card. `POST /settings/access-point/verify` makes the provider's
cheapest authenticated read with the stored key (Storecove: `GET legal_entities/{id}`)
and answers `{result}`: `ok`, which clears `rejectedAt`; `unauthorized`, a 401 or 403,
which sets it; or `unreachable` for anything else — the network, a timeout, a 5xx, a
legal entity the key does not reach. Without credentials it is a 409 `ehf_unavailable`.

`rejected_at`, which meta reports as `accessPointCredentialsRejected`, is set the first
time the provider refuses the key and when the stored key cannot be opened — `APP_SECRET`
changed, or the row was altered — which is also logged at error and answered 503
`ehf_unavailable` wherever the key must be opened (the verify, a PUT that keeps the
key). It is cleared by a successful verify, by a new PUT, and by any call of the
[workers](#workers) the provider accepts — a submission, a 422, an evidence probe, a read
of the event queue. Neither a PUT nor a verify moves a transmission: a row the refused
key held back waits out its hour.

**The Storecove adapter** (`accesspoint/storecove.go`) speaks Storecove's API v2 at
`INVOICES_STORECOVE_BASE_URL`, the operator's setting — so it dials unguarded, as the
Brreg lookup does — never follows a redirect, never retries (the worker retries under
the idempotency key, one call per claim), and bounds each call, every request in it,
by 30 seconds. A submission is `POST document_submissions` with the legal entity, the
transmission's idempotency key as `idempotencyGuid`, the receiver under Storecove's own
scheme (`0192` is `NO:ORG`; any other scheme is refused before any call) and the UBL
base64-encoded for Storecove to parse; Storecove regenerates the UBL it transmits.
Status is Storecove's pull queue (`GET webhook_instances/`, one event or 204; `DELETE
webhook_instances/{guid}` acknowledges): `succeeded` is delivered — the receiving access
point's AS4 receipt, nothing stronger — `failed` and `no_action_taken` are failed, and
every other state is still submitted. The evidence (`GET
document_submissions/{guid}/evidence/sending`, 404 until it succeeded) lists the
delivered documents at expiring URLs, which are fetched at once, over https only, without
the key, at most 20 MiB each; a failed download's error never names its URL, whose query
is the signature that grants it. A 422 is Storecove's refusal of the document **or** of a
key it has already seen — the same answer — 401 and 403 are the key, a 429 carries its
`Retry-After` (seconds, or a date judged by the module's clock), and a transport failure or a 5xx leaves the outcome unknown.

## The brand of a document

Brands on invoices (brands design [B27–B29a](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-11-19-brands-design.md),
delivery E2; migration `00214_invoices_brand.sql`). A document carries `brand_id` (no foreign
key: the brand is Identity's row, read through `contracts.Brands`, which this module never
bypasses), `brand_source` (`chosen`, `customer`, `group`, `default` or `order`, the last added by `00215_invoices_brand_source_order.sql`), `brand_skipped` and,
once issued, the snapshot `brand_name`, `brand_logo_object_key` and `brand_logo_sha256`
(the pair is both or neither, `ck_invoices_brand_logo`). Nothing is read from `contracts.Brands`
under a lock. `contracts.Brands` answers a brand's **published version** only: no draft and no
campaign overlay (B24), so no document ever prints a campaign.

**The draft's brand (B28).** At creation the order is the request's `brandId` (`chosen`), else
`CustomerEntry.BrandID` (`customer`), else `CustomerEntry.GroupBrandID` (`group`), else the
default brand of `Brands.List` (`default`). A candidate that is not among the published,
non-archived brands is skipped and `brand_skipped` is set; no default published is no brand
(NULL). The same order serves every path that makes an invoice without a person choosing: the
quick invoice, invoices from work, consumption and orders, and the billing worker's drafts
(an order's own brand is handled below). A `brandId` that is not published is a
400 on `brandId`, except the one the draft already carries. `PUT /invoices/{id}` with `brandId`
sets it (`chosen`); without it the draft keeps its brand, unless `customerId` changed and the
brand was not `chosen`, when it is picked again from the new customer. A credit-note draft refuses
a `brandId` other than its invoice's (400 on `brandId`). `GET /invoices/brands`
(`invoices:access` + `invoices:create`) lists the published brands for the editor's select.

**A draft made from orders (delivery E3).** `contracts.DueOrder.BrandID` is the brand the order
was confirmed in (a draft order's, its current choice; a subscription made from a quote keeps the
quote's). When every order on a draft carries the same non-nil `BrandID` and it is among the
published brands, the draft starts in it with `brand_source` `order`. Orders that disagree or carry
none hand on none, and the customer's order of choice above applies; an order brand that is not
published is skipped, `brand_skipped` is set and the same order applies. Orders are not grouped by
brand. The issue snapshots whatever brand the draft carries, as for any other invoice.

**The response's `brand {id, name, source, unavailable}`.** A draft's is read now: `name` is the
published name, and `unavailable` is true when the brand is archived or unknown now or when
`brand_skipped` is set. An issued document's, and a credit note's, is the snapshot, and
`unavailable` is false. Documents issued before the migration have no `brand`.

**The snapshot at issue (B27).** Before the lock, an invoice reads its brand with
`Brands.Get`; one that is not published any more is replaced by a fresh pick from the
customer's defaults. The brand's document logo is the `wordmark` slot when it has one, else
`mark_light`; its bytes come from `Brands.LogoBytes`, are judged and normalised as an upload is
([the logo](#the-logo-and-the-phone)), hashed and put under `branding/logo-<sha256>.<png|jpg>` in
the `invoices` scope, never deleted. A brand with no such slot, no object store, a logo that cannot
be read or one that is refused leaves the logo columns NULL, logged: an issue never fails for a
logo, and the document prints the seller's logo (`seller_logo_*`) instead. Under the lock the
columns are written by `IssueDocument`; `invoices.refuse_issued_document_change` compares the whole
row, so they are immutable from then on (a test updates each and sees the refusal). A credit note
copies its invoice's four columns at creation and keeps them at issue, whatever the customer's
default became.

**What prints it.** `documentLogo` returns the brand snapshot's logo when the row has one, else the
seller's, for the PDF, the reminder letters and print batches, and the inline `cid:logo` of the
e-mails; a draft's preview takes the brand's logo as `Brands.LogoBytes` has it now. The EHF
e-invoice carries no logo, and the pay page shows none.

**The seller stays one (B29a).** The legal name, organisation number, VAT registration, address,
bank account, IBAN and footer are the settings row's, in every brand. The brand name is kept in the
snapshot and is not printed in place of the seller's.

## Drafts

A draft is created for a customer id; its buyer is read through
`contracts.CustomerDirectory.BillingProfile` before anything is written. An omitted
`yourReference` is the profile's buyer reference and omitted terms are the profile's,
else the settings' default. The customer gates, in order: merged away (409
`customer_merged` with `mergedInto`), archived — which includes an anonymised person —
(`customer_archived`), disabled — "blocked for invoicing" — (`customer_blocked`), and no
customer at all (`customer_missing`). They run on create, on every save and again at
issue; never on a credit note, and never on a read. An invoice draft's totals are
computed with the rates in force today — a line whose code has no rate period covering
today counts at 0 % and the draft warns `vat_code_not_valid`, which the issue would
refuse — and the issue computes them again for the issue date. A credit-note draft is
totalled at its original lines' rates, in its response and its preview alike. Warnings
never refuse: `customer_currency_differs`, `issued_late` (never on a credit note, which
keeps its original's delivery and is late by nature), `vat_code_not_valid`,
`credit_exceeds_invoice`, `credit_exceeds_line` — a credit draft over both caps carries
both — and `ehf_buyer_reference_missing`: a draft headed for EHF — its customer's
billing profile prefers `ehf` or carries a Peppol id, or, on a credit-note draft, the
buyer snapshot it copied has one — with neither `yourReference` nor `orderReference`.
Peppol needs one of the two (`PEPPOL-EN16931-R003`), and neither changes after the
issue, so the send as EHF would refuse the document with `buyer_reference_missing` and
only a credit note would mend it ([Sending as EHF](#sending-as-ehf)).

A draft that bills work carries its sources on its lines, and every save carries them
by rule; its warnings `line_differs_from_sources`, `sources_released`, `source_changed`
and `source_not_invoiceable` are under [Invoicing work](#invoicing-work). A final
settlement's draft warns `deduction_exceeds_invoice` and `invoice_total_not_positive`
([A-konto and the final settlement](#a-konto-and-the-final-settlement)).

In the app's editor, the totals shown while a draft is being worked on are computed in
the browser by this same rule and are an estimate; the figures the server actually
saves — and, for the last credit note against an invoice, the exact reconciliation
under [Credit notes](#credit-notes) — are always the server's own computation, run
again server-side on save.

## Invoicing work

Phase 3 ([design](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-10-05-invoices-work-to-invoices-design.md))
invoices the work other modules record: Time's hour entries (`time.entry`), Expenses'
lines (`expenses.entry`) and Projects' billing milestones (`projects.milestone`). The
source rows stay the other modules'; this module keeps, per line, which of them the
line bills, and reads them only through the three billable read contracts
(`contracts.BillableHours`, `BillableExpenses`, `BillableMilestones`), each optional — a
module switched off has none.

In the app the view is the card "Uninvoiced work" above a customer's documents on the
customer page's Invoices tab, and the project page's Invoicing tab for one project; the
wizard opens from either, and a draft's editor carries its work, its timesheet and the
"Deduct earlier invoices" step ([the user guide](/en/user/invoices/#invoicing-work)).
All of it asks for `invoices:access` and `invoices:create` and nothing more
([Permissions](#permissions)).

### The uninvoiced view

`GET /work?customerId=` or `GET /work?projectId=` (`invoices:create`), exactly one of the
two (else a 400 on `customerId`), with an optional `until` date: the work not yet
invoiced, per project and per kind, as the billable reads answer it.

- **Before anything is read**, 409 `work_unavailable` when none of the three billable
  reads is composed (time, expenses and projects all switched off), and 409
  `projects_unavailable` with the projects module off — work is invoiced per project.
- **The projects**: for a customer, every project it is billed for
  (`ProjectDirectory.ProjectsForCustomer`, at most 2 000, in any status — exactly
  2 000 warns `work_truncated`, since there may be more); for a project, that one (404
  for an unknown id) and its customer. Ordered by code.
- **The work**: each composed billable read over those projects, dated on or before
  `until` when given, on the pool and never under a lock, one after the other. Time's
  hours are approved, billable and priced; Expenses' lines are ready to invoice
  (`expenses.ready_to_invoice`); Projects' milestones are ready. None is already
  invoiced. A read with more than 5 000 rows answers the first 5 000 and the view
  warns `work_truncated`.
- **What live documents hold**, from this module's own rows: work a draft holds or an
  issued invoice has invoiced (`line_sources` `held` or `invoiced`) is **listed, not
  selectable**, with `heldBy: {invoiceId, number?, status}`, and each project answers
  `heldOnDrafts: [{invoiceId, kind, count}]`.
- **The people** the hours name, through `UserDirectory.Users`, as `users: [{id,
  displayName}]`.

Each row carries `selectable` and, when it is not, `reason`:

| Reason | When |
| --- | --- |
| `held` | A live document holds it (`heldBy` names it). |
| `no_customer` | Its project bills no customer (a project's view only). |
| `non_billable` | Its project is `non-billable` — possible when a project changed model after the work was approved. Any kind. |
| `fixed_price` | An hour of a `fixed-price` project: shown as information, the hours against the plan; the project's ready milestones are what it invoices (design D14). |
| `currency` | Not in NOK, the one currency this module invoices in (D11). |

A row that is not selectable counts in no total; `totals` is the selectable work's
amount per currency. An hour answers its hours, its bill rate, its multiplier and its
effective `rate` — the bill rate times the multiplier, rounded half away from zero to
four decimals, the unit price a line bills it at — and Time's exact `amount`; an
expense its kind, description, supplier and supplier invoice number, net amount,
markup, distance and rate per km, and `billAmount`; a milestone its name, planned date,
`readyAt` and `date` (that instant's [business day](#the-business-day), the work's date) and its
effective `amount`.

| Warning | Where | When |
| --- | --- | --- |
| `work_overdue_to_invoice` | the project | Its oldest selectable work is dated before the same day a calendar month back from today's business day — the month's last day when it is shorter, so 31 March looks back to 28 February — an hour's or an expense's date, a milestone's `readyAt` day: merverdiavgiftsforskriften § 5-2-2's "senest en måned etter levering", the discrete rule. The continuous-service rule (§ 5-2-4) is not applied: nothing tells Vantigo which projects are continuous. |
| `currency_not_nok` | the row | It is in another currency than NOK. |
| `supplier_invoice_rebilled` | the row | A supplier invoice whose supplier (trimmed, case-folded) and number Expenses says another entry has already invoiced, or that another row of this answer repeats — both rows of the pair. Expenses allows the number twice. |
| `work_truncated` | the answer | A billable read had more than 5 000 rows, or the customer has 2 000 projects, as many as the directory answers. |

None refuses anything. The view needs `invoices:create`: whoever builds the invoice sees
the hours, the people and the rates it will state, as any issued PDF shows them to
`invoices:access` (D10). `GET /meta` answers `workAvailable` — any billable read
composed — and `work: {hours, expenses, milestones}`, which kinds.

### From work to a draft

`POST /from-work` (`invoices:create`) makes an invoice draft of the chosen work — 201 —
or, with `invoiceId` and the `revision` it was read at, adds it to an existing invoice
draft of the same customer — 200. The body: `customerId`, `sources: [{kind, id,
revision}]`, `grouping` (default `project`), `vatCodes: {hours?, expenses?,
milestones?}`, an optional `deliveryFrom`/`deliveryTo`, an optional `note` and an
optional `timesheet` — absent, the settings' `timesheetDefault` for a new draft and the
target's own flag for an append ([The timesheet](#the-timesheet)). **In order**, each before
any transaction:

1. **The body**: a customer, at least one source, each of a known kind and named once
   (400 on `sources[i]`), a known grouping, `invoiceId` and `revision` together, a
   delivery period of both days in order. An append's target: 404 unknown, 409
   `invoice_issued` once issued, 400 on `invoiceId` for a credit note ("a credit note
   adds no work") or another customer's draft. Then 409 `too_many_sources` past 5 000
   sources — the target's held work counted with the new — before anything another
   module answers is read.
2. **The settings, the billing profile and the customer gates**
   ([Drafts](#drafts)).
3. **The sources by id**, through each composed billable read, on the pool.
4. **Their projects** (`ProjectDirectory.Projects`; 409 `projects_unavailable` with the
   module off).
5. **The judgments**, each over every source before the next, the first source refused
   named in `sourceKind` and `sourceId`: a project billing another customer, or gone —
   409 `source_not_for_customer`; an hour of a `fixed-price` or `non-billable` project,
   or any work of a `non-billable` one — `source_not_selectable`; a source no longer
   answered (unapproved, not ready, invoiced, deleted) or of a kind whose module is off
   — `source_not_invoiceable`; another revision than the body's, for an hour or a
   milestone — `source_changed` (an expense's revision is display-only: a reimbursement
   moves it without changing what is billed, and its billing facts are taken as read
   now); then the currencies: more than one — `mixed_currency`, judged first — and one
   that is not NOK — `currency_not_nok`.
6. **The lines**: each kind's VAT code ([VAT codes for work](#vat-codes-for-work)), the
   people the lines name (`UserDirectory.Users`, for the `person` and `itemised`
   groupings), the grouping below. With the timesheet on, the hours an append's target
   already holds are read again by id (`BillableHours`) and every hour's person is named
   through the same one `UserDirectory.Users` read. More than 500 lines with the target's
   own — every one, a settlement's deduction lines included — is 409
   `too_many_lines` with `suggestedGrouping`, the next coarser grouping whose lines fit
   (absent when none does); a line too large for its columns is a 400 on `sources`.

Then **one transaction**: the new draft is inserted — or the target is locked `FOR
UPDATE`, still a draft and at the body's revision (else 409 `invoice_issued` or the
revision 409) — and its lines written: an append keeps the target's own lines first,
their work carried — a settlement's deduction lines with the invoice they deduct, their
-1 and their a-kontos' snapshots ([A-konto and the final
settlement](#a-konto-and-the-final-settlement)) — and adds the new ones after, the totals
computed again. Under that
lock the wizard reads whether another live document holds or has invoiced any of the
new work and refuses with 409 `source_held_elsewhere` — `heldBy` and the source name the
first such document — and only then holds the work, in **one statement ordered by kind
and id**. Two wizards racing for the same work end in one hold: the second either finds
the first's hold under its lock, or fails on `ux_line_sources_live`, answered with the
same 409 — never a 500, never a deadlock — and its draft is rolled back with it. With the
timesheet on, its rows are then written for every hour the draft holds, the target's and
the new alike; an append turning a target's timesheet off deletes them.

**Prefills.** A new draft's delivery period is the request's, else the work's first
and last day (an hour's or an expense's date, a milestone's ready day), so every line's
period sits inside the header's; its `yourReference` and terms are the billing
profile's, as `POST /` takes them. An append keeps the rest of the target's header, and
an append widens the target's delivery period to cover the added work, unless the
request gives one: the target's period — or its delivery day as both ends — stretched
to the added work's first and last day, written as a period; a target delivered on one
day that the added work does not leave keeps that delivery date, the period unset; a
target without a delivery takes the first and last day of all the work it then holds,
its own and the added.

**The note.** The request may give the draft's `note` (at most 1 000 characters). Without
one, when any of the chosen work was released by a credit note before, the wizard
suggests the note naming the invoice it replaces ([Release on
credit](#release-on-credit)), in the buyer's language, read on the pool before the
transaction, and cut to fit the note's 1 000 characters: whole sentences only, ending in
"…" when any was left out. An append writes a note only on a target whose note is empty;
on a target that has one, a note in the request is dropped and the target's kept.

**The project.** The draft's project is derived like any other draft's
([The project](#the-project)): after the work is held, from every line source the draft
then holds — on an append the target's own and the added — set when they share one
project and unset when they span two or more or there are none; the code comes from the
project directory read at step 4, which on an append also covers the projects of the
target's held work.

**What each held row takes** (`line_sources`): an hour its hours and Time's exact amount
(up to eight decimals); a mileage line its kilometres and bill amount; an outlay, a
supplier invoice and a milestone 1 and their amount; an expense its kind; every row the
revision, the project, the currency and the date.

**Grouping and the line text** (D4). The key is always the project and the kind of work,
then the grouping's term:

| `grouping` | Hours | Expenses | Milestones |
| --- | --- | --- | --- |
| `project` (default) | one line per project | one line per expense kind | one line each |
| `work_type` | per work type | per expense kind | one line each |
| `person` | per person | per expense kind | one line each |
| `date` | per day | per expense kind | one line each |
| `itemised` | one line per entry | one line per expense | one line each |

**A line has one unit price**, so within a key hours split further by their effective
rate: two people at two rates on one project are two lines under `project`, and an hour
of a work type with a multiplier is billed at its own price. The rate is rounded to
four decimals, the most a line of work takes; where that reaches the øre, the line's net differs from
Time's exact amount and the draft warns `line_differs_from_sources`
([The link and its states](#the-link-and-its-states)). Lines are ordered by the
project's code, then hours, expenses and milestones, then the key.

The text is in the buyer's language — English for a billing profile in English,
Norwegian otherwise, as the buyer snapshot decides:

| Kind | Norwegian | English | Quantity, unit, price |
| --- | --- | --- | --- |
| hours | "Konsulenttimer, <project>, <period>", and " – <work type>" or " – <person>" by grouping | "Consulting hours, <project>, <period>" | the hours, `timer` / `hours` (both `HUR`), the effective rate |
| hours, itemised | "Konsulenttimer, <project>, <day> – <person>[ – <work type>]" | "Consulting hours, <project>, <day> – <person>[ – <work type>]" | as above |
| outlay | "Viderefakturerte kostnader, <project>, <period>" (itemised: the expense's description) | "Re-billed costs, <project>, <period>" | 1, no unit, the bill amounts summed |
| mileage | "Kjøregodtgjørelse, <project>, <period>" (itemised: and " – <description>") | "Mileage, <project>, <period>" | grouped: 1, no unit, the sum; itemised: the kilometres, `km` (`KMT`), the rate per km |
| supplier invoice | "Viderefakturert leverandørfaktura <supplier> <number>"; two or more on one line "Viderefakturerte leverandørfakturaer, <project>, <period>" | "Re-billed supplier invoice <supplier> <number>"; "Re-billed supplier invoices, <project>, <period>" | 1, no unit, the bill amount |
| milestone | its name | its name | 1, no unit, its effective amount |

`<project>` is the project's name. `<period>` runs from the line's first to its last
work date: a whole calendar month by name ("september 2026", "September 2026"),
otherwise its days — "3. sep. 2026" / "3 Sep 2026", "1.–15. sep. 2026" / "1–15 Sep 2026",
"28. aug.–3. sep. 2026" / "28 Aug – 3 Sep 2026". The markup is Expenses' own, already
in the bill amount; Invoices adds none. No line says "utlegg"
([VAT codes for work](#vat-codes-for-work)).

### VAT codes for work

`PUT /settings` (`invoices:manage`, with its revision) carries `workVatCodes: {hours,
expenses, milestones}`, **required** — a body without it is a 400 on `workVatCodes`, so a
client that predates it cannot reset the codes by leaving it out: the code each kind of
work's lines take, each a code that exists (else a 400 on `workVatCodes.hours`,
`workVatCodes.expenses` or `workVatCodes.milestones`) and, when it differs from the
stored one, is active — a code kept as stored passes though it has since been
deactivated, so the seller record can still be saved, and the wizard refuses that
default when it would use it. All three are 1 — `3`, 25 % — until changed; `GET
/settings` answers them.

The wizard takes, per kind of work in the selection, the request's `vatCodes.<kind>`,
else the settings' — or, while the seller is not VAT-registered, id 9 (`7`, category O)
for every kind, since the issue refuses any other category then. A code given must
exist and be active (400 on `vatCodes.<kind>`); a default that has since become
inactive, with no code given, is a 400 on `vatCodes.<kind>` naming it — choose another,
or change the default in the settings. A kind the selection does not have is not
judged. A line's code is then editable like any.

The app's card "Work to invoice" on the settings page offers the active codes and the
one stored, marked "(no longer offered)" when it has since been deactivated. The
wizard shows, for each kind it is given, the code the server would take — the
settings', or id 9 (code `7`) while the seller is not VAT-registered — and always
sends the code shown for every kind chosen, so a deactivated default is the 400 above,
said under the field.

**Every re-billed expense takes the chosen code** — the main supply's rate, never the
receipt's (merverdiavgiftsloven § 4-2 (1)); the VAT Expenses records on a receipt never
reaches the line. **Utlegg** — a cost paid on the customer's behalf and passed on
outside the VAT base (§ 4-1 (2) a) — is **not supported**: no line text says "utlegg",
and a re-billed cost is a sale like any other.

### The link and its states

A line's work is its rows in `invoices.line_sources`, one per source: the kind and id,
and the snapshot the draft took of it — its revision, its project, the quantity (hours,
kilometres or 1), its exact amount, its currency, its date and, for an expense, its kind.

| State | Meaning |
| --- | --- |
| `held` | On a draft. The work is reserved for this draft: no other document can take it. |
| `invoiced` | On an issued invoice. |
| `released` | The credit note that returned its line in full gave the work back; it is uninvoiced again. |

**The floor.** A source is `held` or `invoiced` on one row at most, whatever the
interleaving (`ux_line_sources_live`); a hold an insert would duplicate is 409
`source_held_elsewhere`, naming the document that has it.

**What a save carries.** A save replaces a draft's lines, so the rows go with the old
lines; the save reads them under the document's lock first and inserts again, under
the new lines, each one a line still names — with the snapshot it had, never a figure
from the request — in **one statement ordered by kind and id**, so two transactions
holding overlapping work wait on the index in one order and one fails rather than both
deadlocking. The request names a line's work by identity only, in `lines[i].sources`
(`[{kind, id}]`):

- On a draft that holds work, **every line names its sources** — `[]` for none. A line
  that leaves the field out is a 400 on `lines[i].sources`: a client that does not know
  the field cannot drop work by omission.
- A save **never adds work**: a source the draft does not hold is a 400 on
  `lines[i].sources` ("work is added through the uninvoiced view"), and so is one named
  twice, or a kind this module does not know. A draft that holds no work takes no field
  at all.
- At most 5 000 sources on one document — one billable read's page; past it, a 400 on
  `lines` before any read.
- `POST /invoices` holds no work: a line naming sources is a 400, and so is
  `refreshSources`. A credit-note draft adds none either: sources or `refreshSources` on
  one is a 400.

**What a save drops.** Work no line names any more — left out, or on a line removed —
and, when the save changes the draft's customer, every hold the draft had (the lines'
sources are then not held: a client changing the customer sends `[]`). Deleting the draft
drops its holds with its lines. A save that drops work names it in `releasedSources`
(`[{kind, id}]`) with the warning `sources_released`; the work is uninvoiced again. A
merge that re-points the draft to the surviving customer drops nothing.

**The sources on a document.** Every document that bills work answers, from its own
rows and never a live read, `sources: {count, held, invoiced, released}` and on each line
`sources[]` — `{kind, id, projectId, date, quantity, amount, state}` — and `warnings`, the
line's own codes; a document that bills no work carries neither. A credit-note draft of an
invoice that bills invoiced work answers the block too, its counts zero, with
`wouldRelease` ([Release on credit](#release-on-credit)).

**The warnings.** None refuses a save.

| Warning | When |
| --- | --- |
| `line_differs_from_sources` | On a draft, a line's net is not its sources' amounts summed and rounded to øre — a write-down, a rounding. On the line and once on the document. |
| `sources_released` | On a save's answer, the save dropped work; `releasedSources` names it. |
| `source_changed` | On `GET` of an invoice draft, a source's billing facts changed since the draft took them: for an hour entry or a milestone its revision, project, currency or amount; for an expense its bill amount, project, currency or kind — never its revision, which a reimbursement moves without changing what is billed. On the line and once on the document. |
| `source_not_invoiceable` | On `GET` of an invoice draft, a source its module no longer answers as billable — unapproved, invoiced elsewhere, deleted. On the line and once on the document. |

**Freshness.** `GET /{id}` of an invoice draft that holds work, for a caller holding
`invoices:create`, reads its sources by id through the billable reads, on the pool and
never under a lock, and judges each one by the facts above, amounts by value. A kind
whose module is switched off is not judged; a read that fails is logged and the
warnings are left out. A reader without `invoices:create`, the list, an issued document
and a credit-note draft read nothing.

**Refresh.** `PUT /{id}` with `refreshSources: true` reads the draft's held work and the
billable reads' answer for it before the save's transaction, and the save takes, for
each source its module still answers, its current revision, project, quantity, amount,
date and kind; a source no longer answered is dropped and named in `releasedSources`,
and so is one its module now answers in another currency than the draft took it in — a
refresh never takes work into a document in a currency it was not taken in. A kind whose module is switched off is carried as it stood. Under the
lock the save requires the held work it read — the same sources at the same revisions
and amounts — or answers 409 `invoice_changed`: a save slipped in between. A draft whose
timesheet is on has it written again from the refreshed hours, every row's label with it
([The timesheet](#the-timesheet)).

### The project

A document names **the project its work belongs to** (`project_id`) with that project's
code as a snapshot (`project_reference`, at most 30 characters) — the reference its PDF
and its EHF print from the document's own row, never the directory. Both are
**derived, never written by a request** (a `projectId` or `projectReference` in a body
is ignored):

- **Every save of an invoice draft** sets them to the one project all the line sources
  the draft holds after the save share, and to NULL when they span two projects or
  there are none. Work from another project arriving on a draft that had one clears it
  at the next save; a save that drops the second project's work sets the first.
- **The code** is taken when the document's derived project last became this one, and
  is the stored `project_reference` while the project is unchanged — a later rename in
  Projects does not move it; a refresh whose work its module now answers under another
  project moves the document to that one, with its code. Otherwise it is read through
  `ProjectDirectory.Projects` **before the save's transaction**, a contract call never
  made under the lock, and only when the work the request keeps — the held work its
  lines name, at a refresh's current project — belongs to one project the draft does not
  already name. With Projects switched off, or the project gone from the directory,
  there is no code and both columns stay NULL (`ck_invoices_project`).
- **The issue freezes them** with the rest of the row; the trigger refuses a change.
- **A credit note copies its original's** at `POST /{id}/credit` and keeps them through
  its saves and its issue: it holds no work to derive one from.

`GET /invoices?projectId=` lists the documents that name a project — the derived one, so
a document whose work spans two projects matches neither. Every document and list item
carries `projectId` and `projectReference` when set. The PDF prints "Prosjekt" /
"Project" and the reference after the references ([The PDF](#the-pdf)), the EHF carries
it as BT-11 or, on a credit note, a reference of type 50
([The EHF document](#the-ehf-document)), the CSV export's last column is `Project`
([The CSV export](#the-csv-export)), and a person's export carries it on each document
as `projectReference` ([Retention and personal data](#retention-and-personal-data)).

### The write-back

The issue of an invoice that bills work marks that work invoiced in the modules that own
it, **inside the issue's own transaction**: each module's holder
(`contracts.InvoicedWorkHolder`, [rule 10](/en/contributing/module-boundaries/)) runs on
the issue's `pgx.Tx`, so an issued invoice and its stamps commit together or not at all.
In order:

1. **Before the transaction**, beside the billing profile: the draft's `line_sources`,
   on the pool. When it holds any, every kind must be claimed by a composed holder — a
   kind none claims is a composition bug, logged at error and answered 500, never a
   skipped stamp; with Projects switched off the issue fails closed, 409
   `projects_unavailable`; the projects of the held work are read
   (`ProjectDirectory.Projects`), and one gone or no longer billing the draft's customer
   is 409 `source_customer_changed`; and the issuer's name is read
   (`UserDirectory.User`, `""` for a user the directory does not know) for the holders'
   timeline events. Only work — hours, expenses and milestones — is judged by its project
   here: an energy settlement carries none, and an order allocation's project is its
   order's, carried for the document and judged by Orders' holder, so a draft of orders
   alone neither needs Projects nor is refused `projects_unavailable` (orders design
   §15, Q5). All of it before a number exists. A draft holding no work reads
   nothing more than it did.
2. **Under the lock**, after the number and every check of [Issuing](#issuing), the KID
   included: the draft's `line_sources` again — any difference from what was read before
   the transaction (a source, its revision, its amount or its line) is a save slipped in
   between, 409 `invoice_changed`; then the projects' billing types as read: hours of a
   project now `fixed-price` or `non-billable`, and any work of a project now
   `non-billable`, are 409 `source_not_selectable`. The billing types are the ones read
   before the transaction, and the projects are not locked for them: a project turned
   fixed-price or non-billable while an issue is in flight does not stop that issue.
   The outcome is what it would have been had the change come just after the issue —
   a project's change of billing type never refuses invoiced work — and a credit note
   that returns the work releases it.
3. **The holders**, each kind's once, in the cross-module lock order
   (`contracts.InvoicedWorkOrder`): Projects' milestones, then Expenses' lines, then
   Time's entries, then Energy's settlements and Orders' allocations
   ([Invoicing consumption](#invoicing-consumption), [Invoicing orders](#invoicing-orders)) — after this module's own locks (the document, the settings row, the
   counter), so no transaction waits on another in the opposite order. Each is handed
   its sources by id with the snapshot the draft took — revision, project, currency,
   the exact amount and an expense's kind — and the ref `{ID, Number, IssueDate,
   IssuedAt, IssuedBy, IssuedByDisplay}`: the invoice's id, number and issue date, and
   `IssuedAt`, the issue's own clock read once, which is also the document's
   `issued_at`. Each holder locks its rows in its own order and judges them as they
   stand: already invoiced is `source_already_invoiced`; no longer approved, ready or
   billable is `source_not_invoiceable`; changed since the draft took it is
   `source_changed` — for an hour entry its revision, project, currency or amount; for a
   milestone its revision, currency or amount; for an expense its billing facts and never
   its revision.
4. **Then** the document's `line_sources` move from `held` to `invoiced`, and only then
   the lines' VAT snapshots, the VAT summary and the document itself are written.

**The refusals.** Every refusal about a source is a 409 naming it — `linePosition` (the
first line holding it), `sourceKind` and `sourceId` — and rolls the whole issue back: the
number, and everything any holder wrote. A holder that fails in any other way is a 500,
rolled back the same way. A source refused is still held by the draft: refresh the work
([Refresh](#the-link-and-its-states)) or edit the line, and issue again. The contract's
`InvoicesConflictProblem` schema has one `description` for every 409 `code` across the
module; it lists only the codes the server answers today.

### Release on credit

A credit note gives work back — `invoiced` to `released`, uninvoiced again — only for an
original line it **returns in full**: with the credit notes issued before it, the line's
whole quantity credited, and every credit of the line, theirs and this one, a return at
the line's own unit price and discount — the same last return that squares the line's
øre ([Credit notes](#credit-notes)). A price reduction or a higher discount is never a
return, so a line credited that way never releases; a line credited in part releases
nothing until the rest of it is returned, and then all of its work at once, a grouped
line's every source; a milestone is released whole.

1. **Before the transaction**, the original's `line_sources` are read on the pool; when
   any is `invoiced`, the composed holders are taken and the issuer's name is read
   (`UserDirectory.User`, `""` for a user the directory does not know). An original that
   bills no invoiced work reads nothing more.
2. **Under the lock**, after the original's (the last of this module's own locks), its
   credit book and both caps: the releases are decided — the `invoiced` rows of every
   original line this credit note returns in full.
3. **At the same place as the write-back**, after every check and the number and before
   the credit note is written: `invoices.line_releases` records each release on the
   credit side — the credit note's id, its line returning the source's line, the source's
   row — so the child trigger freezes it with the credit note; the original's rows move
   from `invoiced` to `released`, the one change an issued document's row allows; and each
   kind's holder's `ReleaseInvoiced` runs once, in the lock order, on the issue's
   `pgx.Tx`, with the ref `{ID, Number, IssueDate}` of the **original** — the stamp being
   taken back — and `IssuedAt`, `IssuedBy`, `IssuedByDisplay` of the credit note's issue:
   who took it back, and when.

A credit note is never blocked by its work: a holder tolerates a source that no longer
carries the stamp, and a released source whose kind no composed holder claims is logged at
error and skipped — its stamp stays in its module — while the release is still recorded
here. A holder that fails in any other way is a 500 and rolls the credit note back, its
number with it.

**What a draft would release.** A credit-note draft of an invoice that bills invoiced
work answers `sources: {count: 0, held: 0, invoiced: 0, released: 0, wouldRelease}` — a
credit note holds no work of its own — where `wouldRelease` (`[{kind, id}]`) is what its
issue would release as the draft stands, `[]` for nothing; the issue decides it again
under the original's lock. The original answers its released rows with the state
`released`.

**Pulling released work again.** Released work is uninvoiced: no live row holds it, so a
new draft may hold it and a new invoice bill it, with **no mandatory reference** to the
credit note. The uninvoiced view lists it selectable again, and when the wizard takes it
without a note of the request's, it suggests one naming, for each piece of work, the
invoice its latest release replaced and the credit note that released it — "Erstatter
faktura <n>, kreditert med kreditnota <c>" in Norwegian, "Replaces invoice <n>, credited
by credit note <c>" in English, the buyer's language deciding — each pair once, the
newest first, joined by ". " and cut to fit the note's 1 000 characters, ending in "…"
when a pair was left out; work never released adds nothing. It is a suggestion: the
note can be edited like any.

### The races

The issue races every other writer of the rows it stamps. Each race below is proved
against the real modules by the integration package
([`work_races_test.go`](https://github.com/vantigo-io/vantigo/blob/main/apps/server/internal/integration/work_races_test.go)),
on a database pool of **two connections** serving only the two racing writers — so a
call that took a second pool connection while its transaction held locks would starve
and fail the test rather than pass on a larger pool. A raw transaction on a connection
of its own holds the contested row; the first writer is started and seen waiting on it,
then the second, seen waiting behind the first; the raw transaction commits. Both must
answer within their deadline, with no deadlock — none detected by Postgres either, so
not even one a writer retried away:

| The issue against | Who waits on what | When the other writer is first | When the issue is first |
| --- | --- | --- | --- |
| An expense's manual mark (Expenses' `POST /entries/{id}/invoiced`) | the expense line | the issue finds the line marked by hand under its holder's lock: 409 `source_already_invoiced`, the number rolled back | the mark finds the line stamped under its lock: 409 `invoiced_by_invoices` naming the invoice |
| A batch reimbursement of the held expense (Expenses' `POST /reimbursed`) | the expense line | both commit: a reimbursement moves the line's revision and nothing the bill reads, and the holder judges an expense by its billing facts, never its revision | both commit; the line ends reimbursed and stamped by the invoice |
| A milestone's manual move from ready to invoiced | the project row (`LockProject`) | the issue finds the milestone invoiced by hand: 409 `source_already_invoiced` | the move finds the milestone stamped, at a revision the stamp moved on: the stale-revision 409; a move at the current revision is the 400 on `status` — invoiced cannot move to invoiced |
| A fixed-price project's price edit (`PUT /projects/{id}`) against the issue of a percent milestone | the project row | the milestone's effective amount moved with the price: 409 `source_changed` | the edit commits after the issue; the invoiced milestone keeps the amount it was invoiced at |
| A time unapprove of the held entry | the entry, by id | the issue finds the entry a draft again: 409 `source_not_invoiceable` | the unapprove finds the entry invoiced and refuses it: a 400 on `ids`, "Entry n is invoiced" |
| A customers merge of the draft's customer, the draft holding a milestone of the absorbed customer's project | the number counter, which the issue waits on holding its document | — | the issue holds its document and the merge, which calls the invoices holder before projects' ([module boundaries rule 5](/en/contributing/module-boundaries/#the-rules)), waits on it while holding no project row; the issue's holder takes the project and both commit, the invoice and the project naming the survivor |

**The window the issue accepts.** The projects' billing types are read before the
transaction ([The write-back](#the-write-back)) and the issue locks no project for hours:
hours of a project turned fixed-price after that read — while the issue waits at the
entry's row — are stamped and issued, and nothing under the lock sees the change. The
outcome is the one the change would have had a moment after the issue, which never
refuses invoiced work; a credit note that returns the hours releases them. The
integration package pins this window as it stands.

### A-konto and the final settlement

An **a-konto invoice** is an ordinary invoice — any lines, typically a ready milestone —
in the same series (§ 5-1-3), its VAT due in its term (mval. § 15-9 (1)); nothing marks
it as one. A **final settlement** is an invoice that also carries **deduction lines**,
each deducting one earlier invoice of the same customer at one of its VAT codes:

- `deductsInvoiceId` on the line request names the invoice deducted; it is frozen on the
  line (`invoices.lines.deducts_invoice_id`, with no foreign key — [The model](#the-model))
  and answered on the line as `deductsInvoiceId`.
- The quantity is exactly **-1**, the unit price the amount deducted, **above 0** — so
  EN 16931's BR-27 (no negative price) holds — and the discount 0; the line's gross and
  net are then negative. The quantity may be negative only on such a line: anywhere else
  it is a 400 on `lines[i].quantity`, as is a deduction of any other quantity; a price
  of 0 is a 400 on `unitPrice`, a discount a 400 on `discountPercent`. The schema
  agrees: `ck_lines_quantity` allows `quantity < 0` only with `deducts_invoice_id`, and
  `ck_lines_deduction_no_discount` keeps its discount at 0.
- The VAT code is one the deducted invoice has a line at (a 400 on
  `lines[i].vatCodeId` otherwise), and the line is **taxed at that invoice's line's
  snapshot** — its category and rate — on the draft, in its preview and at the issue,
  never at today's rate of the code. It is therefore exempt from the checks that judge a
  code as it stands today: a code no longer offered for new lines (`vat_code_inactive`)
  or with no rate on the issue date (`vat_code_not_valid`) refuses neither its save nor
  its issue.
- The deducted document is an **issued invoice of the same customer, in the
  settlement's currency** — never a draft (the settlement itself included), a credit
  note, another customer's invoice or one in another currency: a 400 on
  `lines[i].deductsInvoiceId`.
- **A document is not deductible at a code where it carries deduction lines of its
  own** — a settlement's lines there mix today's rate with its a-kontos' older snapshots:
  a 400 on `lines[i].vatCodeId`, and `GET …/deductible` leaves that code out. A deduction line bills no work: naming `sources` on one is
  a 400 on `lines[i].sources`.
- **One deduction line per (deducted invoice, VAT code)** per draft: a second is 409
  `deduction_duplicated`, with the second line's `linePosition`, on a create or a save.
  An a-konto with lines at two codes is deducted by two lines.

The text the editor proposes is "Tidligere fakturert a konto, faktura <n>" /
"Previously invoiced on account, invoice <n>"; the server keeps whatever description
the line is given.

**The cap.** Per (a-konto, VAT code), a deduction may take at most what the a-konto has
left there: its lines' net at the code, less what its issued credit notes credited on
those lines, less what issued settlements' deduction lines took and their issued credit
notes did not give back. Drafts count for nothing. A draft past the cap warns
`deduction_exceeds_invoice`; its issue is refused with the same code and the line's
`linePosition`. The issue reads the cap **after the number is allocated, and never
row-locks the invoices it deducts**: every write that changes what an a-konto has left
is itself an issue — a credit note of it, another settlement, a credit note of a
settlement — and the counter serialises every issue, so the cap read under it is exact;
a row lock would cycle with the customers merge, which locks a customer's documents
newest first, whenever an a-konto is newer than the settlement's draft. **A save locks
the draft only, and a deduction line takes no lock on the deducted invoice** — nor does
the creation of a settlement's credit note, which locks its original: the column has no
foreign key. The issue re-checks that each deducted document is still an issued invoice
of this customer in its currency with a line at the line's code, and that it does not
deduct earlier invoices at that code itself; one that is not, or does, has nothing left
to deduct for it, and is refused `deduction_exceeds_invoice` with the line too — the
detail says which.

**A settlement's gross must be positive.** A draft whose deductions take as much as it
bills, or more, warns `invoice_total_not_positive`, and its issue is refused with it.
A zero settlement could never be corrected — a credit note is refused once nothing is
left to credit (`invoice_fully_credited`) — so neither it nor the a-konto it deducted
could ever be credited; a negative one is a credit in substance. A fixed price billed in
full on account ends with its last a-konto, not a zero settlement.

**What is left to deduct.** `GET /invoices/{id}/deductible` (`invoices:create`) answers,
for an invoice draft, every issued invoice of its customer with something left to deduct,
per VAT code: `invoiceId`, `number`, `issueDate`, `vatCodeId`, the snapshot's `category`
and `ratePercent`, and `left`, by number and then code. The draft itself is never one,
nor an invoice in another currency than the draft's; a settlement is listed like any
invoice, but never at a code where it deducts itself. An
unknown id is a 404, an issued document 409 `invoice_issued`, and a credit-note draft
409 `credit_note_deducts_nothing`: a credit note deducts nothing. It is the editor's
"Deduct earlier invoices" step, which proposes one line per chosen row — the text below,
in the buyer's language from the billing profile, else the reader's,
-1 at the amount chosen (above 0, at most `left`), the row's VAT code — and shows a pair
the draft already deducts without offering it again. On a deduction line the editor
does not let the quantity, the discount or the VAT code be edited
([the user guide](/en/user/invoices/#final-settlement)).

**Credit notes and deductions.** A credit note of a settlement copies its deduction lines
as they are — the negative quantity, the price, the deducted invoice — so its issue
gives the deduction back and the a-konto's cap grows again ([Credit notes](#credit-notes)).
Crediting an a-konto a settlement deducted is judged per VAT code: at a code an issued
settlement deducted, a credit note may take no more than the a-konto has left there;
past it the issue is refused `invoice_deducted`, its detail naming the settlements —
credit the settlement first. At a code no settlement deducted, the line caps alone
decide.

**On the documents.** The PDF prints a deduction as it prints any negative — a leading
minus on the quantity and the line amount, "-1" and "-125 000,00" ("-125,000.00" in
English), the unit price positive — and lists the invoices deducted under the
references, "Fratrukket a konto: Faktura 985 av 01.08.2026" / "Deducted on account:
Invoice 985 of 2026-08-01" ([The PDF](#the-pdf)). The EHF carries one
`cac:BillingReference` per invoice deducted (BG-3) and the deductions as negative lines;
it writes no `PrepaidAmount` ([The EHF document](#the-ehf-document)).

### The timesheet

An invoice may carry a **timesheet** inside its PDF (the design's D5): one row per hour
entry the invoice holds — the date, the person, the work type, the description and the
hours — so the customer sees what the hours lines bill. It is optional per invoice: the
document's `timesheet` flag, off unless asked for, which the settings'
`timesheetDefault` turns on for every new invoice draft whose request leaves it out — the
wizard's, and one created by hand with `POST /`. A credit note carries none (`timesheet:
true` on a credit-note draft is a 400 on `timesheet`). `PUT /settings` (`invoices:manage`,
with its revision) carries `timesheetDefault` and `timesheetPersonLabel`, both
**required** — a body without either, or with null, is a 400 on it, so a client that
predates them cannot reset them by leaving them out — and a label other than `initials`,
`number` or `name` is a 400 on `timesheetPersonLabel`, whether the parse or the column's
CHECK (`ck_settings_timesheet_person_label`) refuses it. `GET /settings` answers them,
`false` and `initials` until changed.

**What a row holds.** The rows are `invoices.timesheet_rows`, a snapshot taken when they
are written: the hours as Time's billable read answers them (`contracts.BillableHour`),
the work type's name, and as the **description the task title, else the project's
name** — the hour's project, else the one its held row took — else the work type, and
only then nothing — **never the time entry's note**. The note is the person's own text and may hold
health data ("legetime", a sick child), and the billable read does not carry it, so it
never reaches this module. The rows are ordered by date, then by the entry; a total per
person and the whole close the block.

**The person** is labelled by the settings' `timesheetPersonLabel`, applied when the rows
are written:

| Label | Prints |
| --- | --- |
| `initials` (the default) | the display name's initials — Kari Nordmann is "KN"; a second person whose initials are "KN" is "KN2", a third "KN3", in order of first appearance on the timesheet |
| `number` | "Person 1", "Person 2", … in order of first appearance on the timesheet — Vantigo stores no employee number |
| `name` | the display name; a second person of the same name gets " 2" |

No two people on one timesheet ever share a label — the totals are per label — so a
suffixed label that is already someone's own takes the next free number ("K N 2" is
"KN2" too; after Kari Nordmann and Knut Nilsen it is "KN22"). A person the user
directory no longer knows is "?". The names are read through
`UserDirectory.Users`, on the pool, before the writer's transaction — never under its
lock.

**When the rows are written.** Each write is whole — every row deleted, then one per
hour the draft holds that Time's billable read answers, every person labelled afresh — so
a timesheet never carries two numbering schemes:

- **The wizard** (`POST /from-work`) with the timesheet on writes them for every hour
  the draft holds once the work is added — on an append the target's own hours, read
  again by id, among them.
- **A save turning the flag on** (`PUT /{id}` with `timesheet: true` on a draft whose
  flag is off) reads the held hours through `BillableHours` by id and their people,
  before its transaction, and writes them.
- **A refresh** (`refreshSources: true`) writes them again from the refreshed hours, every
  label with them.

Otherwise **every save prunes** them to the hours the draft still holds — an hour dropped
from its line loses its row and the rest are written again densely, positions from 1, in
the same transaction; on a timesheet labelled by `number` the "Person n" labels are
renumbered by first appearance among the rows left, with no directory read, while an
`initials` or `name` label stays as written (a snapshot), so a "KN2" may remain without
a "KN". A customer change, which drops every hold, empties the timesheet; **a save turning the flag off** deletes
them; one leaving `timesheet` out keeps the flag. An hour the billable read no longer
answers gets no row — the issue refuses it anyway (`source_not_invoiceable`). With Time
switched off there is nothing to write rows from: a save prunes them and turning the flag
on writes none.

**Frozen at issue.** The flag is frozen with the document and the rows by the child
trigger (`refuse_issued_child_change`), so an issued invoice's timesheet is exactly what
its stored PDF printed. Nothing identity later does to a user — renaming, disabling or
deleting them — touches a snapshot, and neither does a change of the label.

**The employees' data.** A timesheet discloses employees' work to a customer. The basis
for that is the employer's — the installation's — under GDPR art. 6(1)(f) or (b), and the
notice art. 13 requires is the employer's to give its employees; the user guide says so.
The minimised label, `initials`, is the default (art. 25(2)); `name` is an opt-in on the
settings. The rows are kept with the document — **five years after the end of the
financial year** (bokføringsloven § 13, the conservative reading) — and an issued
document's rows are part of the sales document, which art. 17(3)(b) exempts from
erasure ([Retention and personal data](#retention-and-personal-data)).

## Invoicing consumption

Phase 5's delivery D
([design](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-10-24-energy-consumption-billing-design.md)
D7–D9, D11; the readings of the
[plan](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/plans/2026-10-27-invoices-energy.md))
invoices what a customer owes for the electricity its metering points used: Energy's
**settlements** — one per supply period and billing period, priced by Energy's spot
prices and tariffs ([Settlements](/en/reference/energy/#settlements)) — become an
invoice draft's lines. The settlements stay Energy's; this module reads them only
through `contracts.ConsumptionProvider` (`Deps.Consumption`,
[the consumption contract](/en/reference/energy/#the-consumption-contract)), which is
nil when Energy is switched off, and marks them invoiced through Energy's
invoiced-work holder ([The invoiced-work holder](/en/reference/energy/#the-invoiced-work-holder)).
A settlement is a line source of the kind **`energy.settlement`**
(`contracts.WorkSourceSettlement`), held, invoiced and released exactly as work is
([The link and its states](#the-link-and-its-states)); what differs is below.

Every read of the provider is made on the pool before any transaction, through the
accessors in `contractscalls.go`, and never under a lock (the provider's rule,
[module boundaries rule 10](/en/contributing/module-boundaries/#the-rules)). In the app
the view is the card **Consumption**, below the card "Uninvoiced work" on a customer's
Invoices tab, and the wizard is **From consumption**, offered only for an active customer
([the user guide](/en/user/invoices/#invoicing-consumption)). Everything here asks for
`invoices:access` and `invoices:create` and nothing more ([Permissions](#permissions)):
Energy's own permissions are not asked, as Time's and Projects' are not for work.

### The two views

Both are `permission:invoices:access+invoices:create`, take `customerId` (required, a
400 without it) and an optional `through` date — today in the business time zone when
absent — and answer 409 **`consumption_unavailable`** when `Deps.Consumption` is nil.
A billing period is due when it ends on or before the end of `through`: the provider's
`Through` is the start of the day after it in `Europe/Oslo`, the market zone, whatever
the business time zone.

- **`GET /consumption`** — the panel's section. Energy's `DueSupplies` for the
  customer, which **writes nothing and settles nothing**: `{customerId, through,
  supplies[], warnings[]}`, each supply its `supplyPeriodId`, `meteringPointId`,
  `gsrn`, `address` (*"street, postal city"*), `priceArea`, `contractName` (the power
  tariff's name), `cadence` (`monthly`, `quarterly` or `yearly`), `billedThrough` (the
  last day of the last invoiced period — the day before Energy's exclusive end —, absent when none), `duePeriods` (how many periods
  closed through the date are not invoiced) and `blocked`, the first due period's
  blocker (`period_open`, `no_tariff`, `no_consumption`, `incomplete`, `price_gap`,
  `price_preliminary`; [Blockers](/en/reference/energy/#blockers)), absent when none.
- **`GET /consumption/settlements`** — the wizard's list. It reads the billing profile
  and Energy's `DueSupplies` (for the cadences), then `Settle` for the
  customer through the date — the provider's command, which writes **Energy's own**
  draft settlements; this module writes nothing — as `{customerId, through,
  settlements[], warnings[]}`, in a document's order (below). Each settlement carries
  its `id`, `revision`, `kind` (`regular` or `correction`, with `correctsId`), the
  supply period and point, `gsrn`, `address`, `priceArea`, `contractName`,
  `periodFrom` and `periodTo` (its first and last civil day), `kwh`, `estimated`,
  `missingIntervals`, `currency`, `amount`, `state`, `blocked` with `blockedDetail`
  when Energy cannot bill it, and its `lines` — each `kind`, `text`, `band` (`day` or
  `night`) and `month` (a capacity line's month) when they apply, `quantity`, `unit`,
  `unitPrice`, `amount` and `vatHint`. From this module's own rows
  (`LiveSourcesFor`) it adds `selectable` — whether the wizard takes it when no ids are
  named — and, when it is not, `reason`:

| Reason | When |
| --- | --- |
| `held` | A live document of this module holds it or has invoiced it; `heldBy: {invoiceId, number?, status}` names the document. |
| `blocked` | Energy cannot price it (`blocked`, `blockedDetail`). |
| `cadence` | A yearly supply of a person, who is billed at least quarterly (below). |

Both answer the warning **`consumption_truncated`** when either answered `More`, Energy having more than 5 000
(`MaxBillableRows`) to answer: the rest is not in the answer.

### From consumption to a draft

`POST /from-consumption` (`permission:invoices:access+invoices:create`) makes an
invoice draft of a customer's settled consumption — 201 — or, with `invoiceId` and the
`revision` it was read at, adds it to an existing invoice draft of the same customer —
200. The body: `{customerId, through?, settlementIds?, invoiceId?, revision?, vatCodes?:
{energy?, energyExempt?}, note?}`. **In order**, each before any transaction:

1. **The body** (400 on the field): a customer; `settlementIds`, when given, at least one and at most 5 000, each positive and none twice (`settlementIds`, `settlementIds[i]`); `invoiceId` and `revision`
   together; a `note` of at most 1 000 characters.
2. **An append's target**, as the work wizard's: 404 unknown, 409 `invoice_issued`
   once issued, 400 on `invoiceId` for a credit note or another customer's draft; then
   409 `too_many_sources` past 5 000 sources, the target's held ones counted.
3. **409 `consumption_unavailable`** when Energy is off.
4. **The settings, the billing profile and the customer gates** ([Drafts](#drafts)).
5. **The settlements**: Energy's `DueSupplies` for the customer (for the cadences),
   then `Settle` for the customer through the date — or, with `settlementIds`,
   `Settlements` by those ids. An answer with `More` is `too_many_sources`.
6. **The judgments**, each over every settlement before the next, the first refused
   named in `sourceKind` and `sourceId` (`currency_not_nok` in its detail only):
   - a named settlement of another customer — 409 `source_not_for_customer`;
   - a named settlement missing, invoiced or released — `source_not_invoiceable`;
   - a named settlement Energy cannot bill — **`settlement_blocked`**, the blocker and
     its `blockedDetail` in the detail;
   - a settlement of a **yearly** supply for a person — **`cadence_not_allowed`**: a
     consumer is billed at least quarterly, a rule Energy cannot judge, since it does
     not read the directory (design U6). The cadence is the one `DueSupplies` answers;
     a settlement whose supply it does not list (a correction of a supply billed
     through) counts as yearly when its period is longer than three months;
   - a currency other than NOK — `currency_not_nok`.

   **Without `settlementIds`** the wizard takes everything due instead and leaves out,
   rather than refuses, the blocked settlements, those another live document holds and
   those of a yearly supply of a person; nothing left is 409
   **`no_consumption_due`**.
7. **The VAT codes** ([VAT codes for energy](#vat-codes-for-energy)): a 400 on
   `vatCodes.energy` or `vatCodes.energyExempt`.
8. **The lines** ([below](#the-lines-of-a-settlement)); more than 500 with the target's
   own is 409 `too_many_lines` (no `suggestedGrouping`: consumption has no grouping), and
   a line too large for its columns a 400 on `settlementIds`, and a document total too large, judged in the transaction, a 400 on `lines`.
9. **The delivery period** is the settlements' span, from the first period's first day
   to the last period's last, widened on an append as the work wizard widens it
   ([From work to a draft](#from-work-to-a-draft)); **the note** the request's, else the
   suggested note naming the invoices released settlements replace, as for work
   ([Release on credit](#release-on-credit)).

Then **one transaction**, as the work wizard's: the new draft inserted, or the target
locked at its revision (409 `invoice_issued` or the revision 409), its own lines first
and their work carried, the new lines after; under the lock, a settlement another live
document holds is 409 `source_held_elsewhere` with `heldBy`, and the settlements are
then held in one statement ordered by kind and id. The draft's project is derived as
always ([The project](#the-project)) from the held rows that carry one: a settlement
carries none, so a draft of consumption alone names no project, and an append to a
draft of one project's work keeps it. A new draft carries no timesheet (consumption
has no hours); an append keeps the target's as it is.

### The lines of a settlement

The lines are built by one pure function (`energyLines`,
[`energy_lines.go`](https://github.com/vantigo-io/vantigo/blob/main/apps/server/internal/invoices/energy_lines.go)),
which the wizard and a save's refresh share. **One line per settlement line** — the
regulation wants every price element on its own line (§ 7-2 (2) b), so there is no
grouping — in the settlement's own order; the settlements are ordered by GSRN, then
by period start, a regular one before its period's correction, then by id.

**The text** is in the buyer's language, as the work lines' are:

| | Norwegian | English |
| --- | --- | --- |
| a line | "<component><qualifier>, <GSRN> <address>, <period>" | the same |
| a band | qualifier " (dag)" / " (natt)" | " (day)" / " (night)" |
| a capacity line of a settlement spanning more than one month | qualifier " (<month> <year>)", "(oktober 2026)" | "(October 2026)" |
| a correction | "Korreksjon <line's text>: <±q> <unit>, tidligere fakturert <n>" | "Correction <line's text>: <±q> <unit>, previously invoiced <n>" |

`<component>` is the tariff component's own name as Energy answers it, `<address>`
Energy's *"street, postal city"*, and `<period>` the period's first to last civil day
in `Europe/Oslo` as the work lines write a period ("oktober 2026", "1. jan.–31. mars
2026" / "1 Jan – 31 Mar 2026"). On a correction, `<±q>` is the difference in the
line's quantity with its sign and up to three decimals ("+12,5", "−3"), left out with
its unit when the quantity did not change; `<n>` is the number of the invoice the
corrected settlement is invoiced on, read from this module's own rows
(`correctedNumbers`, [`energy_sources.go`](https://github.com/vantigo-io/vantigo/blob/main/apps/server/internal/invoices/energy_sources.go)),
left out with its words when no invoiced row names it. A text is cut to the line's
500 characters.

**The unit** is a word by Energy's unit, each one the EHF unit table maps
([Units](#units)): `kWh` → `kWh` (`KWH`); `month` → `mnd` / `month` (`MON`); `year` →
`år` / `year` (`ANN`); `pcs` → `stk` / `pcs` (`C62`).

**A regular line** bills the settlement line's quantity (three decimals) at a price
found so that **the amount wins** (Energy's reading on the record 3): the settlement
line's own unit price when quantity × it rounds to the line's amount; else the amount
÷ the quantity at eight decimals, when that rounds to it; else the settlement's price,
and the line then differs from its source (`line_differs_from_sources`). That is why
`unit_price` holds **eight decimals** (`numeric(18,8)`, migration 00078): at four, a
1 500 kWh line misses its amount by up to 7 øre nine times in ten, and EHF's
PEPPOL-EN16931-R120 holds a line's net to quantity × price. A line of no quantity and
no amount is left out; a settlement left with no line keeps its first as `1 stk × 0.00`,
so its row always sits on a line. The discount is 0. A save takes eight decimals on a line naming a settlement — and on a credit note's line whose original has more than four — and four on any other, a 400 on `lines[i].unitPrice` past them — except a price this draft already stores with more than four decimals, which a save may give back (a customer change or a detached settlement keeps its lines' prices). The customer's personal-data export writes a unit price with its own decimals, at least four and at most eight.

**What the held row takes** (`line_sources`, `settlementSource`): the kind
`energy.settlement`, the settlement's id and revision, its kind as `source_subkind`
(`regular` or `correction`), **no project** (`project_id` NULL, the one kind allowed
it: `ck_line_sources_project`), its kWh as the quantity — a correction's the
difference, zero or negative, which `ck_line_sources_quantity` allows for it — its
amount, its currency, its period's last day as `source_date` and, for the document to
print from, the snapshot `point_gsrn`, `point_address`, `price_area`,
`contract_name`, `period_from` and `estimated` (`ck_line_sources_point`: all six set
exactly when the row carries no project). The kind CHECK is a shape,
`^[a-z]+\.[a-z_]+$`, so this module's migration names no other module.

### A settlement over several lines

A source is live on one row at most (`ux_line_sources_live`), and a settlement makes a
line per price element, so its one row sits on its **first** line and
**`line_count`** says how many lines in a row, from there, bill it
(`ck_line_sources_line_count`: above 1 only for a row without a project). On the wire
every one of those lines lists the source in `lines[i].sources`, and the source
answers `lineCount`.

- **A save names it on each of its lines**, and they must be **consecutive**: a gap is
  a 400 on `lines[i].sources`, "A settlement's lines stay together, one after
  another". A save that keeps fewer of its lines keeps the source with a smaller count;
  one that names it on none releases it (`releasedSources`), as work is released.
- **`line_differs_from_sources`** compares the sum of its lines' nets with the
  source's amount, and warns on each of its lines; the freshness warnings mark each of
  them.
- **The issue's re-read** under the lock compares each row's position and count too:
  a save slipped in between is `invoice_changed`.

### Correction lines

A correction settlement (Energy's [Corrections](/en/reference/energy/#corrections))
carries per line the difference in quantity and the difference in amount, each on its
own — when only a rate changed the quantity is 0 and the amount is not. Each of its
lines is therefore billed as **±1 × |difference|**: quantity `-1` when the amount is
negative, else `1`, the unit `stk` / `pcs`, the unit price the amount's magnitude, and
the difference in kWh (or months) in the text. It is the deduction line's shape
([A-konto and the final settlement](#a-konto-and-the-final-settlement)), honest when
only a price changed, which no line of kWh could say (design reading 9).

Such a line carries **`correction`** (`invoices.lines.correction`, answered on the
line): set by the module on every write from the line's sources — a line naming a held
correction settlement — and never taken from a request. `ck_lines_quantity` allows a
negative quantity on a correction line as on a deduction line, and
`ck_lines_correction` keeps its discount at 0 and its `deducts_invoice_id` NULL. The
document must still total above zero: a draft whose corrections take it to zero or
below warns `invoice_total_not_positive`, and its issue is refused with it. A credit
of a correction line is negative exactly when the line it credits is, carries
`correction` and takes no discount.

### VAT codes for energy

Energy gives every settlement line a **hint**, not a code: `standard`, or
`exempt_household_north` for a household in Nordland, Troms or Finnmark (mval. § 6-6;
[the metering point's billing facts](/en/reference/energy/#the-metering-points-billing-facts)),
the grid's and the taxes' lines included (design D8). This module maps the hint to a
code:

- **The settings** carry `energyVatCodes: {energy, energyExempt}`
  (`invoices.settings.energy_vat_code`, `energy_vat_code_exempt`, foreign keys onto
  `vat_codes` `ON DELETE RESTRICT`): **1** (code `3`, 25 %) and **10** (code `5N`) until
  changed. `GET /settings` always answers them; on `PUT /settings` the field is
  **optional** — absent keeps the stored codes — and given, each must exist and, when it
  differs from the stored one, be active, else a 400 on `energyVatCodes.energy` or
  `energyVatCodes.energyExempt`.
- **The wizard** takes `vatCodes.energy` for `standard` lines and `vatCodes.energyExempt`
  for exempt ones, else the settings' — or id 9 (code `7`, category O) for both while
  the seller is not VAT-registered. A code given must exist and be active; a default
  that has become inactive, with no code given, is a 400 on the field too; each is
  judged only when a line carries its hint. A line's code is then editable like any.

**The seeded code `5N`.** Migration 00078 seeds id 10, code `5N`, "Fritatt – kraft til
husholdninger i Nord-Norge 0 %", SAF-T `5`, category `Z`, the exemption reason
"Elektrisk kraft til husholdningsbruk i Nord-Norge, mval. § 6-6", at 0 % from
2026-01-01 — only where neither id 10 nor the code `5N` is taken; the exempt default is
10 where it was seeded and 5 otherwise. A Z category carries no reason in EHF (BR-Z-10),
so the reason prints on the PDF's VAT summary; an operator who wants it in the EHF
points the setting at an E code instead (design U4). Two codes of one category and rate
on one document share a summary row, whose reason is the first line's.

### Freshness, refresh and the issue

**Freshness.** `GET /{id}` of an invoice draft holding settlements, for a caller with
`invoices:create`, reads them through `Settlements` when Energy is on — a kind whose
module is off is not judged, as for work — and warns `source_not_invoiceable` when one
is missing, no longer a draft or blocked, and `source_changed` when its revision,
currency or amount (by value) moved. `Settlements` recomputes a draft settlement and
writes it when a figure changed, so a read is how a held settlement stays current
([Drafts, revisions and housekeeping](/en/reference/energy/#drafts-revisions-and-housekeeping)).

**Refresh.** `PUT /{id}` with `refreshSources: true` reads each held settlement again
and **rebuilds its lines** from its current lines with `energyLines` at the place of its first line, in the draft's
buyer language at the settings' codes, the settlement's other lines dropped (another source they named stays on its line) —
their number may change, and more than 500 lines after it is a 400 on `lines`; a settlement no longer invoiceable is dropped and named in
`releasedSources`, as work is — and a dropped **correction** takes its own lines with it,
since a correction line billing nothing must not stay (a line naming other work beside it
keeps that work and is judged on it).

**The issue** ([The write-back](#the-write-back)) differs in four ways:

- `projects_unavailable` applies only when a held row carries a project: a draft of
  consumption alone issues with Projects switched off.
- Before the transaction the held settlements are read through `Settlements`: one Energy no longer has is 409 `source_not_invoiceable`, one that now belongs to another customer `source_customer_changed`, each naming its first line.
- `source_not_selectable` does not apply to the kind.
- Energy's holder is handed the settlements (`ProjectID` 0, no expense kind) **last**,
  after Projects, Expenses and Time (`contracts.InvoicedWorkOrder`), and judges and
  stamps them as its section says
  ([The invoiced-work holder](/en/reference/energy/#the-invoiced-work-holder)): its
  `source_already_invoiced`, `source_not_invoiceable` and `source_changed` refuse the
  issue with the line and roll it back.

**The credit note** releases a settlement once **every one of its lines** is returned in full — by this note's last return of it or by the credit notes issued before it, a line carrying no money excepted — and this note returns at least one of them ([Release on credit](#release-on-credit)): one line returned leaves the settlement
invoiced until the rest are. The `line_releases` row names this note's credit line returning the first of those lines it returns, and
Energy's `ReleaseInvoiced` frees the period for a new settlement, settled afresh by the
next `Settle`. A correction the released settlement had stays invoiced unless its own
lines are credited too ([Corrections](/en/reference/energy/#corrections)).

### On the documents

Both are rendered from the document's own rows — the line sources' snapshot — and
never read Energy (design D9).

- **The PDF** prints, above the first line of each metering point's lines, a block:
  "Målepunkt-ID" / "Metering point ID" (the GSRN), "Adresse" / "Address",
  "Prisområde" / "Price area", "Avtale" / "Contract" (the power tariff's name),
  "Periode" / "Period" (the span of its settlements' periods) and "Forbruk" /
  "Consumption" — the regular settlements' kWh, and the corrections' difference beside
  it, "(korreksjon +12,5 kWh)" / "(correction +12.5 kWh)" — then "Forbruket er delvis
  stipulert" / "The consumption is partly estimated" when a settlement is estimated. A
  save that interleaved a point's lines with others repeats the block above each run.
  For a **person** buyer of a document holding settlements, a footer: "Prisene på strøm
  kan sammenlignes på strømpris.no. Klager kan rettes til Elklagenemnda,
  elklagenemnda.no" / "Electricity prices can be compared at strømpris.no. Complaints
  can be made to Elklagenemnda, elklagenemnda.no". A unit price prints with its own
  decimals, at least two and at most eight.
- **The EHF** carries on each line of a settlement `cac:Item/cac:AdditionalItemProperty`
  — `cbc:Name` "Målepunkt-ID", `cbc:Value` the GSRN — after
  `cac:ClassifiedTaxCategory`; the document's period as `cac:InvoicePeriod`, as work's
  (a line's own period, BT-134/135, stays out); `cbc:PriceAmount` with its own
  decimals, at least four; the units `KWH`, `MON`, `ANN` and `C62` from the unit words;
  and a correction line's −1 as `cbc:InvoicedQuantity` `-1.000`, as a deduction's.

## Invoicing orders

Orders' delivery B
([design](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-11-05-orders-design.md)
O36–O40) invoices what a confirmed order has left to invoice: its lines, in full or in
part (*delfakturering*), one invoice per order or a customer's orders on one
(*samlefaktura*). The orders stay Orders'; this module reads them only through
`contracts.BillableOrders` (`Deps.BillableOrders`, nil when Orders is off;
[the billable read](/en/reference/orders/#the-billable-read)) and has Orders hold what a
draft bills as **allocations** — Orders' rows, one per invoice line, which Orders writes
on its own transaction (`Allocate`, a provider command). An allocation is a line source
of the kind **`orders.allocation`** (`contracts.WorkSourceOrderAllocation`), held,
invoiced and released as work is ([The link and its states](#the-link-and-its-states)),
and stamped by Orders' invoiced-work holder, last in `contracts.InvoicedWorkOrder`
([the holder](/en/reference/orders/#the-invoiced-work-holder)). Every call to Orders is
made on the pool, through the accessors in `contractscalls.go`, never under one of this
module's locks. In the app the wizard is **From orders** (`/invoices/new/from-orders`,
`?orderId=` from an order's **Invoice**), offered on the invoice list while Orders is on
([the user guide](/en/user/invoices/#invoicing-orders)). Everything here asks for
`invoices:access` and `invoices:create`; Orders' permissions are not asked.

**Subscriptions** (Orders' delivery S, O43) reach this module through the same seam: a
subscription is a `DueOrder` of `kind` `subscription` whose lines are its due periods'
lines, each with its `periodStart` and `periodEnd`, and `Allocate` takes
`{SubscriptionID, Through}` and allocates every period due through the date
([Subscriptions](/en/reference/orders/#subscriptions)). An order and a subscription are
numbered apart, so the wizard keys a document by its kind and id together.

### The due list

`GET /from-orders/due` takes exactly one of `customerId` (one or more, at most 100),
the documents — `orderId` and `subscriptionId`, one or more, at most 5 000 together — and
`every=true`, and an optional `until` — the last delivery date an order may have, an order
with none always due, and the date a subscription's periods are due through, Orders'
today when absent. A customer's subscriptions with periods due are listed with their
orders. A 400 for none
or more than one of the three, or an id named twice; 409 **`orders_unavailable`** when
Orders is off. It answers Orders' `DueOrders` as `{orders[], warnings[]}`: each order its
`kind` (`order` or `subscription`), `id`, `number`, `customerId` and `customerName` (from the customer directory, absent when
it does not know the customer), `currency`, `projectId`, `yourReference`, `deliveryDate`,
`deliveryName` and `deliveryAddress`, `paymentTermsDays`, and `blocked` when it cannot be
invoiced now — `draft` or `on_hold`, as Orders answers it, or **`currency_not_supported`**,
set here for an order in another currency than the settings' `defaultCurrency`, which the
wizard shows greyed with its reason; each line its `lineId`, `position`,
`description`, `unit`, `toInvoice` (ordered − cancelled − invoiced − draft-allocated for
a line invoiced on order; delivered − invoiced − draft-allocated for one invoiced on
delivery, so only what is delivered is offered — [invoicing on
delivery](/en/reference/orders/#invoicing-on-delivery); three decimals), `unitPrice`
(eight decimals), `discountPercent`, `vatCodeId`, `invoicePolicy` (`order` or `delivery`)
and `amount`, docmath's net of `toInvoice` — and a subscription's line its
`periodStart` and `periodEnd`, listed once per due period, a pro-rated first period — or a
final period pro-rated to the subscription's end, whose `periodEnd` is the end date — at
its pro-rated unit price. The wizard names a subscription "Abonnement 3001 – januar 2027"
(*Subscription 3001 – January 2027*), its periods by month, and invoices each period
whole. `orders_truncated` warns when
Orders had more than 5 000 lines and the last orders are left out. Nothing is written and
nothing allocated.

### From orders to drafts

`POST /from-orders` takes `{lines: [{orderId, lineId, quantity}], subscriptions:
[{subscriptionId, through}], combine}` and answers 201 with `{invoices: [{invoiceId,
customerId, orderIds, orderNumbers, subscriptionIds, subscriptionNumbers, separatedBy}]}`.
The wizard sends a subscription through the reader's today.
One core, `fromOrders` ([`from_orders.go`](https://github.com/vantigo-io/vantigo/blob/main/apps/server/internal/invoices/from_orders.go)),
serves the handler and the billing run. **In order**, every read before any write:

1. **The body** (400 on the field): 1 to 5 000 lines and subscriptions together, each line
   a positive `orderId` and `lineId`, no line twice, a `quantity` above zero with at most
   three decimals; each subscription positive and named once.
2. **409 `orders_unavailable`** when Orders is off.
3. **`DueOrders`** for the orders named (`too_many_sources` past 5 000 lines), and each
   line judged against it, the first refused named in **`orderLineId`**: its order not
   due or gone, or the line not one of it left to invoice — **`line_not_invoiceable`**;
   the order a draft or on hold — **`order_blocked`**; a quantity above `toInvoice` —
   **`allocation_exceeds_open`**. `DueOrders` for the subscriptions named, through each
   one's date — apart from the orders', whose `Until` bounds a delivery date — each with a
   period due (**`no_orders_due`** otherwise).
4. **The settings, each customer's billing profile and the customer gates**
   ([Drafts](#drafts)); an order in another currency than the settings' —
   **`currency_not_nok`**, the whole request refused: the due list offers no such order,
   so only a body naming one explicitly meets it; a line's VAT code not active today — **`vat_code_inactive`**
   with `orderLineId`; a draft that would hold more than 500 lines, the section lines
   counted — **`too_many_lines`**; the orders' projects' codes, when Projects is on.
5. **`Allocate`** on Orders, which judges every line again under its locks and answers
   `allocation_exceeds_open` or `line_not_invoiceable` for the first it refuses — with
   `orderLineId`, nothing allocated — and `subscription_not_invoiceable` or `nothing_due`
   for a subscription. **The ledger** records every allocation it answered at
   once, on a statement of its own, before anything else can fail
   ([Releases](#releases)). **From here every way out but success releases the
   allocations again** (`ReleaseAllocations`, after the failing step).
6. **One transaction** writes every draft and holds the allocations
   (`source_held_elsewhere` should another live document hold one).

**The grouping** (`groupOrders`, [`order_lines.go`](https://github.com/vantigo-io/vantigo/blob/main/apps/server/internal/invoices/order_lines.go)):
by customer, then by each order's first appearance. Without `combine`, one draft per
order. With it, a customer's orders that share **currency, your reference, project,
payment terms and delivery address** share a draft, in order number order, and each of
the customer's drafts answers `separatedBy` — `currency`, `your_reference`, `project`,
`payment_terms`, `delivery_address` — naming what set it apart from the customer's
others. A draft states one place of delivery, so the address is part of the key,
normalised: each part trimmed, its inner spaces collapsed and its case folded, the
country in capitals (`addressKey`); the delivery name is not. A subscription groups as an
order does, after the customer's orders.

**A line per allocation**, at the order line's description, unit, quantity, unit price at
its **eight decimals**, discount and VAT code, naming the allocation as its one source;
docmath computes the line from the same three numbers Orders computed the allocation's
amount from, so the line's net is the allocation's, and an order invoiced in full by one
invoice nets, taxes and totals exactly what the order does. A save takes eight decimals
on a line naming an allocation, as on a settlement's. **The line keeps the allocation's
numbers**: a save (`PUT /{id}`) that carries an allocation on a line whose quantity, unit
price, discount or VAT code differ from the line that held it — judged under the draft's
lock — is **409 `line_holds_order_allocation`**, with `linePosition`, `sourceKind` and
`sourceId`; its description may change. To bill another quantity the user removes the
line, which releases the allocation, and invoices the order again. On a draft of several orders each
order's lines are opened by a **section line** — "Ordre 2210, Deres ref. PO-1", "Order
2210, your ref. PO-1" in English, "Abonnement 3001" / "Subscription 3001" for a
subscription — at 1 × 0.00 at the VAT code of the document's first line, naming no
source. A subscription's lines come period by period, each line's text its description
and its period — "Support, januar 2027".

**The header** (`headerOf`): your reference from the orders, else the customer's buyer
reference; their payment terms, else the settings' default; the order number as
`order_reference` only when the draft holds one order — none for a subscription; the delivery date the latest of
the orders', today when none has one — or, for a subscription period (delivery S), the
span of the periods as `deliveryFrom`–`deliveryTo`, which takes the orders' delivery dates in too; the delivery address only when every
order has the same complete one (a first line, a city and a two-letter country); and the
project when the orders carry one.

**The held row** (`line_sources`): kind `orders.allocation`, the allocation's id and
revision, `source_subkind` `order_line` (or `subscription_period`), its order's project
when Orders answers one — Orders names it only while Projects is composed — and none
otherwise, its quantity and exact amount, its currency, its date the order's delivery
date or the day the draft was made, no metering point, and `period_from` only for a
subscription period. Migration `00122_invoices_order_sources.sql` relaxes
`ck_line_sources_project`, `ck_line_sources_subkind` and `ck_line_sources_point` for the
kind, naming no other schema.

### Releases

**This module owns the cleanup of the allocations it took.** An allocation a draft no
longer holds goes back to Orders **after the transaction that let go of it has
committed** (`releaseOrderAllocations`): a deleted draft's (`DELETE /{id}`, which reads
them under the draft's lock), a save's dropped ones (`PUT /{id}`, named in
`releasedSources`), and a wizard's that failed after `Allocate`. The call is best effort,
on a context the request's end does not cancel, and logged when it fails; a customer's
anonymisation, which deletes the customer's drafts inside its own transaction, makes
none. What those leave, the ledger and its reconcile give back.

**The ledger** — `invoices.order_allocations_taken` (migration
`00123_invoices_order_allocation_ledger.sql`): one row per allocation `Allocate`
answered, `allocation_id` (Orders' id, opaque), `taken_at`, `run_item_id` (the billing
run item that took it, NULL for the wizard), `claimed_until` and `released_at`. It is
written at once after `Allocate` returns, on a statement of its own, before any draft is;
`released_at` is set when `ReleaseAllocations` for the row has answered; the issue that
stamps an allocation deletes its row on the issue's own transaction — Orders holds it
from there, and a credit note's release is Orders' holder's. A row released 30 days ago
is pruned.

**`invoices.allocation_reconcile`**, a worker on every installation, every 10 minutes:
it claims, in one statement, at most 5 000 rows taken **more than an hour ago**, not
released, and held by **no live line source** (`held` or `invoiced`) — each claimed for
5 minutes (`claimed_until`, `FOR UPDATE SKIP LOCKED`), so two replicas never take one
row — then calls `ReleaseAllocations` for them on the pool, and marks them released. It
holds no connection while it calls Orders, so it is safe on a pool of one; a failed call
leaves the rows to be claimed again once their claim has run out, and Orders' release is
idempotent. An allocation a draft holds is never touched, however old the draft: a
draft invoice of an order may wait as long as it likes. With Orders off a cycle does
nothing.

### Freshness and the issue

**Freshness.** `GET /{id}` of a draft holding allocations, for a caller with
`invoices:create`, reads them through `Allocations` while Orders is on, and warns
`source_not_invoiceable` for one no longer a draft and `source_changed` for one whose
revision, currency or amount moved. A refresh (`refreshSources`) drops the ones no longer
a draft and names them released.

**The issue** ([The write-back](#the-write-back)) first judges each line holding an
allocation against its held row under the issue's lock — its quantity, and its net
against the allocation's amount — and refuses **`source_changed`** with the line and the
allocation should one differ (the save refuses such a change already; this is its
defence in depth). It hands the allocations to Orders' holder last: it judges `source_already_invoiced`, `source_not_invoiceable` — released,
the order no longer confirmed or on hold, the line no longer invoiceable or its quantity
no longer open — and `source_changed` — a revision, currency or exact amount other than
the held row's — refusing the issue with the line, and otherwise stamps the order lines
invoiced and publishes `orders.sales_order.invoiced` on the issue's transaction. An
allocation's project is not judged here (Q5): `projects_unavailable` and
`source_customer_changed` apply only to work, and `source_not_selectable` not at all.

**The credit note** releases an allocation once its invoice line is returned in full —
by this note or with the ones before it ([Release on credit](#release-on-credit)); Orders'
`ReleaseInvoiced` takes its quantity off the line's invoiced, so the line is offered
again, and publishes nothing.

## Billing runs

Phase 5's delivery E
([design](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-10-24-energy-consumption-billing-design.md)
D10; the readings of the
[plan](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/plans/2026-10-27-invoices-billing-runs.md))
invoices consumption for many customers at once: a **billing run** settles, drafts and
— when asked — issues one invoice per customer with consumption due through a date, and
records per customer what it made, skipped or failed. It adds no code path of its own:
each customer goes through the **From consumption** wizard's core (`fromConsumption`,
[From consumption to a draft](#from-consumption-to-a-draft)) and, when the run issues,
the issue's (`issueDraft`, [Issuing](#issuing)) — the handlers of `POST
/from-consumption` and `POST /{id}/issue` map the same outcomes to their responses. A
worker, `invoices-billing`, carries the customers one at a time
([The billing worker](#the-billing-worker)). **Sending is not part of a run**: the
documents a run issued are sent afterwards, by the usual paths or all at once from the
run's page ([Send all](#send-all)). In the
app the pages are **Billing runs** (`/invoices/billing-runs`), under `invoices:create`
([the user guide](/en/user/invoices/#run-billing-for-every-customer)).

A run has a **source** (orders design O40): `consumption`, all of the above, or
`orders` — every customer with order lines or subscription periods due, invoiced through
the From orders wizard's core (`fromOrders`, [From orders to drafts](#from-orders-to-drafts)) one invoice
per order or, with **`combine`**, combined per customer as the wizard combines. Invoices
cannot read Orders' settings, so the run carries `combine` itself; Orders' own
`combineByDefault` is not read. What differs for orders is said in each step below.

### The two tables

Migration `00079_invoices_billing_runs.sql`, naming no other schema:

- **`invoices.billing_runs`** — `id` (from 1001), `through` (the last day a billing
  period may end on, or for orders the last delivery date an order may have), `issue`,
  `source` — `consumption` or `orders` (`ck_billing_runs_source`, migration `00122`,
  `consumption` for every run made before it) —, `combine` — true only for `orders`
  (`ck_billing_runs_combine`) —, `status` — `queued`, `running`, `done` or `cancelled`
  (`ck_billing_runs_status`) —, `customers` (how many items it was made with, ≥ 0),
  `created_by_user_id`, `created_at`, and `started_at` and `finished_at`;
  `ck_billing_runs_finished` holds `finished_at` set exactly when the run is `done` or
  `cancelled`. **`ux_billing_runs_active`**, a unique index on a constant over the rows
  `queued` or `running`, lets **one run at a time** be unfinished: two creates racing end
  in one run and a 409.
- **`invoices.billing_run_items`** — one per customer of a run (`ux_billing_run_items_customer`
  on `(run_id, customer_id)`), deleted with it: `customer_id` (opaque, as every customer
  id here), `status` — `queued`, `drafted`, `issued`, `skipped`, `failed` or
  `cancelled` —, `invoice_ids` (the documents it made, in order; more than one when the
  customer was split, [below](#the-split)), `code` and `detail`, `attempts`,
  `next_attempt_at`, `lease_id`, `lease_until` and `finished_at`.
  `ck_billing_run_items_code` holds `code` set exactly when the item is `skipped` or
  `failed`, and `ck_billing_run_items_finished` `finished_at` set exactly when it is no
  longer `queued`. `invoice_ids` carries **no foreign key**: a draft the run made may be
  deleted afterwards, and the reads answer only the documents that still exist.

**The counts are not stored.** The reads count a run's items by status in one `GROUP
BY`, so they are never out of step with the items; `customers` is only what the run was
made with.

### Making a run

`POST /billing-runs` (`permission:invoices:access+invoices:create`, and
`invoices:issue` when `issue`) takes `{source?, through?, customerIds?, issue, combine?}`.
**In order**, nothing written before the last step:

1. **The body** (400 on the field): `source` `consumption` (the default) or `orders`;
   `combine` true only with `orders` (a 400 on `combine`); `through` a date — today in
   the business time zone when absent ([The business day](#the-business-day));
   `customerIds`, when given, 1 to 5 000, each positive and none twice (`customerIds`,
   `customerIds[i]`).
2. **`issue` without `invoices:issue`** — 403.
3. **409 `consumption_unavailable`** when Energy is off (`Deps.Consumption` nil) — for
   orders, **409 `orders_unavailable`** when Orders is (`Deps.BillableOrders` nil).
4. **409 `billing_run_active`**, with `runId`, while a run is `queued` or `running`.
5. **The customers.** Named, each must be known to the customer directory, read in
   chunks of 2 000 — an unknown one is a 400 on `customerIds[i]`; without a composed
   directory the ids are taken as given. Not named, Energy's
   `DueSupplies` with **`Every`** through the start of the day after `through`, as the
   wizard's `Through` is ([The two views](#the-two-views);
   [the consumption contract](/en/reference/energy/#the-consumption-contract)): the
   distinct customers of the supplies it answers, in id order. An answer with `More`
   (more than 5 000 supplies due) is **409 `too_many_customers`** — name the customers
   instead —, and none at all **409 `no_consumption_due`**. For orders, Orders'
   `DueOrders` with `Every` until `through`: the distinct customers of the orders not
   blocked, in id order — more than 5 000 lines due is `too_many_customers`, none
   **409 `no_orders_due`**.
6. **One transaction**: the run, `queued`, and one item per customer, `queued` and due
   at once. `ux_billing_runs_active` refusing (SQLSTATE 23505) is `billing_run_active`
   too.

201 with the run. A **named** customer with nothing due still gets an item, which the
worker skips `no_consumption_due`: the run says so rather than leaving the customer out.

### The billing worker

**`invoices-billing`** runs on every installation, with no setting of its own, and
polls every **5 seconds**; a cycle carries at most **five items, one at a time**. A
claim is one conditional `UPDATE` over a `FOR UPDATE SKIP LOCKED` pick — the oldest due
`queued` item (`next_attempt_at`, then id) of a run `queued` or `running`, whose lease,
if any, has run out — taking a **10-minute lease**, so two workers — two replicas —
never carry one item (the reminder worker's shape, [The worker](#the-worker)). A run's
first claim moves it **`queued` → `running`** (`started_at`). The item is carried on a
context bounded by the lease less a minute, and every write of it names its lease: one
that changes no row — another actor moved the item — is logged at debug. After each
item, a run with no `queued` item left becomes **`done`** (`finished_at`). Energy is
read on the pool, before any transaction of the item, through the accessors in
`contractscalls.go`.

**The sweep.** Every cycle starts by ending what no claim will: a `running` run with no
`queued` item left — its last item recorded, its finish lost to a crash or a failed
write — becomes `done`, so it never refuses new runs for good; and a `queued` item of a
`cancelled` run whose lease has run out — its claim never recorded an outcome — becomes
`cancelled`. **A panic** while an item is carried is an error like any other: it counts
an attempt. **A shutdown** while an item is carried puts it back due at once, its lease
cleared and no attempt counted. A crash in the instant between the wizard's commit and
the write that lists the new draft on the item (`invoice_ids`) leaves a draft the item
does not list; its settlements are then held, and the next attempt leaves them out.

**The actor** (design reading on the record 10). The item's context carries **the run's
creator** as its principal (`contracts.WithPrincipal` with the creator's id and nothing
else), so everything the code path stamps with its caller is the creator's: the draft's
`created_by_user_id`, the issue's `issued_by_user_id`, the invoiced-work holders'
`IssuedBy` and the issuer's name. The run does not judge the creator's permissions
again: they were judged when the run was made.

### An item, in order

An item of a run of **orders** (`billOrders`): Orders off is `skipped`
`orders_unavailable`; then the allocations **an earlier attempt of this item** took
(the ledger's rows naming the item) and no live line source holds — an attempt that
ended between `Allocate` and its drafts — are released and marked so, a failure being an
error, retried; then `DueOrders` for the customer until `through` — a draft
allocation's quantity is not offered again, so the documents an earlier attempt made are
not drafted twice but carried on (when the run issues, their drafts are issued first);
more than 5 000 lines is `skipped` `too_many_sources`. An order in another currency than
the settings' is left out and named in the item's `detail` — *Orders 2212 (EUR) are in
another currency than NOK and were left out (currency_not_supported).* — on a `drafted` or
`issued` item too. Nothing left and nothing made before is `skipped`:
**`currency_not_supported`** when only such orders were due;
**`orders_held_by_drafts`** when a draft of the customer holds an order allocation —
what is left is on drafts already; else `no_orders_due`. Every line of every other order
not blocked is invoiced in full — and every subscription's periods due through
`through` — by `fromOrders` with the run's `combine` — its
allocations recorded in the ledger under the item —, each draft recorded on the item at
once and — when the run issues — issued by `issueDraft` for today. A wizard refusal skips the
item with its code, an issue refusal fails it, an error is retried as below. A run of
orders has no split: the wizard's grouping decides the documents, and a group past 500
lines is `too_many_lines`. A run of **consumption**:

1. **Energy off** — `skipped` `consumption_unavailable`.
2. **`Settle`** for the customer through the start of the day after `through`. The
   settlements a live document of this module already holds are left out: the run bills
   what is not being invoiced yet — and the documents an earlier attempt of this item
   made are among those. An answer with `More` (more than 5 000 settlements) —
   `skipped` `too_many_sources`. Nothing left and no document of an earlier attempt
   still there — `skipped` `no_consumption_due`. When the run issues, the drafts an
   earlier attempt made are issued first; a refusal there fails the item.
3. **The split** ([below](#the-split)) into one or more documents.
4. **Per document**, in turn: `fromConsumption` with the customer, `through` and the
   document's `settlementIds` — so the wizard judges every settlement by name: a blocked
   one is its `settlement_blocked`, one of a yearly supply of a person its
   `cadence_not_allowed`, rather than left out as the wizard leaves them without ids.
   The new draft's id is added to the item's `invoice_ids` at once. Then, when the run
   issues, `issueDraft` on it, with no issue date — today.
5. **The outcome.**
   - Every document made and, when the run issues, issued — **`drafted`** or
     **`issued`**.
   - **A wizard refusal** (its 409 or 400) — **`skipped`** with its code; a 400 is
     `invalid_request`, its field errors in the detail. When the refusal names a
     settlement the detail names its **metering point**, "Metering point
     <GSRN>: …".
   - **An issue refusal** — **`failed`** with its code, `storage_unavailable` included;
     the draft stays, listed on the item.
   - After a refusal no later document of the customer is tried; the documents made
     before it stay, listed.
6. **An error** — not a refusal: the energy read, the database — counts an attempt and
   puts the item back, `queued`, due after **1 minute**, then **2**, its lease cleared;
   the **third** error fails it, code **`billing_error`**, a fixed detail, the error
   itself logged. Nothing refused is retried.

### The split

One document holds at most 500 lines (`too_many_lines`), and a customer with many
metering points may have more. The run therefore takes the settlements in the wizard's
order (GSRN, period, kind, id; [The lines of a settlement](#the-lines-of-a-settlement)),
groups them **by metering point** and packs the points, one after another, into
documents of **at most 500 lines** — a settlement counted as one line per line Energy
gave it, at least one, the most `energyLines` makes of it. A point is never divided:
one whose settlements alone exceed 500 lines is a document of its own, which the wizard
refuses `too_many_lines`, and the item is `skipped` with it.

### Cancel

`POST /billing-runs/{id}/cancel` (`permission:invoices:access+invoices:create`): a run
`queued` or `running` becomes **`cancelled`** (`finished_at` now), and so do its
`queued` items no live lease holds. An item the worker is carrying finishes and records
its outcome — or, when it ends in an error, is `cancelled` rather than retried. The documents already made stay as they are. 404 for an unknown run; 409
**`billing_run_finished`** for one `done` or `cancelled` already. 200 with the run.

### The reads

Both `permission:invoices:access`.

- **`GET /billing-runs`** — the runs, newest first, paged (25, at most 100), each with
  `id`, `through`, `issue`, `status`, `customers`, `createdByUserId`, `createdAt`,
  `startedAt` and `finishedAt` when set, and `counts`, its items counted by status.
- **`GET /billing-runs/{id}`** — the run and one page of its items in the order they
  were made, of one `status` when the query names one (a 400 for a status that is none
  of the six). Each item: `id`, `customerId`, `customerName` — from the customer
  directory, absent when the directory is off or does not know the customer —,
  `status`, `invoices` — the documents it made **that still exist**, each `invoiceId`,
  `number` once issued and `status`; a draft deleted since is not listed —, `code` and
  `detail` on `skipped` and `failed`, `attempts` and `finishedAt`. 404 for an unknown
  run.

Out of scope and named (design D12): sending after a run ("send all"), a run on a
schedule of its own, and running a failed item again by hand — a new run naming the
customer does it.

### Live updates

The billing runs list and a run's page, and a Send all's page and a run's Sending card,
update by themselves through the platform's
[live updates](/en/contributing/platform-packages/#live-updates). The module registers two
topics through `Module.LiveTopics` (`internal/invoices/live.go`). Events carry the run's or
the batch's id only; a screen that hears one refetches through the ordinary endpoints, which check the
permission as they always do.

| Topic | Authorised by | Events | Presence |
| --- | --- | --- | --- |
| `invoices.billing-runs` | `invoices:access`, as both `GET`s of the runs | `run.changed`, with the run's id, or without one after the worker's sweeps | not allowed |
| `invoices.send-batches` | `invoices:access`, as both `GET`s of the batches | `batch.changed`, with the batch's id ([Send all](#send-all)) | not allowed |

Neither topic has a key: any key is `forbidden`. `invoices.send-batches` is notified by
the enqueue and by a posted confirmation, on the transaction that writes, and by the
`invoices-send` worker on the pool: each job's outcome or retry at most once a second per
batch, and always the batch's end, by the write that ended it or the sweep. Where the module
notifies the billing runs' topic:

- the API, on the transaction that writes: a run made with its items, and a cancel with its
  items;
- the worker (`billing_worker.go`), on the pool: the run started, each item's outcome
  (completed, failed, rescheduled or released), the run finished, and the two sweeps that end a
  stranded run or cancel abandoned items (one event without an id).

A state change always notifies: an item's completion or failure, and the run's end, which is
told whether this call finished it or it was cancelled while the item was carried. The start, a
retry and a release notify **at most once a second** per run, from the worker's own memory, and
an event held back inside that second is sent when it ends; the memory of a run is dropped when
it ends. Recording a document an item made
(`AddBillingRunItemInvoice`) notifies nothing: the item's completion does. The scan test
`TestLive_EveryWriteIsHeard` keeps the list honest.

The pages refetch on an event for their run (the list on any) and poll every 5 s
(`BILLING_RUN_POLL_MS`) **only while the topic is not live**, while a run is at work.

## Issuing

`POST /invoices/{id}/issue` runs one READ COMMITTED transaction in a fixed order:
lock the document, share the settings row, allocate the number, and only then check
every rule — the counter row is what serialises two issues, so every check that
depends on other documents runs after it; then, for an invoice that bills work, the
holders mark it invoiced ([The write-back](#the-write-back)), and for a credit note that
returns a line of work in full they take its stamps back ([Release on
credit](#release-on-credit)); then the lines' snapshots,
the VAT rows and the document are written. The directories — the customer's billing
profile, and for work the projects and the issuer's name — are read before the
transaction and the object store is used after it; none is ever called under a lock. The
lock order is always document → settings → counter → original → the source modules'
rows (Projects, Expenses, Time, then Energy's settlements), and nothing takes them in another order — a
settlement's deducted invoices are read after the counter and never locked, and its save
and its credit note's creation lock only the draft and the original ([A-konto and the
final settlement](#a-konto-and-the-final-settlement)): `PUT /settings` takes only the settings row, the rate operations the
settings row and then the VAT code, `PUT /vat-codes/{id}` only the code, a payment's
registration or removal only its invoice, a send's delivery row only its document,
`FOR SHARE`, and the send as EHF its document `FOR UPDATE` and then the access-point
credentials row `FOR SHARE`, which `PUT` and `DELETE /settings/access-point` lock `FOR
UPDATE` alone; the EHF workers lock no document; no issue locks a code. The merge holder locks the documents it re-points
**newest first** before it writes them: a credit note's issue holds the credit note and
then locks its older original, and an UPDATE alone could lock the original first, a
deadlock. This is the module's one lock invariant, and every multi-row lock inside it
keeps to it: **take locks in descending id**, which is the same rule as "a credit note is
always newer — holds a higher id — than the original it credits", stated twice; any
future path that locks more than one row of `invoices.invoices` at once must keep both
true.

**The receivables' lock order** (phase 4, design D18) keeps that invariant and adds one
rule: **own row first, then invoices in descending id, never the reverse.** Every new
path takes its row locks through one helper each, which reports them to a lock-order
seam its tests pin.

| Path | Locks, in order |
| --- | --- |
| a bank import | the file's account rows, in account order (`FOR SHARE`), then the inserts |
| an account's format change | the account row alone |
| a bank match | the line `FOR NO KEY UPDATE`, then its invoice (a deadline-met waiver inserted) |
| the queue's apply and handle-reversal | the line, then its invoices — those it names and those its payments were registered against — in descending id |
| dismiss, confirm-duplicate | the line, then — when its payments or charge payments were registered against any — those invoices in descending id, to judge its note after an erase |
| treat-as-distinct, reopen | the line alone |
| a charge payment, a waiver, a manual delivery and its removal | the invoice alone (the children's insert triggers share it) |
| a hold, a lift, a hand-off and its withdrawal | the invoice, then its letters (withdrawn), and on a barring lift the waivers inserted |
| a reminder run's item | the invoice, then the letter inserted |
| the reminder worker's dispatch | the invoice, then its letter |
| a print batch's letter | its own batch `FOR SHARE`, then the invoice, then the letter, then the collection rates of its day `FOR SHARE` |
| a batch posted | the batch `FOR NO KEY UPDATE`, then its letters' invoices in descending id, then the letters |
| a batch reprinted | the batch `FOR NO KEY UPDATE`, then its printed letters — no invoice ([Paper and posting](#paper-and-posting)) |
| a collection rate's delete | the rate row alone |
| a letter's withdraw or retry | the letter alone |
| a policy `PUT` | the customer's documents `FOR SHARE`, newest first, then the policy row; the merge: the documents, then the policy rows by customer id |
| a payment attempt's create | the invoice, then the payment credentials `FOR SHARE`, then the attempt inserted; Vipps' answer is recorded in a second transaction under the attempt alone (`FOR NO KEY UPDATE`) |
| the payments worker's claim | one statement, the attempt `FOR NO KEY UPDATE SKIP LOCKED` for that statement alone — outside the helpers and the seam |
| the capture decision, the capture's count before its first call, the registration | the attempt `FOR NO KEY UPDATE`, then its invoice |
| the worker's other writes: authorized, ended, a later capture's count, unknown, failed, cancelled, released, a refund recorded, rescheduled | the attempt alone |
| an abandon | its lease, one statement as the claim's; its write the attempt alone `FOR NO KEY UPDATE`; when Vipps shows money captured, the registration's attempt and then its invoice |
| a pay link made at issue or on demand | the invoice (the link inserted; its trigger shares the invoice) |
| a pay link's revoke | the invoice, then the link `FOR NO KEY UPDATE` |
| a quick invoice's merge follow-up (`RepointQuickInvoice`) | the document alone `FOR UPDATE`, in a transaction of its own after the issue's commit |
| the issue and the quick invoice | the document (locked, or inserted and so held), settings `FOR SHARE`, the counter, as above; a pay link, a manual delivery and the quick invoice's request inserted |
| an on-site request | the invoice, then the payment credentials `FOR SHARE`, then the attempt inserted — an attempt's create |
| a cancel, a release, an on-site request's cancel | the attempt alone |
| an abandon's hand-back to the worker (`UnparkAttempt`: a create Vipps knows, a release made in the portal) | the attempt alone, one statement on the pool |
| a refusal of the keys recorded or cleared (`MarkPaymentCredentialsRejected`, `ClearPaymentCredentialsRejected`) | the credentials row alone, one statement on the pool, for the version the provider was built from |
| a credentials `PUT` or `DELETE` | the credentials row `FOR UPDATE` alone, the live attempts counted under it |
| a payment-settings `PUT` | its row `FOR UPDATE` alone |
| a day's reconciliation | none: an insert |
| the erase | the person's documents `FOR UPDATE`, newest first, then their letters, then their children's notes, then the resolved bank lines (below), then their live pay links `FOR NO KEY UPDATE` in id order — the revoke's order, the invoice before the link; no attempt |

**No path locks an invoice and then a bank line, an account row, a print batch or a
payment attempt**, nor an attempt and then the credentials row: an attempt's create
takes the invoice and the credentials before the attempt exists, and every later write
of the attempt takes it first and then, at most, its invoice — so an invoice-then-attempt
order never meets the capture's attempt-then-invoice order. The pay link is the one row
taken after an invoice, by the revoke and the erase alike, and nothing takes a link and
then an invoice. So
the own-row-first orders cannot cycle with each other or with the invoice-only and
descending paths of payments and credit notes. **The one named exception is the
erase** ([Retention and personal data](#retention-and-personal-data)): holding the
person's documents, it blanks the `resolution_note` of the bank lines linked to their
payments — but only **`resolved`** lines with a **non-empty** note. No path locks a
resolved line before an invoice — `apply` and `handle-reversal` lock `exception` lines,
`dismiss` and `confirm-duplicate` lock an `exception` or `duplicate` line and then the
invoices its payments were registered against, `reopen` locks its line alone; the line
any of them holds is never `resolved` while it takes an invoice lock, since it resolves
the line only after — and the erase's statement skips, without waiting, a line that is
not resolved, so the documents-then-line order can never meet a line-then-invoice order
on the same line. Its blanking of the lines' event notes locks only event rows, which
nothing else locks — the queue only inserts them — and no line row. Likewise its recipient blanking touches only a letter whose
recipient is not blank already, so it never waits on a printed paper letter a reprint
holds without its invoice. A removal of an imported payment locks only the invoice and
never writes its line. Every directory read, object-store call and SMTP send is made
outside any transaction, read-only snapshots included.

The checks, each a 409 that rolls the number back: `seller_incomplete`, `no_lines`,
`delivery_date_missing`, `issue_date_not_allowed` (with `allowedIssueDates`); for an
invoice the customer gates, `buyer_incomplete`, `vat_code_inactive` and
`vat_code_not_valid` (with `linePosition`), `vat_not_registered` (a seller outside the
register issues only O lines), `category_o_not_allowed` (a registered seller issues no O
line), `reverse_charge_needs_org_number`, `buyer_org_number_required` ([the 2028 buyer
rule](#the-2028-buyer-rule), invoices and credit notes alike), `vat_codes_ambiguous` and, under a KID agreement,
`kid_length_exceeded` (the allocated number no longer fits a shortened agreement), and for
a final settlement `deduction_exceeds_invoice` (with `linePosition`) and
`invoice_total_not_positive` (also for an invoice whose energy correction lines take it to zero or below) — a deduction line is exempt from the two VAT code checks,
taxed at its a-konto's snapshot; for a credit note
`invoice_written_off` (a write-off of its original stands, read right after the original's
lock), `credit_exceeds_line` (with `linePosition`), `credit_exceeds_invoice`,
`credit_total_negative` (its gross below zero) and `invoice_deducted` (an a-konto credited
past what a settlement left of it); last, for an
invoice that bills work, `invoice_changed` (its work changed since the reads before the
transaction), `source_not_selectable` and a holder's `source_already_invoiced`,
`source_not_invoiceable` or `source_changed` (each with `linePosition`, `sourceKind` and
`sourceId`). Before the transaction: `invoice_issued`, for work `projects_unavailable` and
`source_customer_changed` (with the source), and 503 `storage_unavailable` when no object
store is configured — an issued number whose PDF could never be stored is not allowed to exist.
A Norwegian business's organisation number reaches the buyer snapshot only from this
release on: before it, the snapshot compared the directory's lowercase country
case-sensitively, so a document issued to one then carries `buyer_foreign_id` `no…`
instead — snapshots are immutable, so credit and re-issue one where it matters
([upgrading](https://github.com/vantigo-io/vantigo/blob/main/deploy/compose/README.md#upgrading)).
A merge that re-points the draft between the directory read and the lock is
`invoice_changed`.

### The quick invoice

For a job finished on site, `POST /invoices/quick` (`invoices:create` **and**
`invoices:issue`, the rule `permission:invoices:access+invoices:create+invoices:issue`)
creates an invoice and issues it **in one transaction** (payments and reminders design
D17). The body is `{customerId, lines, deliveryDate?, paymentTermsDays?, yourReference?,
note?, payOnSite?, requestId?}`, one to ten lines of `{description, quantity, unit?, unitPrice,
discountPercent?, vatCodeId}`, every field by a draft's rules ([Drafts](#drafts)); the
delivery date is today's business day when omitted, and the terms and the reference fall back
to the billing profile's and then the settings' as a create's do.

**The request id.** `requestId`, a UUID the client makes, makes the request safe to send
again after a lost answer. A request whose `requestId` is kept already is answered before
anything else is read: **200** with the invoice the first request issued — read as it
stands now, nothing run again, no payment request made again — when the body is the same
(compared by the SHA-256 of the body as decoded), and 409 **`request_id_reused`** when it
is not, naming in `invoiceId` the invoice the id already issued — so a client that lost
the first answer leads to that invoice rather than issuing a second. The id is kept in `invoices.quick_requests` (the id, the invoice, the body's hash,
when; never changed), inserted in the transaction right after the draft: a second request
with the same id waits on that key, holding only its own uncommitted draft, and finds it
taken once the first commits — rolled back, it answers the first's invoice. A request
that is refused keeps no id, so the id may come again with the body corrected.

Before the transaction, in order: the body (a 400 naming the field; `lines` when there
are none or more than ten); 503 `storage_unavailable` without an object store; the
billing profile and the customer gates (409 `customer_merged`, `customer_archived`,
`customer_blocked`, `customer_missing`); the VAT codes on the delivery date and the
document's bound (a 400). Then one transaction:

1. inserts the draft and its lines, as a create does — the row the transaction now holds —
   and the `requestId` when there is one, so the lock order is **the document, the request
   id's key, the settings row `FOR SHARE`, the counter**;
2. issues it with the issue's own body (`issueLocked`, which `POST /{id}/issue` runs
   after its `LockInvoice`): the settings, the number, every check of
   [Issuing](#issuing) — `seller_incomplete`, `issue_date_not_allowed`,
   `buyer_incomplete`, the VAT checks, `kid_length_exceeded` — and the writes;
3. records a **manual delivery `handed_over`** on the issue date, by the caller
   ([The delivery fact](#the-delivery-fact)), since the invoice was handed over on site.

**Any refusal rolls everything back**: no draft is left behind and no number is taken.

**A merge in the window.** The billing profile is read before the transaction, and a
merge's `RepointCustomer` cannot see a document that has not committed, so a merge that
commits while the quick invoice's transaction is open would leave the issued invoice on
the customer merged away. After its commit the quick invoice reads the profile again,
outside any lock, follows `mergedInto` to the survivor and, when it moved, gives the
document the survivor's id under the document's own `FOR UPDATE`, in a transaction of
its own — exactly the re-point's write for an issued document: the customer id alone, the
buyer snapshot as issued, logged at info with the invoice and both customers. The answer names the survivor. This re-read and the PDF's store run after the commit without the request's cancellation, so a client that hangs up then leaves neither undone. A merge that has still not
committed when the profile is read again is not seen, as with an ordinary issue racing
the same merge. **An erase in the window** refuses nothing: the erase keeps issued
documents and cannot see the uncommitted draft, and the manual delivery's parent trigger
blanks its note rather than refusing it; the invoice stays as every issued document of an
anonymised customer does.

**The clock** is read once before the transaction, for the draft's defaults — its
delivery day and `created_at` — and once in the issue's body after the counter, as the
issue does: a quick invoice that waits there across midnight is delivered the day it
began and issued, and handed over, the day it is issued.

The PDF is stored after the commit, as an issue's is. The answer is 201
`{invoice, paymentRequestError?}`: the issued invoice, an ordinary invoice in the
ordinary series with terms and a due date like any other; a replay is 200 with the same
`invoice` and no `paymentRequestError`. `payOnSite: true` asks for a
Vipps payment on site once the invoice is committed, through the on-site request's own
path ([Paid on site — kontantsalg](#paid-on-site--kontantsalg)), with a clock read of its
own: the answer carries `paymentRequest` (`{attemptId, reference, qrSvg, expiresAt}`), or
`paymentRequestError` — the refusal the request met, `on_site_payments_unavailable`,
`buyer_identity_missing`, `provider_failed` and the rest, or a codeless 500-status problem
when it failed unexpectedly (logged) — and the invoice is issued either way. Only the
request that issues the invoice makes one: **a replay never makes a second request**; it
answers the invoice's live on-site request — read, never made, with `qrSvg` while the
customer has not answered — as `paymentRequest`, so a client that lost the first answer
shows the same QR again, or else cancels it and makes a new one on the invoice. It gets a pay link at
issue only when on-site payment is available; otherwise the e-mail send makes one
([Pay links](#pay-links)). A quick invoice paid later —
by KID through the bank, or by a pay link once the tradesperson has left — is a **credit
sale**; paid on site with Vipps it is kontantsalg, which Invoices offers only as a
kontantfaktura ([Paid on site — kontantsalg](#paid-on-site--kontantsalg)). Meta answers
`capabilities.canQuickInvoice`, `invoices:create` and `invoices:issue` both.

#### Paid on site — kontantsalg

A sale paid at handover is **kontantsalg** whatever document it carries: Vipps at
delivery is "kontanter" (bokføringsforskriften § 5-3-1 c; Skattedirektoratet's statement
of 29.06.2017), so a quick invoice paid on site does not become a credit sale by being an
invoice (payments and reminders design D17, research R4 §9). Kontantsalg must be
registered in a declared kassasystem (bokføringsloven § 10 a) unless an exemption fits,
and the one that fits a business invoicing identified customers is the **kontantfaktura**
(§ 5-4-1 tredje ledd), which Skattedirektoratet reads narrowly (07.01.2019): for a
business that ordinarily sells on credit to identified customers, never for retail or
counter sales, with a full delkapittel 5-1 invoice naming the buyer by address or
organisation number for every such sale, whatever the amount. Skatteetaten makes the
same condition **the supplier's**: software on which a cash sale can be registered
without the buyer's name and address is a kassasystem. So Invoices offers on-site
payment only through one request, and holds it to five hard rules that no setting
relaxes, each enforced by the server:

1. **On-site payment is available.** `paymentsAvailable`'s on-site answer — the
   `INVOICES_VIPPS_ENABLED` switch, Vipps credentials stored and not refused, and the
   payment settings' `on_site_payments_enabled` — never the setting alone; the setting is
   turned on only with the kontantsalg acknowledgement (a 400 without it, and
   `ck_payment_settings_on_site` in the database). Judged on the pool before any provider
   is built and again under the invoice's lock: 409 `on_site_payments_unavailable`.
2. **The buyer is identified before any payment starts**, on an **issued invoice**
   only: 409 `credit_note_no_payments` and `invoice_draft`; then, on the stored snapshot
   under the lock, a non-empty `buyer_name` and `buyerComplete` (an organisation number,
   or line 1, city and country, and the postal code for NO) and the customer not in
   `invoices.erased_customers` — an anonymisation blanks the snapshot after the issue —
   else 409 `buyer_identity_missing`. The quick invoice requires `customerId`, and no
   operation of the contract takes a payment without an issued invoice: **there is no
   anonymous, "kontantkunde" or receipt-only path**. What it cannot check is that the
   name and address are true; the acknowledgement puts that on the user.
3. **One payment, one invoice.** The request takes no amount: the attempt is always the
   invoice's **whole open amount**. One live on-site attempt per invoice
   (`ux_payment_attempts_on_site_live`: `creating`, `created`, `authorized`, `capturing`,
   `capture_unknown`) — judged under the lock, 409 `payment_request_active` naming the
   live attempt in `attemptId`, with the index as the last word (a unique violation on
   it is answered the same). A create the payments worker gave up on (`creating` or
   `created`, never polled again) holds the invoice too, and the refusal says a manager
   must abandon it first ([Abandon](#abandon)).
4. **The notice.** On-site payment is off until an `invoices:manage` holder turns it on
   with the kontantsalg acknowledgement, recorded with who and when
   ([Credentials and payment settings](#credentials-and-payment-settings)); the settings
   card shows its text in full.
5. **The time of every payment, a daily list and its reconciliation**
   ([The day's Vipps payments](#the-days-vipps-payments)).

What remains **advisory**: a user can open the issued PDF — which prints the pay link's
QR for a customer at home — and hold it up on site; Invoices cannot prevent that, and the
notice says that showing the pay link or its QR on site is the same kontantsalg. The app
shows no pay link or QR on screen unless on-site payment is enabled ([Pay
links](#pay-links)). On-site payment is not limited to business buyers.

**The request.** `POST /{id}/payment-requests` (`invoices:issue`) `{flow: "on_site"}`
(400 for any other flow): on-site availability on the pool, then an attempt's create
([Payment attempts](#payment-attempts)) — one transaction locks the invoice and judges,
in order, `on_site_payments_unavailable`, `credit_note_no_payments`, `invoice_draft`,
`buyer_identity_missing`, `payment_request_active`, then the facts every flow shares
(`invoice_settled`, `invoice_fully_credited`, `invoice_handed_off`,
`payment_in_progress`, `amount_out_of_range`, `too_many_attempts`), shares the
credentials row and compares its version (a retryable 503 `payments_unavailable`), and
inserts the attempt `creating` with `flow = on_site`, `created_by_user_id` the caller and
its idempotency keys; after the commit, outside any lock and on a context the request's
cancellation does not reach (bounded at 45 seconds, for both flows — a tablet that hangs
up mid-call does not cut the create short), Vipps is asked for a QR
(`userFlow: QR`, `customerInteraction: CUSTOMER_PRESENT`, `qrFormat: TEXT/TARGETURL`) and
the code of the target URL it answers is rendered by the server (`payments/qrsvg`) —
never an image fetched from Vipps. The target URL is kept in the attempt's `redirect_url`
(never logged or answered as a URL; NULL, never empty, when Vipps answered none). 201
`{attemptId, reference, qrSvg, expiresAt}`; the
client shows `qrSvg` only as `<img src="data:image/svg+xml;base64,…">`, never inlined,
and never prints it. A definitive refusal fails the attempt (502 `provider_failed`, and
a new request may follow); an unknown outcome — no answer, or a QR whose reference or key
Vipps says is in use (4150, 4020), which is never read back because a read's
`redirectUrl` is not promised to be the QR's target — is 502 `provider_failed` too and
leaves the attempt `creating` for the payments worker, holding the invoice's one request
until it ends or is abandoned.

`GET /{id}/payment-requests/{attemptId}` (`invoices:issue`) answers `{state, qrSvg?,
capturedAt?}` from the database only — the tablet polls it every two seconds; `qrSvg` is
the same QR rendered again from the kept target while the request is `created`, so a
tablet whose 201 was lost shows it again — the recovery is that, or a cancel and a new
request; 404 unless the attempt is an on-site attempt of that invoice. `POST
/{id}/payment-requests/{attemptId}/cancel` (`invoices:issue`) locks the attempt alone: a
`created` request moves to `cancelling`, due at once, and the payments worker cancels it
at Vipps — releasing anything the customer approved meanwhile — and records it
`cancelled`; a request already over is answered as it stands; one Vipps has not confirmed
yet (`creating`; a parked one's refusal says a manager abandons it) or that the customer approved (`authorized`, `capturing`,
`capture_unknown`, `captured`, `capture_failed`) is refused 409 `payment_request_active`.

## Foreign currency

NOK is the functional currency (design I17–I28; [plan](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/plans/2026-11-18-invoices-phase6-c-plan.md)).
`invoices.settings.currencies` (`char(3)[]`, `ck_settings_currencies`: no NOK) lists the
currencies a document may be in, each one Norges Bank publishes (`nbCurrencies`; its
indices I44 and TWI and the SDR are left out); `defaultCurrency` stays NOK (400 *NOK is
the functional currency*).

**Rates.** `invoices.exchange_rates(currency, rate_date, rate numeric(18,10), source,
fetched_at, entered_by_user_id)`, primary key (currency, rate_date): NOK per one unit, to
ten decimals, so a currency worth little — VND, IDR — loses less than 0.0001 % (the
document's `exchange_rate` is `numeric(18,10)` too);
`source` `norges_bank` or `manual` (`ck_exchange_rates_actor`: a user exactly on a manual
row). A manual row replaces a fetched row of its day and is never overwritten by a fetch
— the upsert's `ON CONFLICT … WHERE source = 'norges_bank'` and
`refuse_exchange_rate_overwrite`, which also refuses deleting a fetched row. A day's rate
(`resolveRate`) is the latest row on or before it and at most 7 days before. Each write
publishes `invoices.exchange_rate.fetched` (`currency`, `day`, `source`).

**The fetch.** `GET {INVOICES_RATES_URL}/EXR/B.{CUR+CUR}.NOK.SP?format=sdmx-json&startPeriod&endPeriod&locale=en`
through netguard, no redirects, 20 s, 1 MiB. The SDMX-JSON is read by its own structure:
a series' BASE_CUR index resolves through `structure.dimensions.series` (Norges Bank
answers another order than the request's), the value (a string) is divided by
10^UNIT_MULT resolved through the attribute's `values[i].id` (JPY, SEK and DKK are per
100), rounded to ten decimals; `detail=dataonly` is never sent. A 404 with the
`errors[0].code` 404 body is no data. Other outcomes are `disallowed_address`,
`unreachable`, `unreadable`, `too_large`, `answered_redirect`, `answered_<status>`, kept on
`invoices.rate_fetches.last_error`.

**The worker `invoices-rates`**, every 15 minutes while `INVOICES_RATES_ENABLED`: a
currency is due when not fetched since the latest business day's 16:30 in the business
time zone, or fetched since without that day's rate and not asked for an hour. Each
currency's `rate_fetches` row is claimed with a five-minute lease (`FOR NO KEY UPDATE SKIP
LOCKED`, one statement), Norges Bank is asked with no transaction open, and a short
transaction per currency upserts the rows (from a week before the newest fetched day, else
30 days back) and releases the lease. It holds no connection across the call and runs on
a pool of one. `POST /invoices/exchange-rates/fetch` (`invoices:manage`, 10 per 10
minutes) runs one cycle at once. `GET /invoices/exchange-rates` (`invoices:access`),
`PUT` and `DELETE /invoices/exchange-rates/{currency}/{day}` (`invoices:manage`; a manual
rate of any currency Norges Bank publishes — so one can be entered before the currency is
turned on — never a future day; DELETE of a fetched row 409 `exchange_rate_fetched`; DELETE
of a manual row fetches that day from Norges Bank again at once, after the transaction, so
the day is not left without a rate). The three writes are `x-vantigo-api: never`: an API
key may read the rates, never set them.

**The contract** `contracts.ExchangeRates.Rate(ctx, currency, day)` takes the day in the
business time zone (`holidays.DayIn`), so another module asking for a timestamp's rate
gets that business day's, not UTC's.

**Turning a currency on** (`PUT /settings` with `currencies`) fetches its last 30 days
before the transaction, then under the settings lock refuses 409 `iban_required` (IBAN or
BIC empty) and 409 `exchange_rate_missing` (with `currency`) without a rate within 7 days
of today. Turning one off is allowed; open drafts stay issuable.

**The draft** takes the request's `currency`, else the billing profile's when enabled,
else NOK (400 *This currency is not turned on in the settings*);
`customer_currency_differs` warns when the profile's differs. A draft holding sources or
deduction lines keeps its currency. `exchangeRate`/`exchangeRateDate` set an agreed rate
(source `manual`); a `PUT` that leaves `exchangeRate` out keeps a stored agreed rate of the
same currency, and only `useNorgesBankRate: true` drops it; without one each save stores
Norges Bank's rate of today (source `norges_bank`), or 1 with no date and the warning
`exchange_rate_missing`.
`ck_invoices_exchange_rate_source`: `nok` exactly for NOK, and NOK's rate is 1. Work,
consumption and the quick invoice stay NOK; orders in an enabled currency are invoiced, a
draft per currency (`currency_not_enabled` otherwise, in the due list, the wizard and a
billing run's item).

**The issue** (`issueRate`, under the issue's lock): a credit note keeps its original's
rate and date; an invoice in currency is refused `iban_required` and, with an automatic
rate, `exchange_rate_missing` when none is found within 7 days before the issue date —
otherwise the rate is resolved again for the issue date; an agreed one stands.
`IssueDocument` writes the rate, its date and its source — `manual` when the rate resolved
for the day is one a manager entered in place of Norges Bank's, so the PDF prints *avtalt
kurs* and the CSV `manual`. Per VAT row `BaseNOK =
round(base × rate)` and `VATNOK = round(VAT × rate)` (`vat_summaries.taxable_amount_nok`,
`vat_amount_nok`); each line's `line_net_nok = round(net × rate)` with its row's remainder
on the row's largest line (`docmath.NetsNOK`). **The receivable in NOK** is Σ BaseNOK +
Σ VATNOK (`invoices.document_nok()`), never round(gross × rate). A final credit note
squares the NOK base as it squares the NOK VAT. NULL snapshots are documents issued
before this — every one NOK — read as their currency figures. No pay link is made off NOK;
`POST …/pay-link` and a Vipps attempt refuse 409 `currency_not_nok`, and so does `POST …/send-efaktura`: eFaktura and AvtaleGiro carry NOK only, so the claim sweep (`RequestSettledClaimsCancel`) reads NOK invoices alone.

**The EHF** off NOK writes `cbc:TaxCurrencyCode` NOK after `DocumentCurrencyCode` and a
second `cac:TaxTotal` with only `cbc:TaxAmount currencyID="NOK"` (`vat_total_nok`) after
the one with subtotals; PaymentMeans 30 pays the IBAN with the BIC whatever the buyer's
country. The pre-check adds `PEPPOL-EN16931-R005` (the tax currency is not the document's)
and `tax_total_nok` (exactly two totals with a tax currency, the second without
subtotals, in it and equal to the VAT in NOK; one without). NOK goldens are unchanged;
`invoice-eur.xml`, `credit-note-eur.xml` and the invalid
`tax-currency-equals-document.xml` pass the oracle.

**Payments** (design I24, reading 5). A payment's `amount` is in the invoice's currency and
`amount_nok` is what arrived; `payments.exchange_difference_nok` (0 for NOK,
`ck_payments_exchange_difference`) is `amount_nok` less the NOK receivable it cleared:
`round(amount × rate)` while the invoice stays open, and on the movement that brings the
currency open amount to zero the NOK receivable still open (`invoices.open_nok()`: the
document's NOK, less its credit notes', less the live payments' `amount_nok −
exchange_difference_nok`, less the standing write-off's `amount_nok`, plus the NOK moved),
so `open_nok()` reaches exactly 0. A partial movement never clears more than the NOK still
open. **A credit note that closes** an invoice in currency — bringing what is open in the
currency to zero while øre are left in NOK — writes that rest to
`invoices.exchange_differences` (`invoice_id`, `document_id` the credit note, unique,
`difference_day`, `amount_nok` ≠ 0; immutable), a journal fact `exchange_difference` whose
`exchange_difference_nok` is the rest turned (a loss when NOK was left), and `open_nok()`
subtracts it; the credit note's own VAT figures are never bent. **A recovery** of a
written-off invoice in currency clears its share of the write-off's NOK — the write-off's
`amount_nok` × what the live recoveries will have recovered ÷ its `amount`, less what the
earlier ones cleared, the recovery reaching the whole amount taking the rest — and what
arrived beyond or short of it is its `exchange_difference_nok`; the fact's
`recovered_before_nok` sums what the earlier ones cleared, so a ledger never gives back
more VAT than the write-off took. By hand `amountNok` is required off NOK (400) and must
equal `amount` on NOK; the response proposes `proposedRate`. A write-off and a credit note
move off NOK take the NOK rest. Credit applied is used at its carrying NOK (the balance's
NOK × use / balance, all of it on the last use) and its payment carries the difference;
a refund off NOK asks `amountNok` and `credit_refunds.exchange_difference_nok` is the
carrying NOK less it. A credit note's surplus returned in parts is reversed at its NOK
cumulatively, the last part taking the rest, so the movement reaches 0 in both. A charge payment off NOK is refused `currency_not_nok`.

**Bank lines stay NOK.** Matching queues a line whose KID names an invoice in another
currency with `currency_differs` (the split never takes one). Its apply needs each such
allocation's `amountNok`, the line's share (the sum check reads it); keep-as-credit takes
`amount` (default what is open) and `amountNok`, and the line's NOK rest is kept as an
overpayment in **NOK** naming the line. A dismissed `currency_differs` line is owed back to
the customer, as any line naming an invoice is.

**Reminders** off NOK claim no fee and no compensation (`foreign_currency` in the
letter's charge notes); interest is computed as on any invoice. **The CSV export** gains
*Exchange rate*, *Rate date* and *Rate source*, and *Base NOK* reads the snapshot. **Stats**
sum in NOK: a document's `document_nok()` gross and `open_nok()` off NOK.

The Down of `00203_invoices_currency.sql` refuses while any document, payment, write-off or
credit row is not in NOK, while a rate or an exchange difference exists, or while a line
was queued `currency_differs`.

## Credit notes

`POST /invoices/{id}/credit` makes a credit-note draft of an issued invoice: the
customer, currency, rate and the date it was taken on, delivery, references and the
**buyer snapshot** are copied — no directory is read, so an anonymised customer's
correction names the person the original named — with every line, its VAT code and
the line it credits. A credit draft
may remove lines, lower a quantity or a unit price, and edit a description and the
notes; anything else is a 400 on the field. The caps are decided at issue under the
original's lock: per original line, the quantity and net credited by the issued credit
notes and this one; and this one's gross against what the invoice has left. A credit
note skips every customer gate, the VAT active and validity checks and the registration
rules — it reverses the original's treatment at the original's rates — and keeps the
issue-date rule, `seller_incomplete`, `no_lines`, `delivery_date_missing` and both
caps. It has no due date and no payment block. Refusals: `invoice_draft`,
`credit_note_not_creditable`, `invoice_fully_credited`, and **`invoice_written_off`
while a write-off of the invoice stands** (accounting design R15): the draft's creation,
each save of a credit-note draft and its issue are refused, each judged under the
original's lock — the save takes it after the draft's, as the issue does — since the
customer would otherwise be shown a refund of money never paid and a ledger would take the
VAT back twice. Undo the write-off first, then credit. The cap is common practice, not
law. A credit note adds no work, and one that returns a line of work in full releases
that line's work in its issue ([Release on credit](#release-on-credit)).

**Squaring the øre, per line.** A credit note rounds as any document does: each line on
its own quantity and price, the VAT per (category, rate) row on the sum of its lines'
nets, half away from zero. So partial notes' roundings do not in general sum back to
what was charged — three returns of one unit of a 3 × 31.66 line are not 94.99 until
something squares them. Squaring is **per line**: the credit that returns a line's last
unit — with the issued credit notes before it, the line's whole quantity credited, and
every credit of that line, theirs and this one, a return at the line's own unit price
and discount — takes that line's *remaining* gross, allowance and net (the original's
less what the issued notes credited on it), whatever the note's other lines do. The
**final** credit note — every line of the invoice returned in full that way, each by an
earlier note's last return or by one of this note's — also takes each VAT row's VAT and
NOK VAT as charged less what the issued notes reversed on that row; when an earlier
partial note over-reversed a rate — its own rounding took more than that row's fair
share — the final note carries a row at that rate with a taxable amount of 0.00 and the
small negative VAT remainder. It prints on the PDF as it is, and the EHF phase (2) must
be able to carry a negative VAT row too. A price reduction ("prisavslag") or a higher
discount is never squared: its credit was a choice, not a rounding, and squaring after
it would credit the reduction again. Whatever is squared, every note's line nets sum to
its net total (EN 16931 BR-CO-10), so no credit note is one an EHF could not carry.

**A settlement's credit note** copies its deduction lines with their negative quantity and
the invoice they deduct ([A-konto and the final
settlement](#a-konto-and-the-final-settlement)). A credit line is negative **exactly when
the line it credits is negative — a deduction line, or an energy correction line that pays back —** — decided once the original is read, a 400 on
`lines[i].quantity` otherwise — and `deductsInvoiceId` on a credit note's own request is a
400: its lines deduct what the lines they credit deducted. Every comparison of a credit
line with its line is **by magnitude and of the same sign**: lowering a quantity (a
deduction's -1 to -0.5, never to -1.5 or +1), the per-line cap across the issued credit
notes, and the last return that squares the line. A credit note whose gross is **below
zero** — a settlement's deduction credited without its work — is refused at the issue,
`credit_total_negative`; a zero one stays allowed.

**A free line needs no return.** An original line with no money in it — "Frakt 0,-" —
does not have to be credited for the last note to be the final one: leaving it out of
the last note (the natural edit) still squares the VAT rows, where it would otherwise
leave an øre that the headline cap then refuses.

**A price reduction uses up the line's quantity.** The per-line cap counts quantity as
well as net, so a prisavslag credit of a line's full quantity at a lower price uses the
line's whole quantity cap: a later return of goods on that line is refused
`credit_exceeds_line`. The workaround is to return the goods first and then credit the
reduction only on the units that are kept, so the cap still has room for both. The cap is
kept as it is because it is what stops one line at 25 % being reversed twice while a 0 %
line is never credited, which would misstate the VAT return per SAF-T code.

**A draft's stored totals can lag.** A credit-note draft's totals as stored — what the
list and an invoice's `creditNotes` show — can lag an øre behind once a sibling credit
note against the same invoice issues and changes what a line has left; the draft's own
page, its preview and its issue always total it afresh.

**A credit note's surplus moves to the customer** (invoices phase 6 design I10). When an
issued credit note leaves its original below zero open — it credits what was already paid
— a follow-up transaction right after the issue's commit writes the `credit_note` movement
of the difference for the original's customer, dated the credit note's issue date, with no
registering user: the customer's credit lock, then the original `FOR UPDATE`, the open
amount read under them. The issue's own lock order is untouched, and a failure there is
logged at warn and never fails the issue; the `invoices.credit_moves` worker moves what a
follow-up left within five minutes. One move per credit note (`ux_customer_credits_credit_note`),
so a second run writes nothing. Migration 00197 moved the surplus of every invoice below
zero when it ran, naming its latest credit note.

## Payments and the state of an invoice

**A payment is a registration.** `POST /invoices/{id}/payments` records money received
against an issued invoice: `paidOn`, the day it arrived — on or after the invoice's issue
date and not after today (the [business day](#the-business-day) of the server's clock) — `amount`, above 0 with at most
two decimals and at most 99 999 999 999.99, and optionally `reference` (the bank's or
the payer's, at most 100 characters) and `note` (at most 500), both trimmed. The
currency is the invoice's, copied, never chosen. Every field that fails is named in one
400. A credit note takes no payment, draft or issued (409 `credit_note_no_payments`,
judged before the status), and an invoice draft none either (409 `invoice_draft`). No
directory is read and no customer gate runs: the customer may be disabled, archived,
merged or anonymised since, and the money arrived regardless.

**Never more than is open.** The registration locks the invoice `FOR UPDATE` — the only
row it locks — and only then reads what its issued credit notes credit, what its live
payments paid and what its live Vipps reservations hold. **The open amount** is gross −
credited − paid − reserved: a reservation is a Vipps capture decided and not yet
registered or disproved ([Capture and the reservation](#capture-and-the-reservation)),
money that may already have moved, so nothing else may take it. Nothing open (open ≤ 0)
is 409 `invoice_settled`; an amount above the open amount is 409 `payment_exceeds_open`,
whose problem carries `openAmount` — unless the body says `keepRestAsCredit: true`, when the
payment takes what is open and the rest is an `overpayment` of the customer's credit
([Customer credit](#customer-credit)). When a reservation is why, the detail says so — "A
Vipps payment of X is being completed; try again once it is registered or released." —
rather than that the invoice is paid; a hand-off of an invoice whose open amount is only
reserved is refused `invoice_settled` with the same sentence, since a claim being paid
is not handed off. **The document's own figures do not see a reservation**: its open
amount and state are gross − credited − paid − written off + moved, for a reservation is
not a payment; the reservation is shown on its attempt. The reminder engine and so the
overdue list do subtract it, so an invoice whose open amount is wholly reserved is not
reminded of and leaves the overdue list. An overpayment is never registered as a
payment: it is kept as the customer's credit, or refused, so payments alone never take
the open amount below zero. A payment of exactly the open amount is accepted, and the invoice is then `paid`.
The response is the document, with its new state, open amount and payments.

**The lock a registration and a credit issue share.** A credit note's issue locks its
original last, after the counter ([Issuing](#issuing)); a registration locks that same
row. The two serialise on it, and each reads its figures after the lock — under READ
COMMITTED every statement after the lock sees every commit before it — so the credit's
caps and the payment's are each judged on figures the other cannot change underneath
it. **A credit note after a payment is allowed**: what it credits beyond the open amount
moves to the customer's credit right after its issue, so the invoice's open amount reads 0,
never below it ([Customer credit](#customer-credit)). `refundDue` is gone from the
invoice: the customer's credit replaces it. Two registrations of
the whole open amount racing each other give one 200 and one `invoice_settled`. A
retried registration of a partial amount registers twice — two receipts are what the
body says — and no idempotency key is taken in this phase.

**Removal, never deletion.** `POST /invoices/{id}/payments/{paymentId}/remove` takes a
`reason` — 1 to 200 characters once trimmed, judged before anything is read — locks the
invoice first and reads the payment after the lock, so two removals of one payment give
one 200 and one 409 `payment_removed`, and sets `removed_at`, `removed_by_user_id` and
`removal_reason` together. A payment that is not that invoice's is a 404. A removed
registration counts for nothing but keeps its row: the document answers every payment,
removed ones included with their removal, in the order the money arrived. A removal is
never undone, and a payment is never edited: a mistake is removed with a reason and the
payment registered again.

**Where a payment came from.** Every payment answers `source` — `manual` for one
registered here, `ocr` or `camt054` for one a bank line was matched or applied to
([Matching](#matching)), with `bankTransactionId` naming the line — and
`registeredByUserId`, the person who registered it: the caller here, the uploader or the
caller of `…/match` for a match. A payment the payments worker registered from a Vipps
capture is `source = vipps` with `paymentAttemptId`, the attempt it came from, and has
no registering person — the only source without one, so `registeredByUserId` is
optional on the wire. An imported payment
is removed like any other, with a reason — how a refund made outside Vantigo is
recorded — and the removal locks only the invoice and never touches the line: what a
line has applied is derived from its live payments, so a line whose payments are all
removed goes back to a person through [the exception queue](#the-exception-queue)'s
reopen — unless a reversal removed one, which marks the line so its money is never
applied again.

**Why a row never leaves.** A registration is kept as long as the document it is
registered against — bokføringsloven § 13, five years after the end of the financial
year, as this module reads it for the document. That reading is **unconfirmed**, as the
document's own is ([Retention and personal data](#retention-and-personal-data)): the
2027 wording of § 13 is unread, and the research (§ 2.5) speaks of the sales
documentation, not of payment registrations by name. So nothing deletes one. Two
triggers hold it in the database: `tr_payments_immutable` refuses every DELETE and every
UPDATE but two writes, which one statement may make together — the removal, which sets
the three removal columns from NULL, once, and an anonymisation's blanking of the note
to `''` — with the rest of the row unchanged ("invoices: a payment registration is
immutable", SQLSTATE `P0001`); `tr_payments_parent` reads the document and its current
customer `FOR SHARE` on INSERT, refuses a row under anything but an issued invoice
("invoices: a payment needs an issued invoice"), and then writes the note as `''` when
the customer has been anonymised — so a registration that raced the erase, or came
after it, never keeps a staff note about the person. A CHECK holds the three removal columns together and the
reason non-empty, another the amount above 0, and the foreign key is `ON DELETE
RESTRICT`. The API refuses first, with its own codes; the triggers are the floor.

**The state is derived, never stored.** Judged against today's [business day](#the-business-day), with `credited`
the issued credit notes' gross (0 for a credit note), `paid` what settles the principal —
the live payments that are not recoveries, plus the standing
[write-off](#write-offs-and-recovered-payments) — and `writtenOff` that write-off's amount
when its reason is not `rounding` (0 for a rounding one: a small difference is not a loss,
so an invoice a rounding write-off closed — automatic or manual, the ones made before
migration 00200 included — is `paid`), the first match wins:

| State | When |
| --- | --- |
| `draft` | a draft, invoice or credit note |
| `issued` | an issued credit note |
| `credited` | an issued invoice with `credited > 0` and `credited ≥ gross` |
| `written_off` | gross − credited − paid ≤ 0 and `writtenOff > 0` |
| `paid` | gross − credited − paid ≤ 0 |
| `overdue` | the due date is before today |
| `partially_paid` | something is paid |
| `open` | otherwise |

The order is the rule: a fully credited invoice is `credited` even when it was paid
first (the money is then a refund due); a paid invoice is never `overdue`; a late partial
payment is `overdue`, not `partially_paid` — overdue is the fact that matters. An invoice
is not overdue on its due date, and is from the day after. `credited > 0` keeps an
invoice of free lines only (gross 0, which can never be credited) out of `credited`: it is
`paid`, nothing being open. The rule lives once in SQL, `invoices.invoice_state(kind,
status, gross, credited, paid, written_off, due_date, today)` (migration 00182, every caller
passing `invoices.loss_written_off_amount(id)` as `written_off` since migration 00200; 00035's
`document_state` is its rule without the write-off, which the overdue checks still call
with the write-off counted in `paid`), `IMMUTABLE`, with `today` always a parameter from
the server's clock and never `CURRENT_DATE`; the list and the stats filter with it. What
settles the principal is one SQL function too, `invoices.settled_amount(invoice_id)`, which
every open amount this module derives reads — the list, the stats, the customer's
receivables, the overdue list and the reminder runs, the attention items, the bank queue's
candidates, the pay page — so a written-off invoice is not open, not overdue and never
reminded. `documentState` in `state.go` is its Go mirror, for one response at a time, and
a test runs every combination through both.

Every document answers `state`. An issued invoice also answers `paidAmount`,
`openAmount` (gross − credited − paid − written off + moved, where moved is what a credit
note's surplus moved to the customer's credit, less what came back of it; not below zero
once the surplus has moved), and `payments`; a draft and a credit note answer none of them — money is absent,
not null, where it does not apply. An issued invoice answers `writtenOffAmount`,
`recoveredAmount` and `writeOffs` too, and each payment its `kind`. `GET /invoices?state=`
takes one of `open`, `partially_paid`, `overdue`, `paid`, `written_off` or `credited` —
anything else is a 400 — combines with
the other filters, and only an issued invoice can match it. Each list item answers
`state` and, on an issued invoice, `openAmount`. The list's order is unchanged: there is
no sort by state.

**What comes next.** An issued invoice also answers `nextAction`, what the reminder engine
says to do with it today — a reminder or the collection notice with the letter as it
would go, a suggested hand-off, or why it waits or is blocked ([The rules](#the-rules)) —
and `reminders`, its letters ([Runs](#runs)). A paid invoice answers `none`.

## Customer credit

A customer's **credit** is money the company owes them: what they paid beyond what was
open, or what a credit note credited beyond it
([design](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-11-17-invoices-phase6-design.md)
I8–I13, I17a, as the [plan](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/plans/2026-11-17-invoices-phase6-plan.md)'s
readings amend them). It lives in `invoices.customer_credits`, one immutable row per
movement; the balance per customer and currency is their sum and **never goes below zero**
— `credit_exceeds_balance`, with `balance`, judged under the customer's credit lock, and
`tr_customer_credits_guard` as the floor.

| Kind | Sign | Written by |
| --- | --- | --- |
| `overpayment` | + | a payment registered with `keepRestAsCredit` (naming the payment), or **keep-as-credit** in the queue (naming the bank line) |
| `credit_note` | + | the follow-up of a credit note's issue, or the `invoices.credit_moves` worker ([Credit notes](#credit-notes)) |
| `applied` | − | `POST /{id}/apply-credit`, or the issue's `useCredit`, naming its payment of source `credit` |
| `refunded` | − | `POST /customers/{customerId}/credit/refunds`, naming the refund |
| `reversed` | ± | the removal of what wrote a movement: the opposite sign, all of the movement once — a `credit_note` row in parts |

**The lock order** (I17a as the plan's reading 1 amends it). Every path that writes credit
takes, in order: the bank line, if any; the **customer's credit lock** — a transaction-scoped
advisory lock on `hashtextextended('invoices.customer_credit:' || customer_id, 0)`,
`lockCustomerCredit`, reported `customer` to the lock-order seam — or, for a merge, both
customers' in ascending id, **before** `LockCustomerDocuments`; then the invoices in
descending id; then the settings and the counter. The erase takes the customer's lock
before its documents too, so every path is customer before invoice. A path reads the
invoice's customer on the pool, takes that customer's lock, locks the invoice and compares:
a merge that committed in between moved the invoice, so the transaction rolls back and runs
once more with the new customer; a second move is an error. Issue never writes credit, so
its order does not change.

**By hand** (I9). `POST /{id}/payments` with `keepRestAsCredit: true` takes the customer's
lock, then the invoice; an amount above what is open registers what is open as the payment
and the rest as an `overpayment` naming it, with its note. With nothing open it is
`invoice_settled` all the same — money for a settled invoice is kept as credit from the
queue — and a recovered payment refuses the flag (400 on `keepRestAsCredit`).

**From the queue** (I9). `POST /bank-transactions/{id}/keep-as-credit` `{invoiceId?, note?}`
— the invoice defaulting to the line's suggestion, else the one its KID names (400 on
`invoiceId` when there is none) — for an `exception` queued `exceeds_open` or
`invoice_settled` (else `bank_transaction_not_open` or `bank_transaction_not_applicable`).
The line `FOR NO KEY UPDATE`; the customer's lock; the invoices the line paid and the one
named, in descending id; `bank_transaction_reversed`, `allocation_not_an_invoice`,
`paid_before_issue`; then what is left of the line — its amount less its live payments' NOK,
its charge payments and its standing overpayments (`LiveAppliedTo`) —
`allocation_exceeds_transaction` when nothing is, `bank_transaction_not_applicable` when
the invoice's open amount takes all of it. What is open is registered as the apply
registers a payment, the deadline-met waiver with it, and the rest is an `overpayment`
naming the line. A line on a customer KID moves the invoice's live claim on it to `paid`,
as a match does (plan reading 15). The line becomes `resolved`, `applied`, with a
`kept_as_credit` event. A
line keeps its arithmetic in NOK (I13): `unappliedOf`, the apply's
`allocation_exceeds_transaction`, the reopen's `bank_transaction_applied` and the list's
`unapplied` filter each count a payment's `amount_nok` and the line's standing
overpayments, and its applied list names each as kind `credit`, `removed` once reversed.
A dismissed surplus stays money owed back, as before. Automatic matching never keeps credit
by itself: a surplus still queues.

**Applied** (I11). `POST /{id}/apply-credit` `{amount, paidOn?}` (`invoices:payments`;
`paidOn` today when omitted, on or after the issue date and not after today): the
customer's lock, the invoice; 409 `credit_note_no_payments`, `invoice_draft`,
`invoice_settled`, `credit_exceeds_open` (with `openAmount`) and `credit_exceeds_balance`
(with `balance`); then a payment of `source = credit`, `kind = payment`, the caller as its
user and no bank line, and the `applied` movement naming it. An optional `Idempotency-Key`
header (1 to 200 characters, no surrounding whitespace or control characters, else 400 on
`Idempotency-Key`) is stored on the `applied` row, unique per person
(`ux_customer_credits_idempotency`): read under the customer's lock, the same key for the
same invoice and amount answers the invoice and applies nothing again, and for another
invoice or amount is 409 `idempotency_key_reused`. The dialog sends one key per amount and
day. **On issue**,
`InvoicesIssueRequest.useCredit` runs that transaction after the issue's commit for the
lesser of the balance and the open amount, as the issuer — who also needs
`invoices:payments`, else nothing is applied — on the issue date; a failure, or an issuer
without the key, is the answer's warning `credit_not_applied`, never a refusal, and nothing
to apply writes nothing. A credit note ignores it; the quick invoice and a billing run do not offer it.

**Refunds** (I12). `POST /customers/{customerId}/credit/refunds` `{refundedOn, amount,
currency, bankAccount, reference?, note?}` records money paid back outside Vantigo:
`refundedOn` not after today, `currency` NOK in this version, `bankAccount` 11 digits with
a valid MOD11 check digit, each a 400 on its field; the customer's lock alone; 409
`credit_exceeds_balance`; the refund row and its `refunded` movement. `POST …/refunds/{refundId}/remove`
`{reason}` removes one — the triple and a `reversed` movement — 404 when the customer has
no such refund, 409 `refund_removed` the second time. Vantigo moves no money; a refund
through Vipps is later. `GET /customers/{customerId}/credit` (`invoices:access`) answers the
balance per currency, a page of movements — the newest first, each with the numbers of its
invoice, credit note and bank line — and every refund. A refund's `bankAccount` and a
movement's `lineRef` are answered only to a caller who also holds `invoices:payments`, as
the bank queue and the payments are; without it they are absent.

**Removals reverse credit.** A payment's removal reads the payment on the pool first; one of
source `credit`, or one an `overpayment` names, or of an invoice whose credit note's surplus
moved, takes the customer's lock before the invoice — one found so only under the invoice's
lock runs again on that path. It writes a `reversed` row of each movement naming the
payment: credit applied comes back; an overpayment kept beside it is taken back, 409
`credit_exceeds_balance` when it was used. When the removal reopens an invoice whose
surplus moved, it **returns moved credit** — up to the least of what moved, what the invoice
now has open and the customer's balance, from the newest move — so the invoice never duns
what the customer holds as credit. The write-off's undo does the same. A reversal in the
queue takes back the overpayments a reversed line kept with `reverseCredits:
[{creditId}]`: the line, the credits' customers in ascending id, the invoices; each must be
an overpayment of a bank line (404), not taken back (409 `payment_removed`) and within the
balance (409 `credit_exceeds_balance`); its line gets the `reversed` event. A payment the
reversal names with `removePayments` is removed as a removal removes it: the named payments'
invoices' customers join the credits' in that ascending lock order, before the invoices; the
overpayment kept beside the payment is taken back (409 `credit_exceeds_balance`, nothing
written, when it was used); and each invoice it reopens **returns moved credit**, after the
credits the reversal names. A payment of source `credit` is refused, 409
`bank_transaction_not_applicable`: no bank took it, so remove it on the invoice.

**The worker.** `invoices.credit_moves`, on every installation, every five minutes: the
issued credit notes whose original reads below zero open and that moved nothing
(`PendingCreditNoteMoves`, at most 200 a cycle), each moved in its own transaction by the
follow-up's own code. It holds no connection across moves and runs on a pool of one.

**Merge and erase.** The merge takes both customers' credit locks in ascending id before
the documents, re-points every movement and refund, and writes one `credit_merges` row per
currency in which the absorbed customer held credit, so the balances add; it reports
`invoices.customerCredits` and `invoices.creditRefunds`. The erase takes the customer's
lock first, blanks the notes of both tables and keeps the amounts, reporting the same two
kinds before the policy. A person's export carries the movements and the refunds.

**Events.** `invoices.customer_credit.changed` (`customerId`, `currency`, `balance`) is
published by a trigger on every movement and, for each of its two customers, on every
`credit_merges` row.

## Write-offs and recovered payments

Decided in [`docs/superpowers/specs/2026-11-14-accounting-design.md`](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-11-14-accounting-design.md)
(A16 as amended by R4): an invoice's receivable given up, which a ledger cannot do
without. All three writes are `invoices:payments` — "what the company says it is owed",
as registering and removing a payment are; the design's `invoices:write` is no key of this
module, and payments are the nearest precedent.

**Writing off.** `POST /invoices/{id}/write-off` takes `writtenOffOn` (on or after the
issue date and not after today's business day), `reason` — `loss` (a loss that is
konstatert), `rounding` (a small difference) or `other` — and `vatCorrection` (default
false; only with `loss`, else 400: mval. § 4-7 takes back the VAT of a konstatert loss).
A credit note is refused 409 `credit_note_no_payments`, a draft `invoice_draft`. The
write locks the invoice `FOR UPDATE`, reads the open amount and the live Vipps
reservations under the lock ([Payments and the state of an invoice](#payments-and-the-state-of-an-invoice)),
refuses 409 `vipps_in_progress` while a reservation holds part of it and `invoice_settled`
when nothing is open — a standing write-off included — and writes the whole open amount
off: an `invoices.write_offs` row with the day, the amount and its `amount_nok` (passed as a
payment's is, the amount itself for NOK, migration 00197), the currency, the reason, the
flag and who and when. The invoice is then `written_off`.

**The undo.** `POST /invoices/{id}/write-off/undo` takes a `reason` (1–200 characters
once trimmed), locks the invoice, and sets `undone_at`, `undone_by_user_id` and
`undo_reason` together on the standing write-off; none standing is 409 `no_write_off`.
It is always allowed — Invoices cannot see a ledger's lock and does not need to: the
ledger books the undoing in its first open period — **except while a recovered payment of
it stands** (409 `write_off_recovered`), for that money would then belong to no
write-off: remove the recoveries first, undo, and register them as payments. A new
write-off may follow an undo.

**Money that arrives after it.** `POST /invoices/{id}/payments` with `kind: recovered`
registers a payment of kind `recovered`, naming the standing write-off (`writeOffId`): 409
`no_write_off` without one, and `recovery_exceeds_written_off` above what is written off
less the live recoveries, with `openAmount` the room left. A recovery is not part of the
open amount — the write-off closed that — so the invoice stays `written_off`; it is
removed like any payment. A recovery is always a person's: a bank line paying a
written-off invoice — an `ocr` or `camt054` file's, or a `feed` line the bank feed read,
judged by the same matching — is queued **`invoice_written_off`** (R15) and registers
nothing, neither a payment nor a charge payment of the charges a letter claimed; a person
registers the money with `kind: recovered` and dismisses the line. **No credit note while
it stands**: a credit note of a written-off invoice is refused `invoice_written_off`
([Credit notes](#credit-notes)).

**The database keeps it.** `invoices.write_offs` (migration 00182) is immutable but for
the undo (`tr_write_offs_immutable`), belongs to an issued invoice
(`tr_write_offs_parent`, `FOR SHARE`), holds at most one standing write-off per invoice
(`ux_write_offs_live`), and keeps `vat_correction` to a loss. A payment's `kind` is
`payment` or `recovered`, a recovery names its write-off and is `manual`
(`ck_payments_recovered`). The Down refuses while a write-off or a recovery exists.

### Small differences

[Phase 6](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-11-17-invoices-phase6-design.md)
(I15, as the [plan's readings](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/plans/2026-11-17-invoices-phase6-plan.md)
10–12 amend it) writes the `rounding` write-off by itself.

**The rule.** `roundOffResidual` runs after a payment is registered, in its transaction and
under the invoice's `FOR UPDATE` lock: by hand (`POST /{id}/payments`, a `payment` kind,
never a recovery), by a match, and by the queue's apply — unless money of the line stays
unapplied after it, which a person applies or keeps as the customer's credit instead. It
reads `invoices.settings.tolerance` in that transaction — a change applies from the next
payment on — and the open amount and the live Vipps reservations after the payment. When
the tolerance is above 0, no reservation holds part of the invoice, the open principal is
above 0 and, **in NOK at the document's rate**, at most the tolerance, and **the payment
covered at least 95 % of what was open just before it** (plan reading 14, the owner's
default: a test transfer of a krone or an instalment never closes an invoice — 997 of 1000
is rounded off, 450 of 500 is not, whatever the tolerance), it writes a write-off of the whole open amount with `reason`
`rounding`, `source` `auto`, no `registered_by_user_id`, `written_off_on` the payment's day
(`paid_on`, a line's booking day) and the request's clock as `registered_at`. A Vipps
capture never runs it (it pays the reserved amount exactly), nor credit applied, nor the
keep-as-credit action or [the automatic split](#the-automatic-split), which pay what is
open in full. Every document is NOK in this
phase; the comparison already converts, for C's foreign currencies.

**The write-off.** `invoices.write_offs.source` is `manual` or `auto`
(`ck_write_offs_source`, default `manual`); `registered_by_user_id` is NULL exactly for
`auto` (`ck_write_offs_actor`), and only a `rounding` write-off is ever `auto`
(`ck_write_offs_auto`). `InvoicesWriteOff` answers `source`, and `registeredByUserId` is
absent on an automatic one. It is undone, and posted, as any other: the fact is
`write_off`, and Accounting's `sales.write_off_rounding` posts it to 7790. **It goes with
its payment**: removing a payment of the invoice (`POST /{id}/payments/{paymentId}/remove`)
or a reversal taking one back (`handle-reversal`) undoes, in the same transaction, every
standing automatic write-off of that invoice, by the person, with the reason `payment
removed` (`UndoAutoWriteOffs`); the invoice is open again by the whole of it.

**The state and a late residual.** A standing `rounding` write-off reads `paid`
([Payments and the state of an invoice](#payments-and-the-state-of-an-invoice)), so the
reminder rules and the attention items, which follow the state, treat it as paid. A bank
line that pays an invoice a `rounding` write-off closed is no recovery: matching's
`invoice_written_off` row looks only at a standing write-off that is not `rounding`
(`lossWrittenOffOf`), so the line falls through to `invoice_settled`, and a person keeps
it as the customer's credit ([Customer credit](#customer-credit)). A recovery
(`kind: recovered`) is registered by hand on a standing `loss` or `other` write-off only:
against a `rounding` one it is 409 `no_write_off`, saying a small difference is no loss
(plan reading 11). A credit note
is still refused `invoice_written_off` while a rounding write-off stands.

**The setting.** `GET /settings` answers `tolerance`; `PUT /settings` takes it, optional
(absent keeps the stored one), 0 to 100 with at most two decimals, else 400 on
`tolerance`. The Down of migration 00200 refuses while an automatic write-off or an
`auto_split` event exists.

## Charges

Phase 4 ([design](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-10-06-invoices-payments-reminders-design.md),
D9) adds what a reminder claims beside the invoice — a reminder fee or the compensation,
and late interest — and keeps it apart from the invoice's own amount.

**Not principal.** Fees and interest are never folded into the principal
(Finanstilsynet's letter of 2020): the open amount, the state and the payments
([Payments and the state of an invoice](#payments-and-the-state-of-an-invoice)) stay
principal-only, and nothing here changes them. What a letter claims lives on the letter,
written when it is sent: its `fee` (the reminder fee, `fee_kind = reminder_fee`) or its
`compensation` (the § 3a compensation, `fee_kind = compensation`), never both, and its
`interest`, the cumulative late interest from the day after the due date to the letter's
date. **Only a sent letter claims**: one still queued, awaiting print, printed or failed
claims nothing yet, a withdrawn one never.

**What is outstanding.** An invoice's charges outstanding are

```text
  Σ fee + Σ compensation over its sent letters − their waivers
+ the latest sent letter's cumulative interest − Σ interest waivers
− Σ its live charge payments
```

— the same terms a letter's own total states, so the letter and the invoice never
disagree. The formula is `reminderrules.Charges`, one pure function, which the
document and every charges write call. Below zero — a charge paid, then waived — the
invoice answers **`refundDue`**, what is owed back, and nothing is outstanding; the
refund is made outside Vantigo.

**Allocation within charges.** A charge payment pays the fees and the compensation
first, the oldest letter first, each net of its waivers, then interest — at most the
latest sent letter's interest less the interest waivers, so no payment is ever counted
as interest twice — and what is left is `refundDue`. The allocation is **recomputed over
every live charge payment** whenever it is read, and **each letter freezes the figures it
printed** (its `charges_earlier`, `interest_paid` and total, as they stood when it was
sent). So a surplus that was `refundDue` against the first letter is absorbed by the
interest a later letter claims on the same invoice. That is the same invoice's charges
meeting each other, not a set-off against another invoice, which phase 4 does not do.

**The block.** An issued invoice answers `charges` — `claimed` (the sent letters' fees
and compensation and the latest one's cumulative interest, before waivers), `waived` (every waiver's amount), `paid` (the live charge payments),
`outstanding` (never below zero), `refundDue` only above zero and `interestToday` — the
late interest accrued to today as a letter sent today would claim it, cumulative and before
waivers and what is paid of it, present only when interest applies and the rates cover the
period ([The rules](#the-rules)) — with `chargePayments`
(every one, removed ones included with their removal, in the order the money arrived)
and `waivers` (the first first). A draft and a credit note answer none of them: a credit
note is never reminded of.

**Charge payments.** `POST /invoices/{id}/charge-payments` (`invoices:payments`)
registers money received against the charges: a payment's fields and rules
([Payments](#payments-and-the-state-of-an-invoice)) — 404; 409 `credit_note_no_payments`
for a credit note, draft or issued, and `invoice_draft` for an invoice draft, judged
before the body; 400 on `paidOn` (from the issue date to today's business day), `amount` (above 0,
two decimals, the document bound), `reference` or `note`. Then one transaction locks the
invoice `FOR UPDATE` — the only row it locks — reads the sent letters, the waivers and
the live charge payments after the lock and refuses 409 **`no_charges_outstanding`** when
nothing is outstanding (no letter sent, everything waived or paid, or a refund due) and
409 **`charge_payment_exceeds_outstanding`** above what is, its problem carrying
**`chargesOutstanding`**. The currency is the invoice's. A charge payment registered by
hand is `source = manual`; `ocr` and `camt054` name the bank line it was taken from
(`bank_transaction_id`, `ck_charge_payments_origin`). `POST
/invoices/{id}/charge-payments/{chargePaymentId}/remove` takes a `reason` and removes one
as a payment is removed: the reason judged first (400), the invoice locked, then the
charge payment read — another document's is a 404, one removed already 409
`payment_removed`. A removal of a charge payment taken from a bank line writes nothing to
the line. `tr_charge_payments_immutable` refuses a DELETE and every UPDATE but the removal,
once, and the erase's blanking of the note; `tr_charge_payments_parent` refuses a row
under anything but an issued invoice and blanks the note of an anonymised customer's.

**Waivers and their reasons.** `POST /invoices/{id}/charges/waive`
(`invoices:payments`) takes `{waivers: [{reminderId, kind}], reason, note}` — one to 50
waivers, `kind` `fee`, `compensation` or `interest`, `reason` **`objection_upheld`** (the
debtor's objection was right), **`claimed_in_error`** or **`goodwill`**, and a note of at
most 500 characters; anything else is a 400. The fourth reason, **`deadline_met`**, is reserved
for the bank match (a fee claimed after a deadline the payments in fact met) and is never
taken from a person. 404; 409 `credit_note_no_reminders`, `invoice_draft`. Then, under the
invoice's lock, each waiver is judged in order against what the earlier ones left, and
one refusal writes none of them:

- a letter that is not the invoice's is a 404;
- **a fee or the compensation is waived whole** — whatever was paid of it, which then
  becomes a refund due — once per letter (`ux_charge_waivers_letter_kind`); it is 409
  **`charge_not_claimed`** when the letter was not sent, claimed no such charge, or it is
  waived already;
- **interest is waived as an amount**: the interest the latest sent letter claimed less
  every earlier interest waiver and the charge payments allocated to interest — what is
  claimed and unpaid, nothing accrued since. It names the latest sent letter, and the
  waiver records that letter's sent day as `interest_through`. An earlier letter, or no
  interest left unpaid, is `charge_not_claimed`. Interest waivers may follow one another:
  20 claimed and 12 paid waives 8; a later letter claiming 33 waives 33 − 8 − 12 = 13.

A waived charge leaves the charges outstanding and every later letter's
`charges_earlier`; the letters themselves are history and keep what they said. A waiver is never removed or changed
(`tr_charge_waivers_immutable`; the erase blanks its note), its letter is the same
invoice's (the composite foreign key onto `(id, invoice_id)` of the reminders), and
`tr_charge_waivers_parent` refuses one under anything but an issued invoice.

**VAT and bookkeeping.** A statutory fee and late interest are outside the VAT base
(merverdiavgiftsloven § 4-1 (2) b and c); the § 3a compensation very likely too — that
reading is **unconfirmed**. A reminder takes no number from the invoice series and is not
treated as a salgsdokument — also **unconfirmed** as a statement, an inference from
bokføringsforskriften § 5-1-1. The sent letter and its row are the documentation of the
claim, and a waiver the documentation of its release (bokføringsloven § 10). Charges are
not exported in phase 4.

## The PDF

**The currency is on the page** (§ 5-1-1 nr. 6): the line amounts' header reads
"Beløp (NOK)" / "Amount (NOK)", the VAT column "MVA (NOK)" / "VAT (NOK)", and the
amount to pay "NOK 15 045,00" — the document's own currency. Off NOK a block below the
VAT rows prints the rate — *Kurs EUR/NOK 11,7234, Norges Bank 16.11.2026*, or *avtalt
kurs* for a manual one — and a table of each rate's *Grunnlag (NOK)* and *MVA (NOK)* with
their total, and the payment block leads with the IBAN and the BIC, then the account and
the KID; there is no Vipps line. A NOK document renders byte for byte as before (its
pinned hash is unchanged); a EUR fixture with two rates is pinned beside it.

Rendered with maroto v2 (pure Go; the runtime image has no fonts) in **Noto Sans**,
embedded, under the SIL Open Font License 1.1 — its text is
`apps/server/internal/invoices/fonts/LICENSE`. A document prints in its buyer's language
(nb, or en), except the reverse-charge text "Omvendt avgiftsplikt – Merverdiavgift ikke
beregnet", which is the regulation's own wording and printed in Norwegian always.

**Store-once is what makes it lawful, not determinism.** Right after an issue commits,
the PDF is rendered from the document's own rows and snapshots only — never the
settings, the directory or the VAT tables — hashed, and put under
`documents/<id>/<number>-<sha256>.pdf` in the `invoices` scope (physically
`invoices/documents/…`), and the row records the key and hash once. A store failure there
never fails the issue: the response says `pdfStored: false` and the first download — or
the first send — stores it. Every download streams the stored object, verified against
its hash; a document whose hash is set is never rendered again, and the module never
deletes an object. A stored object that is gone or no longer matches its hash is a 500
logged at error — an operator problem, never papered over. A first download that cannot
reach the store is a 503 to retry; one that cannot render the document is a 500, since
retrying does not mend it. Reproducible bytes are a nice-to-have: catalog sorting and a
fixed modification date are set process-wide and the creation date is the issue instant,
but the bytes may change with a maroto, gofpdf or font upgrade; stored PDFs never do.

**The logo** (invoices phase 6 design I3) prints top left of the first page, fitted inside
45 × 20 mm — the first three of the page's twelve columns, 20 mm high — with its
proportions kept, and the title beside it; the parties and everything below are where
they always were. It is the logo the document's snapshot names
(`seller_logo_object_key`, `seller_logo_sha256`), read from the store when the PDF is
first rendered and **checked against the snapshot's SHA-256**: bytes that do not hash to
it fail the render — a 500, never the document printed with another logo — and a store
that cannot be read is the 503 to retry. A document without a logo renders byte for byte
as before phase 6. The EHF carries no logo. **The phone**, when the snapshot has one,
prints in the seller block after the e-mail.

**The payment block** of an invoice lists the account, its KID when it has one (the
"KID" line, verified as above), the IBAN and BIC when set, and the due date; the note
under it asks for the KID ("Vennligst bruk KID ved betaling" / "Please use the KID with
your payment") when there is one, and for the invoice number otherwise.

**The project** a document's work belongs to prints in the meta block after the
references, "Prosjekt" / "Project" and its reference, when the document names one
([The project](#the-project)).

**A final settlement** lists each invoice it deducts after them, "Fratrukket a konto" /
"Deducted on account" with "Faktura 985 av 01.08.2026" / "Invoice 985 of 2026-08-01",
and prints a deduction line with a leading minus on its quantity and its amount ("-1",
"-125 000,00"), the unit price positive ([A-konto and the final
settlement](#a-konto-and-the-final-settlement)). A credit note of a settlement lists
none: its one preceding invoice is the settlement.

**Consumption** prints a block per metering point above its lines and, for a person
buyer, the footer naming strømpris.no and Elklagenemnda; a unit price prints with its
own decimals, two to eight ([On the documents](#on-the-documents)).

**The timesheet** of an invoice whose flag is on prints after everything else, on pages
of its own: "Timeliste" / "Timesheet", the columns "Dato", "Person", "Arbeidstype",
"Beskrivelse", "Timer" / "Date", "Person", "Work type", "Description", "Hours", one line
per stored row with the hours to two decimals, then "Sum <person>" / "Total <person>" for
each person in order of first appearance and "Sum timer" / "Total hours" for the whole.
It is laid out with maroto's `AddRows`, which breaks to a new page wherever one ends, so a
timesheet of any length paginates, with the column header repeated at the top of every
one of its pages; the document's own pages are the same with the timesheet or without. It is part of the one PDF: the store-once key and the
stored hash cover it like every other word, the EHF attaches it with the rest, and the
draft's preview renders it as it stands ([The timesheet](#the-timesheet)).

`GET /invoices/{id}/preview.pdf` renders a draft on demand with the watermark
"UTKAST — ikke et salgsdokument", no number, today's date, the current settings — the
logo and the phone among them — and,
for an invoice draft, the customer's current profile at today's rates; a credit-note
draft keeps its copied buyer and its original lines' rates. It is never stored. The app
opens it in a new browser tab — opened with the click, before the PDF is fetched, so
the browser's pop-up blocker never sees a `window.open` outside a click — and falls
back to a plain download when the tab could not be opened at all.

## The EHF document

An issued document can be rendered as **EHF Billing 3.0** — a Peppol BIS Billing 3.0
UBL 2.1 `Invoice` or `CreditNote` (EHF is Peppol BIS plus the two Norwegian checks
NO-R-001 and NO-R-002, with no customization id of its own) — by the package
[`apps/server/internal/invoices/ehf`](https://github.com/vantigo-io/vantigo/tree/main/apps/server/internal/invoices/ehf).
This section is the document; storing it and transmitting it over Peppol belong to the
send.

**Identifiers.** `cbc:CustomizationID`
`urn:cen.eu:en16931:2017#compliant#urn:fdc:peppol.eu:2017:poacc:billing:3.0`,
`cbc:ProfileID` `urn:fdc:peppol.eu:2017:poacc:billing:01:1.0`, no `cbc:UBLVersionID`,
`cbc:InvoiceTypeCode` **380** or `cbc:CreditNoteTypeCode` **381** — a credit note is
never a negative invoice, and its amounts are positive, as stored.

**Deterministic.** The EHF is a pure function of the document's own rows and snapshots,
the seller's Peppol id at the time of rendering (not part of the snapshot) and the
stored PDF's bytes: no clock, no randomness, and the same inputs render the same bytes.
It is written by a small hand writer over Go's `encoding/xml` encoder with literal
`cac:`/`cbc:` element names, the three namespace declarations on the root and the
elements in the UBL schema's order. Amounts have exactly two decimals, quantities their
stored three and unit prices their own decimals, at least four and at most the eight an
energy line may carry ([On the documents](#on-the-documents)), never in exponent form; an empty value
is left out rather than written as an empty element (PEPPOL-EN16931-R008).

**The mapping**, from the snapshot and nothing else (the directory is never read; the
buyer is the snapshot's, as the PDF prints it):

| UBL | From |
| --- | --- |
| `cbc:ID`, `cbc:IssueDate`, `cbc:DueDate` (invoice only) | `number`, `issue_date`, `due_date` |
| `cbc:DocumentCurrencyCode` | `currency` (NOK) |
| `cbc:BuyerReference` (BT-10) | `your_reference`, when set |
| `cac:OrderReference/cbc:ID` | `order_reference`, when set. Peppol needs one of the two references (PEPPOL-EN16931-R003) |
| `cac:BillingReference/cac:InvoiceDocumentReference` (BG-3) | on a credit note, the original's `number` and `issue_date`; on a final settlement, one per invoice its deduction lines deduct, by number, each its `number` and `issue_date` ([A-konto and the final settlement](#a-konto-and-the-final-settlement)); none on any other invoice. A settlement's deductions are negative lines, never a `PrepaidAmount`, which lowers the amount due but not the VAT base — the a-kontos were VAT invoices |
| `cac:InvoicePeriod` (`cbc:StartDate`, `cbc:EndDate`) | `delivery_from`, `delivery_to` |
| `cac:Delivery/cbc:ActualDeliveryDate` | `delivery_date` |
| `cac:Delivery/cac:DeliveryLocation/cac:Address` | the place of delivery, **only when it has a country** (BR-57); one without a country is left out of the EHF, the PDF still prints it |
| `cac:AdditionalDocumentReference` | the stored PDF: `cbc:ID` the number, `cbc:DocumentDescription` "Faktura (PDF)" / "Invoice (PDF)" ("Kreditnota (PDF)" / "Credit note (PDF)" on a credit note), `cac:Attachment/cbc:EmbeddedDocumentBinaryObject` the bytes in Base64 with `mimeCode="application/pdf"` and `filename` the download's name |
| `cac:ProjectReference/cbc:ID` (BT-11, invoice only) | `project_reference`, when set ([The project](#the-project)); one per invoice (PEPPOL-EN16931-R080), after the `AdditionalDocumentReference` as the schema orders it |
| a second `cac:AdditionalDocumentReference` (credit note only) | `project_reference`, when set: a credit note's syntax has no `ProjectReference`, so `cbc:ID` the reference and `cbc:DocumentTypeCode` **50**, no description and no attachment (BIS §11.3.7), after the PDF's |
| `cac:AccountingSupplierParty/cac:Party` | `cbc:EndpointID@schemeID` the seller's Peppol id split at its colon; `cac:PartyName/cbc:Name` and `cac:PostalAddress` from the seller snapshot; `cac:PartyTaxScheme` with `cbc:CompanyID` `NO<organisation number>MVA` under `VAT` **only when VAT-registered** (NO-R-001), and `Foretaksregisteret` under `TAX` **only when registered there** (NO-R-002, a warning when absent); `cac:PartyLegalEntity` the legal name and the organisation number under `schemeID="0192"`; `cac:Contact/cbc:ElectronicMail` the seller's e-mail when set |
| `cac:AccountingCustomerParty/cac:Party` | `cbc:EndpointID@schemeID` from `buyer_peppol_id` (the scheme its prefix, the value the rest); `cac:PostalAddress` from the buyer snapshot, the region as `cbc:CountrySubentity`; `cac:PartyLegalEntity/cbc:RegistrationName` **always** (BR-07), with `cbc:CompanyID@schemeID="0192"` for a Norwegian business's organisation number, `cbc:CompanyID` without a scheme for a foreign id, and none for a person |
| `cac:PaymentMeans` (invoice only) | **one**, `cbc:PaymentMeansCode` **30** (credit transfer); `cac:PayeeFinancialAccount/cbc:ID` the domestic account, or for a buyer whose country is not NO the IBAN with `cac:FinancialInstitutionBranch/cbc:ID` the BIC when the seller has an IBAN; `cbc:PaymentID` the KID, and **no `PaymentID` at all without one** — Norwegian receivers read it as a KID |
| `cac:PaymentTerms/cbc:Note` | "Forfall 15.10.2026" / "Due 2026-10-15" on an invoice; "Kreditnota – beløpet godskrives" / "Credit note – the amount is credited" on a credit note, which has no due date (BR-CO-25) |
| `cac:TaxTotal` | `cbc:TaxAmount` the VAT total; one `cac:TaxSubtotal` per VAT summary row, in the document's order: `cbc:TaxableAmount`, `cbc:TaxAmount`, and `cac:TaxCategory` by the category rules below |
| `cac:LegalMonetaryTotal` | `cbc:LineExtensionAmount` and `cbc:TaxExclusiveAmount` the net total, `cbc:TaxInclusiveAmount` and `cbc:PayableAmount` the gross total; no rounding amount |
| `cac:InvoiceLine` / `cac:CreditNoteLine` | `cbc:ID` the position; `cbc:InvoicedQuantity` / `cbc:CreditedQuantity` with `unitCode` from the unit table — `-1.000` on a deduction line and on a credit note's copy of one; `cbc:LineExtensionAmount` the line net, negative on such a line, so the totals and the VAT rows sum it as they are (BR-CO-10, BR-CO-13); when the discount is not zero, `cac:AllowanceCharge` with `cbc:ChargeIndicator` false, reason code `95` and reason "Rabatt" / "Discount" (BR-42), `cbc:MultiplierFactorNumeric` the discount percent, `cbc:Amount` the line allowance and `cbc:BaseAmount` the line gross (PEPPOL-EN16931-R040–R042); `cac:Item/cbc:Name` the description; `cac:Item/cac:ClassifiedTaxCategory` the line's snapshot category, with `cbc:Percent` except for O; `cac:Price/cbc:PriceAmount` the unit price |

**The category rules.** `cbc:Percent` is written for S, Z, E, AE, G and K, **never for
O** (BR-O-05). In a VAT summary row, AE, G and O carry `cbc:TaxExemptionReasonCode`
`VATEX-EU-AE`, `VATEX-EU-G` and `VATEX-EU-O`; **E alone carries the free-text reason**
as `cbc:TaxExemptionReason`; Z carries nothing (BR-Z-10 forbids any reason on Z), and
nor does S. A final credit note's squaring row — a taxable amount of 0.00 with a small
negative VAT — is written as stored, inside BR-CO-17's and BR-S-09's one-krone
tolerance; and since BR-S-08 requires a line at a VAT row's rate to exist, **every VAT
row with no line at its category and rate gets a zero line** after the real ones: the
next position after the highest, a quantity of `0.000` `C62`, a line amount of `0.00`,
the name "Avrunding merverdiavgift 15 %" / "VAT rounding 15 %" in the document's
language, the row's category and rate, and a price of `0.0000`. It adds nothing to any
sum, and the stored document is unchanged. Category K needs the buyer's VAT identifier, which
the module does not hold, so a document with a K line is never sent as EHF (the
pre-check below); its PDF is unaffected.

**A line billing a settlement** carries the metering point as
`cac:Item/cac:AdditionalItemProperty` — `cbc:Name` "Målepunkt-ID", `cbc:Value` the
GSRN — after its `cac:ClassifiedTaxCategory`, and a correction line its −1 as a
deduction line does ([On the documents](#on-the-documents)).

### Units

A line's `unit` is free text; EHF needs a UN/ECE Recommendation 20 code on every
quantity. The module maps the common words, trimmed, case-insensitively and with
trailing punctuation stripped (`Stk.` is `stk`), by one table:

| Code | Words |
| --- | --- |
| `C62` (one) | `stk`, `pcs`, `piece` — and every unit not below, the empty one included |
| `HUR` | `time`, `timer`, `h`, `hour`, `hours` |
| `MIN` | `min` |
| `DAY` | `dag`, `day` |
| `WEE` | `uke`, `week` |
| `MON` | `mnd`, `month` |
| `ANN` | `år`, `year` |
| `KGM` | `kg` |
| `GRM` | `g` |
| `MTR` | `m` |
| `MTK` | `m2`, `m²` |
| `MTQ` | `m3`, `m³` |
| `LTR` | `l`, `liter`, `litre` |
| `KMT` | `km` |
| `XPK` | `pakke`, `pack`, `pk` |
| `SET` | `sett`, `set` |
| `KWH` | `kWh` |

`t` is deliberately not mapped — hour or tonne — and falls back to `C62`, as does any
other word; the description carries the meaning. There is no unit-code column and no
picker.

### The pre-check

Two checks run on the rendered bytes. **The pre-check** reads the XML alone and names
the rules a person can be told about: neither a buyer reference nor an order reference
(`PEPPOL-EN16931-R003`); no buyer endpoint (`PEPPOL-EN16931-R010`), or a buyer endpoint
scheme not on the Peppol EAS code list (`PEPPOL-EN16931-CL008`; the list is vendored
whole from the Peppol BIS release `v3.0.20`); a seller VAT id beginning `NO` that is not
`NO`, a valid organisation number and `MVA` (`NO-R-001`); a K category
(`vat_category_k_unsupported`). **The invariants** are what only the module could get
wrong, and a broken one is an error, never a refusal in words: the totals re-summed from
the lines and the VAT (`BR-CO-10`, `BR-CO-13`, `BR-CO-15`), and the VAT rows re-summed
against them — their VAT against the VAT total (`BR-CO-14`) and their taxable amounts
against the net (`vat_taxable_sum`); the KID re-verified against
its stored algorithm and the payment id equal to it, with no payment id without a KID
(`kid_invalid`, `payment_id_without_kid`); the stored PDF attached
(`pdf_attachment_missing`); every unit code one of the table's (`unit_code_unknown`).
Neither replaces the official XSD and Schematron artefacts, which validate the committed
golden documents (`apps/server/internal/invoices/ehf/testdata/golden`); hand-tampered
documents under `testdata/invalid`, with a manifest of the rule ids each must trip, hold
the pre-check to the same ids.

## The sending channel

Documents and reminder letters go to **customers**, in the tenant's name, so they leave
through a Communications channel an Owner chose and **never on the installation's `SMTP_*`
credentials** — the system mailbox, which writes to the tenant's own employees
(integrations design T4–T6; [module boundaries](/en/contributing/module-boundaries/) rule 17).
The seam is `contracts.OutboundMail` ([Communications](/en/reference/communications/#customer-mail-from-other-modules)),
`Deps.OutboundMail`, called through the accessors in `contractscalls.go`, outside any lock
and recorded by the lock-rule tests as `OutboundMail.Channels`, `.Channel` and `.Send`.

`invoices.settings.send_channel` stores the choice (migration
`00096_invoices_send_channel.sql`, no foreign key). `GET /settings` and `PUT /settings`
carry it:

- **`sendChannel`** — the stored id, or null (Disabled). On `PUT` it is **optional and
  nullable**: absent keeps the stored one, so a client that predates it does not disable
  sending by leaving it out; `null` is Disabled; an id must be a channel that exists
  (`OutboundMail.Channel` does not answer `ErrChannelUnknown`; the check is made before
  the settings' transaction opens), else a 400 on `sendChannel` — **unless it is the stored
  one**, so a setting whose channel has since gone can still be saved. A value that is not
  a UUID is the same 400. It is judged under the settings' own rule (`invoices:manage`
  with its revision); the row is read again under the lock and a request that left it
  out keeps what the lock saw.
- **`sendChannelState`** (response) — what the stored id is now: `disabled`; `ready` (the
  channel can send); `unavailable` (it exists but cannot send — its provider is off, or
  an SMTP channel has no credentials); `gone` (no active channel has the id, or
  Communications is off).
- **`sendChannels`** (response) — the choices: the active mail channels as
  `OutboundMail.Channels` lists them, `{id, address, displayName, provider,
  providerDisplayName, available}`. Names and addresses, which any module may read; no
  Communications permission is involved.

**`mailAvailable`** — what `GET /meta` answers, and what `capabilities.canSend` and the
reminder runs' choice between e-mail and paper key on — is now **a channel is chosen and
`OutboundMail.Channel` answers it available**. Disabled, `gone`, `unavailable`, an error
reading either, and a nil slot (Communications off) all answer false: a document is never
sent on a guess. The words are one sentence everywhere: **"Sending is disabled in Invoice
settings, or the chosen channel cannot send."** — the send's 503 detail and the reminder
worker's `last_error` (`reasonMailUnavailable`).

A channel that goes away is not repaired for the Owner: Communications never writes this
module's settings, so the setting reads `gone` and the module behaves as Disabled until an
Owner chooses again. EHF is untouched by all of this: it has its own switch and access
point.

## Sending a document

`POST /invoices/{id}/send` e-mails an issued document's **stored PDF** — an invoice's or
a credit note's — to the customer, now, and logs it. It is synchronous: no outbox and no
worker, and a failure is the caller's to see. It needs `invoices:issue`
([Permissions](#permissions)); the body is `{recipient?, message?}`. In order:

1. **503 `mail_unavailable`** when [sending is disabled or the chosen channel cannot
   send](#the-sending-channel), judged before anything is read. Then **the personal
   message**: `message`, its line breaks — `\r\n` and a lone `\r` — as `\n`, trimmed, at
   most 2,000 characters and with no control character but a line break or a tab, else a
   400 on `message`; absent or blank is none. The detail is *Sending is
   disabled in Invoice settings, or the chosen channel cannot send.* The channel read here
   is the one the send goes out on.
2. 404; 409 `invoice_draft` on a draft.
3. **409 `customer_anonymised`** when this module has anonymised the document's customer
   (the marker, below): a person who has been anonymised is not written to again, at an
   override's address or any other.
4. **The recipient**: `recipient` when given — a bare address that parses to itself, at
   most 254 characters once trimmed, so `"Name <a@b>"` is a 400 on `recipient` — else
   the invoice e-mail of the customer's **current** billing profile, read from the
   directory outside any lock. A credit note reads the profile too: it goes to the same
   buyer at today's address, not the snapshot's, because a person's mailbox changes and
   the document does not. No address is 409 `no_invoice_email`; a directory that fails
   here is a 500.
   Then, for an invoice, **a pay link** when pay links are available and it has none
   live, made in a transaction of its own ([Pay links](#pay-links)), so the cover text
   carries it. A send that fails after this step — a 503, a 500 or a 502 — leaves the
   link made: it is the invoice's, not the send's.
5. **The PDF**, through the download's own path: stored first when it never was, and
   otherwise read and verified against its hash, so a send never attaches bytes the store
   does not hold — 503 `storage_unavailable`, and a 500 for a stored object gone or
   altered or a document that cannot be rendered, as `GET /{id}/pdf` answers.
6. **The envelope.** From is the **chosen channel's address** (Communications sets it)
   under the display name of the document's **seller snapshot** — the legal name the PDF prints. **Reply-To is the
   current settings' e-mail** — replies should reach today's mailbox, not the one the
   document was issued under — and there is none when the settings have none (the
   platform's `mail.Outbound.ReplyTo`). To is the recipient, alone. The Message-ID is a
   fresh `{uuid}@vantigo.invalid`, bare. The PDF is attached as `application/pdf` under
   the download's own name — `faktura-1001.pdf`, `invoice-1001.pdf`,
   `kreditnota-1002.pdf`, `credit-note-1002.pdf`. The body is the text below in the
   document's language, with the message after the greeting, and **an HTML body that
   says the same** (invoices phase 6 design I5): one small `html/template`, every value
   escaped, the message's line breaks as `<br>`, the pay link as the one link, inline
   styles only, no external image and no tracking. When the document's snapshot names a
   logo, the HTML starts with `<img src="cid:logo" alt="{seller}">` and the logo goes
   beside the PDF as an inline part, `Content-ID: <logo>` — read from the store and
   checked against the snapshot's hash as the PDF's render does (503
   `storage_unavailable` when the store cannot be read). The text body is what it was
   before phase 6 but for the message.
7. **The send**, through `OutboundMail.Send` on the chosen channel — an SMTP channel's own
   credentials or a Microsoft 365 mailbox, both through Communications; never the
   installation's `SMTP_*`. **A failure is 502 `mail_failed` and records nothing** — an
   `ErrChannelUnavailable` that appears between step 1 and the send is a failure here too — but a pay link
   step 4 made; its detail says
   the mail may still have been delivered if the server timed out, so check before
   sending again. The error is logged at warn with the document id and never put on the
   wire.
8. **The log**: one row in `invoices.deliveries`, the message with it. The answer is the document, its
   `deliveries` holding the row and `sendDefaults.warnings` the send's warnings.

**Three contexts.** The reads before the send run on the request's context and stop with
it. The send runs on a context the request's cancellation does not reach, bounded at
**30 seconds**: a browser that goes away must not abort a transfer the mail server may
already have accepted. The delivery row is written on an uncancellable context of its
own, bounded at **5 seconds** — never what is left of the send's 30, so a send accepted at
the 29th second is still logged — and the response is rendered uncancellable too,
bounded at 5 seconds of its own, so a caller that went away gets no error-level log for
a send that succeeded.

**The timeout caveat.** A send that times out after the mail server has taken the data
answers 502 `mail_failed` and logs nothing, though the mail may have gone. And the row's
five seconds include the delivery trigger's lock wait: the insert waits on the document
behind an anonymisation that holds the customer's documents
([Retention and personal data](#retention-and-personal-data)), so an erase that holds
them longer than five seconds leaves a sent mail with no row. A row that cannot be
written after a successful send — for that reason or any other — is a 500 and an
error-level log line naming the document id only, never the recipient, whose address may
be a person's being anonymised at that moment: the mail went, and the operator is told.

**Re-sending.** Sending twice is allowed and logged twice: a re-send is a legitimate act.
No suppression list is read — `communications.suppressions` is another module's table
([module boundaries](/en/contributing/module-boundaries/), rule 4). **A bounce goes to the envelope
sender**, the channel's address, not to the seller's Reply-To, and Vantigo
records none: a delivery row means the mail server accepted the mail, not that it
arrived. Point the channel at a mailbox someone reads if bounces matter. There is no bulk send.

**The rate limit.** 60 sends per client per 10 minutes (the policy `invoices-send`):
with an arbitrary override the endpoint is an authenticated relay through the
chosen channel, and a limit is cheap. It is counted per client IP address —
an office behind one NAT shares one budget — before the access check, so every request
to the endpoint counts, a refused one too. Over it is a 429 in the limiter's shape
everywhere in Vantigo — `application/json` `{"error": {"code": "rate_limited",
"message": …}}` with `Retry-After` — never a problem document.

**The texts.** A document whose buyer language is `en` is written in English, every other
in Norwegian (nb). `{number}` is the document's number, `{seller}` the seller snapshot's
legal name, `{amount}` the gross and `{open}` the open amount at the send, both as the PDF
prints money (`NOK 15 045,00`, `NOK 15,045.00`), `{due}` the due date as the PDF prints a
date (`31.10.2026`, `2026-10-31`), `{account}` the snapshot's bank account, `{iban}` and
`{bic}` its IBAN and BIC, and `{original}` the number of the invoice a credit note
credits.

Invoice, nb — subject `Faktura {number} fra {seller}`:

```text
Hei,

Vedlagt følger faktura {number} fra {seller} på {amount}, med forfall {due}.
{the payment paragraph}

Med vennlig hilsen
{seller}
```

Invoice, en — subject `Invoice {number} from {seller}`:

```text
Hello,

Please find attached invoice {number} from {seller} for {amount}, due {due}.
{the payment paragraph}

Kind regards
{seller}
```

Credit note, nb — subject `Kreditnota {number} fra {seller}`:

```text
Hei,

Vedlagt følger kreditnota {number} fra {seller} på {amount}, som krediterer faktura {original}.

Med vennlig hilsen
{seller}
```

Credit note, en — subject `Credit note {number} from {seller}`:

```text
Hello,

Please find attached credit note {number} from {seller} for {amount}, crediting invoice {original}.

Kind regards
{seller}
```

**The payment paragraph** of an invoice follows the open amount at the send, so a
re-send never asks for money that is not owed; a credit note has none:

| Open at the send | nb | en |
| --- | --- | --- |
| the whole gross | `Beløpet betales til kontonummer {account}. Merk betalingen med fakturanummer {number}.` | `Please pay {to}, quoting invoice number {number}.` |
| above 0, below the gross | `Utestående beløp er {open}, som betales til kontonummer {account}. Merk betalingen med fakturanummer {number}.` | `The outstanding amount is {open}; please pay it {to}, quoting invoice number {number}.` |
| 0 or below (paid or credited) | `Fakturaen er gjort opp. Det er ingenting å betale.` | `The invoice has been settled. Nothing is due.` |

An invoice with a KID is marked with it instead of its number: `Merk betalingen med KID
{kid}.` / `quoting KID {kid}.` in the same sentences.

**The IBAN form.** In English `{to}` is `to IBAN {iban} (BIC {bic})` when the snapshot has
an IBAN — the BIC in brackets only when it has one too — and `to account {account}`
otherwise: an English-language buyer is usually abroad and cannot pay a domestic
account. The Norwegian text always names the account. A seller without a bank account
cannot have issued (`seller_incomplete`), so the account is always there.

**The warnings** are never refusals: a send is never refused for one. They are on
`sendDefaults.warnings` and on the send's own response, and the server judges each
against today's business day from its own clock — never the browser, which has neither, and a
code is what a test with a fixed clock can pin.

| Warning | When |
| --- | --- |
| `delivery_preference_ehf` | the customer's current billing profile says `ehf`: the customer expects EHF, and an e-mailed PDF does not meet the e-invoicing duty — when this document cannot go as EHF |
| `ehf_preferred` | the same preference, **in place of** `delivery_preference_ehf`, when the caller can send as EHF on this installation (`capabilities.canSendEhf`) **and** the document's `ehf.blockedBy` is empty: send it as EHF instead ([Sending as EHF](#sending-as-ehf)). A document that cannot go — no Peppol id in its snapshot, no reference, already sent — keeps `delivery_preference_ehf` |
| `delivery_preference_other` | the profile says `efaktura` or `paper` |
| `buyer_norwegian_business` | the buyer snapshot has an organisation number and today is before 2027-01-01: from that day a Norwegian business must receive an e-invoice, and this is a PDF |
| `buyer_norwegian_business_required` | the same buyer from **2027-01-01**, when an e-mailed PDF no longer meets the B2B duty |

**The public-body half, dropped, and what replaces it.** The 1A review asked for a
warning when the buyer is a public body. The directory carries no such fact — "Public
sector" in [Customers](/en/reference/customers/#groups) is a group an installation may name, a word
of its own vocabulary, not a fact a module can read — so that half is not built, and no
fact is added to the contract for it. What the snapshot does carry is the buyer's
organisation number, which every public body and every Norwegian business has; the two
`buyer_norwegian_business` warnings key on it, and from 2027 the B2B duty makes that the
warning that matters.

**`sendDefaults`** — `{recipient?, preference?, warnings}` — is what the Send dialog opens
with: the customer's current invoice e-mail, the profile's invoice delivery preference,
and the warnings. It is on an issued document's `GET /{id}` and on the send's own
response only, and only for a caller who may send — `invoices:issue` on an installation
that can send: the customer's invoice e-mail sits behind `customers:view` in its own
module, and `invoices:access` alone must not widen that. A customer this module has
anonymised gets none, and the directory is not asked: a send to one is refused. A
payment's, a removal's, an issue's and a credit's responses never carry it, so no write
adds a directory call to its answer. It is the one directory read on an issued document,
and it is best effort: a directory that fails leaves `sendDefaults` out and logs at
warn, never a 500 on a read of bookkeeping material. The document's own `warnings`
(`issued_late`, …) are another list and never mixed with the send's. Where
`sendDefaults` would be, an anonymised customer's document answers `customerAnonymised:
true` instead, so the app offers no send; it is absent otherwise.

**The delivery log.** `invoices.deliveries` holds one row per mail the server took: the
recipient, the personal message (`''` for none), the subject as sent, the bare
Message-ID, the SHA-256 of the PDF attached, when, and the sender's user id. Every issued
document answers `deliveries`, the first first. **The recipient and the message are on
the wire only for a caller with `invoices:issue`**; a reader sees when each send
happened, by whom and its subject, not the address or the words. Two triggers hold the
log: `tr_deliveries_immutable` refuses a DELETE and every UPDATE but the recipient and
the message both to `''`, the rest of the row unchanged — the one write an anonymisation
makes ("invoices: a delivery is immutable") — and `tr_deliveries_parent` reads the
document's status and current customer `FOR SHARE` on INSERT, refuses a draft's
("invoices: a delivery needs an issued document"), and then blanks the recipient and the
message when the customer has been anonymised.

**The anonymised customer.** A send reads its recipient before it sends and writes its
row after; an anonymisation committing in between would otherwise blank the rows that
existed and leave the new one holding the person's address, for good.
`invoices.erased_customers`, written by the erase under a lock on the customer's
documents, closes that: a send after the erase is refused `customer_anonymised`; a row
written while the erase holds the documents waits on the trigger's `FOR SHARE` and, once
the erase commits, sees the marker and is written with `''`; a row written after the
erase is blanked the same way; a row written before it is blanked by the erase. The check
is the trigger's because only a statement run after the lock wait sees an erase that
committed during it — the inserting statement's own snapshot was taken before. The
trigger reads the document's current customer, so a merge in between is covered too. A
delivery whose recipient is `''` is one whose customer was anonymised; its message is
blanked with it, as a payment's note is.

**The usage.** A document sent counts once in the installation's usage, which an operator may
bill by ([Usage metrics](/en/reference/usage-metrics/)), in the transaction that records the
hand-over, one metric per channel: `invoices.sent.email` with the `deliveries` row,
`invoices.sent.ehf` and `invoices.sent.efaktura` when the channel's worker records the
provider's acceptance with its `provider_ref`, and `invoices.sent.print` when [send all](#send-all)
ends a job `awaiting_print`. A transmission without a `provider_ref` — its answer was lost, or
was a 422 on a retry — counts nothing until it settles on a proof that the provider had it: the
provider's event or status, or a person resolving it as delivered. One that settles without proof,
refused or resolved as failed, is never counted. Each transmission counts at most once, and a
document sent twice counts twice.

### Send all

Phase 6 delivery E-1 (design I35, I36;
[plan](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/plans/2026-11-18-invoices-phase6-e-plan.md),
E1–E9 and readings E2–E6, E13) sends many issued documents in one action, on migration
`00205_invoices_send_jobs.sql`. `POST /invoices/send-batches` (`invoices:issue`) takes
exactly one of `invoiceIds` — 1 to 500, a repeat dropped — and `billingRunId`, a run
`done` or `cancelled` (else 409 `billing_run_not_finished`; 404 for an unknown run),
whose every document its items made is asked for. Neither, both, none or a run that
made none is 400 `send_batch_empty`; past 500, 400 `send_batch_too_large`. The rate limit
counts **documents, not calls**, per principal — a person or an API key's integration user:
500 per 10 minutes (`sendAllPolicy`, through `ratelimit.Limiter.HitN`), else 429
`send_batch_rate_limited` and nothing is written.

**The batch and the job.** One transaction writes an `invoices.send_batches` row
(`source` `selection` or `billing_run`, `billing_run_id` exactly with the second,
`requested_by`) and one `invoices.send_jobs` row per document, then notifies the live
topic. A document is not queued but written `skipped` at once, so the answer lists every
document asked for:

| Code | When |
| --- | --- |
| `invoice_draft` | the document is a draft |
| `invoice_not_found` | no document has the id |
| `already_delivered` | the document is delivered already, on **any** channel (reading E2): an e-mail in `invoices.deliveries`, a transmission EHF or eFaktura `queued`, `submitted`, `delivered` or `unconfirmed`, a manual delivery not removed, or a send job of any batch `awaiting_print` or `printed` (`DeliveredDocuments`) |
| `send_uncertain_elsewhere` | a send job of any batch may have mailed it: `uncertain`, or `failed` `mail_failed` (`UncertainDocuments`). It is never sent again by send all |
| `send_in_progress` | another batch's job for the document is `queued` or `sending`: `ux_send_jobs_live` allows one, and the insert's `ON CONFLICT DO NOTHING` waits for a racing enqueue's commit, so two batches at once end in one job and one skip |

Per document, not per channel: a document mailed by hand and then sent as EHF by send all
would be delivered twice, so any delivery skips it, and a second Send all over the same
documents — a run sent again — sends none of them twice. A second channel is the document's
own send. A job's states:

| State | Meaning | Moves to |
| --- | --- | --- |
| `queued` | waiting, due at `lease_until` (null: at once) | `sending` |
| `sending` | claimed: `lease_id`, `lease_until`, `started_at` | `sending` (a reclaim), `queued` (a retry or a release), or an end state |
| `sent` | e-mailed; `delivery_id` the log row | — |
| `handed_over` | an EHF or eFaktura queued for its worker; `transmission_id` | — |
| `awaiting_print` | left for the print ZIP; its PDF stored | `printed` |
| `printed` | confirmed posted | — |
| `skipped` | nothing tried; `code` | — |
| `failed` | a refusal, or the last attempt; `code` | — |
| `uncertain` | `send_uncertain`: a reclaimed e-mail with no delivery logged | — |

`tr_send_jobs_immutable` refuses a DELETE, a change of `id`, `batch_id`, `invoice_id` or
`created_at`, and any state move but those; `tr_send_batches_immutable` refuses a DELETE
and every change but `finished_at` set once. `invoice_id` carries no foreign key, as a
billing run item's documents do not: a draft asked for may be deleted. Neither table
holds personal data — the recipient stays in `invoices.deliveries`, and `detail` is the
module's own sentence, never a provider's body — so an erasure blanks nothing here. A
batch's `finished_at` is set by the write that ends its last live job, by the enqueue when
nothing was queued, and by the worker's sweep for a batch whose last write was lost.

**The channel**, chosen when the job runs and never at enqueue (reading E3): the
lookups leave the process. `chooseSendChannel` (`send_channel.go`) is a pure function of
the customer's billing profile (`Type`, `InvoiceDelivery`, the invoice e-mail), the
document (a credit note, and an organisation number on its snapshot), today, and what
the installation can send by (`mailAvailable`, `ehfAvailable`, `efakturaAvailable`):

| Customer | Channels tried | When they run out |
| --- | --- | --- |
| prefers `ehf` | EHF | — (`failed ehf_unavailable` when EHF cannot send) |
| prefers `efaktura` | eFaktura; a credit note as a person without a preference, eFaktura left out | — (`failed efaktura_unavailable` when eFaktura cannot send) |
| prefers `email` | e-mail | — (`skipped buyer_norwegian_business_required` for a Norwegian business from 2027-01-01; `failed mail_unavailable` without mail) |
| prefers `paper` | print | — |
| a person, no preference | eFaktura (not for a credit note, and only while it can send), e-mail (with an invoice e-mail and mail), print | — (from 2027-01-01, when the snapshot has an organisation number: no e-mail and no print, `skipped buyer_norwegian_business_required`) |
| a business, no preference | EHF (while it can send), e-mail | `skipped buyer_norwegian_business_required` instead of e-mail for a Norwegian business from 2027-01-01 (reading E5); `failed mail_unavailable` or `no_invoice_email` |

A customer the directory does not know is a business when the snapshot has an
organisation number, a person otherwise. **A preferred channel that refuses fails the job
with its code**: nothing else is tried, and sending another way is a person's call. On the
path without a preference, a refusal that means "not by this way" moves on to the next
channel — eFaktura's `efaktura_not_found`, `efaktura_due_too_soon`,
`efaktura_due_too_far`, `currency_not_nok` and `kid_missing`, EHF's `no_peppol_id` and
`peppol_not_receivable` — and any other refusal fails the job. The duty's day is
`b2bDutyFrom`, the single send's, judged on today's business day.

**The worker `invoices-send`** (`send_worker.go`), always on, every 5 s, at most 50 jobs a
cycle; SMTP's pacing is the mail driver's. It is the billing worker's shape: `ClaimSendJob`
is one UPDATE over a `FOR UPDATE OF j SKIP LOCKED` pick of the oldest job `queued` or
`sending` whose `lease_until` is null or past, setting `sending`, `attempts + 1`,
`started_at` and a lease of 3 minutes, and answering the state and `started_at` the job
had before; it commits before any send. The job runs on a context bounded by the lease
less a margin of 60 s — the SMTP send's 30 s, the delivery row's 5 s and the outcome
write's 10 s, which run uncancelled after it, with room to spare — under the batch's
requester as the principal, so each core records the requester as the sender. In order:
the requester still active and holding `invoices:access` and `invoices:issue`
(`Access.UserHolds`; else `skipped requester_not_allowed`); the document, issued, not
delivered meanwhile and not uncertain elsewhere (else `skipped`); the billing profile and the installation's channels, on the pool; the
rule; then each channel, recorded on the row (`SetSendJobChannel`) before it is tried,
through the send's own core — `sendEmailCore`, `sendEhfCore`, `sendEfakturaCore`, the
handlers' cores with no request — or, for print, the stored PDF, stored now when it never
was, and the job `awaiting_print`. No core calls out of the process under a lock. Called
from the worker (`withSendAll`), each core re-checks `DeliveredDocuments` and
`UncertainDocuments` on the document's lock — the EHF and eFaktura cores inside the
transaction that queues the transmission, the e-mail core in a short one just before the
SMTP call, which no lock may span — and refuses `already_delivered`, which the job records
`skipped`: a delivery another way between the worker's reads and the send is seen. The
outcome is written in a transaction of its own, the document's lock first and then the
job (lease-checked), with `invoices.send_job.finished` and the batch's end.

A refusal is final. An unavailability — a 502 or a 503: `mail_unavailable`,
`peppol_lookup_failed`, `efaktura_lookup_failed`, `storage_unavailable`,
`ehf_unavailable`, `efaktura_unavailable` — puts the job back `queued`, its channel cleared, due one minute per attempt later, five
attempts in all, then `failed`. `mail_failed` is not retried: the
mail server may have taken it. An error is the same as an unavailability, logged, its
last `send_error`. A worker stopped mid-job releases it uncounted, its channel cleared too:
a job whose channel is null is never judged a reclaim.

**At most once for e-mail** (reading E4). SMTP has no idempotency key and the delivery
row follows the send, so a job **reclaimed** in `sending` that chose e-mail is `sent` when
a delivery of its document was logged at or after the lost claim's `started_at`, and
`uncertain` (`send_uncertain`) otherwise — never mailed again by itself; a sent mail
whose row could not be written is `uncertain` too. A reclaimed EHF or eFaktura job is
`handed_over` when its live transmission exists, and runs again otherwise: the core's
`ActiveTransmissionExists` under the document's lock makes that safe. An
`ehf_already_sent` or `efaktura_already_sent` on a fresh job is `skipped
already_delivered`.

**Print** (reading E13): there was no print batch for invoices — reminder print batches
are letters'. `GET /send-batches/{id}/print.zip` (`invoices:issue`) answers a ZIP
(`archive/zip`, stored, not deflated) of the batch's `awaiting_print` jobs' **stored**
PDFs, verified against their hashes and never rendered again, each `<number>.pdf`,
**streamed** onto the response one document at a time; 404 when none awaits print. Before
the first byte every document's object is checked to exist — 503 `storage_unavailable`
when the store cannot be read, 500 when an object is gone; a failure after it cuts the ZIP
short and is logged.
`POST /send-batches/{id}/posted` (`invoices:issue`, `{postedOn}` from the batch's day to
today, else 400) takes, for each job awaiting print, the document FOR UPDATE and then the
job: an invoice gets a manual delivery of kind `posted` on `postedOn`, as
`POST /{id}/manual-deliveries` records one, and the job becomes `printed`; a credit note,
which records no delivery (`credit_note_no_reminders`), only becomes `printed`.

`GET /send-batches/{id}` (`invoices:access`) answers the batch, its jobs counted by state
and every job with its document's number, its customer's name from the directory, its
channel, state, code and detail; `GET /send-batches?billingRunId=` lists a run's batches,
newest first. A batch made in the last 7 days with jobs `failed` or `uncertain` is an
attention item, `sendBatchNotSent` ([Attention](#attention)).

## Sending as EHF

`POST /invoices/{id}/send-ehf` queues an issued document's EHF — the UBL of
[The EHF document](#the-ehf-document), the stored PDF embedded — for the Peppol network.
It needs `invoices:issue` and takes no body. It does **not** call the access point: it
judges, renders, re-checks the receiver, stores the UBL and writes one row in
`invoices.transmissions` as `queued`, and the `invoices-ehf` worker submits what is
queued. In order:

1. **503 `ehf_unavailable`** when the installation cannot send as EHF —
   `INVOICES_EHF_ENABLED` off, the Peppol lookup disabled, no access-point credentials
   stored, or no seller Peppol id — judged before anything is read, as meta's
   `ehfAvailable` is.
2. 404; 409 `invoice_draft` on a draft; 409 `customer_anonymised` when this module has
   anonymised the document's customer.
3. **409 `no_peppol_id`** when the buyer snapshot has no Peppol id, or one that is not
   `<scheme>:<value>` — the snapshot is the document's, so one issued before the customer
   got a Peppol id is credited and issued again, or e-mailed.
4. **409 `buyer_reference_missing`** when neither `yourReference` nor `orderReference` is
   set (`PEPPOL-EN16931-R003`); drafts warn of it early (`ehf_buyer_reference_missing`,
   [Drafts](#drafts)).
5. **409 `ehf_already_sent`** while a transmission of the document is `queued`,
   `submitted`, `delivered` or `unconfirmed` — read without a lock for a quick answer, and
   judged again in step 9.
6. **The render.** The stored PDF, through the download's own path (503
   `storage_unavailable`; 500 for a stored object gone or altered), the UBL rendered from
   the document's rows, the seller's current Peppol id and those PDF bytes, and
   [the pre-check](#the-pre-check) on the bytes: a failed rule is **409 `ehf_invalid`**
   with `rules` — each `{id, message}`, the official rule id where there is one. A broken
   invariant is a 500 and an error log. Cheap and local, before the network.
7. **The re-check.** The receiver — the snapshot's Peppol id — is looked up on the Peppol
   network now, outside any lock, never read from the customers module's stored answer:
   not registered, or registered without this document's type (an invoice or a credit
   note), is **409 `peppol_not_receivable`** with `peppolRegistered` and
   `peppolCanReceive`; a network that cannot answer is **502 `peppol_lookup_failed`**,
   logged by its kind (`timeout`, `network`, …) and never with the identifier.
8. **The UBL stored once** by its SHA-256 under `documents/<id>/<number>-<sha256>.xml` in
   the `invoices` scope (`application/xml`), outside any lock — `Exists` before `Put`, so
   a send after a cancel that renders the same bytes stores nothing again; 503
   `storage_unavailable`. **The reuse rule:** when any of the document's transmissions is
   `failed` with `resolved_by_user_id` set — it was `unconfirmed`, and a person resolved
   it as failed — its bytes may have reached the receiver, so the new transmission
   carries the same object, hash, PDF hash and sender as the newest such one, read back
   and verified against its hash (a 500 when it is gone or altered). All of the
   document's rows are looked at, not only the latest: a reused send that is then
   cancelled leaves the next send carrying the same bytes still. Without one, after any
   other `failed`, or a `cancelled`, the send renders fresh, so a corrected seller id or
   a mapping fixed in a later release is not locked out.
9. **One transaction**: the document `FOR UPDATE` — two sends serialise on it; the
   anonymisation judged again (an erasure that committed meanwhile has, by then); the
   access-point credentials row `FOR SHARE` — a `DELETE` of them locks it `FOR UPDATE`
   and counts what is in flight, so it either waits and is refused
   `transmissions_active`, or commits first and the send finds no row (503
   `ehf_unavailable`); `ehf_already_sent` judged again; then the row: `queued`, a fresh
   idempotency key, the sender (the settings' Peppol id) and the receiver, the document
   type and process, the UBL's key and hash, the PDF's hash, the lookup it was queued
   under, queued and due now, and who sent it. **The floor** is `ux_transmissions_active`
   — one live transmission per document — whose violation is `ehf_already_sent` too; the
   insert trigger's own refusal of an anonymised customer, an erasure committing after
   the judgment, is `customer_anonymised` — never a 500. The locks are always taken in
   this order — the document, then the credentials — and the workers lock no document,
   so the send cannot deadlock against them.
10. The answer is the document with its `ehf` block, without `sendDefaults`.

It is rate limited apart from the e-mail send: 60 per client per 10 minutes under the
policy `invoices-send-ehf`, counted as `invoices-send` is.

**Cancel.** `POST /{id}/transmissions/{transmissionId}/cancel` (`invoices:issue`, no body)
cancels a transmission only while it is `queued`, **never attempted** — the worker
stamps `submit_attempted_at` immediately before it calls the provider — and not leased
by a worker at that moment; anything else is **409 `transmission_not_cancellable`**: once
the provider may hold the document, only its outcome decides. A transmission named under
another document is a 404. A cancelled transmission lets the document be sent again.

**Resolve.** `POST /{id}/transmissions/{transmissionId}/resolve` (`invoices:issue`) takes
`{outcome, note}` — `outcome` `delivered` or `failed` (anything else a 400; the query
also refuses any other outcome on its own), `note` 1 to 500 characters once trimmed —
and resolves only an `unconfirmed` transmission, recording the outcome, who and the
note; anything else is **409 `transmission_not_resolvable`**. `delivered` closes it with
its delivery time; `failed` lets the document be sent again, with the same bytes (the
reuse rule).

**The UBL.** `GET /{id}/transmissions/{transmissionId}/ubl` (`invoices:access`) answers
the stored UBL as `application/xml`, named as the PDF is, with the transmission's id
added — `faktura-1001-1001.xml`, `invoice-…`, `kreditnota-…` or `credit-note-…` by the
document's kind and the buyer's language — never cached — read whole and verified
against the transmission's `ubl_sha256`. A stored object gone or altered is a 500 and an
error log, never a render; a store that cannot be read is 503 `storage_unavailable`.

**The `ehf` block.** Every issued document answers `ehf` (a draft has none): `{status,
queuedAt?, submittedAt?, deliveredAt?, failedAt?, providerRef?, reason?, canSend,
blockedBy?, preference?, buyerPeppolId?, transmissions}`. `status` and the four
timestamps are the latest transmission's, or `not_sent`. `transmissions` is every one,
the newest first — `{id, status, provider, idempotencyKey, receiverParticipant,
ublSha256, queuedAt, submitAttemptedAt?, submittedAt?, deliveredAt?, failedAt?,
cancelledAt?, providerRef?, reason?, resolvedByUserId?, resolutionNote?, ublUrl}`,
`resolvedByUserId` absent when the machine resolved it — the provider's evidence or its
event — and `submitAttemptedAt` the crash marker — when the worker last stamped it,
right before calling the provider; absent while the transmission was never attempted,
which is when a queued one can still be cancelled. **`providerRef`, `reason` and
`submitAttemptedAt` are answered only to a caller with `invoices:issue`**; `reason` is
`last_error` with every e-mail address replaced by `<e-mail>` and every `NNNN:`
participant identifier by `<participant>`, cut to 500 characters on a character boundary
— never the provider's words to a reader. **`canSend`** is what the send would answer
without the network and without a render, and **`blockedBy`** names the first refusal:
`ehf_unavailable`, `customer_anonymised`, `no_peppol_id`, `buyer_reference_missing`,
`ehf_already_sent`, or `ehf_invalid` for a line in VAT category K — the one pre-check
rule the lines alone decide; every other `ehf_invalid` is found at the send.
**`preference`** (the billing profile's invoice delivery) and **`buyerPeppolId`** (the
customer's current Peppol id) are answered by `GET /{id}` only, to a caller with
`invoices:issue`, from the same best-effort directory read as `sendDefaults` — on an
installation that can send as EHF as well as on one that can mail, since an EHF-only
installation has no SMTP — and are absent when the directory could not be read. The list
answers `ehfStatus` on each issued document: its latest transmission's status, or
`not_sent`, the page's in one query.

**Channel precedence** is the app's: the receiver's acceptance is known only at the
send's re-check. The e-mail dialog's `ehf_preferred` (in place of
`delivery_preference_ehf` when the caller can send as EHF and nothing blocks the
document) says so; neither channel is refused for the other.

### Workers

Two background workers carry a queued transmission to its outcome
([design D9](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-10-03-invoices-ehf-peppol-kid-design.md)).
A third, `invoices-reminders`, sends the reminder letters and runs on every
installation ([The worker](#the-worker)); a fourth, `invoices-payments`, carries Vipps
payments to their end while `INVOICES_VIPPS_ENABLED` is on
([Capture and the reservation](#capture-and-the-reservation)); a fifth,
`invoices-billing`, carries billing runs and runs on every installation
([The billing worker](#the-billing-worker)); a sixth, `invoices.allocation_reconcile`,
gives back the order allocations no draft holds and runs on every installation
([Releases](#releases)); a seventh, `invoices.credit_moves`, moves a credit note's surplus
the issue's follow-up left and runs on every installation ([Customer credit](#customer-credit)). The first two run only when `INVOICES_EHF_ENABLED` is on — off, neither is handed to the
runner — and both run with `PEPPOL_LOOKUP_ENABLED` off too: what is already submitted
still completes, the 48-hour age cap still reaches a `queued` row (it makes no call),
and short of it a `queued` row is left alone, unleased, said in one log line when the
number left changes or an hour after it last was. Each builds the access-point adapter
from the credentials row on every claim or drain. When it cannot — no credentials row,
a key that cannot be opened, settings that do not decode — it logs at error and sets
`rejected_at`, which meta reports as `accessPointCredentialsRejected`; the claimed row
waits an hour, uncounted, and the drain waits for its next cycle. Every time they judge is the module clock's; no
document is locked and no call is made inside a transaction.

**`invoices-ehf`** polls every 5 seconds. It claims one due row at a time by a
conditional `UPDATE` with a **60-second lease** (`FOR UPDATE SKIP LOCKED`, the
communications outbox's shape) and makes **exactly one provider call per claim**,
bounded to 30 seconds. Every completion names the lease and the status the claim saw;
when either changed — the events worker moved the row, or the lease ran out and another
worker took it — the completion changes nothing and is logged at debug. `last_error` is
always redacted as `reason` is. What a claim does depends on the row:

- **`queued`.** First **the age cap**: a row queued more than **48 hours** ago becomes
  `unconfirmed` when `submit_attempted_at` is set — the provider may have the document —
  and `failed` when it never was. Attempts are never capped. Then, when the lookup the
  row was queued under is more than 24 hours old, the receiver is looked up again (a
  lookup, not a provider call) and the `lookup_*` columns refreshed; a receiver no longer
  registered or no longer taking the document type ends the row `failed` with
  `receiver_not_receivable`, the marker untouched. A lookup that fails counts an attempt
  and waits on the backoff, as a store that cannot be read does. Then the adapter, the stored UBL read — bounded as a provider call is — and
  checked against `ubl_sha256` (gone or altered: an error log and an hour's wait — never
  a new render). A claim with less of its lease left than the call may take (30 seconds)
  stops there: the row is due again at once, unmarked and uncounted. Then **the crash
  marker** `submit_attempted_at`, stamped and committed immediately before `Submit`:
  - accepted → `submitted` with the provider's reference and `submitted_at`, the first
    probe five minutes out;
  - **the 422 rule** — the provider answers a validation refusal and a duplicate
    idempotency key alike: when the marker was NULL before this claim it is a
    validation refusal, `failed` with the provider's messages; when it was already set it
    may be the duplicate of a submission that went through, so the row becomes
    `submitted` **without a reference**, for the event drain to match by its key;
  - a transport failure, a timeout or a 5xx → still `queued`, `submit_attempts` + 1, and
    the next attempt after `min(3600, 2^n)` seconds; the marker stays set — the outcome
    is unknown, and the retry goes under the same idempotency key;
  - 429 → the provider's `Retry-After` (seconds or an HTTP date), a minute when it names
    none; 401 or 403 → an hour, `rejected_at` set and an error log; a receiver scheme
    the adapter cannot map → `failed`. These three prove the provider did not take the
    document: none counts an attempt, and each puts the marker back to what it was
    before the claim.
- **`submitted` with a reference** is probed with `Evidence` on a cadence by
  `poll_attempts` — 5 minutes after the submission, 15 after the first probe, then
  hourly. The evidence is the status: not yet available means not yet delivered, an
  answer means **`delivered`** (`delivered_at` the probe's time) even if the provider's
  event was lost. **Seven days after `submitted_at`** without an outcome the row becomes
  `unconfirmed`. A probe answered 429 or 401/403 is treated as the submit's is — the
  `Retry-After`, or an hour with `rejected_at` set — and counts no probe. `submitted`
  **without** a reference is never probed: it is looked at hourly and becomes
  `unconfirmed` at seven days, never probed again.
- **`delivered`** without its evidence stays claimable: the next claim fetches the
  evidence again and stores it once — `Exists` before `Put` — beside the document's PDF:
  the provider's receipt as `documents/<id>/<number>-<transmission>-receipt.json` and the
  document the provider actually transmitted (Storecove regenerates the UBL it was
  given) as `…-delivered.xml`; `evidence_object_key` is the receipt's key and
  `evidence_sha256` the hash of the receipt **as stored** — an object an earlier claim
  stored is kept and read back for it, since every fetch of the evidence differs (its
  document URLs are presigned and expire). A failed fetch or store is retried on the
  probe cadence.
- **`unconfirmed`** is a person's to resolve ([Resolve](#sending-as-ehf)). With a
  reference the worker still probes it **once a day for thirty days** — the thirty days
  after the seven — and when the evidence answers it resolves the row itself:
  `delivered`, `resolved_by_user_id` NULL and the note "Resolved by the provider's
  evidence." After the thirty days, or at once without a reference, `next_attempt_at` is
  `'infinity'` and the row waits for a person.

**`invoices-ehf-events`** polls every 30 seconds and drains the provider's event queue
(Storecove's pull queue: `GET webhook_instances/`, `DELETE webhook_instances/{guid}`)
under a PostgreSQL advisory lock (key `0x494E5645484631`, "INVEHF1"), so one replica
drains at a time. It asks the provider nothing unless a row awaits an event — one
`submitted`; `unconfirmed` and still probed, or without a provider reference and queued
less than fourteen days ago; or `queued` with the marker set — and then reads until the
queue is empty, at most 500 events a cycle; the next cycle reads on. An `unconfirmed` row
parked at `'infinity'` with a reference waits for a person and is not listened for; one
parked without a reference is, for fourteen days from its queueing, since an event
matched by its idempotency key is the machine's only way to resolve it. An event for any
row still in the queue is applied whenever a drain runs. Each event is applied **idempotently and without a row lease**: matched
by its provider reference, or by its idempotency key when the row never learned the
reference (which it then takes), and only while the row is `queued`, `submitted` or
`unconfirmed`. `succeeded` makes it `delivered` at the worker's clock (Storecove's
events carry no time); `failed` and `no_action_taken` make it `failed` with the
provider's reason, redacted; any other state changes nothing. An `unconfirmed` row so
resolved — delivered or failed, the machine's verdict either way — carries the note
"Resolved by the provider's event." and no user; resolved as failed, it does not make
the reuse rule hold the next send to its bytes, which only a person's verdict does. An event that
matches no row in flight — a duplicate, a row the probe already delivered, a failed row,
a submission not of this installation — is logged by its guid. **Every event read is
acknowledged**, so **an installation must have its provider account to itself**: another
system on the same account would lose its events. An event the database refuses — a
value the column cannot hold (SQLSTATE class 22), a constraint (class 23) or a trigger's
refusal (`P0001`) — would be refused every cycle and, the queue being first in, first
out, hold every event behind it: it is **dead-lettered**, logged at error with its guid,
reference, state and SQLSTATE (never the provider's wording), and acknowledged. Any
other failure to apply it — a lost connection, a lock timeout — and a read or an
acknowledgement that fails end the cycle unacknowledged, and the next one reads the same
event again.

**Any event not recognised as a submission's is stored before it is acknowledged**,
since the acknowledgement deletes it at the provider. The adapter calls an event
`received` when its type is `received_document`, whose `document_guid` becomes
`provider_ref`, and `other` when it is any other type or does not decode. Both names are
from Storecove's public API document (2.0.1) and have not been confirmed against an
account, so the provider's answer is kept whole in `invoices.received_documents` in every
case. The row is committed first. The same queue entry read again adds no row and is
acknowledged; another entry naming the same document is a row of its own, since it may say
something else and is the only copy. A failed insert, **whatever its
SQLSTATE**, ends the cycle with the event unacknowledged; there is no dead letter here. So
that no event can be one the table refuses, `raw_notice` is `bytea` with no limit of its own
(the adapter reads at most 20 MiB), and an entry id or a document reference longer than 200
bytes or holding a NUL is stored as `sha256:` and its hash. A cycle that kept anything logs
one warning with the count and nothing of the content. An answer that cannot be stored under
an entry id or acknowledged — larger than 20 MiB, not JSON, or without a `guid` that is a
non-empty string — is neither deleted nor skipped: `accesspoint.ErrUnreadableEvent` ends every
cycle with *the access point's queue is blocked* and the reason in the log, until the provider
removes it ([When sending fails](/en/admin/e-invoicing/#when-sending-fails)). An `other` can be
a submission event whose fields had an unexpected type, so it may concern a document of ours;
the evidence probe still follows that row. The rows are not processed: Vantigo
does not receive e-invoices yet, and the queue is still read only while a row of our own
awaits an event.

## Sending as eFaktura

Phase 6 delivery D
([design](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-11-17-invoices-phase6-design.md)
I29–I35, [plan](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/plans/2026-11-18-invoices-phase6-d-plan.md))
sends an issued invoice to a person's online bank as eFaktura, and with it an
AvtaleGiro claim when the person has a mandate, through Mastercard Payment Services
(MPS), on migration `00201_invoices_efaktura.sql`.

### The port and the adapter

`internal/consumerinvoice` is a platform package beside `internal/payments`: values and
one interface, no SQL, no module import (`purity_test.go`). `Provider` has `Lookup`
(batched to 1 000), `Send`, `Status`, `Cancel`, `Mandates` (the delta queue, one page
per request id), `Covers` (whether a mandate covers an amount — the payer's limit is
never answered) and `Verify`. A consumer's key has phone, e-mail, date of birth, name and
address, and **no field for a national identity number**. The errors are
`ErrUnauthorized`, `ErrThrottled`, `ErrDuplicate` and `ErrRefused{Code, Text}`; any other
is retryable. `consumerinvoice/mps` is MPS: the Kombo submitter service over SOAP with a
WS-Security user, in the variant where MPS hosts the PDF Vantigo sends, and the creditor
Mandate API over REST, both over mutual TLS with the operator's client certificate. A SOAP
fault comes back as HTTP 500 and is read from the body. `mps/mpstest` is its fake, for
tests only (depguard's `test-fakes`): a TLS listener that requires a client certificate,
MPS's matching rule, shipments whose states advance by the test's clock, cancellation
until 14:00 the day before the due date, the paged mandate queue with replay, coverage,
and failures injected per operation with `FailOn` and `RefuseOn`.

`contractscalls`' `consumerProvider` opens it from the stored settings and the operator's
files (`INVOICES_MPS_*`), dialling through `Deps.HTTPTransport`; every call is reported as
`ConsumerInvoice.<Method>`, and none is made inside a transaction.

### The consumer provider's settings

`invoices.consumer_provider_credentials` is one row: `provider` `mps`, `settings_json`
(`efakturaAgreement` and `avtalegiroAgreement`, each `none`, `pending` or `active`;
`creditorAccount`, 11 digits; `brandName`, at most 40; `abbreviatedName`, at most 10),
`secret_ciphertext` — an optional Mandate API certificate and key, sealed under
`invoices/consumer-provider-credential`, `''` for none — `rejected_at`, and the daily
housekeeping's lease (`housekeeping_at`, `housekeeping_lease_until`). The issuer is the
seller's organisation number; no MPS id is stored. The submitter's certificate, key, user
and password are the operator's, read from files when the adapter is opened. A PUT keeps
an omitted certificate by opening and sealing it again from a `FOR UPDATE` read; a
DELETE is 409 `transmissions_active` while an eFaktura is queued, submitted or
unconfirmed, or a claim is submitted, accepted or asked to cancel. `efakturaAvailable` is
`INVOICES_EFAKTURA_ENABLED` on, the row stored and its eFaktura agreement `active`.

### The consumer lookups

`invoices.consumer_lookups`, keyed by `customer_id`: `status` `found`, `not_found`,
`blocked` (found, and blocking this issuer) or `ambiguous`, `efaktura_identifier` (9
digits, set only when found), `auto_accept`, `has_agreement`, `checked_at`,
`next_check_at`. **Sendable** is `found` and `auto_accept OR has_agreement`. No name,
phone or e-mail is copied: the key is read from the billing profile each time —
`InvoiceEmail`, `Phone` (given `+47` when eight digits), `DateOfBirth`, the name split at
its last word, the invoice address. Only a person is looked up; one whose keys do not
satisfy MPS's matching rule (two of phone, e-mail and date of birth; or one with the
name, address or postal code; or the name, address and postal code) is stored
`not_found` with no call. Each answer is due again after seven days; a send refreshes one
older than that, and the worker the due ones, up to 1 000 a day.

### The send

`POST /{id}/send-efaktura` (`invoices:issue`, 60 per client per 10 minutes), in order:

1. 503 `efaktura_unavailable`, before anything is read.
2. 404; 409 `invoice_draft`; 409 `efaktura_credit_note`; 409 `customer_anonymised`.
3. 409 `currency_not_nok`; 409 `kid_missing`.
4. The due date on the business day: 409 `efaktura_due_too_soon` before today + 3, 409
   `efaktura_due_too_far` after today + 12 months.
5. The lookup, refreshed outside any transaction when older than seven days (502
   `efaktura_lookup_failed`); 409 `efaktura_not_found` with `efakturaReason` —
   `not_found`, `blocked`, `no_agreement` or `ambiguous` — unless sendable.
6. 409 `efaktura_already_sent` while an eFaktura is live.
7. **The claim**: AvtaleGiro on, the customer's newest `active` mandate, the due date at
   least the fourth calendar day after the next working day still before 14:00 in Oslo,
   and `Covers(mandate KID, open amount)` true — asked outside any transaction. Otherwise
   none, and the answer says why: `avtalegiro_off`, `avtalegiro_no_mandate`,
   `avtalegiro_due_too_soon`, `avtalegiro_limit` or `avtalegiro_check_failed`.
8. The stored PDF (503 `storage_unavailable`, 500 a stored object gone or altered).
9. Under the document's `FOR UPDATE` and the settings' `FOR SHARE`: the anonymisation
   and `efaktura_already_sent` judged again; the transmission inserted (`channel`
   `efaktura`, provider `mps`, a fresh `shipment_id` and transaction id —
   `idempotency_key` — the identifier, `payment_type` `efaktura` or `both`, the PDF's key
   and hash); the claim inserted `submitted` with the open amount, the due date and the
   mandate's KID; and their events.

The answer is 200 with `invoice` — the document, its `efaktura` block — and
`avtalegiro` (`included`, `reason`). The block's `canSend` and `blockedBy` judge steps 1
to 6 without the network.

**The transmission's channel** (reading 2): `invoices.transmissions` gains `channel`
(`ehf` or `efaktura`, default `ehf`), `efaktura_identifier`, `shipment_id`,
`payment_type`, `pdf_object_key` and the state column `provider_status`. The nine Peppol
columns lose `NOT NULL` under `ck_transmissions_channel`: an `ehf` row has all nine and
none of the four, an `efaktura` row the reverse. `ux_transmissions_active` is
`(invoice_id, channel)`, so an EHF and an eFaktura of one document are different sends.
`refuse_transmission_change` is 00036's with `provider_status` among the state columns.
Every EHF query filters `channel = 'ehf'`; the list's `efakturaStatus` reads the same
query on the other channel.

### The claim

A second live claim on one invoice is 409 `avtalegiro_claim_exists`. A credit note's issue
cancels at once a claim whose eFaktura was never handed over, and the worker never asks
MPS to cancel it; a cancellation MPS refuses puts the claim back as `accepted` only when the
bank had accepted it, else `submitted`.

`invoices.avtalegiro_claims`: `invoice_id`, `transmission_id`, `mandate_id`, `amount`,
`due_date` and `kid` — what was claimed, frozen — and its state: `status`
(`submitted`, `accepted`, `rejected`, `cancel_requested`, `cancelled`, `paid`),
`attention` (the bank's flag that the amount is above the payer's limit),
`rejection_code`, `rejection_text` (redacted, 500 characters), the worker's lease and a
stamp for each state. `tr_avtalegiro_claims_immutable` refuses every DELETE and every
change but the state's; a rejected, cancelled or paid claim is final.
`ux_avtalegiro_claims_live` allows one submitted, accepted or cancel-requested claim
per invoice. **A credit note's issue** moves its invoice's live claim to
`cancel_requested` on the issue's transaction (reading 15); the worker carries it to MPS.
A paid claim is left as it is. **An invoice settled another way** — paid by hand, with
credit, by a split, a queue apply or a rounding, or written off — has its live
(`submitted` or `accepted`) claim asked to cancel by the worker's sweep each cycle
(`CancelSettled`, `RequestSettledClaimsCancel`: gross less what issued credit notes took
less `settled_amount`, B-1's `moved_amount` in it, at 0 or below), unless the provider
already refused to cancel it (`cancel_refused_at`); a claim whose eFaktura was never
handed over is cancelled outright, as on a credit note. Every move to `paid` — a match, a
queue apply, a keep-as-credit or the settling below — publishes
`invoices.avtalegiro.claim_changed` on its transaction (`payClaimOfDebit`).

### The mandates and the customer KID

`invoices.avtalegiro_mandates`: `kid` (unique), `customer_id` (NULL while unresolved),
`status` (`active`, `inactive`, `pending`, from `ACTV`, `INAC`, `PEND`; a deleted mandate
is `inactive`), `notify_by_mail`, `provider_seen_at`, `resolved_by_user_id`. No limit is
stored. The worker drains the queue once a day; a mandate's customer is the newest issued
document whose `buyer_customer_number` is the number its KID carries, followed through a
merge — the directory reads by id only (reading 10). `GET /avtalegiro/mandates`
(`unresolved=true` for those without a customer) and
`POST /avtalegiro/mandates/{mandateId}/resolve` (`invoices:payments`, 409
`mandate_resolved`) let a person assign one.

`POST /avtalegiro/mandates/{mandateId}/resolve` refuses a business
(`mandate_customer_not_person`), a merged-away customer (`customer_merged`) and an
anonymised one (`customer_anonymised`), and a customer whose number the KID does not
carry (`mandate_kid_mismatch`) unless `confirmMismatch` is true with a `reason`, kept as
`resolution_note`. `POST /avtalegiro/mandates/{mandateId}/unassign` (`invoices:payments`)
takes the customer away again — 409 `mandate_not_resolved`, or `mandate_has_live_claim`
while a claim on it is live.

**The customer KID** (`kid.CustomerKID`) is the digit 9, the customer number padded to
the agreed length less two, then the check digit. **`PUT /settings/avtalegiro`**
(`invoices:manage`) turns AvtaleGiro on — 409 `kid_agreement_missing`,
`avtalegiro_agreement_missing`, or `avtalegiro_kid_space_taken` when the next number has
more than length − 2 digits (`kid.FitsReserved`) or an issued KID begins with 9 — under
the settings lock, and 503 `efaktura_unavailable` while `INVOICES_EFAKTURA_ENABLED` is off.
Turning it on sets `settings.kid_space_reserved` for good: customer KIDs have been
handed out, so from then on — AvtaleGiro on or off — the issue computes the KID with
`kid.ComputeReserved`, and the settings' KID length check (`kidFitRefusal`) counts the
reserved digit; so every invoice KID begins with 0 and `kid_length_exceeded`
refuses at the lower cap; the settings warning `kid_headroom_low` counts the reserved
digit. While AvtaleGiro and the live switch are both on, a person's invoice freezes
`buyer_avtalegiro_kid` on its snapshot, and its PDF
prints *AvtaleGiro: opprett avtale i nettbanken med KID {kid}* (in English: *set up an
agreement in your online bank*) under the payment details; a document without it renders
byte for byte as before, and a second hash pins the render with it.

### The invoices-efaktura worker

Registered only while `INVOICES_EFAKTURA_ENABLED` is on; every 30 seconds; the lease
worker shape of `invoices-ehf` — a conditional UPDATE over a `SKIP LOCKED` pick, a
60-second lease, the crash marker `submit_attempted_at`, each completion checked against
the lease and the status the claim saw, every time `Deps.Clock()`'s. A completion and its
events are one short transaction; no connection is held across a call (a pool-of-one
test runs it).

- **Submit** a queued row: the stored PDF checked against its hash, one shipment of one
  transaction (`messageIdentifier` `vantigo-{id}`, the invoice's KID — or the claim's,
  for both — its account, gross or the claim's amount, due date, identifier, the customer
  number as eFaktura reference, the brand and short names). `ErrDuplicate` is the earlier
  send that went. A refusal fails the row and cancels its claim; a refused submitter
  flags `rejected_at` and waits an hour; a 48-hour age cap as EHF's.
- **Poll** a submitted or unconfirmed row with `Status`, after 1, 5, 15 and 30 minutes,
  then hourly: `ACCEPTED` or `PROCESSED` → `delivered`; `REJECTED`, `STOPPED` or
  `NOT_FOUND` → `failed`; seven days without → `unconfirmed`, polled daily. The
  AvtaleGiro half moves the claim (`PROCESSED` → accepted, with `attention`; `REJECTED`
  → rejected; `CANCELLED` → cancelled). A delivered row is the evidence rule's (reading
  3): while its claim is submitted, or accepted with its due date not past, it is polled
  every six hours; then the last answer is stored as
  `documents/{invoice}/{transmission}-efaktura-status.xml` and the row is final.
- **Cancel** a `cancel_requested` claim with `Cancel` until 14:00 Oslo time the day
  before its due date: `CANCELLATION_REQUESTED` → `cancelled`; `NOT_ALLOWED`, or past the
  deadline → `accepted` with `cancel_refused_at` — the payment then comes, and its surplus
  is credit; `TRY_LATER` → again in 15 minutes.
- **Once a day**, under the lease on the settings row (long enough for 100 pages of 30
  seconds and the lookups): the mandate queue drained, and the due lookups refreshed.
  Each page's `X-Request-ID` is stored in `mandate_request_id` before it is asked for
  and cleared only once the page is stored, so a lost answer or a failed store asks
  again under the same id, which replays the same page. A mandate's `queue_position`
  grows with the drain and the order in it; an older delivery never overwrites a newer
  one.
- **Unpaid**: an accepted claim no debit matched by five business days after its due
  date becomes `unpaid` (`unpaid_at`); the reminder engine's wait ends with it, and a
  late debit still pays it. A past-due accepted claim no longer counts in what holds the
  settings (`EfakturaInFlight`).
- A step that fails puts its row back with the back-off; the cycle goes on to the other
  rows, the cancellations, the unpaid claims and the housekeeping.
- **An unconfirmed eFaktura** is polled by its own `shipment_id` when it has no
  reference, daily for 37 days after its queueing, then parked; MPS not knowing the
  shipment fails it. `POST /{id}/transmissions/{transmissionId}/resolve` takes an
  eFaktura too, and cancels its claim when the bank never accepted it.

### Matching, reminders and the delivery fact

**The mandate rule runs first** in classification, before step 5: a KID in the customer
space (`kid.IsCustomerKID`) that is a mandate's resolves to that customer's claim
`accepted` (or `cancel_requested`) with the line's amount, due on the booking day or on a
weekend or holiday day the bank moved to it. One fits: the invoice is matched, and
`registerMatch` marks the claim `paid` in the match's transaction; the claim's own
account is the AvtaleGiro creditor account, so step 7's check of the account the invoice
printed is not made on this path. Two: queued `kid_unknown`. None, and a 9 KID that is no
mandate's, take today's path, `invoiceOfKid`, which finds an invoice issued before the
space was reserved or queues `kid_unknown`. **A claim's debit its invoice cannot take**
— queued `invoice_settled` or `exceeds_open` because the invoice was settled another
way and the claim was past its cancel deadline — is never a second payment
(`settleClaimDebit`): after it is queued, the keep-as-credit's transaction keeps what the
invoice has open as a payment and the rest as an `overpayment`, by the file's uploader or
the caller of `…/match`, and the claim moves to `paid`; the line is counted matched. A
line of the bank feed's sync, which has no user to keep credit by
(`ck_customer_credits_actor`), or one keep-as-credit refuses, stays queued for a person,
and its claim is paid all the same so the worker never marks it `unpaid`. A queue
**apply** of a customer-KID line pays the applied invoice's claim, as a match does.
**The reminder engine** (reading 13): with an accepted claim
(`reminderrules.Input.AvtaleGiroDue`, from `RuleAvtaleGiroClaims`) the first letter's
earliest day is `max(EffectiveDue + first_reminder_days, NextBusinessDay(due + 1))`,
and before it the outcome is `waiting` with the reason `avtalegiro_claim`.
**The delivery fact** (reading 14): `RuleDeliveries` reads the transmission's `channel`
as its kind, so a delivered eFaktura is a delivery as a delivered EHF is.

### The customer slots

A merge drops the from-customer's lookup, makes the into-customer's due now and re-points
its mandates (`invoices.consumerLookups`, `invoices.avtalegiroMandates`). An erase
deletes the lookup, cancels a claim whose eFaktura the erase cancelled unattempted
(`invoices.avtalegiroClaims`), and keeps the mandates and the other claims — amounts and
dates, no person. The customer's export carries `avtalegiroMandates` and
`avtalegiroClaims`.

## Bank files and the exception queue

Phase 4 reads the bank's own record of the money that arrived
([design](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-10-06-invoices-payments-reminders-design.md),
D3). A person with `invoices:payments` uploads a file of incoming payments; the import
checks it all or nothing, keeps the file, and stores each payment in it as a bank line.
Once it has committed, every line it stored that is not a duplicate is **matched on its
KID** ([Matching](#matching)): it becomes a payment against an invoice, or a case for a
person in [the exception queue](#the-exception-queue). A line is `pending` only until
matching reaches it.

**Two formats.** `POST /invoices/bank-files` takes one multipart part named `file`, at
most 10 MiB (the operation's own body limit, 10 MiB and 64 KiB for the framing). The
format is detected from the bytes, a UTF-8 byte-order mark dropped first: an **OCR
giro** file (Mastercard Payment Services' format, the OCR/KID agreement's) when the first
non-blank line, CR/LF stripped, is 80 characters beginning `NY000010`; a **camt.054**
notification when the document's root is `Document` in the namespace
`urn:iso:std:iso:20022:tech:xsd:camt.054.001.02` or `…001.08`. Anything else is 400 on
`file`, "Not an OCR giro or camt.054 file". A part missing, sent twice, empty or past the
limit, and a body past the operation's limit, are the same 400 on `file`.

**Checked all or nothing.** The parser (package
[`bankfile`](https://github.com/vantigo-io/vantigo/tree/main/apps/server/internal/invoices/bankfile),
a leaf that reads no database) refuses the whole file at the first rule it breaks, and
the 400 on `file` names where — `record 7: …` for an OCR record, the element's path such
as `Ntry[2]/NtryDtls/TxDtls[1]/Amt: …` for camt.054. Nothing is stored or written.

- **OCR giro**: every record exactly 80 characters, starting `NY`; the records in the
  grammar `10 (20 (30 31 [32])+ 88)+ 89`; an amount item's second and third records share
  its first's transaction number and type, the third present exactly for types 20 and 21;
  per assignment and per transmission, the transaction count, the record count (start and
  end records included), the **signed** sum (a line with the sign `-` subtracts; a type 18
  or 20 reversal adds, as the specification says) and the first and last settlement date
  equal the end records'; service code 09 only; dates DDMMYY in 2000–2099; a KID of digits
  with an optional trailing `-` (MOD11); amounts at most `numeric(14,2)`. The text of a
  type 20 or 21 is read as ISO-8859-1.
- **camt.054**: read with a strict XML decoder; a `DOCTYPE` or any other declaration
  refused, at most 64 levels of nesting and 10 000 elements plus 100 per transaction, the
  encodings UTF-8, ISO-8859-1 and US-ASCII only — a hostile file is refused, not parsed;
  both versions' paths; per entry, the transactions' amounts sum to the entry's and their
  count equals `Btch/NbOfTxs` when present, and `TxsSummry` agrees when present; **every
  booked amount is in NOK** — the entry's, and `.08`'s transaction amount and
  `AmtDtls/TxAmt` — a missing currency counting as not NOK, so a file in another currency
  is refused whole (research case m); an instructed, counter-value or remitted amount
  and a charge are not judged; an amount has at most two decimals. The ISO 20022 schemas
  are not validated at run time.
- **Both**: every booking day on or before today (the request's business day, from its one clock read)
  and not before 2000-01-01; at most 5 000 transactions, since each is later matched in a
  transaction of its own.

**What becomes a line.** OCR: every amount item of types 10–17 (the giro kinds), its
amount in øre; a line with the sign `-` is stored with `negative` set. Types 18–21 (card
information — Vantigo has no terminal agreement) are checked, summed and **ignored**,
counted `card_information`. camt.054: every transaction (`TxDtls`) of a booked (`BOOK`)
credit entry — an entry without transactions is one line of its own amount; a debit
entry only when it is a reversal (`RvslInd` true, or the bank code `PMNT/…/RRTN`), stored
with `direction` `debit`; any other debit entry is ignored `debit`, an entry not booked
`not_booked`. A transaction of 0.00 in either format is ignored `zero_amount`. Each line
keeps what the bank wrote: `line_ref` (OCR `<assignment>/<transaction>`, camt
`<notification>/<entry>/<transaction>`, 1-based), the receiving account, the booking day
(OCR's settlement date, camt's `BookgDt`), the value day, OCR's ordering day
(`ordered_on`, `Oppdragsdato`; camt has none), the amount, the KID as written (the first
`SCOR` reference in camt that fits a KID's 25 characters — the first too-long reference
before it does not hide it but leads the remittance text as `SCOR <ref>`; none is `NULL`), the remittance text (camt's `Ustrd` lines
joined by a space, else the entry's `AddtlNtryInf`, else OCR's text; at most 1 000
characters), the debtor's name and account, the archive reference (OCR's
`Arkivreferanse`, camt's `TxDtls/Refs/AcctSvcrRef`) and the bank's transaction code.

**The account** (research case m). Every account a file names — OCR's assignment
account, camt's `Ntfctn/Acct`, a Norwegian IBAN read as its 11-digit BBAN — must be the
seller's **Bank account** or one an issued invoice printed (its `seller_bank_account`
snapshot), so a payment to an account the seller had before is still read. Otherwise the
file is 409 **`bank_account_unknown`**, its detail naming the account's last four digits.

**The file twice.** A file's SHA-256 and its own identity — OCR's
`sender:transmission:recipient` from the start record (`Dataavsender`,
`Forsendelsesnummer`, `Datamottaker`), camt's `MsgId|CreDtTm` — are each unique
(`uq_bank_files_sha256`, `uq_bank_files_identity`, the latter per format). Either seen
before is 409 **`bank_file_duplicate`** with `bankFileId`, `uploadedAt` and
`uploadedBy` of the earlier import: read on the pool first, the hash before the identity,
before anything is stored; an import that commits the same file meanwhile is caught by
the unique index inside the transaction and answered the same way.

**Stored once.** Before the transaction, the bytes are stored under the module's scope
as `bank-files/<sha256>.ocr` or `bank-files/<sha256>.xml` — `Exists` first, `Put` only when
absent, the PDFs' shape — because the file is the documentation of the payments booked
from it (bokføringsloven § 10) and is kept like them: never deleted or overwritten
([object storage](/en/admin/object-storage/)). Without an object store, or when the store
fails, the import is 503 `storage_unavailable` and nothing is written. An object stored
by a request that then fails is harmless: the same bytes land on the same key, and the
next import of them finds it there.

**One transaction**, READ COMMITTED, in this order:

1. **The file's accounts, in account order** (`lockImportAccounts`): the accounts not
   seen before inserted with the file's format — an account's first import sets its
   format — then every one read `FOR SHARE`. An account whose format is not the file's is
   409 **`bank_import_format_mismatch`**, the detail naming the account and its format,
   and the whole import is rolled back (an account the refused file named for the first
   time gets no row). These are the transaction's first statements, so two first imports
   of overlapping files queue on the same rows in the same order.
2. **The file row**, `duplicates` still `NULL`.
3. **Every line in one `INSERT … ON CONFLICT DO NOTHING`, ordered by fingerprint**,
   against `ux_bank_transactions_fingerprint` — one live line per account and
   fingerprint. Two overlapping imports wait on that index in the same order, so they
   never deadlock: the second waits for the first, then skips what the first committed.
4. **The lines the conflict skipped**, inserted again as `duplicate` rows whose
   `duplicate_of_id` names the live line of the same account and fingerprint; the
   partial index leaves them out for good, so a skipped line is kept and visible, not
   only counted.
5. The file's `duplicates` set, once, from `NULL` (the only write `bank_files` takes).

No line event is written by the import: a line's first event is its matching.

**The fingerprint** is the hex SHA-256 over the receiving account, the booking day, the
amount in øre with its sign, the KID — or, without one, the remittance text trimmed,
case-folded and its whitespace collapsed — the debtor's account and the archive
reference when present, and an **ordinal**: the n-th line with all the rest identical in
the same file. The same file again under a new identity, or a file overlapping an earlier
one, reproduces the ordinals, so its lines become `duplicate` rows; two identical
payments in one file stay two. Two genuine identical payments of one day split across
two files without a reference collide, and the second is a `duplicate` row a person can
treat as distinct.

**The account's format and its cutover.** `GET /invoices/bank-accounts`
(`invoices:payments`) lists every account a file was imported for, in account order:
its format, the previous format and cutover a change kept, who set it and when, its
latest file and the latest booking day of its lines. `PUT
/invoices/bank-accounts/{account}/format` (`invoices:manage`) takes `{format}`, `ocr` or
`camt054` (else 400 on `format`), and locks the account's row `FOR UPDATE` — its only
lock. The same format answers the account unchanged; another keeps the old one as
`previous_format` with **`cutover_through` the latest booking day of the account's own
lines in the old format** — never a file's `last_booked_on`, which a file naming two
accounts can push past this one's — or `NULL` when it has none, and sets the new one. An
account never imported is 404. Matching then holds back a line of the new format booked
on or before the cutover as `possible_duplicate`, since the old format may already have
registered it. The PUT never takes `feed`, which only [the bank feed's switch](#the-bank-feed)
sets; under the same lock, a change away from `feed` is refused 409 **`bank_feed_enabled`**
while the feed is switched on for the account, and made as any other once it is off. A
change of bank
is a new account and gets its own row.

**The reads.** `GET /invoices/bank-files` (`invoices:payments`) pages the files newest
first, each with its lines counted by status — `pending`, `exceptions`, `matched` — and
`duplicates`, `ignored` and `ignoredKinds` (`debit`, `notBooked`, `cardInformation`,
`zeroAmount`). `GET /invoices/bank-files/{id}` answers `{file, transactions}`, every line
the file brought, duplicates included, in the order they were stored: its live lines
first, then its duplicates, each in fingerprint order.
The import's 201 answers the file, `transactions`, `matched` and `matchedAmount`,
`exceptions` and `exceptionsAmount`, `duplicates`, `ignored` by kind and `pending` — 0
unless matching stopped early. `GET /meta` answers `capabilities.canImportBankFiles`,
`invoices:payments`.

### The bank feed

The bank feed reads an account's incoming payments from the bank's API instead of a file
([design](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-11-13-bank-feed-folio-design.md),
F3–F10; [plan](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/plans/2026-11-14-bank-feed-folio-plan.md)).
Folio is the one bank, behind the platform's port ([the bank feed
port](/en/contributing/platform-packages/#the-bank-feed-port)). This part is the
connection and the accounts; [the sync](#the-bank-feeds-sync) reads them.

**The instance switch.** `INVOICES_BANK_FEED_ENABLED` (default on), `INVOICES_FOLIO_BASE_URL`
(default `https://api.folio.no/v2`, `https` only — refused at load otherwise) and
`INVOICES_BANK_FEED_INTERVAL` (default 30 minutes, 5 minutes to 24 hours both included —
refused at load otherwise) are the operator's. With the switch off no Folio client is made,
the `invoices-bank-feed` worker is not handed to the runner, and nothing is sent to the
bank: a connection PUT, the accounts list, a switch on and Fetch now answer 409
**`bank_feed_disabled`**; the GET says `enabledOnInstance: false` and what is stored
stays.

**The connection** is one row, `invoices.bank_feed_connections` (`id = 1`), the
payment provider's shape: `provider` (`folio`), the API key sealed by the secrets box
under the purpose `invoices/bank-feed-credential`, `key_last4` — its last four
characters, the one part kept in clear — `status` (`ok`, or `unauthorized` once the bank
refused the key, with `rejected_at`), and who connected it and when. No part of the key
but its last four is ever answered, logged or put in an error.

- `GET /invoices/bank-feed` (`invoices:access`, plan finding 8: it answers no secret)
  answers `{connected, enabledOnInstance, provider?, keyLastFour?, status?, rejectedAt?,
  connectedBy?, connectedAt?, accounts}`, the fields of the connection absent while none
  is stored, and every account of `invoices.bank_feed_accounts` in account order.
- `PUT /invoices/bank-feed` (`invoices:manage`, `x-vantigo-assistant: never`) takes
  `{provider, apiKey}`: 400 on `provider` unless `folio`, on `apiKey` when it is empty or
  blank once trimmed, under 12 or over 1 000 characters, or holds a space or a character
  outside printable ASCII. The key is **verified first**, by one `Accounts` call, outside
  any transaction (plan finding 6): the bank refusing it (401 or 403) is 422
  **`bank_feed_credential_rejected`**; anything else — a transport error, a 429, a 5xx,
  an answer that does not decode — is 503 **`bank_feed_unavailable`**; nothing is stored
  either way. Then one transaction: the row inserted or written over by one statement,
  which locks it, so two PUTs at once store one row, the later; the key sealed, its last
  four kept, `status` `ok`, `rejected_at` cleared, the connection's who and when the
  caller and now; and every account whose status is `unauthorized` made `ok` again, due
  now when it is enabled. 200 answers the GET's body.
- `DELETE /invoices/bank-feed` (`invoices:manage`) takes the row `FOR UPDATE`, deletes
  it and switches every account off — `enabled` false, no next sync, the lease cleared —
  in one transaction. Bank files, lines, payments and each account's format stay. 204,
  also when nothing is stored.

A call to the bank that answers 401 or 403 marks the connection `unauthorized`, with
`rejected_at` (the first refusal's), and every enabled account `unauthorized` with no next
sync and no lease, in one statement, against the version the key was opened from (its
`updated_at`): a refusal of a key a later PUT replaced flags nothing. A stored key the secrets box cannot open is
503 `bank_feed_unavailable`, logged at error. Every call is reported as
`BankFeed.Verify`, `BankFeed.Accounts` or `BankFeed.Transactions` to the module's
contract-call seam, and none is made while a transaction holds locks.

**The accounts.** `GET /invoices/bank-feed/accounts` (`invoices:manage`) reads the bank's
accounts now and answers each as `{account, name, kind, canEnable, whyNot?}`: `account`
its 11 digits when the bank's number reads as a Norwegian account number
(`bankfile.NormaliseAccount`, a Norwegian IBAN read as its BBAN), else as the bank
writes it; `kind` `operational`, `tax`, `savings`, `earmarks`, `card` or `other`;
`canEnable` unless `whyNot` is `card` (never offered) or `not_sellers_account` — not the
seller's **Bank account** nor one an issued invoice printed, the rule a bank file's
accounts are held to. 409 `bank_feed_disabled` or **`bank_feed_not_connected`**; 422
`bank_feed_credential_rejected`; 503 `bank_feed_unavailable`.

`PUT /invoices/bank-feed/accounts/{account}` (`invoices:manage`) takes `{enabled,
startDay?}`; `account` must be 11 digits with a valid check digit (400 on `account`).
409 `bank_feed_not_connected` without a connection.

- **On**: `startDay` defaults to today in the business time zone and may be neither after
  it nor more than 13 months before it (400 on `startDay`). The bank's accounts are read first, outside any transaction (409
  `bank_feed_disabled`, 422, 503 as above); the account must be one it answers and not a
  card (409 **`bank_feed_account_not_offered`**) and the seller's (409
  `bank_account_unknown`, naming its last four digits). Then one transaction: the
  account's `bank_import_accounts` row inserted with format `feed` by the caller when it
  has none — the import's own statement — then taken `FOR UPDATE`; the connection read
  `FOR SHARE`, so a DELETE meanwhile waits and then switches the account off with the
  rest (gone already: 409 `bank_feed_not_connected`; written over by another key since
  the bank's read, whose version — its `updated_at` — differs: 409
  **`bank_feed_key_changed`**); a row in another format changed
  to `feed` exactly as the format PUT changes one — `previous_format` the old one and
  `cutover_through` the latest booking day of the account's own lines in it — a row
  already `feed` left as it is (a change to or from `feed` whose old format brought the
  account no lines carries the previous format and cutover forward instead, so a detour
  through the feed loses no file cutover); then `invoices.bank_feed_accounts` upserted `enabled`,
  from `startDay`, `status` `ok`, no reason, no failures, due now, by the caller.
- **Off**: the account's import row `FOR UPDATE`, then the feed row `enabled` false, no
  next sync, its lease cleared; its format is left as it is. 404 for an account the feed
  was never switched on for. The switch off, and the DELETE, are logged at info with the
  caller's user id: neither table keeps who did them.

**The rate limits.** Per client, under policies of their own: the connection PUT 10 per 10
minutes (`invoices-bank-feed-key`), since each tries a key against the bank; the accounts
list 60 per 10 minutes (`invoices-bank-feed-accounts`) and the switch 60 per 10 minutes
(`invoices-bank-feed-switch`), each a call to the bank; Fetch now 30 per 10 minutes
(`invoices-bank-feed-sync`), since each makes the worker read every account it names.
Past one, 429 with `Retry-After`.

200 answers the account `{account, enabled, startDay, status, reason?, detail?,
lastSyncedAt?, lastBankFileId?, nextSyncAt?}`. While an account's format is `feed`, a
file uploaded for it is refused 409 `bank_import_format_mismatch`, the import's rule.

**The lock order.** A switch takes the account's import row, then the connection; a
format PUT the account's import row alone, reading the feed row under it; a connection
PUT and the DELETE the connection, then the accounts; a sync's import the account's import
row `FOR SHARE`, then its feed row `FOR SHARE` under the claim's lease, then the file's
rows. No path takes them the other way round.

**The schema.** `invoices.bank_feed_accounts`: `account` (11 digits, the key), `enabled`,
`start_day`, `status` (`ok`, `failing`, `refused`, `unauthorized`), `reason`, `detail`
(at most 500 characters), `failures`, `last_synced_at`, `last_bank_file_id`,
`next_sync_at` and the lease, `lease_id` and `lease_until` together; the index
`ix_bank_feed_accounts_due` on `next_sync_at` where `enabled`. Neither table is frozen.
00178 also prepares the rest of the tables for the sync (design F10, plan findings 3 and
4): `bank_files.provider`, and `uploaded_by_user_id` absent exactly when the format is
`feed` and the provider present (`ck_bank_files_origin`); `feed` among the formats of
files, lines and accounts; a `bank_feed` payment names its line and no attempt, with a
registering user or none — none when the feed matched it, the person's when a person
applied it — while an `ocr` or `camt054` payment still needs its user
(`ck_payments_origin`); a charge payment needs a user unless its source is `bank_feed`
(`ck_charge_payments_origin`); a waiver needs one unless its reason is `deadline_met`
(`ck_charge_waivers_by`); a line's `matched` or `queued` event may be by no user, every
other event keeps its user (`ck_bank_transaction_events_by`). Its Down restores 00041's and
00046's checks and `NOT NULL`s exactly, and fails while a row registered by no user, or a
feed batch, exists.

`GET /meta` answers `capabilities.canManageBankFeed`, `invoices:manage`; the page is
Workspace admin › Integrations › Bank in the host, `/workspace/bank`, for `invoices:access`
and `invoices:manage` both.

### The bank feed's sync

A sync is an import without an upload (design F5, F6, F7; plan C2–C5). The
**`invoices-bank-feed`** worker, handed to the runner while `INVOICES_BANK_FEED_ENABLED` is
on, ticks once a minute and claims the accounts due one after another until none is:
`ClaimBankFeedAccount`, one statement — `FOR NO KEY UPDATE SKIP LOCKED` over the enabled
accounts whose `next_sync_at` has come and whose lease, if any, has run out, only while the
connection's status is `ok` — sets a five-minute lease. The claim holds no connection while
it works: the claim, the bank, the object store, the import's transaction and each line's
match take and release one each, so a cycle runs on a pool of one connection. Every write
that ends the claim names its lease and clears it; one that finds the lease gone writes
nothing (the claim was lost — the account switched off, the key refused, or the lease ran
out and another claim took it).

**The read cursor** (migration `00179_invoices_bank_feed_cursor.sql`):
`bank_feed_accounts.read_through` (`date`, nullable) is the last day an account was read
successfully to the end of a window, NULL until the first and again whenever switching the
feed on sets a start day — which also clears a cycle in flight's lease, so that cycle
loses its claim at its next write and cannot write the old cursor back;
`rate_limited_until` (`timestamptz`, nullable) is when Folio, answering 429, said it may be
asked again: neither the claim, nor a released claim, nor a new key's revival, nor Fetch
now makes the account due before it. Both are the worker's alone. The cursor never moves
back: `AdvanceBankFeedRead` writes `greatest(read_through, @read_through)`.

**One cycle**, with the claim's one clock read, the bank called outside any transaction:

1. **The account's format** is read first: anything but `feed` — a person moved it back to
   files — refuses the batch `format_mismatch` without asking the bank.
2. **The days.** Forward first: from the day after `read_through` — the cursor, not the
   last payment kept, so an account with few incoming payments reads a short span too —
   or from the start day, to today, the business day, oldest first; then the overlap
   again, the 10 days before the cursor the cycle started with (not before the start day),
   **newest first**, its windows ending at the span's end and stepping back, at the size
   the forward span ended with — so a payment booked later on a day already read is read
   by the next cycle however small the windows are. Both are read in
   **windows of at most 31 days**, each its own batch, the cycle budgeted by eight calls to
   the bank so it never outlives its lease. An answer past the adapter's bound
   (`bankfeed.ErrTooLarge`) or past a bank file's 5 000 transactions or 10 MiB halves the
   window, rounded up, and asks again, the smaller size kept for the rest of the cycle;
   a single day still too large fails the cycle with reason `answer_too_large`. After each
   window is judged and stored — also when it held nothing to keep — `read_through` moves
   to its end, never back, under the claim's lease. Calls spent with days left: the
   account is due again at once (`next_sync_at` the claim's time) when the cycle moved the
   cursor past where it started, and fails as `answer_too_large` (`errFeedNoProgress`),
   backing off, when it did not; the overlap's oldest days left unread wait for the next
   cycle.
3. **Refuse the whole batch**, storing nothing, on the first transaction booked on or after
   the start day that carries an id the answer already carried with an incoming credit
   among the two (`duplicate_transaction`; two payments out or card lines sharing an id are
   counted) or a direction the adapter could not place (`direction_unknown` — never read as a
   payment, nor passed over as one going out), or that is an **incoming credit** of a kind
   the port does not name, with an empty id, an id over 60 characters or an amount over
   `numeric(14,2)` (`transaction_unreadable`), booked after today (`booked_in_future`) or
   in another currency than `NOK` (`currency_not_nok`). A payment out, a card transaction
   or an internal transfer is never a refusal, however odd. `detail` names the bank's id
   of the transaction, never a name or a text. A refused account reads nothing new: the
   same answer is refused at every read until a manager switches it off and on again with
   a start day after the transaction, or back to files.
4. **Keep** the transfers that are credits above zero, booked on or after the start day.
   The rest are counted on the batch's `ignored_kinds` — `internal_transfer` (a transfer
   between the customer's own accounts, whatever its direction), `card_information` (a card
   transaction), `debit`, `zero_amount` — only when booked after the previous
   `read_through`, so the overlap is not counted in every batch, and stored nowhere; one
   booked before the start day is neither judged nor counted.
5. **Drop what is stored**: a kept transaction whose fingerprint a live line of the account
   has, or whose id a feed line of the account has as its `line_ref` with the same amount
   and KID (the same transaction booked on another day since), is the same record read
   again and gets no row. The same id with another amount or KID refuses the batch
   `duplicate_transaction`. Nothing left: no batch.
6. **The document**: the kept transactions' bytes as the bank sent them, in its order, as
   one JSON array; its SHA-256; stored under `bank-files/<sha256>.json` by `Exists`, then
   `Put`, as an upload's file. Without an object store, or with one that fails, the cycle
   fails.
7. **The import's transaction**: the account's `bank_import_accounts` row read `FOR SHARE`
   — never inserted: the switch on, a person, makes it (plan finding 10) — missing or in
   another format is `format_mismatch`; its `bank_feed_accounts` row read `FOR SHARE` still
   enabled under the claim's lease, else the claim is lost and the transaction rolls back;
   then the file row — format `feed`, provider `folio`, no uploader, identity
   `folio|<account>|<from>..<to>|<lease id>`, unique per window and claim — the lines,
   their duplicate rows and the duplicates count, the upload's own code. A unique violation
   — the same batch committed meanwhile — releases the claim, due now, logged at info.
8. **Matching** after the windows — also after a refused or failed read, a refused key
   among them since matching needs no bank, never after a claim lost — by no user, over every feed batch of the account with a
   line still pending — this cycle's and any an earlier cycle stored and did not get to
   match — so a process that stopped between the commit and the match registers nothing
   twice and leaves nothing pending for good. A line whose match fails for anything but
   the context's end is logged at warn, left pending and passed over, and matching goes on
   with the next line and the next batch; the account stays `ok` with reason
   `line_unmatched` and the line's transaction id in `detail`. Three lines failing in a
   row stop that batch's matching, and the next batch is matched; one failing as the
   database's connection does (SQLSTATE classes 08, 53, 57P, a connect error or a timeout)
   stops all matching of the cycle. Either is a failure of the cycle
   (`errFeedMatchingStopped`), not `line_unmatched`, which keeps the last batch the cycle
   stored; a read of the pending batches that fails is one too, in words of its own.

**Reversals.** Folio marks none: money the bank sends back arrives as an ordinary
outgoing transaction, which is counted as `debit` and stored nowhere. The payment it
reverses stays registered until a person removes it with a reason.

**A feed line** has `line_ref` the bank's transaction id; `archive_ref` the same id without
its hyphens (32 hex digits: `archive_ref` is `varchar(35)`, plan finding 1); the account;
the booking day; no value or ordering day; the amount; the KID trimmed — absent when it
was longer than 25 characters, the camt.054 rule, so the line is queued `no_kid`; the
remittance text cut to 1 000 characters and the debtor's name to 140, on character
boundaries, every control character a space; the debtor's account, empty when longer than
34; no bank code. The fingerprint is the files' own, unchanged; since it covers the archive
reference it is unique per transaction, the ordinal is always 1, and two genuine payments
of one day, amount and KID are two lines.

**Matching by no user.** A payment or charge payment from a feed line has source
**`bank_feed`** (`paymentSourceOf`: a line of format `feed` registers `bank_feed`, a file's
line its format), its `bank_transaction_id` and no attempt. The sync registers it by **no
user**, as it writes the line's `matched` and `queued` events and a `deadline_met` waiver;
a person who applies a feed line from the exception queue, or calls
`POST /bank-files/{id}/match` on a feed batch, registers it as themselves (plan finding 3).
Classification, the cutover, the soft key, the lock order and the allocation are
unchanged: a line of a feed account booked on or before its cutover from files, or with
the day, amount and KID of a payment registered from another batch, is held back as
`possible_duplicate`.

**The outcome** ends the claim (F7):

| What happened | The account | Next read |
| --- | --- | --- |
| success | `ok`, no failures, no reason and no detail but `line_unmatched` and its transaction, `last_synced_at` the claim's time, `last_bank_file_id` the last batch when one was stored, `rate_limited_until` cleared | after the interval; at once while a backlog of windows is left |
| the batch refused (steps 1, 3 and 5) | `refused`, its `reason` and `detail`, no failures, `last_bank_file_id` the last batch an earlier window stored, `rate_limited_until` cleared | after the interval |
| 429 (`bankfeed.ErrRateLimited`) | one more cycle in a row that read nothing, `failing` from the third as for a failure, the wait in `detail`, `rate_limited_until` the claim's time plus the wait (at least a minute) | after `max(Retry-After, interval)` |
| 401 or 403 (`bankfeed.ErrUnauthorized`), the refusal recorded | the connection and every enabled account `unauthorized`, no next sync, no lease (see above) | none until a PUT stores a key, which makes them `ok` and due now |
| 401 or 403 of a key a manager replaced while the call was out (the stored key's version differs) | nothing written; the claim released | at once, with the new key |
| 401 or 403 whose refusal could not be recorded, or any other error — a transport error, a timeout, an answer that does not decode, a day too large (`answer_too_large`), the object store, the database | one more failure in a row, `failing` from the third, `detail` a sentence on what failed (never the bank's answer), `rate_limited_until` cleared | after the interval doubled once per failure (`interval << failures`), at most 6 hours, never sooner than the interval |

Every end but the 429's keeps a `next_sync_at` that Fetch now moved after the claim's
time, so a fetch during a cycle reads the account again right after it.

`updated_at` moves only when the status (or a refusal's reason) changes, and dates the
attention item. A failure is logged at warn with the account and the adapter's error,
which names the status and never the key; a refusal at warn with its reason.

**Fetch now.** `POST /invoices/bank-feed/sync` (`invoices:access+invoices:payments`; the
Assistant confirms it, the default for a write) takes `{account?}`: 400 on an `account`
that is not 11 digits with a valid check digit; 409 `bank_feed_disabled` or
`bank_feed_not_connected`; 404 for an account the feed is not switched on for. One
statement makes the account, or every enabled one, due at `greatest(now,
rate_limited_until)` — over a failure's backoff, but never before Folio's 429 allows —
where it was due later or a cycle holds its lease; never an `unauthorized` one, nor one
whose last read succeeded in the last two minutes; the lease is left: a cycle in flight
finishes and keeps the fetch's `next_sync_at`. 202 answers `{accounts}`, the enabled
accounts named as they now stand. It calls nothing itself; the worker reads within a
minute.

**The bank data's freshness** (reminder runs' `bank_import_stale`, the overdue list's
`freshness`; `FeedFreshness`): the bank feed counts through the **earliest**
`read_through` of its enabled accounts, beside the files' latest booking day; that day
more than `staleImportDays` before today is stale, and so is any enabled feed account with
no `read_through`, a status other than `ok`, or reason `line_unmatched`. The rule for files
is unchanged.

**Attention** (`GET /stats/attention`): for a caller holding `invoices:manage`, one item per
enabled account whose status is `unauthorized`, `failing` or `refused` —
**`bankFeedUnauthorized`**, **`bankFeedFailing`**, **`bankFeedRefused`** — id
`<type>/<account>`, `entityId` the account, title its last four digits, `occurredAt` its
`updated_at`. The host leads each to `/workspace/bank`.

**On the wire** (`openapi/invoices.yaml`): `InvoicesBankFile` and a line's
`InvoicesBankTransactionFile` carry `provider` for a feed batch, and `uploadedBy` is absent
on one — as on the 409 `bank_file_duplicate` that names one; `InvoicesBankTransactionEvent.by`,
`InvoicesChargePayment.registeredByUserId` and `InvoicesChargeWaiver.waivedBy` are absent
where no person did it, as `InvoicesPayment.registeredByUserId` already was;
`bank_feed` is in both `source` enums; `InvoicesBankIgnored` gains `internalTransfer`, 0 on
a file and on a batch stored before it existed. The personal-data export carries a
`bank_feed` payment with its source and its bank line, as any imported one.

### Matching

Once the import's transaction has committed, every line it stored that is not a
duplicate is matched, one at a time in the order stored, the **uploader registering**
([design](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-10-06-invoices-payments-reminders-design.md),
D4). `POST /invoices/bank-files/{id}/match` (`invoices:payments`) does the same over a
file's `pending` lines, **its caller registering** — what finishes a file whose matching
stopped early. It is 404 for no such file, and otherwise 200 with the file as it now
stands, `matched` and `matchedAmount`, `exceptions` and `exceptionsAmount` of what that
request did, and the `pending` left; run again, it finds nothing to do.

**Classification**, read on the pool, in order; the first step that applies queues the
line — status `exception`, its reason, and a `queued` event by the registering user:

1. A reversal (`direction` `debit`) → `reversal`; a negative line → `negative_amount`.
2. **A possible duplicate**: the account has a previous format, the line is in its
   current one and is booked on or before `cutover_through`; or the **soft key** — a line
   of **another file** on the same account, booking day, amount and KID has a live
   payment or charge payment, or had one a reversal took back
   (`ix_bank_transactions_soft`) → `possible_duplicate`: reversed money is never
   registered again by itself.
3. No KID, and the text reads `Vippsnr` and a number → `vipps_payout`: a Vipps payout,
   never a customer's payment.
4. No KID → `no_kid`.
5. The KID is not 2–25 characters, digits but for a last digit or MOD11's `-`
   (`kid.Parse`), or its check character verifies under neither MOD10 nor MOD11 →
   `kid_invalid`.
6. Its digits exceed `int64` (another agreement's 25-digit KID), or no issued document
   has that number with **exactly** this KID, verified under the algorithm it was issued
   with → `kid_unknown`. The KID is found by its number (`ux_invoices_number`); there is no
   index on the KID, and a credit note has none.
7. The invoice printed another account (`seller_bank_account`) than the line's →
   `account_mismatch`.

Otherwise the line is a candidate for that invoice. A line queued after its KID named an
invoice keeps that invoice as its `suggested_invoice_id`. Queueing is only from
`pending`: a line another run of matching took meanwhile is left as it is.

**Under the lock.** A candidate is matched in **one READ COMMITTED transaction of its
own**: the line `FOR NO KEY UPDATE` — still `pending`, else there is nothing to do — then
the invoice `FOR UPDATE`, and nothing else (the line, then its invoice; never an invoice
and then a line). Every figure is read after both: **the soft key again first**, so the
other notification of the same payment, matched while this one waited, is seen and the
line queued `possible_duplicate`; then the open amount (gross − credited − live
payments) and the charges outstanding ([Charges](#charges)). The first row that holds
decides:

| Judged | Result |
| --- | --- |
| credited > 0 and credited ≥ gross | queued `invoice_credited` |
| a write-off of the invoice stands whose reason is not `rounding` | queued `invoice_written_off` |
| booked before the invoice's issue day | queued `paid_before_issue` |
| open > 0 and amount ≤ open | a payment of the amount |
| open > 0 and amount ≤ open + charges | a payment of the open amount and a charge payment of the rest |
| open ≤ 0 and amount ≤ charges | a charge payment of the amount |
| open ≤ 0 and amount > charges | queued `invoice_settled` |
| amount > open + charges | queued `exceeds_open` |

**What a match registers.** The payment and the charge payment carry `source` the file's
format (`ocr`, `camt054`), `bank_transaction_id` the line, `paid_on` the **booking day**
— OCR's settlement date, camt.054's `BookgDt`, never the ordering day or the clock —
`reference` the KID, and the registering user at the request's one clock read. **The
principal is paid first, then the charges**, as two rows, so the allocation can be
explained (inkassoloven § 16). The line becomes `matched`, with a `matched` event. An
invoice on hold or handed off to collection is matched like any other: a payment is
always registered.

**The deadline-met waiver.** In the same transaction, after every match, the invoice's
facts are read again under its lock — the new payment among them — and every sent letter
whose **reminder fee** was claimed after an earlier letter's deadline that the payments
in fact met has that fee waived **`deadline_met`** by the registering user
(`ReliedOnMetDeadline`, [Waivers](#charges)). A payment meets a deadline by its ordering
day where the bank gives one (`ordered_on`, OCR's alone), else by its booking day — so a
camt.054 payment booked within an earlier letter's deadline, but imported after the next
fee letter went out, has that fee waived too. A payment ordered or booked after the
deadline waives nothing. The compensation is never waived so: it is due from the due
date, on no deadline.

**Possible duplicates.** Two genuine payments of one day, amount and KID in one file are
both registered — the soft key looks only at other files, and the fingerprint's ordinal
keeps them two lines. The same payment in another file — the intraday and the end-of-day
notification of it, or a genuine second payment with another reference — is held back as
`possible_duplicate`: kept, not registered, for a person to confirm or apply. An OCR file
and a camt.054 file of the same payment never both register it: the cutover holds back
the second on the pool, and two files of one format are caught by the soft key under the
lock.

**Stopping early.** Matching stops at the first error — the database's, or a line whose
KID names an invoice in another currency than NOK, which a NOK line cannot pay and no
reason of the queue names yet, so the match fails closed — or when the request ends: the line in hand rolls back and stays `pending` with the rest, the stop is
logged at warn with the file and the line, and the import's 201 (or `…/match`'s 200)
reports what is left in `pending`. The file's rows, committed before matching began,
stand. Matching reads no directory and calls nothing out of the module, so no call is
made under its locks.

### The automatic split

Phase 6 (I14, as the plan's reading 10 amends it): one bank line for several invoices.

**When it is tried.** Before a line is queued `no_kid` or `kid_unknown` by the
classification, or `exceeds_open` by the judgement under the lock, its remittance is read on
the pool (`referencesOf`, pure): the tokens of `remittance_refs`, of the remittance text
and of the KID field — split at whitespace and `,;/:#+&()` — that are a valid KID under MOD10
or MOD11, each then looked up as step 6 does, exactly; and every **invoice number of the
series** (from `series_start` to the counter's next value) standing as a whole token. A line whose KID is in the
customer KIDs' space and an AvtaleGiro mandate's (`mandateHolds`) is never tried: it is a
debit, which pays its claim's invoice by [the mandate rule](#the-mandates-and-the-customer-kid)
or is queued for a person.

**The token rule** (`wholeNumbers`, as delivery B-2's review settled it). Before any
token is read, each anchored at a word's start: an amount the currency follows (`3000 kr`,
`1 250,50 NOK`), an amount with grouped thousands and decimals (`1 250,00`, `12.500,-`), a
date (`17.11.2026`, `17/11/26`, `2026-11-17`) and an account number in its groups
(`1234 56 78903`) are blanked out. Then a run of ASCII digits, not inside a longer one, is
an invoice number when it is bounded on each side by the text's start or end, whitespace,
one of `,;/:#+&()`, or:

- a `.` or `-` followed by whitespace, the end or a non-digit (`faktura 1001.`);
- a `,` or `.` between two runs, which is a **list** (`1001,1002`, `1001.1002` name both)
  unless the run after it is one or two digits, or the next character is `-`: then it is a
  decimal separator and neither run is a number (`1250,00`, `1001.50`, `1250,-`);
- a `-` between two runs of three digits or more, which names **both ends** and never the
  numbers between (`1001-1002`); between shorter runs it joins them, and neither is one.

Never right after a currency code (`NOK`, `kr`, `EUR`, `USD`, `SEK`, `DKK`, `GBP`, `CHF`,
`ISK`, `PLN`, with whitespace or a dot between, or none); never with a leading zero, so a
KID's digits are never one; at most 18 digits. `Faktura 10023 450,00` names 10023;
`inv 1001+1002` and `(1001) (1002)` name both; `NOK 1001`, `3000 kr`, `1001.50` and
`00010017` name nothing.

**The judgement**, made on the pool to decide whether to try and again under the locks to
decide: **two or more** invoices, every one an issued NOK invoice of **one customer**, not
fully credited, with no standing write-off, something open and no live Vipps reservation,
printed with the line's account and issued on or before the line's booking day; the line's
soft key clear when it has a KID; and their open principals adding up to the line's amount
**exactly**. Charges are never taken.

**The transaction.** The line `FOR NO KEY UPDATE` — still `pending`, else nothing to do —
then the invoices `FOR UPDATE` in descending id (D18); no customer lock, since no credit
is written. Under them the judgement runs again; if it no longer holds, nothing is written
and the line is queued with its reason as before, on the pool. If it holds, one payment
per invoice of its open amount, the **earliest due date first** (then the number), each
`source` the line's (`camt054`, `ocr` or `bank_feed`), `reference` the line's KID, paid on
the booking day, registered by the uploader or the caller of `…/match` — by no one for the
bank feed (`ck_payments_origin` requires a user on `ocr` and `camt054`) — then the
deadline-met waiver for each, the line `matched` and one **`auto_split`** event, by the
same user or none (`ck_bank_transaction_events_by` allows it, as for `matched`).

**Any doubt queues**: two customers, a sum that differs, a candidate credited in full or
written off, a single invoice, more than 20 invoices named (`IssuedInvoicesByNumbers`
reads 21). The queue's suggestions (`number_in_text`) read the
references as well as the text, so such a line is offered the invoices it named.

### The exception queue

A line matching did not register is a case for a person
([design](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-10-06-invoices-payments-reminders-design.md),
D5): an `exception` with its reason, or a `duplicate` row. Every queue operation needs
`invoices:payments`, reads no directory and calls nothing out of the module.

| Reason | What it is | What a person usually does |
| --- | --- | --- |
| `kid_invalid` | the KID fails `kid.Parse` or both check digits | apply by hand, or dismiss |
| `kid_unknown` | no issued invoice carries exactly that KID — another system's, another agreement's | apply, or dismiss |
| `invoice_credited` | the KID's invoice is credited in full | dismiss with a note: a refund is owed and made outside Vantigo |
| `invoice_settled` | nothing is open on the KID's invoice, and the line is more than its charges | keep it as the customer's credit, or dismiss with a note |
| `exceeds_open` | more than the open amount and the charges outstanding | keep the rest as credit, or apply part to the invoice and its charges and leave the rest unapplied |
| `no_kid` | no KID | apply to one or several invoices from the suggestions |
| `negative_amount` | an OCR line with a minus sign | dismiss with a note |
| `reversal` | a camt.054 reversal (`direction` `debit`) | handle it: remove the payment it reverses, or say why none |
| `vipps_payout` | a Vipps payout | dismiss — not a customer payment |
| `paid_before_issue` | booked before the KID's invoice was issued | apply after checking, or dismiss |
| `account_mismatch` | paid into another account than the invoice printed | apply after checking, or dismiss |
| `possible_duplicate` | the account's cutover, or the soft key — the same payment from another file | confirm it a duplicate, or apply it as a distinct payment |
| `payment_removed` | a matched line whose payments were all removed, reopened | apply again, or dismiss |
| `invoice_written_off` | a write-off stands on the KID's invoice (accounting design R15) | register the money on the invoice as a recovered payment, then dismiss the line with a note |
| (status `duplicate`) | the fingerprint's twin, kept as a row | confirm it, or treat it as distinct |

**The list.** `GET /invoices/bank-transactions` pages every line — `status`, `reason`,
`bankFileId`, the receiving `account` (its 11 digits), the `amount` (compared by value,
which is how the screen finds the payments a reversal may take back), the booking days
`from` and `to` (inclusive) and `unapplied` filter it; an unknown status or reason, `from`
after `to`, an account that is not 11 digits, an amount that is not above 0 with at most
two decimals, an `order` other than `queue` or `newest`, or paging out of range is 400.
By default (`order=queue`) the open lines — `pending`, `exception`, `duplicate` — come
first, each group oldest booking day first, then by id; `order=newest` lists every line
newest booking day first, then the highest id first — the screen reads a reversal's
candidates so, the latest 500 before it; the total counts the filtered lines. Each line answers what the bank wrote,
its file (`bankFile`: id, format, upload time), **`applied`** — every payment and charge
payment that refers to it, removed ones included, with the invoice and its number — and
**`unappliedAmount`**: its amount less its live payments and charge payments, and 0 for a
reversal, a negative line, a `duplicate` row, a line a reversal took a payment back from
(below), and a line resolved otherwise than `applied` — none of which is money waiting to
be applied — except a line **dismissed after it was queued `invoice_credited`,
`invoice_settled` or `exceeds_open`**: that money is owed back to the payer, refunded
outside Vantigo, so its whole amount stays unapplied. `unapplied=true` keeps the
`matched` and `resolved` lines with such a rest: a line applied in part, a line matched
and its payment since removed, and a line dismissed as money owed back. **What is not applied stays visible** there — phase 4 keeps no
customer credit balance and makes no refund. Each line also answers its `resolution`,
`resolvedBy`, `resolvedAt` and `resolutionNote`, its `suggestedInvoiceId` and its
**events**, the first first. `GET /invoices/bank-files/{id}` answers its lines with the
same fields, but no suggestions.

**Suggestions.** An exception queued `no_kid`, `kid_invalid`, `kid_unknown` or
`payment_removed` — or `possible_duplicate` without a suggested invoice — carries the
issued invoices it may pay, read when it is read and never registered by themselves (R4
§3.5 j): an invoice whose **number** is a whole word of the line's text
(`number_in_text`); one whose **open amount** equals the line's amount
(`amount_equals_open`); the open invoices of the customers whose earlier payments from a
bank line — one booked on or before this one, never the line itself — came from the
line's **debtor account** (`debtor_account`) — at most ten of
each, each invoice once under the first reason in that order, with its number, customer,
buyer and open amount. When a line is queued — by matching, by treat-as-distinct or by a
reopen — and has no invoice of its own, the one suggestion, if there is exactly one, is
kept as its `suggestedInvoiceId`; a line whose KID named an invoice keeps that one. A
`possible_duplicate` or `duplicate` line answers **`possibleDuplicateOf`**: the line it
was kept as a duplicate of, or else the earliest `matched` or `resolved` line of another
file with the same account, booking day, amount and KID, one with a live payment first —
with that line's payments and `reversed`, whether a reversal took a payment back from it,
which is why its payment is gone. The suggestions are computed per line as the page is read — a
few statements a line, on the queue's list and each action's answer only.

**The actions.** Each judges its body, then the line on the pool, then runs **one READ
COMMITTED transaction whose first lock is the line**, `FOR NO KEY UPDATE`, under which the
line is judged again — a line another person dealt with meanwhile is refused as the pool
would have refused it. The apply and the reversal then lock their invoices **`FOR
UPDATE` in descending id** — the module's invariant — together with every invoice the
line's payments and charge payments were ever registered against; a dismissal and a
duplicate's confirmation lock those too, when there are any; the treat-as-distinct and
the reopen lock the line alone. Never an invoice and then a line. A refusal rolls the
whole action back. Every action writes the line's event — what, the reason, the note, by
the caller at the request's one clock read — and answers the line as it now stands. **An
action that writes a note writes none when any of those invoices belongs to an
anonymised customer** ([Retention and personal data](#retention-and-personal-data)): the
note on the line and on its event is `""`, read after the invoices' locks.

- **Apply** — `POST /invoices/bank-transactions/{id}/apply` `{allocations: [{invoiceId,
  amount, chargesAmount?}], note?}`. In order: 400 on the fields — 1 to 20 allocations
  (`allocations`), each invoice once (`allocations[n].invoiceId`), `amount` and
  `chargesAmount` 0 or more with at most two decimals and **their sum above 0**, so a
  line can pay the charges alone of a settled invoice (`allocations[n].amount`,
  `…chargesAmount`), the note at most 500 characters; 404; 409
  **`bank_transaction_not_open`** unless the line is an `exception`; 409
  **`bank_transaction_not_applicable`** for a reversal or a negative line. Under the
  line's lock, 409 **`bank_transaction_reversed`** when the line was kept as a duplicate
  of a line a reversal took a payment back from — the same transaction. Under the
  invoices' locks, per invoice in descending id: 409 **`allocation_not_an_invoice`** unless it is
  an issued invoice; 409 `payment_exceeds_open` when `amount` is more than its open
  amount, with `invoiceId` and `openAmount`; 409 `charge_payment_exceeds_outstanding`
  when `chargesAmount` is more than its charges outstanding, with `chargesOutstanding`;
  409 **`paid_before_issue`** when the line was booked before the invoice's issue day;
  then 409 **`allocation_exceeds_transaction`** when the allocations add up to more than
  the line's amount less what its live payments and charge payments already apply. Each
  allocation registers what a match does ([Matching](#matching)): a payment of `amount`
  and a charge payment of `chargesAmount`, each when above 0, `source` the file's
  format, the line, paid on its booking day, the KID as reference, by the caller — and
  the deadline-met waiver of that invoice. The line becomes `resolved`, `applied`, its
  reason kept, the note on it, with an `applied` event.
- **Dismiss** — `POST …/{id}/dismiss` `{note}`, 1 to 500 characters (400 on `note`);
  404; 409 `bank_transaction_not_open` unless the line is an `exception`; 409
  `bank_transaction_not_applicable` for a reversal, which is handled instead. The line
  becomes `resolved`, `not_customer_payment`, with a `dismissed` event.
- **Keep the rest as credit** — `POST …/{id}/keep-as-credit` `{invoiceId?, note?}`, on a
  line queued `exceeds_open` or `invoice_settled` ([Customer credit](#customer-credit)).
- **Handle a reversal** — `POST …/{id}/handle-reversal` `{note?, reverseCredits?, removePayments:
  [{invoiceId, paymentId}], noPayment?}`. 400 on the fields — at most 20 payments, each
  once, not both payments and `noPayment`, the note at most 500 characters; 404; 409
  `bank_transaction_not_open` unless an `exception`; 409 `bank_transaction_not_applicable`
  unless it is queued `reversal`; 409 **`reversal_payment_required`** when no payment is
  named and `noPayment` with a note is not given. Under the line's lock the named
  payments' invoices are locked in descending id, and each payment is removed by the
  removal's own rules — 404 a payment that is not its invoice's, 409 `payment_removed`
  one already removed — with the reason **"Reversed by the bank: line {lineRef}"**, by
  the caller, and **the line each removed payment came from gets a `reversed` event**
  with that reason as its note — its money went back, so it is **never applied again**:
  no unapplied rest, out of `unapplied=true`, and never reopened. (The event's foreign key
  takes `FOR KEY SHARE` on that line, which its `FOR NO KEY UPDATE` lets through: no wait
  and no new lock order.) The reversal line becomes `resolved`, `reversal_handled`, with a
  `reversal_handled` event. Nothing links a reversal to a payment by itself: the person
  names it. A reversal that named the wrong payment cannot be undone — a removal is never
  undone, and the reversal line is resolved — so register that payment again by hand.
  The reversed money stays out of reach elsewhere too: another notification of the same
  payment is held back by the soft key, and a `duplicate` row of the reversed line is
  refused treat-as-distinct and apply (below).
- **Confirm a duplicate** — `POST …/{id}/confirm-duplicate` `{note?}` (400 past 500
  characters): a `duplicate` row, or an `exception` queued `possible_duplicate`, becomes
  `resolved`, `duplicate_confirmed`, **its reason set to `possible_duplicate`** — so a
  reopen lands on a reason — with a `duplicate_confirmed` event. 404; 409
  `bank_transaction_not_open` for any other status; 409 `bank_transaction_not_applicable`
  for an exception of another reason.
- **Treat as distinct** — `POST …/{id}/treat-as-distinct`: a `duplicate` row becomes an
  `exception` queued `possible_duplicate`, so it can be applied, with a
  `treated_as_distinct` event. Its `duplicate_of_id` stays, and it stays out of
  `ux_bank_transactions_fingerprint`: the same payment imported again is a duplicate of
  the original live line. 404; 409 `bank_transaction_not_applicable` for an exception;
  409 `bank_transaction_not_open` for any other status; under the lock 409
  **`bank_transaction_reversed`** when the line it duplicates had a payment taken back by
  a reversal — an identical fingerprint is the same transaction, whose money went back;
  confirm it a duplicate instead. A soft-key `possible_duplicate` is not refused: a
  genuine second payment is possible, and its twin shows `reversed`.
- **Reopen** — `POST …/{id}/reopen`: a `resolved` line back to an `exception` with its
  reason; a `matched` line whose payments and charge payments were all removed back to an
  `exception` queued **`payment_removed`**. Its resolution, who, when and the note are
  cleared on the line and kept in its events, with a `reopened` event. 404; 409
  `bank_transaction_not_applicable` for a line that is `pending`, an `exception` or a
  `duplicate`; 409 **`bank_transaction_applied`** while any live payment or charge
  payment refers to it — remove them first; 409 **`bank_transaction_reversed`** when a
  reversal took back one of its payments. A payment removed by its own removal — a refund
  recorded by hand — does not block the reopen; only a reversal does. A reversal reopened finds its removed
  payments still removed: a removal is never undone.

A payment's removal never writes its line ([Payments](#payments-and-the-state-of-an-invoice)):
a line matched or applied stays as it is until a person reopens it.

## Reminders

Phase 4 ([design](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-10-06-invoices-payments-reminders-design.md))
chases what is owed: reminders (purringer) and the creditor's collection notice
(inkassovarsel), with the reminder fee, the business compensation and late interest
they may claim. This section grows with the phase. It begins with what every letter is
judged against: the statutory rates as dated rows, the two collection-law regimes and
their review, the reminder settings, and a customer's reminder policy; then the engine
that decides the next letter ([The rules](#the-rules)), the overdue list it judges
([The overdue list](#the-overdue-list)) and the runs that make the letters
([Runs](#runs)); the letters are then sent by e-mail ([The worker](#the-worker)) or
printed and posted ([Paper and posting](#paper-and-posting)).

### Collection rates

`invoices.collection_rates` holds the three statutory figures a letter may need, each as
dated rows: `late_interest_percent` — the forsinkelsesrente, percent a year, set per
half-year (forsinkelsesrenteloven § 3); `b2b_compensation_nok` — the compensation a
business debtor owes for the creditor's costs (§ 3a), set per half-year; and
`inkassosats` — the collection rate the reminder fee is a twentieth of. **A row is in force from its `valid_from` until the next row of its kind.** The
two half-yearly kinds start on 1 January or 1 July only (`ck_collection_rates_half_year`).

The release seeds them, every value read on Lovdata:

| `valid_from` | Late interest | Compensation | Regulation |
| --- | --- | --- | --- |
| 2024-01-01 | 12.50 | 470 | FOR-2023-12-14-2043 |
| 2024-07-01 | 12.50 | 460 | FOR-2024-06-26-1320 |
| 2025-01-01 | 12.50 | 470 | FOR-2024-12-19-3279 |
| 2025-07-01 | 12.25 | 460 | FOR-2025-06-23-1321 |
| 2026-01-01 | 12.00 | 460 | FOR-2025-12-18-2658 |
| 2026-07-01 | 12.25 | 430 | FOR-2026-06-25-1372 |

and the inkassosats 700 from 2019-01-01 (FOR-2018-12-20-2050) and 750 from 2026-01-01
(FOR-2025-12-19-2709). A seeded row has no `created_by_user_id`.

**Append-only.** A trigger refuses every UPDATE but one — `release_value` and
`release_source_ref` set once from NULL, nothing else changed — and the DELETE of a
seeded row. **A later release seeds through `invoices.seed_collection_rate(kind,
valid_from, value, source_ref)`**, the function `00041` itself calls: a new day is
inserted as a seeded row; a day a user already added keeps the user's value and gains
the release's beside it, in `release_value` and `release_source_ref`, once, whether or
not the two are equal; a seeded row is left as it is. So a release never fails on a row
a user added first. While a row's `release_value` differs from its `value` (compared as
numbers) the list warns **`collection_rate_differs_from_release`**: somebody typed a
rate the regulation did not set, and should check it.

**Reading the rates.** `GET /invoices/collection-rates` (`invoices:access`) answers every
row by kind and date, with `seeded`, `createdBy`, `releaseValue` and `releaseSourceRef`,
`inForce` — the row in force today, the business day of the server's clock, which moves
at midnight in the business time zone — and `usable`, false once a printed or sent letter dated on or after the
row's `valid_from` and before the next row of its kind has relied on it, and the list's
`warnings`. A paper letter is printed for a posting date up to seven days ahead, so a
row not yet in force can already be used.

**Adding a rate.** `POST /invoices/collection-rates` (`invoices:manage`) takes `kind`,
`validFrom`, `value` and `sourceRef`, the regulation. A rate is added ahead of a release,
so `validFrom` is after today's business day, and after the date of the latest printed or sent
letter — a paper letter is printed for a posting date ahead of today, and a new row must
never contradict a letter already printed or posted; a half-yearly kind starts on 1 January or 1 July;
`value` has at most two decimals and is within its kind's bounds — late interest
0.01–30, compensation 100–2 000, the inkassosats 100–5 000; `sourceRef` is 1–100
characters. Each is a 400 on its field, all of them together, before the one 409:
**`collection_rate_exists`**, a row of the kind on that day already (the unique key, so
two adds racing each other cannot both land). 201 with the row.

**Deleting a rate.** `DELETE /invoices/collection-rates/{id}` (`invoices:manage`)
deletes a mistaken row only while nothing can have relied on it. It locks the row `FOR
UPDATE` first and judges after the lock, so a print batch that holds the rates its
letters rely on until it commits is waited for, and its letters seen. A seeded row, a row in
force or past (`valid_from` on or before today), and a row a printed or sent letter used
are each **409 `collection_rate_in_force`**, the detail saying which. An unknown id is a
404; a deletion a 204. **A deleted row a release had seeded over is replaced in the same
transaction by a seeded row of the release's value and regulation**, so the half-year
never goes empty and refuses every letter that needs it.

**Outdated rates.** A letter needs the rate of every half-year it charges interest
across, and the compensation of its own half-year — a row **starting on that
half-year's first day**. A half-year with none — after the last row, between two rows,
or before the first — is outdated: an older rate is never carried across it, and the
letters that need it wait until a manager adds the row or a release seeds it
(`collection_rates_outdated`, naming the kind and the half-year; the reminder run, the
dispatch and the overdue list come later in the phase). The inkassosats is not
half-yearly and needs only a row in force on the letter's date. A half-year before
2024-H1 can be filled only by a release's seed.

### The two regimes and the review

The inkasso law of 2026 (LOV-2026-05-22-19) replaces the one of 1988 on a day the King
has not yet set; it is signalled for 2027-01-01. `inkassolov_2026_from`, in the reminder
settings, is that day once known. **A letter is judged under the regime of its own
date**, and records it: before `inkassolov_2026_from`, or while it is NULL, the **1988
regime** (inkassoloven 1988 and inkassoforskriften) — every rule of reminders, fees and
the creditor's collection notice; on or after it, the **2026 regime** — no reminder fee on
any letter (the creditor's own fee-bearing letters wait for the regulation under the new
§ 19), no creditor's collection notice (under the new § 20 it is the collection agency's),
and the last letter before a hand-off announces the agency; late interest and the
compensation continue.

**The review.** `regime_reviewed_through`, seeded 2026-12-31 — the last day before the
signalled date — is the last day a letter carrying a fee, or a creditor's collection
notice, may be made under the 1988 regime without anybody having looked again. A letter
dated after it that would carry either waits (`collection_regime_unreviewed`); fee-free
reminders continue. A manager clears it in the reminder settings by setting
`inkassolov2026From` or by moving `regimeReviewedThrough` forward — at most a year after
today — and the settings record who did it and when (`regimeReviewedBy`,
`regimeReviewedAt`); a release may do either once the day is announced. Under a law whose
day is unknown, the one failure this cannot allow is the creditor's own fee-bearing
notice sent after the signalled day without anyone having looked.

### The reminder settings

`invoices.reminder_settings` is one row (`id = 1`), off the settings row every issue
shares. `GET /invoices/settings/reminders` (`invoices:access`) reads it;
`PUT /invoices/settings/reminders` (`invoices:manage`) replaces it:

| Field | Rule | Default |
| --- | --- | --- |
| `enabled` | reminders offered at all | false |
| `firstReminderDays` | the first letter's earliest day after the effective due date, 1–60 | 14 |
| `deadlineDays` | every letter's deadline after it is sent, 14–60 (at least 14: inkassoloven § 9, inkassoforskriften § 1-3), moved to the next business day | 14 |
| `graceDays` | days after a deadline before the next letter, 1–10 — a payment ordered on the deadline is on time and booked later (inkassoforskriften § 1-2) | 3 |
| `remindersBeforeNotice` | reminders before the collection notice, 0–2 (a reminder is not required before a notice, FinKN 2023-845) | 1 |
| `collectionNotice` | the creditor's collection notice offered (1988 regime only) | true |
| `personCharge` | `fee` or `none` — a consumer never owes the compensation (forsinkelsesrenteloven § 4 d) | `fee` |
| `businessCharge` | `fee`, `compensation` or `none` — never both: they offset each other (inkassoforskriften §§ 1-5, 2-6) | `fee` |
| `lateInterest` | late interest claimed on letters | false |
| `staleImportDays` | how old the last imported booking may be before a charging run needs confirmation, 1–30 | 3 |
| `inkassolov2026From` | the 2026 regime's day, or null while unknown | null |
| `regimeReviewedThrough` | the review, at most a year after today | 2026-12-31 |

**Every field is required**, and null is a value only for `inkassolov2026From`: a body
without a field, or with null for any other, is a 400 on it, so a client that predates a
field cannot reset it by leaving it out. Each field out of its bounds is a 400 on it too,
all of them in one answer — `revision` included: a body without it is a 400 on
`revision`. The answer also carries `regimeReviewedBy` and
`regimeReviewedAt` — who last moved the review or set the 2026 regime's day, and when;
absent and the migration's time until somebody does — and `revision`, `updatedAt` and
`updatedBy`. One statement replaces the row when the body's `revision` is the stored one;
a stale revision is a 409 without a code, naming both. **Changing the settings changes
only letters made afterwards**: a letter records its facts when it is sent.

### A customer's reminder policy

`invoices.customer_reminder_policies` holds, per customer, whether they are reminded and
charged: `normal` — letters as the settings make them; `no_charges` — letters without fee,
compensation or interest; `none` — no letter at all (the invoice is still overdue, and
says why). **No row is `normal`.** A row has its `note` (at most 500 characters) and who
set it when.

`GET /invoices/customers/{customerId}/reminder-policy` (`invoices:access`) answers the
policy, `normal` with an empty note and neither `updatedAt` nor `updatedBy` when there is
no row. `PUT` (`invoices:payments`) takes `mode` and `note` (trimmed): an unknown mode or
a note over 500 characters is a 400 on its field. Then, in one transaction, the
customer's documents are read **`FOR SHARE`, newest first** — the order of the merge's
own lock and of every path that locks invoices alone — and under that lock the customer
must have a document here, an issued one or a draft, and **must not be anonymised**;
otherwise 404, so an anonymised person gets no fresh note. Only then is the policy row
locked and written; **`normal` with an empty note deletes the row**. A PUT racing a merge
of the customer either lands first, and the merge — waiting on the documents — moves its
row, or waits on the merge's documents and, once the merge has committed, finds the
customer has none left: 404. Without the share lock, a PUT that saw the documents before
the merge committed would insert a row for the absorbed customer after the merge had
looked: an orphan nobody could reach.

**Why an invoices table**, not the customers module's billing profile: the profile
carries where to send a reminder (`reminderEmail`, `reminderDelivery`) — contact data the
customers module owns under its own permissions. Whether to remind and charge a debtor
is a credit-control decision, under the sensitive `invoices:payments`, and no customers
permission should exempt anyone from reminders. A policy for a customer group is not
offered.

**Merging and erasing.** A merge re-points the absorbed customer's row to the survivor;
when both have one, **the stricter mode wins** — `none` over `no_charges` over `normal`
— the notes are joined, the survivor's first, ` / ` between them and an empty one left
out, cut to 500 characters, and the absorbed row is deleted; the merged row is recorded
as the stricter row's author's, at the merge's time. A person's export carries the
policy, and their anonymisation deletes it ([Retention and personal
data](#retention-and-personal-data)).

### The delivery fact

An invoice that was not validly delivered does not fall due, and a reminder fee on it is
invalid (Finansklagenemnda, FinKN 2017-492). **A charge — a fee, the compensation or
interest — needs a recorded delivery on or before the due date**, and a delivery after
the due date counts as none. Three kinds count, each by its [business day](#the-business-day):

- an **e-mail** that handed the invoice over (`invoices.deliveries`), by the business day
  of its `sent_at` — with the zone `Europe/Oslo`, 23:30 in Oslo on the due date counts,
  00:30 the day after does not;
- an **EHF or eFaktura transmission** `delivered`, by the business day of its `delivered_at`
  (`RuleDeliveries` reads the channel as the kind); a queued, failed, unconfirmed or
  cancelled one is not a delivery;
- a **manual delivery** not removed, by its `delivered_on`.

Without one, the invoice is not due: the reminder engine offers only fee-free reminders,
at most `max(reminders_before_notice, 1)` of them, and blocks the collection notice and
the hand-off `not_delivered` until a delivery is recorded.

**A manual delivery** records an invoice handed over or posted, for an invoice that went
on paper or by hand. `POST /invoices/{id}/manual-deliveries` (`invoices:issue`) takes
`{kind, deliveredOn, note?}`: 404; 409 `credit_note_no_reminders` for a credit note,
draft or issued, and `invoice_draft` for an invoice draft; 400 on `kind` (`handed_over`
or `posted`), `deliveredOn` (from the issue date to today's business day) and `note` (at most 500
characters, trimmed). One transaction locks the invoice and inserts the record with who
and when. An issued invoice answers `manualDeliveries`, every one, removed ones included
with their removal, the earliest first.

**Its removal.** `POST /invoices/{id}/manual-deliveries/{deliveryId}/remove`
(`invoices:issue`) takes a `reason` (1 to 200 characters, judged first), locks the
invoice and reads the record after the lock: another document's is a 404, one removed
already 409 **`delivery_removed`**. While a letter of the invoice that carries its facts
and is not withdrawn — sent, printed for the post, or being sent by e-mail — carries a
fee or the compensation not waived, or interest beyond what was waived, and no other
delivery on or before the due date would remain, the record is relied on: 409
**`delivery_relied_on`**. A printed or in-flight letter counts as a sent one does, since
its charges are on paper or on their way. A mistaken record is corrected by waiving those
charges `claimed_in_error` once the letter is sent, and removing it after; an e-mail or
another record on or before the due date lets it go at once, and a record dated after
the due date is never relied on.
The row is kept and counts for nothing. `tr_manual_deliveries_immutable` refuses a DELETE
and every UPDATE but the removal, once, and the erase's blanking of the note;
`tr_manual_deliveries_parent` reads the invoice `FOR SHARE`, refuses a row under anything
but an issued invoice, and blanks the note of an anonymised customer's.

### The rules

**One engine.** What to do next with an issued invoice is one pure function,
`reminderrules.Next` (the package `internal/invoices/reminderrules`, which reads no store
and no clock — a test holds it to that). The overdue list, the run's preview, each item of
a run and, later in the phase, the letter's dispatch and the posting of paper all call it,
so they never disagree. Its input is read by the rule-input loader alone — on the pool in
a handful of statements for a whole list, whatever its length, or after the invoice's
lock for one — and is:

- the invoice's own snapshot: the buyer's type, organisation number and foreign id, the
  issue date, the due date and the gross — never a fresh read of the customer;
- the principal's history: each issued credit note's day and gross, each live payment's
  `paid_on`, amount and — when an OCR giro line brought it — the day the payer ordered it
  (`ordered_on`; a camt.054 line carries none), and the live reservations (none until
  the payments port);
- the deliveries ([The delivery fact](#the-delivery-fact));
- every letter: the sent ones with the facts written at their sending, and those in
  flight — `queued`, `awaiting_print`, `printed` or `failed` — without; the waivers and the
  live charge payments ([Charges](#charges));
- the reminder settings, the customer's policy, a live hold, whether a lifted hold barred
  charges, a live hand-off, every collection rate;
- the day `L` it is asked about: today's [business day](#the-business-day), one clock read
  and one read of the zone per request, both before any transaction.

**Days.** Months are added clamped to the month's end — 31 August plus six months is
28 February, or the 29th in a leap year, where a naive addition would give 3 March.
**`E`, the effective due date,** is the due date moved to the next business day when it
falls on a Saturday, a Sunday or a Norwegian public holiday (New Year's Day, Maundy
Thursday, Good Friday, Easter Sunday and Monday, 1 May, 17 May, Ascension Day, Whit Sunday
and Monday, Christmas Day, Boxing Day — the platform's calendar,
[`internal/holidays`](/en/contributing/platform-packages/#the-holidays)). **A letter's deadline** is
`max(deadline_days, 14)` days after it is sent, moved off such a day the same way. Both
only ever delay a charge: a payment order reaches no bank on a holiday.

**The next action**, the first that applies:

1. nothing of the principal is open → `none` (charges may still be outstanding);
2. a live hand-off → `none`, `handed_off`;
3. a live hold → `blocked`, `on_hold`;
4. the customer's policy `none` → `blocked`, `policy_none`; reminders off → `blocked`,
   `reminders_disabled`;
5. a letter in flight → `blocked`, `letter_pending` (the dispatch, judging the letter it
   sends, leaves that one out);
6. no letter sent → a `reminder`, from `E + first_reminder_days` — or, when
   `reminders_before_notice` is 0, the `collection_notice` (under the 1988 regime, when it
   is offered) or a reminder announcing the hand-off (under the 2026 regime);
7. the last letter's deadline plus `grace_days` not yet passed → `waiting`, until the day
   after;
8. fewer letters sent than `reminders_before_notice` → a `reminder`;
9. under the 1988 regime, the `collection_notice` when it is offered and none was sent;
   under the 2026 regime, one more reminder that announces the hand-off
   (`announcesCollection`) when none did;
10. otherwise → `hand_off`: suggested, never automatic.

**Without a delivery** on or before the due date only fee-free reminders go, at most
`max(reminders_before_notice, 1)` of them, and whatever would follow is `blocked`,
`not_delivered`, from the day it would have come. Under the 2026 regime a letter that
would be the collection notice is a reminder announcing the hand-off.

**A deadline met.** A letter's deadline counts as met when the live payments ordered on or
before it — `ordered_on` where the bank line has one, else `paid_on`, which is never
earlier — cover what was open of the principal when it was sent; a credit note issued by
the deadline lowers what had to be paid. A reminder fee claimed on a letter sent after an
earlier letter's deadline that the payments in fact met — a second fee, or a first one
after a fee-free letter — is waived `deadline_met` when the proof arrives (the bank match).
A camt.054 line carries no order day, so a payment it brings is judged by its booking
day: the default `grace_days` of 3 covers a payment ordered on the deadline and booked
after an ordinary long weekend; Easter can take longer, and the stale-import confirmation
of a run ([Runs](#runs)) is the guard then.

**The reminder fee** (`fee_kind = reminder_fee`) is claimed only when every one of these
holds:

- the 1988 regime on `L`, and the review not lapsed ([The two regimes and the
  review](#the-two-regimes-and-the-review)) — the 2026 regime takes no fee (R20);
- a delivery on or before the due date;
- `L` at least `E + 14` days (R7, inkassoforskriften § 1-2) — a letter before that goes
  without a fee, `fee_before_14_days`;
- the charge setting for the buyer — `personCharge` or `businessCharge` — is `fee`, the
  policy is `normal`, and no lifted hold barred charges (R16), else `charges_barred`;
- **the two-fee cap with its six-month reset** (R9, R11, inkassoforskriften § 1-3): from the
  latest sent fee letter — a waived fee still counts, it was claimed — count back through
  the earlier fee letters, stopping at the first gap of more than six months between two of
  them; when `L` is more than six months after the latest the count is 0. The six months end
  on the anniversary, so the fee is allowed from the day after it. A fee is allowed while the
  count is below 2, else `fee_cap_reached`;
- a second fee only when the previous fee letter's deadline was at least 14 days after its
  sending, has passed by `L` and was not met (R10), else `fee_deadline_not_missed`;
- under `compensation` for a business, never (R6).

The amount is the inkassosats in force on `L`, ÷ 20, rounded to the krone with .50 up
(R8): 750 → 38, 725 → 36, 770 → 39. The reset, pinned:

| Fee letters sent | `L` | Count | Fee |
| --- | --- | --- | --- |
| 1 Jan, 1 Feb | 2 Jul | 2 (a one-month gap) | refused |
| 1 Jan, 1 Feb | 1 Aug | 2 (the anniversary is still inside) | refused |
| 1 Jan, 1 Feb | 2 Aug | 0 (`L` is past 1 Feb + 6 months) | allowed |
| 31 Aug | 28 Feb (not a leap year) | 1 | allowed |
| 15 Aug, 31 Aug | 1 Mar (not a leap year) | 0 (31 Aug + 6 months is 28 Feb) | allowed |
| 31 Aug, 15 Sep | 15 Mar | 2 | refused |
| 31 Aug, 15 Sep | 16 Mar | 0 | allowed |
| 1 Jan, 2 Jul, 15 Jul | 1 Aug | 2 (2 Jul to 1 Jan is more than six months: the chain stops) | refused |
| 1 Jan, 2 Jul | 3 Jul | 1 (the chain stops at the gap) | allowed |
| 1 Jan, 1 Jul | 2 Jul | 2 (exactly six months does not break the chain) | refused |

**The compensation** (`fee_kind = compensation`; forsinkelsesrenteloven § 3a, R5) is
claimed for a business with an organisation number — `buyerType` `business` and an
organisation number or foreign id on the snapshot; any other buyer is treated as a person
and never owes it (§ 4 d, R17) — when `businessCharge` is `compensation`, the policy is
`normal`, the invoice was delivered on or before its due date and no lifted hold barred
charges: once per invoice, on its first letter, the NOK figure in force on `L`. Under
`compensation` no reminder fee is ever claimed on that invoice (R6). It is claimed under
either regime.

**Late interest** (forsinkelsesrenteloven §§ 2–3, R1–R3), when `lateInterest` is on, the
policy is `normal` and the invoice was delivered on or before its due date: **simple**
interest on the principal, always cumulative from the day after `E` to `L` — a waiver of
interest is an amount beside it, never a new start. Each day `d` bears
`open(d) × rate(d) / 100 / 365`, where `open(d)` is the gross less the credit notes issued
on or before `d` and the live payments paid before `d` — a credit note lowers the
principal from its own day, a payment from the day after — and `rate(d)` is the row in
force on `d`. The segments split at every rate change, credit note and payment; the sum
is rounded to øre once, the half away from zero. Interest is never charged on fees or the
compensation. Pinned: 10 000 due Monday 15 June 2026, asked on 15 July, with 4 000
credited on 5 July → 84.89; with 4 000 paid on 5 July instead → 86.23.

**A missing rate refuses.** A letter needing a half-yearly rate — the late interest for
each half-year of its interest period, the compensation for its own — for a half-year
without a row starting on its first day (a gap, or after the last row, or before the
first) is `blocked`, `collection_rates_outdated`, naming the kind and the half-year; the
inkassosats only needs a row in force on `L`. An old rate is never carried across a
missing half-year. A letter that would carry a fee or be the collection notice past the
review under the 1988 regime is `blocked`, `collection_regime_unreviewed`.

**The outcome** is the action, its earliest day, the reasons it is blocked or waits
(`on_hold`, `handed_off`, `policy_none`, `reminders_disabled`, `letter_pending`, `waiting`,
`not_delivered`, `collection_rates_outdated` with the missing rate, and
`collection_regime_unreviewed`), and for a letter due on `L` its facts: the level,
whether it announces the hand-off, the regime, the charge it claims, the amounts apart —
the principal open, `chargesEarlier` (the earlier letters' fees and compensation not
waived or paid; below zero when charge payments beyond them pay this letter's own
charge), this letter's fee or compensation, the cumulative interest with its from-day and
segments, what of it is waived and paid — the total, and the deadline; and its **charge
notes**, why it claims less than it might:

| Note | Why |
| --- | --- |
| `not_delivered` | no delivery on or before the due date: nothing is due yet |
| `charges_barred` | a lifted hold barred fees and the compensation for good |
| `fee_cap_reached` | two fees within six months already |
| `fee_before_14_days` | the letter comes before `E + 14` |
| `fee_deadline_not_missed` | the previous fee letter's deadline was met, too short, or not yet passed |

The rules and their sources (the research, §2.11): R1–R3 forsinkelsesrenteloven §§ 2–3
(interest from the due date, the half-yearly rate on each day, simple, apart from the
principal); R5–R6 § 3a and inkassoforskriften §§ 1-5, 2-6 (the compensation, never beside
a fee); R7–R11 inkassoforskriften §§ 1-2, 1-3 (14 days, 1/20 of the inkassosats, two fees,
a missed deadline, the six-month reset); R12 inkassoloven § 9 (the notice's deadline of at
least 14 days); R16 inkassoloven § 17 (no costs on a claim with a reasonable objection);
R17 § 4 d (a consumer never owes the compensation); R20 the 2026 inkassoloven §§ 2, 19, 20.
The creditor's own betalingsoppfordring (3/20) is not offered.

### The overdue list

`GET /invoices/overdue` (`invoices:access`) lists the issued invoices whose state is
`overdue` today — and, with `charges=outstanding`, also the `paid` ones whose sent
letters claimed charges still outstanding — the oldest due date first. `customerId` and
`dueBefore` (a due date before that day) narrow the set; past **5 000** invoices it is
409 **`too_many_overdue`**, asking for one of them. **The whole set is judged before it is
paged** (M7): read on the pool through the rule-input loader in a handful of statements,
no lock, the engine run on each invoice, then the `action` filter (`reminder`,
`collection_notice`, `hand_off`, `blocked`, `waiting`) and then the page (`page`,
`pageSize`, 25 by default and at most 100) — so a page of blocked invoices is the blocked
ones', and `total` counts the set after the filter.

Each item: the invoice (`invoiceId`, `number`, `customerId`, `buyerName`, `buyerType`,
`issueDate`, `dueDate`); `daysOverdue`, counted from `E` and never below zero;
`principalOpen`; `charges`, the block of [Charges](#charges) with `interestToday`, and
`interestToday` beside it; `delivered` — on or before the due date; `lastLetter`, the
latest letter not withdrawn, with its status and, once printed or sent, its day and
deadline; `nextAction` — the action, `earliestOn`, `reasons`, `chargeNotes`, `outdated`
naming a missing rate, and `letter`, the letter as it would go today, when it is due; a
live `hold` and `handoff`; and `policyMode`, the customer's policy.

The answer carries the bank data's **`freshness`** — `lastBookedOn`, the latest booking day
of any imported file or the earliest `read_through` of the enabled bank feed accounts,
whichever is later, absent when there is neither; `stale` when that is more than
`staleImportDays` before today, always when there is neither, when the earliest
`read_through` is, and whenever an enabled bank feed account has none, is not `ok`, or
holds reason `line_unmatched`
([the bank feed's sync](#the-bank-feeds-sync)); `ocrAccounts`, the accounts
imported as OCR giro — and the **warnings** that apply: `collection_rates_outdated`
(reminders on and a rate the settings use — the late interest, the compensation, the
inkassosats — has no row for today's half-year, or a listed letter is blocked by a missing
one), `collection_regime_unreviewed` (reminders on, today under the 1988 regime past the
review with a fee or the notice in use, or a listed letter blocked by it),
`collection_rate_differs_from_release` (a release seeded another value over a rate a
manager added), `bank_data_stale` and `ocr_without_kid_payments` — a payment without a KID
never reaches an OCR giro file, so it must be registered by hand before a run. One clock
read per request.

### Runs

`POST /invoices/reminder-runs` (`invoices:access` and `invoices:payments`) previews a run
or makes one.

**The preview** (`dryRun: true`) judges the overdue set as the list does — the same
function on the same figures, so the two agree — and answers every invoice whose next
action is a `reminder` or a `collection_notice` due today or earlier, each with its letter
as it would go today, its **channel and recipient**, their warnings and its charge notes;
the invoices `blocked` or `waiting`, with their next action and reasons; the bank data's
freshness and the list's warnings. It takes the list's `customerId` and `dueBefore`
(read by the preview only), so more than 5 000 overdue invoices — past which it is 409
`too_many_overdue` — can be previewed in parts. It writes nothing and takes no lock. **The channel** comes from the
customer's billing profile, read through the directory once per customer: `paper` when
`reminderDelivery` says paper; otherwise e-mail to `reminderEmail` — paper with
**`reminder_email_missing`** when there is no address, paper with **`mail_unavailable`**
when [sending is disabled or the chosen channel cannot send](#the-sending-channel).

**The run** (`dryRun: false`) takes `items` — 1 to 500, each an invoice once with the
`action` its preview showed — and `acknowledgeStaleImport`. Refused in order:

1. 400 on `items`: none, more than 500, an invoice twice, an action other than `reminder`
   or `collection_notice`, an id that is not an issued invoice;
2. 409 **`reminders_disabled`** — reminders are off in the settings;
3. judged on the pool before anything is written, every item with the engine:
   409 **`collection_rates_outdated`** when an item's letter needs a rate a half-year
   lacks, the problem naming the `kind` and the `halfYear`; then 409
   **`collection_regime_unreviewed`** when an item would carry a fee or be the collection
   notice past the review under the 1988 regime; then 409 **`bank_import_stale`** when the
   bank data is stale, an item would claim a fee, the compensation or interest, and
   `acknowledgeStaleImport` is not `true` — with `lastBookedOn` once a file was ever
   imported. Letters without charges are never held back by stale bank data: what the bank
   has not yet told Vantigo can make a fee wrong, not a reminder.

A refusal writes nothing. Then the items' billing profiles are read — once per customer,
before any lock — and the `invoices.reminder_runs` row is written: the day, the caller,
the bank data's `last_booked_on` and `stale_import_acknowledged`. **Each item is one
transaction**: the invoice `FOR UPDATE` and every figure read after it, so a payment, a
hold or another run that held the invoice first has committed by then; an anonymised
customer is skipped **`customer_anonymised`**; the engine judges the invoice again on
today, and an action other than the item's — paid meanwhile, another letter now in
flight, held, newly outdated or unreviewed — is skipped **`action_changed`**. So is an
invoice whose customer is no longer the one its recipient was read for (merged since),
and — while the bank data is stale and the run unconfirmed — a letter that now claims a
fee, the compensation or interest though the pre-pass judged it free of charges (a
delivery recorded meanwhile, say): the stale guard holds under the lock too. Otherwise the
letter is inserted with the next sequence of the invoice: its level and whether it
announces the hand-off, the channel and recipient, the language (the buyer snapshot's when
it is English, Norwegian otherwise), the run and the caller — `queued` for e-mail, due for
the worker at once, or `awaiting_print` for paper. **A letter is created without its
facts**: its day, deadline, regime and amounts are written when it is sent, by e-mail, or
printed for a posting day, because its deadline runs from its sending (inkassoloven § 9)
and its fee is judged on its own date (inkassoforskriften § 1-2). At the end the run's
`letters` and `skipped` are set, once; a run that stopped half-way keeps neither, and its
letters say what it made. 201 with the run, the letters made and the items skipped with
their reasons.

**Two runs over one invoice** serialise on its lock: the second sees the first's letter in
flight and skips it `action_changed`, and `UNIQUE (invoice_id, sequence)` is the floor
beneath. **The lock order** of an item is the invoice alone, then the letter inserted; the
directory is never read under it.

`GET /invoices/reminder-runs` (`invoices:access` and `invoices:payments`) lists the runs,
newest first, paged; `GET /invoices/reminder-runs/{id}` answers one run and its letters
with their current status, in the order it made them (404 for none). The items a run
skipped are answered by the run itself only; its row keeps their count.

**An invoice's letters.** An issued invoice answers `reminders` — every letter, any
status, by sequence, its facts once it has them — and `nextAction`; a letter's
`recipient` is answered only to a caller holding `invoices:payments`.

### Letters

A letter is one row of `invoices.reminders`, made by a run without its facts and moved
by the worker, a print batch or a person through its statuses:

| Status | What it means | What moves it on |
| --- | --- | --- |
| `queued` | An e-mail letter waiting for the worker, due at `next_attempt_at` | the worker sends it, withdraws it at sending, or fails it; a person withdraws it |
| `awaiting_print` | A paper letter waiting for a print batch | a print batch; a person withdraws it |
| `printed` | Printed for a posting day, its facts written | the posting confirmed sends it; a person withdraws it |
| `sent` | Mailed, or posted — final | nothing: its PDF's key and hash are set once, and the erase blanks its recipient |
| `withdrawn` | Will never go — final | nothing but the erase's blanking |
| `failed` | Unsent 48 hours after its first attempt | a person's retry puts it back in the queue |

**Why the facts are written at sending.** A letter's deadline is at least 14 days from
the day it is sent (inkassoloven § 9) and its fee is judged on its own date
(inkassoforskriften § 1-2), so a run that makes a letter on Monday that goes on Thursday
must not fix Monday's figures. The facts — `sent_on`, the deadline, the regime, the
principal open, the fee or the compensation, the earlier charges, the interest with its
segments and from-date, what of it is waived and paid, the inkassosats, the total and
the charge notes — are written by each dispatch attempt for e-mail (on the day it is
mailed) and by the print for paper (for the posting day), and frozen once the letter is
sent. A failed attempt clears them again with its lease, so a letter carrying facts is
always one a live claim holds — or a printed one.

**Withdrawn by whom.** `withdrawal_reason` is a code when the module withdrew the letter
and `withdrawn_by_user_id` is NULL — `settled`, `on_hold`, `handed_off`, `policy_none`,
`customer_anonymised` or `action_changed` — and the person's own words when a person did.

**What makes and moves them**: a run makes them ([Runs](#runs)); the worker sends the
e-mail ones ([The worker](#the-worker)); a hold, a hand-off and the erase withdraw the
ones in flight ([Holds and the hand-off to collection](#holds-and-the-hand-off-to-collection));
a person withdraws one or retries a failed one:

- `GET /invoices/reminders` (`invoices:access`) lists the letters, newest first, filtered
  by `status`, `channel`, `invoiceId` and `runId`, paged (25 by default, at most 100); a
  status or a channel that is none of the letters' is a 400. A letter's `recipient` is
  answered only to a caller holding `invoices:payments`; its `heldReason` says why a
  queued letter waits.
- `GET /invoices/reminders/{id}/pdf` (`invoices:access`) answers a printed or sent
  letter's PDF — the stored object, read whole and verified against `pdf_sha256`, never
  rendered again — as `purring-<number>-<sequence>.pdf` or
  `inkassovarsel-<number>-<sequence>.pdf` (`reminder-…` and `collection-notice-…` in
  English), `Cache-Control: private, no-store`. 404 for no letter; 409
  **`reminder_not_sent`** for one neither printed nor sent; 500 when the object is gone,
  altered or never recorded; 503 `storage_unavailable` when the store is not configured
  or cannot be read.
- `POST /invoices/reminders/{id}/withdraw` `{reason}` (`invoices:access` and
  `invoices:payments`) withdraws a `queued`, `awaiting_print`, `printed` or `failed`
  letter with the person's reason (1 to 200 characters) and id. **The letter alone is
  locked**; the worker re-reads its status after its own locks, so a letter withdrawn
  before its dispatch takes it is never sent. 400 on `reason`; 404; 409
  **`reminder_not_withdrawable`** for a sent or withdrawn letter, and for one **being
  sent** — `queued`, its facts written, under a lease still live (`lease_until` after the
  request's clock reading): it is mailed outside any lock, and a withdrawal then would
  leave a mailed letter recorded as withdrawn. A minute later it is sent, or its attempt
  failed and it may be withdrawn again.
- `POST /invoices/reminders/{id}/retry` (`invoices:access` and `invoices:payments`)
  puts a `failed` letter back to `queued`, due at once, its attempts, its 48 hours and its
  backoff begun again; the letter alone is locked. The next claim judges it again and
  withdraws it if the invoice was paid, held or handed off meanwhile. 404; 409
  **`reminder_not_failed`**.

### The worker

**`invoices-reminders`** sends the letters queued for e-mail. It runs on every
installation, whatever `INVOICES_EHF_ENABLED` says — a letter is queued only while
reminders are on and mail is available, and each claim judges its letter again — and
polls every 5 seconds; a cycle handles at most **five letters, one at a time, at most one
a second**. A claim takes one `queued` letter whose `next_attempt_at` has come by a
conditional `UPDATE` over a `FOR UPDATE SKIP LOCKED` pick, with a **60-second lease**, so
two workers — two replicas — never take one letter; a lease is free again at exactly its
end (`lease_until <= now`), the complement of "being sent", so no instant has a letter
both claimable and unwithdrawable, or neither. The claim's one clock read is its time,
and its day in the business time zone, read once for the claim and before it, its
`today`. Then four steps:

1. **One transaction, the invoice `FOR UPDATE`, then the letter `FOR NO KEY UPDATE`** —
   the order of every invoice-then-letter path (a run, a hold, a hand-off, the erase).
   The letter is re-read: no longer `queued` under this claim's lease — withdrawn
   meanwhile, or claimed again after this lease ran out — and the claim ends. Otherwise
   the engine judges the invoice on `today` with this letter left out of the letters in
   flight ([The rules](#the-rules)):
   - **a rate missing or the regime unreviewed** — a half-year the letter needs has no
     rate row, or it would carry a fee or be a collection notice past the review — and
     the letter waits an hour, `held_reason` `collection_rates_outdated` or
     `collection_regime_unreviewed`, **the try not counted**: neither `attempts` nor
     `first_attempt_at` moves, so waiting never makes it `failed`. Attention names the
     waiting letters by cause. Adding the rate or reviewing the regime lets the next
     claim send it, and clears `held_reason`;
   - **the letter no longer goes** — the customer anonymised (`customer_anonymised`), the
     principal settled (`settled`), the invoice handed off (`handed_off`) or on hold
     (`on_hold`), the customer's policy `none` (`policy_none`), or the engine giving
     another action or level — reminders switched off, another letter on its way, a
     notice where a reminder was made (`action_changed`) — and it is **withdrawn** with
     that reason and no user;
   - otherwise its **facts are written**, `sent_on` today and the deadline
     `max(deadline_days, 14)` days on, moved to the next business day off a weekend or a
     public holiday.
2. **The PDF** is rendered from the row ([The letter's content](#the-letters-content)) and
   stored once — `Exists` before `Put` — at
   `reminders/<invoiceId>/<reminderId>-<sentOn>-<sha256>.pdf`, outside any lock, the store's
   two calls under a 15-second timeout. The key carries the hash of the bytes, so a
   different render — a same-day retry after a payment moved the principal — lands on a
   key of its own and never records a new hash over an old object; earlier objects stay
   (the module deletes none). The row is told the key and the hash.
3. **The mail**, through the installation's SMTP settings, only **while the lease still
   covers it**: a claim with less than 30 seconds of its lease left — the send's
   20-second timeout and a 10-second margin for marking it sent — does not send, and the
   attempt fails. Nor is it sent **past midnight** in the business time zone: when the
   clock read just before the send is on a later day there than the claim's `today`, the
   letter is put back, due
   at once, its lease and facts cleared, `held_reason` empty and **the try not counted**,
   so the next claim judges it on the new day — a letter never leaves with a `sent_on`
   and a deadline counted from the day before it was mailed (inkassoloven § 9). The mail goes to the letter's recipient, from the seller's legal name,
   **Reply-To the seller's e-mail** in the settings, the subject "Purring: faktura
   {n}" or "Inkassovarsel: faktura {n}" ("Reminder: invoice {n}", "Debt collection notice:
   invoice {n}"), a short cover in the letter's language and the PDF attached. Its
   **Message-ID** is `reminder-<uuid>@vantigo.invalid`, made at the letter's first claim,
   stored on the row while it is queued and kept on every retry: a mail sent twice — the
   server took it but the mark never came — is recognisably one, and never another
   installation's.
4. **One transaction, the invoice, then the letter** — the letter, still this claim's,
   **`sent`** at the claim's time. When a hold was placed, or a lift barred the charges,
   while the letter was being sent (steps 2 and 3 run under no lock, and a hold leaves a
   letter being sent alone), its fee and compensation are **waived `claimed_in_error`**
   in this transaction, after the status change, in the name of the run's author. A
   letter the mail server took but the claim no longer holds at its mark — the process
   stalled past the lease and another actor moved it — is left as that actor left it,
   and the worker logs it at warn.

**The mail goes through the chosen channel** — `OutboundMail.Send` under the send's
timeout, never on the installation's `SMTP_*` — and **a letter with sending disabled, or
a chosen channel that cannot send, fails its attempt** with the sentence *Sending is
disabled in Invoice settings, or the chosen channel cannot send.* ([the sending
channel](#the-sending-channel)); it is judged again each time it comes due.

**A failed attempt** — the store (or no store configured), the settings unreadable, the
sending disabled, the send, a lease run short, a render — counts the attempt, records in `last_error` a fixed
sentence naming which step failed (never the mail server's or the store's own words,
which may quote the address), and **clears the lease and the facts**, so the
letter is not "being sent" and may be withdrawn again, and is due again after
`min(3600, 2^n)` seconds for its n-th attempt. A letter still unsent **48 hours after its
first attempt** is **`failed`** (`failed_at`), an attention item until a person retries
or withdraws it. Every write of a claim names its lease and the status it saw, and
changes nothing when another actor moved the letter. No call leaves the module inside a
transaction.

### The letter's content

A letter is one A4 page in the invoice PDF's layout and font, in the letter's language —
English when the buyer snapshot's is, Norwegian otherwise — rendered from its row and its
invoice's snapshots, so a row renders the same bytes every time (its creation date is
`sent_on`). It holds, in order:

- the seller block (the seller snapshot: name, address, organisation number with MVA,
  Foretaksregisteret, e-mail, phone) and the buyer block, the date `sent_on`, the heading
  **"Purring"** or **"Inkassovarsel"** ("Payment reminder", "Debt collection notice"),
  beside the logo of the invoice's own snapshot when it has one — so a letter for a
  document issued before the logo was set has none — placed and checked as on the invoice
  ([The PDF](#the-pdf)); a logo the store cannot give fails the attempt as the store's
  failure, retried;
- the invoice it concerns — number, issue date, due date — and the payment deadline, with
  an opening that says payment was not registered, or, when part of the invoice is paid,
  that the full amount was not received;
- **the claim with every amount apart** (inkassoloven § 10 c and d by choice): the
  invoice's total, what its issued credit notes had taken off it when the facts were
  written (`credited`), what was paid, the
  **principal open**; the **earlier fees and compensation still outstanding**
  (`charges_earlier`) — worded **as a credit from earlier payments of charges** when it is
  negative, the charges paid beyond the earlier ones paying this letter's own; this
  letter's **reminder fee** — on an inkassovarsel "Gebyr for inkassovarsel" ("Collection
  notice fee") — or **compensation for recovery costs**; the **late payment
  interest** accrued to `sent_on` from its from-date, each segment with its rate, its days
  and its base; what of the interest is waived and what is already paid; and **the amount
  to pay**;
- "Betal {total} innen {deadline}", the account number, the invoice's **KID** when it has
  one with "Merk betalingen med KID {kid}", else "Merk betalingen med fakturanummer {n}",
  and IBAN and BIC when the seller has them;
- **an inkassovarsel** says, clearly, "Kravet vil bli sendt til inkasso dersom det ikke
  er betalt innen {deadline}" (inkassoloven § 9) and that collection **may** add costs —
  never that it will;
- **a reminder announcing the hand-off** under the 2026 act says the claim "vil bli
  oversendt til et inkassoforetak" if unpaid by the deadline (Prop. 3 L (2025–2026)
  12.5.5);
- every letter: "Har du betalt i mellomtiden, kan du se bort fra dette brevet", and the
  objection sentence "Har du innsigelser mot kravet, gi oss beskjed før fristen" (FinKN
  2025-240).

A letter sent by e-mail carries its cover text and an HTML body that says the same,
with the invoice's logo inline when it has one ([Sending a document](#sending-a-document)'s
template); it takes no personal message.

The English letter says the same in English. The words are pinned by text goldens of
each level in both languages ([`testdata/reminders`](https://github.com/vantigo-io/vantigo/tree/main/apps/server/internal/invoices/testdata/reminders)).

### Paper and posting

**A paper letter is sent when it is posted, and only on the day it bears.** A run makes a
paper letter `awaiting_print`, without facts. A person prints letters for the day they
will go in the post — a **print batch** — and each letter is judged again for that day
and given that day's facts; when the person confirms the batch was posted that day, its
letters are `sent`. Posted on any other day, the batch is reprinted and its letters
printed again for the right one. Every fact on a letter — R7's 14 days, R10's passed
deadline, the six-month reset, the inkassosats, the regime and its review, the deadline
itself — is judged for its posting day: posted earlier, a letter would carry a fee judged
for a later day; posted later, it would give the debtor less time than it says
(inkassoloven § 9, inkassoforskriften § 1-2). A printed letter is in flight
([The rules](#the-rules)): no run writes to its invoice, and it counts for no fee, until
it is posted or reprinted.

**`invoices.reminder_print_batches`** is one batch: `post_on`, who made it and when, and
either the posting — `posted_on`, `posted_by_user_id` and `posted_at`, set together once
— or the reprint, `reprinted_at`, set once; never both, and never anything else.

**Printing.** `POST /invoices/reminder-print-batches` `{reminderIds, postOn}`
(`invoices:access` and `invoices:payments`):

- `reminderIds` names 1 to 200 letters, each once and each a letter; `postOn` is today or
  one of the next 7 days, counted from today's business day — each a 400 on its field. Without an object store, 503
  `storage_unavailable`. Then every letter is read on the pool: one that is not
  `awaiting_print` is 409 **`reminder_not_awaiting_print`**, naming it. Nothing is
  written before these.
- The batch row is inserted, and then **each letter in its own transaction: the batch
  `FOR SHARE`, its invoice `FOR UPDATE`, then the letter `FOR NO KEY UPDATE`, then the
  collection rates in force on `postOn` `FOR KEY SHARE`** — and only then are the
  engine's rates read. The batch's share waits on a posting or a reprint of the batch
  (`FOR NO KEY UPDATE`), and they on it, so a batch is never posted or reprinted while a
  letter is being printed into it: a letter printed first is seen by the posting or the
  reprint, and one whose turn comes after finds the batch closed. The rates are, of each
  kind, the row a letter dated `postOn` relies on — the rows [deleting a
  rate](#collection-rates) judges "used". The rate's `DELETE` takes its row `FOR UPDATE`
  first, so it waits for the letter's transaction and then sees the letter printed, and
  is refused; or it deleted the row before, and the letter is judged without it. The
  share decides "in force" on its own snapshot, so once the letter is judged the rows in
  force are read again, and a row that came into force on `postOn` meanwhile — added, or
  left in force by a deletion the share waited on — rolls the letter's transaction back
  and tries it again (three times at most). The letter is judged on `L = postOn`, with
  itself left out of the letters in flight, as the worker's first step judges an e-mail
  letter ([The worker](#the-worker)):
  - a letter of a batch posted or reprinted while this request was still printing it is
    **left out**, `print_batch_closed`, and stays `awaiting_print` for another batch;
  - a letter no longer `awaiting_print` under its lock — withdrawn meanwhile, or printed
    by another batch naming it — is **left out** as it is, `not_awaiting_print`;
  - one that on `postOn` needs a rate with no row for a half-year, or would carry a fee or
    be a collection notice past the regime review, is **left out and stays
    `awaiting_print`**, with `collection_rates_outdated` (naming the kind and the
    half-year) or `collection_regime_unreviewed` — as a run refuses and the worker waits;
  - one the engine no longer gives on `postOn` — the principal settled, the invoice held
    or handed off, the customer's policy `none` or the customer anonymised, another action
    or level — is **withdrawn** with that reason and no user, and left out;
  - every other gets its facts — `sent_on` is `postOn`, the deadline runs from it, the
    fee or compensation, the interest to that day — and is **`printed`** in the batch.
- After the last letter, outside any transaction, each printed letter's PDF is rendered
  from its row and stored once under its hash's key, `reminders/<invoiceId>/<reminderId>-<postOn>-<sha256>.pdf`,
  and recorded on the letter while it is still in the batch, printed — or sent, when the
  batch was posted in between — and has none. A store that fails is logged; the letter
  stays printed, its own download is a 500 for now, and the batch's PDF is rendered from
  the rows anyway. **The next posting of the batch, and the next download of its PDF**,
  store every printed or sent letter of it that has no PDF yet, outside any transaction
  — the stored PDF is what the letter's own download answers, never a render. Each of
  the three stores the letters one at a time and **stops at the first the store fails**
  (each call may wait 15 seconds), logging it once and answering as it otherwise would,
  so a store that is down costs a request one timeout, not one per letter.
- 201 with the batch and its letters, `pdfUrl` — its combined PDF — and `leftOut`, each
  letter left out with its invoice and reason.

**The combined PDF.** `GET /invoices/reminder-print-batches/{id}/pdf` (`invoices:access`
and `invoices:payments`) renders the batch's **`printed` and `sent`** letters — never one
withdrawn since printing — from their rows, in id order, each starting on a page of its
own, read in one snapshot and rendered after it: the same pages as often as it is asked
for — a letter renders from its facts alone, and what it prints as credited is
`credited`, fixed with them, so a credit note issued after printing changes nothing on
paper already printed — `paper-letters-<id>-<postOn>.pdf`, `Cache-Control: private, no-store`. 404 for no
batch, or one with no printed or sent letter (reprinted, or every letter withdrawn or
left out).

**Confirming the posting.** `POST /invoices/reminder-print-batches/{id}/posted`
`{postedOn}` (`invoices:access` and `invoices:payments`): a `postedOn` after today is a
400 — no day to come is posted. Then **the batch `FOR NO KEY UPDATE`** (the key-share
locks its letters' foreign keys take on it never conflict with that; a letter still being
printed into it holds it `FOR SHARE`, and the posting waits for that letter), **its letters'
invoices `FOR UPDATE` in descending id, then each letter**: a batch posted or reprinted
already is 409 **`print_batch_closed`**; `postedOn` before `postOn` 409
**`reminder_posted_early`**, after it 409 **`reminder_posted_late`** — reprint the batch.
On `postOn` itself, **the re-judge**: each `printed` letter is judged on `postOn` again,
left out of the letters in flight, becomes **`sent`** with `sent_at` the confirmation's
time, and keeps the facts and the PDF it was printed with — it is in the post already.
A letter withdrawn by hand since printing is **skipped**, never sent, and listed. A letter
whose invoice was **settled, put on hold, handed off or its customer anonymised** since
printing (holds, hand-offs and the erase leave printed letters to the posting), whose
customer's policy became `none`, whose charges **a lift barred**, or whose re-judged
outcome **no longer carries the fee or compensation it printed**, has that fee and
compensation **waived `claimed_in_error`** ([Charges](#charges)) in the same
transaction, after it is marked sent — a waiver names a sent letter — in the name of
the person confirming. 200 with the batch, `skipped` and `waived` — each waiver's letter,
invoice, kinds and reason (`settled`, `on_hold`, `handed_off`, `policy_none`,
`customer_anonymised`, `charges_barred` or `action_changed`). 404 for no batch.

**Reprinting.** `POST /invoices/reminder-print-batches/{id}/reprint` (`invoices:access`
and `invoices:payments`): **the batch `FOR NO KEY UPDATE`, then every printed letter of
it**, which goes back to `awaiting_print` with every fact, its batch and its PDF key
cleared — a later batch prints it again for its own day, under a new key (the old object
stays). Letters withdrawn since printing keep naming the batch. A batch posted or
reprinted already is 409 **`print_batch_closed`**: a batch is reprinted at most once, and
a posted one never. 200 with the batch; 404 for no batch. **The reprint locks no
invoice**, the one path that writes a letter without its invoice's lock, and it cannot
cycle: the reprint never waits on an invoice, so a cycle would need a path holding a
printed letter of the batch while it waits on something the reprint holds — and none
does. The worker claims only queued letters; a hold, a hand-off and the erase hold the
invoice and write only the letters in flight (`queued`, `awaiting_print`, `failed`),
whose `UPDATE` passes a printed row without waiting on it — the erase among them, which
locks no printed letter because a paper letter's recipient is `''` already, and must keep
to that; a print batch's letter holds its own batch `FOR SHARE` and its invoice, then waits
on the letter and on the rates, never on a batch it does not hold — and a letter of the
reprinted batch itself takes the batch first, so it and the reprint queue on the batch
row; a person's withdrawal holds the letter alone; and the posting takes the batch first,
so it and a reprint queue on the batch row.

**The list.** `GET /invoices/reminder-print-batches` (`invoices:access` and
`invoices:payments`) answers the batches newest first, each with its letters, paged (25
by default, at most 100): `posted=true` the posted ones, `posted=false` the open ones —
neither posted nor reprinted, which the paper page lists to post — absent, all. 400 on
paging.

## Holds and the hand-off to collection

An invoice the customer disputes is put **on hold**, and one a collection agency has
taken over is **handed off**. Both stop the letters; neither stops the money. Each is
recorded under the invoice's lock and read by the reminder engine
([The rules](#the-rules)): a live hold makes the next action `blocked` with `on_hold`; a
live hand-off makes it `none` with `handed_off`.

**The hold.** `POST /invoices/{id}/hold` `{note}` (`invoices:access` and
`invoices:payments`) marks an issued invoice disputed — `kind` `disputed`, the note (1 to
500 characters) saying what the customer disputes, who placed it and when. Refused in
order: 400 on `note`; 404; 409 **`credit_note_no_reminders`** for a credit note, a draft
one included, and **`invoice_draft`** for a draft; then one transaction locks the invoice
and, after that lock, refuses **`invoice_on_hold`** while a hold is live (one live hold per
invoice, `ux_invoice_holds_live` beneath). In the same transaction every letter of the
invoice still in flight — `queued`, `awaiting_print` or `failed` — is withdrawn with the
reason `on_hold` and no user. Two letters are left alone and named in the answer's
`lettersLeft` (`reminderId`, `status`, `printBatchId`), by sequence:

- a **printed** letter, which may be in the post already: it is left for the posting's
  re-judge, which sends it with its charges waived `claimed_in_error` when the invoice is
  held by then, and a person can pull it from the batch and withdraw it by hand;
- a letter **being sent** — `queued`, its facts written, under a lease still live
  (`lease_until` after the request's clock reading): it is mailed outside any lock and
  becomes `sent`. A letter being sent when charges are barred is marked sent with its fee
  and compensation waived `claimed_in_error`; one already sent when a barring lift comes
  is waived by the lift.

While the hold is live no run makes a letter for the invoice, its late interest keeps
running, and it still takes payments, manual or from a bank file
([Matching](#matching)).

**The lift.** `POST /invoices/{id}/hold/lift` `{chargesAllowed, note}` lifts the live hold,
once, and records the answer to the question the law asks: was the objection **obviously
groundless**? `chargesAllowed` is required — a body without it is a 400 on it, never read
as `false` — and the note holds at most 500 characters. One transaction locks the invoice
(404 for none) and refuses **`invoice_not_on_hold`** when no hold is live.

- `chargesAllowed: false` — the form's default — means the objection had reasonable
  grounds. A creditor may then claim no costs for the period of the dispute (inkassoloven
  § 17 second paragraph; the 2026 act's § 18), so **every fee and compensation the
  invoice's sent letters claimed, and no waiver released yet, is waived** in the same
  transaction — reason `objection_upheld`, the lift's note as the waivers' note, one
  waiver per letter and kind, a fee waived before (goodwill, say) skipped — and fees and
  the compensation are **barred on the invoice for good**: the engine reads a lifted hold
  with `charges_allowed = false` and gives every later letter no fee and no compensation,
  with the charge note `charges_barred`. A printed letter is not sent, so it claimed
  nothing yet; the posting judges it.
- `chargesAllowed: true` — the objection was groundless — waives nothing.

**Late interest is not a cost**: the lift never waives it, and it keeps running on the
invoice whatever the answer.

**The hand-off.** `POST /invoices/{id}/collection` `{handedOn, agency, agencyReference?,
note?, acknowledgeNotDelivered?}` (`invoices:access` and `invoices:payments`) records that
the claim was handed to a collection agency — done outside Vantigo, recorded here.
Refused in order:

1. 400 on the fields: `handedOn` missing or after today's business day; `agency` blank or over
   200 characters; `agencyReference` over 100; `note` over 500;
2. 404; 409 `credit_note_no_reminders`, `invoice_draft`;
3. 400 on `handedOn` before the invoice's issue date;
4. under the invoice's lock: 409 **`invoice_settled`** when nothing of the principal is
   open; 409 **`invoice_handed_off`** while a hand-off is live (one per invoice,
   `ux_collection_handoffs_live`); 409 **`invoice_not_delivered`** when no delivery — an
   e-mail, a delivered EHF transmission or a manual delivery
   ([The delivery fact](#the-delivery-fact)) — is on or before the due date, unless
   `acknowledgeNotDelivered` is `true`. An invoice not validly delivered may not have
   fallen due (FinKN 2017-492), so the refusal's detail asks for a manual delivery first
   when the invoice was in fact delivered; when it was not, the acknowledgement records
   what was done regardless — refusing the record would only keep Vantigo writing to a
   debtor whose claim sits with an agency.

The hand-off is then inserted and the letters in flight are withdrawn `handed_off`, as a
hold withdraws them, the printed letters and any being sent named in `lettersLeft`. While
the hand-off is live no letter is made, and **payments are still registered** — the
creditor still owns the claim (inkassoloven § 2) — and a payment received directly must be
reported to the agency. `POST /invoices/{id}/collection/withdraw` `{withdrawnOn, reason}`
ends it: 400 on `withdrawnOn` (missing or after today) or `reason` (1 to 200 characters);
then under the invoice's lock 404, 409 **`invoice_not_handed_off`** when none is live, and
400 on a `withdrawnOn` before the hand-off's `handedOn`. The row keeps who withdrew it, the
day and why, and the engine judges the invoice again.

Each of the four answers `{invoice, lettersLeft}`: the document — which carries `hold` and
`handoff`, its latest of each, live or ended, absent when there was none — and the letters
no withdrawal reached. A lift and a withdrawal withdraw nothing; their `lettersLeft` names
the printed letters and any being sent all the same. **The lock order** (D18): the
invoice, then the letters withdrawn — reported to the lock-order seam by id — and, on a
barring lift, the waivers inserted; a lift and a withdrawal lock the invoice alone. A
withdrawal by the module records no user and writes the reason as a code (`on_hold`,
`handed_off`; the erase writes `customer_anonymised` the same way), where a person's
withdrawal writes their own words.

**The collection file.** `GET /invoices/collection-export.csv` (`invoices:access` and
`invoices:payments`) is what an agency is sent: one row per invoice, either the invoices
with a live hand-off whose `handedOn` is from `handedFrom` to `handedTo` (both, together),
or the issued invoices named by `invoiceId`, repeated, 1 to 500 — exactly one of the two.
400 for neither or both, one date alone, `handedFrom` after `handedTo`, more than 500 ids
or one that is not an issued invoice, and past 500 rows — never a file cut short. Rows in
invoice number order. The file is the module's CSV form ([The CSV export](#the-csv-export):
UTF-8 with a byte order mark, semicolons, the decimal comma, YYYY-MM-DD, CRLF, RFC 4180
quoting, the formula guard on the text columns only), `text/csv`, served as
`invoices-collection-<today>.csv` with `Cache-Control: private, no-store`. Its columns,
fixed and English, in this order — **the principal apart from the charges, and what was
waived out of what is claimed**:

| Column | Holds |
| --- | --- |
| `Invoice number`, `Issue date`, `Due date` | The invoice's. |
| `Delivery` | The delivery of what was sold: its day, or the period as `from/to`. |
| `Delivered` | The first recorded delivery of the invoice, its kind and day: `handed_over`, `posted`, `email` or `ehf`, then the date. |
| `KID` | The invoice's KID, or empty. |
| `Customer number`, `Debtor`, `Debtor type`, `Org no`, `Foreign id`, `Address line 1`, `Address line 2`, `Postal code`, `City`, `Country` | The buyer snapshot written at issue. No national identity number is held, so none is exported. |
| `E-mail` | The customer's reminder address, read from the customer directory with no transaction open, before the snapshot below; empty when the read fails, which is logged at warn, and for a customer only the snapshot's re-read sees. |
| `Gross`, `Credited`, `Paid`, `Principal open` | The principal: the gross, what the issued credit notes credited, the live payments, and what is open of it. |
| `Payments` | Each live payment as `day amount`, joined by ` \| `. |
| `Fees claimed`, `Compensation claimed` | What the sent letters claimed, net of waivers. |
| `Charges waived` | Every waiver's total — fees, compensation and interest. |
| `Interest rate`, `Interest from`, `Interest to`, `Interest accrued` | The late interest as a letter today would claim it: the rate of the last interest segment (the one in force today), the first day it accrued, today, and the amount less what was waived of it. Empty but for `Interest to` and `0,00` when no interest applies yet; the rate and the amount empty when a rate the period needs is missing. |
| `Charges paid` | The live charge payments. |
| `Letters` | Each sent letter as its day, level, deadline and the fee or compensation it claimed — `2026-07-30 reminder deadline 2026-08-13 fee 35,00 (waived)`, `(waived)` when a waiver released it — joined by ` \| `. |
| `Notice sent`, `Notice deadline` | The latest sent collection notice's day and deadline. |
| `Disputed` | `yes` while a hold is live, else `no`. |
| `Handed on`, `Agency`, `Agency reference` | The live hand-off's, empty without one. |

The reads, in order, with one clock reading and no lock: the selection's rows on the pool,
with no transaction open, judged against the cap (the ids each taken once before the 500
cap counts them); the reminder addresses from the customer directory, still with no
transaction open — the directory's own reads take a pool connection, and one asked for
while the export held another could starve a small pool; then one read-only
`REPEATABLE READ` transaction that reads the rows again, judges them again, and reads the
engine's inputs (the rule-input loader's read) and the deliveries — one snapshot for every
figure in the file. A customer the snapshot's rows name and the first read did not (a
hand-off recorded in between) gets an empty `E-mail`, logged at warn.

## Vipps payments

Phase 4's second half (4C) lets a customer pay an issued invoice with Vipps MobilePay.
Invoices speaks to Vipps through the platform's
[payments port](/en/contributing/platform-packages/#the-payments-port): one interface,
amounts in øre across it, the provider's errors typed, the idempotency keys the
module's own. The module keeps its own tables; the port has none.

**Webhooks are not supported yet**: the `invoices-payments` worker follows every
attempt by reading Vipps (polling), and no webhook is registered or received. The
credentials row's webhook columns stay empty, and the public host's allowlist
(`security.PayRoutes()`) names no webhook path — one is added with the webhook itself.

### Credentials and payment settings

**The credentials** are one row of their own, `invoices.payment_provider_credentials`,
the access point's shape ([The access point's credentials](#the-access-points-credentials)):
one sales unit per installation, its Merchant Serial Number (`msn`) stored in clear and
its three keys — the client id, the client secret and the subscription key — sealed
together by the secrets box under the purpose `invoices/payment-provider-credential`.
No key is ever answered, logged or sent anywhere but to Vipps.

`PUT /settings/vipps` (`invoices:manage`) takes `{msn, clientId?, clientSecret?,
subscriptionKey?}`: `msn` is 1–10 digits, each key trimmed, non-blank and at most 1 000
characters. The first PUT needs all three keys; an omitted or null key keeps the stored
one, which the PUT opens and seals again from the row it read `FOR UPDATE` in its own
transaction — the one lock it takes. When a kept key cannot be opened the PUT answers 503
`payments_unavailable` and flags the credentials as rejected. **A change of the sales
unit** — `msn` — is refused with 409 `payment_attempts_active` while any payment attempt
is live: `creating`, `created`,
`authorized`, `capturing`, `capture_unknown` or `cancelling`, or captured with a release
pending. The attempts are counted under the credentials row's lock, and an attempt's
create shares that row after its invoice, so no attempt can be made under the old sales
unit after the count. **New keys of the same `msn`** — `clientId`, `clientSecret`,
`subscriptionKey`, any of them, and stored keys that cannot be opened replaced by all
three — are a rotation and are stored whatever is live: the attempts are read and
captured under their own `msn`, and refusing the rotation would hold keys Vipps refuses,
and every live attempt with them, for ever. The row's `updated_at` moves, so a create
whose provider was built from the old keys refuses with a retryable 503 (below), and a
refusal recorded or cleared stays the old version's. With no row stored there is nothing to
lock: the first PUT inserts it, and when a concurrent first PUT's row is there — the
insert waits for that transaction — it writes nothing and runs once more on the locked
path, so the second of two first PUTs is judged like any other change of the sales unit
and never writes over the first unjudged; a row removed again meanwhile is a 409 with
no code. A PUT clears `rejectedAt`. `DELETE` removes
the row (204, also when there is none), refused with the same 409 while an attempt is
live. `GET /settings/vipps` (`invoices:manage`) answers `{msn?, hasCredentials,
rejectedAt?}`; with nothing stored a 200 with `hasCredentials: false`.

`POST /settings/vipps/verify` (`invoices:manage`) fetches an access token and reads the
sales unit's webhook registrations — the keys and the MSN together — outside any
transaction, and answers `{result}`: `ok`, which clears `rejectedAt`; `unauthorized`, a
401 or 403, which sets it; or `unreachable` for anything else — the network, a timeout,
a 5xx, a throttle. Without credentials it is a 409 `payments_unavailable`; with keys
that cannot be opened, or with Vipps switched off on the installation, a 503
`payments_unavailable`, and nothing is sent.

**The provider** is made for each use from the row, read on the pool and opened there,
dialling `INVOICES_VIPPS_BASE_URL` (the operator's setting) through the module's HTTP
transport; it is never made or called inside a transaction that holds a lock. With
`INVOICES_VIPPS_ENABLED=0` no client is made at all: the verify, and every later
provider call — an attempt's create, an on-site request, the payment worker — stops
with `payments_unavailable`. Every call is reported as `payments.<operation>` to the
module's contract-call check, and a 401 or 403 Vipps answers to any of them sets
`rejected_at`, as keys the secrets box cannot open do (logged at error). The row's
`updated_at` is the credentials' **version**: every PUT moves it, the provider carries
the version it was built from, and a refusal is recorded — and a verify's `ok` clears
one — only while the row is still that version, so nothing learned from keys a PUT
replaced meanwhile is applied to the new ones. A later path that locks the row compares
the same version.

**The payment settings** are one row, `invoices.payment_settings`, inserted by the
migration with the installation's **reference prefix** — six random base36 characters
every Vipps payment reference starts with, so references from two installations never
collide on one sales unit; it never changes. `GET /settings/payments`
(`invoices:access`) answers `{referencePrefix, payLinksEnabled, termsUrl?, privacyUrl?,
onSitePaymentsEnabled, kontantsalgAcknowledgedBy?, kontantsalgAcknowledgedAt?, revision,
updatedAt, updatedBy?}`. `PUT` (`invoices:manage`) replaces every field under the row's
`FOR UPDATE`, its only lock, and checks, in this order:

- 400 on a field: `payLinksEnabled`, `termsUrl`, `privacyUrl`, `onSitePaymentsEnabled`
  and `revision` are required, null only for the two URLs; a URL is an absolute `https`
  URL of at most 500 characters; pay links need both URLs (Vipps shows them as the
  merchant's legal links, and so does the pay page); turning `onSitePaymentsEnabled` on
  needs `acknowledgeKontantsalg: true` in the same body;
- 409 on a stale revision (no code; the detail names both);
- 409 `public_url_missing` when pay links are turned on and `PUBLIC_BASE_URL` is unset;
- 409 `payments_unavailable` when pay links or on-site payment are turned on and no
  credentials are stored.

What is judged is the turning on: a setting already on stays on without being judged
again, so a manager can still change the URLs of an installation that lost its
credentials — meta then says nothing is available. **The kontantsalg acknowledgement**:
turning on-site payment on records the caller and the time; it stays while on-site
payment stays on, and turning it off clears both. An on-site Vipps payment is
kontantsalg, offered only as a kontantfaktura, so whoever turns it on says they have read
what that means.

**Meta** answers three fields and a capability from this, touching no network:
`payLinksAvailable` — `INVOICES_VIPPS_ENABLED` on, `PUBLIC_BASE_URL` set, credentials
stored and not rejected, and `payLinksEnabled`; `onSitePaymentsAvailable` — the same
without `PUBLIC_BASE_URL`, and `onSitePaymentsEnabled`; `vippsCredentialsRejected` —
reported beside, never folded in, so a page can say why; and
`capabilities.canTakeOnSitePayment` — `invoices:issue` and `onSitePaymentsAvailable`.
The same judgement, `paymentsAvailable`, is what every path that offers Vipps gates on —
never a settings switch alone — read on the pool by meta and through its own
transaction by a path that re-judges under its locks. A setting left on therefore comes
back into service by itself when good keys are stored again, and on-site payment keeps
the acknowledgement given when it was turned on.

### Pay links

A **pay link** is an issued invoice's stable address on the installation's pay page,
`PUBLIC_BASE_URL/pay?token=<token>`, where the customer pays the invoice with Vipps; the
Vipps payment itself is made only when the customer asks for it there. The token is 32
random bytes, base64url without padding — only `A–Z`, `a–z`, `0–9`, `-` and `_` — and
travels in the query string, which the request log never writes. The row
(`invoices.pay_links`) keeps only the token's SHA-256, for the lookup, and the whole URL
sealed by the secrets box under `invoices/pay-link`, so the PDF, the cover e-mail and a
reminder letter can print it again. An invoice has at most one live link.

**Made at issue.** The issue inserts the link in its own transaction, after the
document is written, when pay links are available (`paymentsAvailable`, judged through
that transaction — never `pay_links_enabled` alone); it is made by nobody
(`created_by_user_id` NULL). The insert runs under a savepoint: when its trigger refuses
an anonymised customer — an erase whose marker committed while the issue ran, which a
quick invoice's uncommitted draft cannot stop — the savepoint is rolled back and the
invoice is issued without a link. **The quick invoice** is handed over on
site, where a link shown to the customer is kontantsalg, so it gets a link at issue only
when on-site payment is available too. A credit note never gets one.

**Made on demand.** `POST /invoices/{id}/pay-link` (`invoices:issue`) locks the invoice
(404 when there is none) and refuses, in order, `credit_note_no_payments`, `invoice_draft`,
`customer_anonymised`, `pay_links_unavailable` and `pay_link_exists`, then inserts the
link: 201, the invoice. **The e-mail send** makes one the same way — in a transaction of
its own, before the cover text is written — when pay links are available and the invoice
has no live link, so a quick invoice or an invoice issued before pay links is e-mailed
with one; a refusal there is no failure of the send.

**Revoked.** `POST /invoices/{id}/pay-link/revoke` (`invoices:issue`) locks the invoice,
then the link (`FOR NO KEY UPDATE`), and revokes it once, with who and when: 204, or 404
when there is no live link. A new link can then be made.

**Where it is printed.** The PDF prints **"Betal med Vipps"** ("Pay with Vipps"), the URL
and a QR code of it under the payment block, from the live link read and opened when the
PDF is first stored, outside any lock, while pay links are available and the customer is
not anonymised: a link revoked before that store is not printed, nor one while the
credentials are briefly refused or Vipps is off, and a stored PDF never changes — an
invoice issued before pay links, a quick invoice without on-site payment, or one whose
PDF was first stored in such a moment, has none in its PDF. The **cover e-mail** of an invoice with
something open carries "Du kan også betale med Vipps: <URL>" ("You can also pay with
Vipps"), read live when it is written, while pay links are available and the customer is
not anonymised, so a revoked link is no longer carried. A **reminder letter** prints "Du
kan betale fakturaen med Vipps: <URL>" and — the link pays the invoice's principal only —
when the letter claims fees, compensation or interest, that those are paid by bank to the
account above, marked with the KID or the invoice number. The letter's link is **one of
its facts** (`invoices.reminders.pay_link_id`): judged once, under the invoice's lock, as
the facts are written — the live link while pay links are available and the customer is
not anonymised — cleared with them, frozen once the letter is sent, and printed from that
link's sealed URL whether or not the link was revoked later. A letter therefore renders
the same bytes every time — a print batch downloaded again after posting is what was
posted — and a letter whose facts are written after a revoke carries none. A link that
cannot be opened is logged and left out.

**What the response answers.** An issued invoice with a live link carries
`payLink {id, createdAt}` to every reader. Its `url` and `qrSvg` — the URL as a QR code,
an SVG of squares alone, shown as an image and never inlined — are answered only to a
caller holding `invoices:issue` while `onSitePaymentsAvailable` is true: without on-site
payment the app shows no pay link on screen, because a link a customer is shown on site
is kontantsalg (D17). The rule is the server's, not the frontend's.

### The pay page

The pay page (`PUBLIC_BASE_URL/pay?token=…`, a public route of the app) calls three
operations, all **anonymous** — no session is needed, and a signed-in caller is
answered exactly as anyone else; none reads who is asking. Each is rate limited per
client address in a bucket of its own:

| Operation | Policy | Limit |
| --- | --- | --- |
| `POST /invoices/pay/read` `{token}` | `invoices-pay-read` | 60 per 10 minutes |
| `POST /invoices/pay/attempts` `{token, acceptTerms}` | `invoices-pay-attempt` | 10 per 10 minutes |
| `GET /invoices/pay/attempts/{reference}?nonce=` | `invoices-pay-status` | 400 per 10 minutes |

The limit is counted before anything is read, so an unknown token counts too. The page
polls the status every 2 seconds for the first minute after the payer returns, then
every 5 seconds, for at most ten minutes — about 150 reads, within its bucket. Behind a
reverse proxy the client address is the proxy's unless `TRUSTED_PROXY_HOPS` and
`TRUSTED_PROXY_CIDRS` are set, and every payer then shares one bucket. **A known
limit**: a bucket is one client address, so a client holding many IPv6 addresses (a
whole /64) is not held to one bucket.

**The read is a POST**, with the token in the body, so the token never travels in an
API URL, where a proxy's access log would keep it. The token is hashed and looked up;
a token no link has, live or revoked, is a 404 — the token's 256 bits are the
protection. The answer is what the page shows: the seller snapshot's name and
organisation number, the invoice's number, issue date and due date, the open amount and
its currency, the KID (to pay by bank instead), the seller's sales terms and privacy
notice from the payment settings, and the language (`en` when the buyer snapshot's is,
else `nb`). **It never answers the buyer's name or address.** The open amount is the
principal open — gross less credited less paid — less the live reservations of Vipps
payments being completed, never below 0. `payable` is true when a Vipps payment can be
started now; otherwise `reason` says why, judged in this order:

- `revoked` — the link was revoked, or the customer has been anonymised;
- `credited` — credit notes took the whole invoice;
- `settled` — nothing is open;
- `handed_off` — the invoice is with a collection agency, which the payer contacts;
- `unavailable` — pay links are not available (`paymentsAvailable`: the switch, keys
  stored and not refused, `PUBLIC_BASE_URL`, the setting);
- `payment_in_progress` — live reservations leave less than 1.00 open;
- `amount_out_of_range` — the open amount is below 1.00 or above 650 000.00, Vipps'
  limits.

**The create** takes the token and `acceptTerms`, which must be true — the payer
accepted the seller's terms and privacy notice, as Vipps requires (400 otherwise). It
is a 404 for an unknown token; a 409 for each reason above, with `reason` beside the
code — `invoice_settled`, `invoice_fully_credited`, `invoice_handed_off`,
`payment_in_progress`, `amount_out_of_range`, or `pay_links_unavailable` for `revoked`
and `unavailable`; a 409 `too_many_attempts` at five live attempts of the link; a 503
`payments_unavailable` when the stored keys cannot be opened, were refused or were
replaced while the request ran — worded for the payer, never naming the switch or the
keys; a 502 `provider_failed` when Vipps refused or did not answer; and otherwise
a 201 `{reference, redirectUrl}`, which the page opens at once, unchanged. Vipps sends
the payer back to `PUBLIC_BASE_URL/pay?attempt=<reference>&nonce=<nonce>`: **the nonce,
never the token**. The nonce is 16 random bytes, base64url, stored only as its SHA-256
on the attempt, and grants nothing but reading that attempt's state — so Vipps and the
proxies on the way back learn no more than one payment's outcome.

**The status read** answers `{state}` only when the nonce hashes to the attempt's (a
404 otherwise, as for an unknown reference): `pending` while the payment is being
created, awaits the payer or is being captured, `paid` once its capture is registered,
`failed` when Vipps refused it, nothing could be captured or a manager abandoned it,
`cancelled` when the payer
stopped, it expired or nothing was left to capture.

The three paths, and nothing else of the Invoices API, are on the public host's allowlist
([the public host](/en/admin/payments/#the-public-host)), which also carries the
Calendar's answer page and its two operations
([the answer by link](/en/reference/calendar/#the-answer-by-link)); the page's same-origin POSTs pass the
platform's cross-origin protection, and a cross-site one is refused 403.

### Payment attempts

An **attempt** (`invoices.payment_attempts`) is one Vipps payment of an invoice: made
by the pay page (`flow = pay_link`) or on site (`on_site`). Its **reference** is
`<reference prefix>-<invoice number>-<attempt id>`, made by a trigger from the row's
own id as it is inserted — letters, digits and hyphens only. A pay link has at most
five live attempts — `authorized`, `capturing` or `capture_unknown`, or `creating` or
`created` until the request expires ten minutes after it was made (the payments worker
still resolves an expired one, but it no longer counts). The cap is the link's, so
revoking a link and making a new one restores service; on site it is the invoice's.

**The create runs in two steps around the call to Vipps**, which is never made while a
transaction holds a lock:

1. On the pool, the request is judged as the read judges it — so a link that cannot pay
   never reaches Vipps — and the provider is built from the stored credentials, which
   carry their version (`updated_at`).
2. **One transaction**: the invoice `FOR UPDATE`; under that lock the link, the invoice's
   open amount and reservations, its hand-off, the erase marker and the availability
   (`paymentsAvailable` through the transaction — the switch, a refusal of the keys,
   `PUBLIC_BASE_URL` and the setting, never `pay_links_enabled` alone) are read again
   and judged, so a revoke or a settings change that committed while the create waited
   is seen; the cap is counted; then the credentials row is read **`FOR SHARE`**, so a
   change of the sales unit waits for this attempt and counts it; keys refused
   (`rejected_at`) meanwhile, or a version other than the provider's — keys a PUT
   replaced meanwhile — are a retryable 503 with nothing inserted. The attempt is inserted `creating`, `amount` the open amount,
   `msn` the stored sales unit, its create and cancel keys stored with it, `expires_at`
   ten minutes on and its first poll five seconds on. Commit.
3. **After the commit**, outside any lock, Vipps is asked for a `WEB_REDIRECT` payment of
   the amount in øre, with the reference, the stored create key as its idempotency key,
   the seller's terms and privacy notice and the return address.
4. **A second transaction**, the attempt alone (`FOR NO KEY UPDATE`), records the
   answer: `created`, with the address the payer is sent to and the next poll five
   seconds on; or `failed` when Vipps refused for good — a 400 naming a code, refused
   keys, a request refused before it was sent (`payments.IsDefinitiveCreateRefusal`; a
   409 never is). Any other failure leaves the outcome unknown: the attempt stays
   `creating` for the payments worker to read back, and the create answers 502 all the
   same.

An issued invoice answers its attempts as `paymentAttempts`, oldest first — reference,
flow, state, amounts and times, and who made one on site — but never the address the
payer is sent to. A payment registered from a Vipps capture carries
`source = vipps` and `paymentAttemptId`, the attempt it came from.

### Capture and the reservation

**The worker.** `invoices-payments` runs every second while `INVOICES_VIPPS_ENABLED` is
on — off, it is not handed to the runner and no provider call is made on a schedule, but
the reservations of attempts left capturing stay counted. Each cycle drains every due
attempt, one claim after another with no pause between them: an attempt paces itself by
`next_poll_at`, and Vipps' limits are per reference. A **claim** is one statement that
leases the next due attempt (`ix_payment_attempts_due`: a live state, a release pending,
a refund watch; a two-minute lease) and counts it as a poll. It reads the clock once,
and builds the provider from the stored credentials on the pool; when it cannot — Vipps
switched off, no credentials, keys that cannot be opened — the attempt waits an hour,
`last_error` saying why. **An attempt made under another sales unit than the stored one
is never sent to it**: it is left as it is and looked at again in an hour, its
reservation kept for a manager to abandon. Every write of a claim is made under the
attempt's lock, names the claim's lease and ends the claim; one that finds the lease
gone — the attempt abandoned, or claimed again after the lease ran out — changes
nothing. Every call to Vipps is made outside any transaction.

**Reading a request** (`creating`, `created`): `Get`. `CREATED` is read again every 2
seconds while the request's ten minutes run, then every minute: **an attempt is never
expired locally**, only by Vipps' own `ABORTED`, `EXPIRED` or `TERMINATED`, which it
takes as its state. `AUTHORIZED` makes it `authorized` with the amount Vipps reserved,
when, and `captureGuaranteedUntil`, and due at once. A 404 is no proof that nothing was
made: within the ten minutes the read is repeated, and after them a `creating` attempt —
whose create's answer was never learned — is **created again under its stored create key
and reference**. A payment the first create made conflicts with it, and the attempt is
read on; one it never made is made now — its payer was long since told the create failed
— and Vipps expires it. Only a refusal that names the request (a 400 with a code, or a
request refused before it was sent) fails the attempt; refused keys say nothing about
the first create and leave it polled. After ten tries in a row with no answer that
settles it — a conflict on the key reused with another return address, a reference in
use — the attempt is **parked**, `next_poll_at` cleared and `last_error` saying to look
the reference up in the Vipps portal.

**The decision**, from `authorized`, is one transaction that makes no call: the attempt
`FOR NO KEY UPDATE`, then its invoice `FOR UPDATE`, then the open amount — gross −
credited − paid − every live reservation, of which this attempt holds none yet — and
**capture = min(authorized, open)**. Above zero the attempt becomes `capturing` with
`reserved_amount` = capture and a new capture key; at zero or below it becomes
`cancelling`. From that commit the reservation counts in the invoice's open amount, so a
manual payment, a bank match, a second attempt or a credit note that comes after it sees
it. Two attempts both authorized serialise on the invoice and the second captures only
what the first left, or cancels.

**The capture** (`capturing`, `capture_unknown`) reads first: anything Vipps holds
captured — the answer to an earlier capture lost on the way — is registered. **Only
Vipps' own read ends a capture**: nothing captured on a payment Vipps reports `ABORTED`,
`EXPIRED` or `TERMINATED`, or whose authorization it has released, is a capture failure.
Our clock passing `captureGuaranteedUntil` is no such answer — Vipps may still capture:
with no capture sent yet the capture is sent; with one sent the attempt waits as an
unknown outcome, its reservation kept. Otherwise one
transaction counts the capture about to be sent (`capture_attempts`), with the key it
will carry already stored. **While no capture has been sent** that transaction takes the
decision's locks again — the attempt, then the invoice — and decides again on the open
amount less the other reservations: when a credit note or a payment landed since the
decision and less is open, the reservation is lowered under a new capture key, or the
attempt cancels when nothing is left. **Once a capture has been sent the amount is
fixed**: the key cannot be replaced (the table's trigger refuses it), and a credit note
issued afterwards moves its surplus to the customer's credit
([Customer credit](#customer-credit)) — never a smaller capture. That is the window that remains: between the call being sent and its answer, a
credit note cannot change what is captured. Then, after the commit, `Capture` of the
reserved amount under the key:

- **captured** — the answer's captured amount above zero, never the status alone — is
  registered;
- **a capture failure** — only Vipps' 6260 (insufficient funds) or 6280 (capture failed),
  each only on a 400 (`payments.IsCaptureFailure`) — took nothing and is not final: it
  is tried again on the backoff — until three 6260 answers, counted on their own
  (`insufficient_funds`), or for a 6280 until `captureGuaranteedUntil` or 30 days after
  the authorization, whichever is first; then the attempt is
  **`capture_failed`**, its reservation released and its release pending;
- **anything else** — a 401, 403, 404, 409, 423 or 429, a 5xx, a timeout, an answer that
  does not decode — is an **unknown outcome**: the money may have moved. The attempt
  stays `capturing` with its reservation and the same key, and is tried again after
  `min(600, 2^n)` seconds, `n` the failed calls in a row (`failures`, cleared by any
  call that succeeds; a throttle's `Retry-After` when longer, but never more than ten
  minutes, so no header leaves a reservation unread longer than the backoff would). After seven days of
  unknown outcomes from its authorization it becomes **`capture_unknown`**: **its
  reservation is kept** — no manual payment of that amount and no fee-bearing reminder
  while the money may have been taken — and it is read every hour up to 180 days after
  the authorization (Vipps' capture limit), then daily; the first definitive answer
  resolves it as above. A person who has checked in the Vipps portal that nothing was
  captured may [abandon](#abandon) it once Vipps' own read agrees.

**The registration** reads the time of the capture from Vipps' event log first, outside
any lock — the earliest successful `CAPTURED` — then, in one transaction, the attempt
and then its invoice: a payment `source = vipps`, `payment_attempt_id` the attempt —
unique, so a capture is registered once however many claims race — `amount` what Vipps
captured, `paid_on` **the business day of the capture event** (the claim's day when the log
cannot be read), so a capture resolved weeks later does not overstate interest on a
partly open invoice, `reference` the attempt's reference, and no registering person. In
the same commit the attempt becomes `captured` with its reservation released, so the
payment and the reservation never both count against the open amount; `release_pending`
is set when Vipps authorized more than it captured, and `refund_watch_until` 30 days on.
A capture of less than was reserved is registered as captured, and the rest released.
A registration that fails keeps the attempt's state and reservation, records why in
`last_error` and when in `registration_failed_at`, and is tried again on the backoff.

**Captured money is always registered.** On an attempt not yet `captured` — a
`capture_failed` one whose capture landed after all, a `cancelling` one captured in the
Vipps portal — whatever Vipps' read or its answer to a cancel shows captured is
registered as above, the attempt becoming `captured`; it is never closed as a release.

**Releasing what was not captured** (`cancelling`, or a release pending after
`captured` or `capture_failed`): the payment is read first unless it is already
`captured`, then `Cancel` under the attempt's cancel key, on the
backoff until it succeeds — "already cancelled" is success — then `cancelled_amount` and,
from `cancelling`, the state `cancelled`. A released amount of zero is taken only from
Vipps' read of the payment. **A release Vipps refuses for good** — a 400 naming a code —
while its read still shows an amount neither captured nor released is **parked**:
`next_poll_at` is cleared, so it is never claimed again, and `last_error` says to release
it in the Vipps portal. A parked release still counts as live against a change of the
sales unit or the keys' removal (`payment_attempts_active`).

### Abandon

`POST /invoices/payment-attempts/{id}/abandon` (`invoices:manage`) takes `{reason,
confirmNotCaptured}`: the person has checked in the Vipps portal that nothing was
captured, and says why. `confirmNotCaptured` must be `true` and `reason` 1–500
characters once trimmed, or 400; no attempt with that id is a 404. The request reads the
clock once. **Abandon never loses money**: a capture may be in flight, so the person's
check is not taken on its own.

Abandonable, as read on the pool, are an attempt **`capture_unknown`**, one
**`capturing`** that the worker cannot carry, and a **create the worker gave up on** —
`creating` or `created` with `next_poll_at` cleared after ten tries, which on site holds
the invoice's one live on-site attempt (`ux_payment_attempts_on_site_live`), so no new
request can be made until it is abandoned. Every other state is 409
`attempt_not_abandonable`.

**Where Vipps can be read** for the attempt — Vipps on, its sales unit the stored one —
a `capturing` attempt is the worker's and is refused. Otherwise the abandon first takes
a lease on the attempt of its own, in one statement as the worker's claim does, only
while no claim's lease is live and the attempt is still in the state and at the count
of captures sent it read — a create still parked, not handed back to the worker by
another abandon since (else 409, *the payments worker is reading it*); while the
lease lives no worker claims the attempt, so nothing is sent to Vipps between the read
and the write. Then `Get`, outside any lock:

- a read that fails — 502 `provider_failed`, the lease given back, nothing changed;
- **money captured** on a capture — registered exactly as [the
  worker](#capture-and-the-reservation) registers it, under the abandon's lease (the
  attempt, then its invoice; the event log's day as `paid_on`), and the abandon refused
  with the amount named — "being registered" when the worker took the attempt over
  meanwhile and registers it itself;
- a create Vipps does not know (404), or has ended with nothing captured — abandoned;
- a create Vipps knows and has not ended (`CREATED`, `AUTHORIZED`, or anything
  captured) — handed back to the worker, `next_poll_at` the request's time, and refused:
  the worker completes it and registers what it captures;
- a capture Vipps still holds capturable — `AUTHORIZED` with nothing captured and
  nothing released — refused, the lease given back: release it in the portal first;
- a capture Vipps has ended (`ABORTED`, `EXPIRED`, `TERMINATED`, or its authorization
  released) with nothing captured — abandoned.

**Where Vipps cannot be read** — `INVOICES_VIPPS_ENABLED=0`, no usable credentials, or
the attempt made under a sales unit that is no longer the stored one (I20; the
reservation stranded) — only a capture **never sent** (`capture_attempts = 0`) is
abandoned: no money can have moved by Vantigo's hand. A capture sent, or a create, is
refused until Vipps can be read again.

**The write** takes the attempt alone `FOR NO KEY UPDATE` (D18) and judges it again:
still abandonable (a create still parked), the same state and captures sent, and the
abandon's lease (or, unread, no live claim) — else 409. A read of Vipps answered after
the abandon's two-minute lease ran out, the worker having claimed the attempt and sent a
capture meanwhile, is refused here. The attempt becomes `abandoned`, `reserved_amount` released, `abandoned_by_user_id`,
`abandoned_at` and `abandon_reason` set (00046's check requires all three),
`registration_failed_at` cleared, finished,
never polled again; 200 answers the attempt with them. A capture discovered later is
registered by hand. A claim that held the attempt before the abandon finds its lease gone
and changes nothing.

**A parked release** — a captured or failed attempt whose release of the uncaptured rest
Vipps refused for good — is never abandoned: it holds no reservation and its payment is
registered. Once the person has released the rest in the Vipps portal, the call hands it
back to the worker, due at once, and answers 409; the worker reads Vipps again and
records the release.

### The refund watch

A captured attempt (`refund_watch_until`, 30 days after the capture) is read with `Get`
once a day, the last read on that day, then never again. A `refundedAmount` above the
recorded one — a refund made in the Vipps portal — is stored in `refunded_amount`, with
a warning in the log, and raises `vippsRefundSeen` ([Attention](#attention)). **No
payment is removed**: the person removes the Vipps payment (and registers the part kept,
if any), which clears the item. A read that fails is tried again on the backoff and
changes no money; past the 30 days it ends the watch, with a warning in the log that a
refund made since is not seen. When Vipps cannot be read for the attempt at all — the
credentials removed, or another sales unit stored — it is read again an hour later, and
past the 30 days the watch ends unread, with the same kind of warning, instead of
waiting for ever. There is no column for "seen" and
nothing to acknowledge: the item is the stored refund on a payment still live.

### The day's Vipps payments

Every attempt records `authorized_at` and `captured_at`. `GET /vipps-payments?date=`
(`invoices:access`) lists one day's Vipps payments — every registered Vipps payment
**paid on** that day, oldest registration first. A Vipps payment's `paid_on` is the
[business day](#the-business-day) of Vipps' capture event ([Capture and the reservation](#capture-and-the-reservation)),
the payment's day in the ledger and in the Vipps settlement, so a capture the payments
worker learns of and registers after midnight, or days later, is listed on the day Vipps
took the money — never on the day of its registration (`captured_at`). Each row: the
attempt and its reference, the invoice and its number, the buyer as the snapshot names
it (blank once anonymised), the flow, the payment's amount, `paidOn`, `capturedAt` (when
it was registered) and `refundedAmount`, a refund the refund watch saw since — shown
beside the payment, **never deducted from the totals**: the day's totals are what Vipps
captured that day. **A Vipps payment removed since** — a refund recorded by removing it
with a reason — stays on the list and in the totals, and in a reconciliation's sums, for
the same reason. **Pay-link payments are listed with the on-site ones**:
Invoices cannot know where the customer stood. The answer carries `count`, `total`,
`onSiteTotal` and `payLinkTotal`, and the day's `reconciliation` once one is recorded; a
missing or impossible `date` is a 400. `GET /vipps-payments.csv?date=` is the same rows
as a file in the module's CSV form ([The CSV export](#the-csv-export)) — a byte order
mark, semicolons, the decimal comma, CRLF, RFC 4180 quoting, the formula guard on the
buyer and the reference — with the header `Paid on;Registered at;Invoice number;Buyer;Flow;Amount;Refunded;Reference`,
the registration's time in the business time zone, served as `vipps-payments-<date>.csv` and never
cached.

**The reconciliation.** `POST /vipps-payments/reconciliations` (`invoices:payments`)
`{day, note?}` records, in `invoices.vipps_day_reconciliations`, that the day was
reconciled against the Vipps settlement: one insert sums the Vipps payments paid on the
day as they stand — `payments`, `total`, `on_site_total`, `pay_link_total`, refunds not
deducted — with the caller, the time and the
note (trimmed, at most 500 characters). It takes no lock. 409 **`day_not_over`** for today
or a later business day; 409 **`day_already_reconciled`** when the day has a record. The
record is immutable (a trigger refuses any update or delete): a capture Vipps made that
day and the payments worker registers later changes the list, never the record, and the
list shows both. It is
built in as bokføringsforskriften § 5-4-5's daily count, which arguably reaches
kontantfaktura sales (R4 §9.6 item 4 — uncertain).

## The journal

`GET /invoices/journal?from&to` lists the issued documents with an issue date in the
range in number order, credit notes **signed negative** in every amount (they are stored
positive), totals per SAF-T code, category and rate over the whole range, and the gap
check: every number from one past the issued document before the range's first (the
series start when there is none) to the range's last that no issued document holds — at
most 1000 listed. A gap can thus lie before the range's own first document — between
the previous period's last document and this one's first — and a hole straddling two
ranges is listed in full by the later one, not only the number just before its first.
An empty range, one no issued document falls inside, carries no `checkedFrom` or
`checkedTo`; otherwise they are the numbers the check actually covered, not the
requested range. `counterLast` is the counter's last allocated number and
`highestIssued` the highest number an issued document holds, whatever its date;
`counterLast` is never lower than `highestIssued` — every issued document took its
number from the counter — so **`counterLast` greater than `highestIssued`** is exactly
what it means for a number to have been taken without a document ever being issued for
it. Neither a non-empty `gaps` nor a `counterLast` above `highestIssued` is ever normal:
a failed issue rolls its number back inside the same transaction and an issued row
never changes afterwards, so either can only mean the series was broken from outside
the application — a manual SQL statement, a partial restore. A closed month's journal
can still change after the month ends, while today's calendar day is 15 or less: a
document may still be dated that month's last day under the backdating rule above, and
only while no later-dated document has yet been issued. This is what shows "det ikke er
brudd i nummerserien".

## The CSV export

`GET /invoices/export.csv?from&to` is the accountant's file of a period: the journal's
selection — the issued documents with an issue date from `from` to `to`, both required
calendar dates, `from` on or before `to` — in number order, **one row per document and
VAT summary row**, and within a document by category then rate. A credit note is signed
negative in every amount column, as the journal signs it (it is stored positive).

The columns, fixed and English, in this order:

```text
Number;Kind;Issue date;Delivery;Due;Customer number;Buyer;Buyer org no;Currency;SAF-T code;Rate;Base;VAT;Base NOK;VAT NOK;Credits number;KID;Project
```

| Column | Rule |
| --- | --- |
| `Number` | the document's number |
| `Kind` | `invoice` or `credit_note` |
| `Issue date` | the issue date |
| `Delivery` | the delivery day, or the period as `YYYY-MM-DD/YYYY-MM-DD` (ISO 8601's interval notation); empty when there is none |
| `Due` | the invoice's due date; empty on a credit note |
| `Customer number` | the buyer snapshot's |
| `Buyer` | the buyer snapshot's name |
| `Buyer org no` | the buyer snapshot's organisation number; empty for a person or a foreign buyer |
| `Currency` | the document's — NOK in this phase |
| `SAF-T code` | the VAT row's |
| `Rate` | the VAT row's rate in percent (`25,00`) |
| `Base` | the VAT row's taxable amount, in the document's currency |
| `VAT` | the VAT row's VAT, in the document's currency |
| `Base NOK` | `Base` × the document's exchange rate (1 in this phase), rounded to øre — the one computed column |
| `VAT NOK` | the VAT row's stored NOK VAT |
| `Credits number` | on a credit note, the number of the invoice it credits; empty on an invoice |
| `KID` | an invoice's KID, appended in phase 2 so the earlier columns keep their places; empty without one and on a credit note. Guarded as text, though a KID never begins with a character the guard is for. A spreadsheet that reads it as a number strips its leading zeros — import the column as text |
| `Project` | the document's project reference as frozen at issue — a credit note's its original's ([The project](#the-project)) — appended last in phase 3; empty on a document that names no project |

**The byte format** is the expenses payroll file's ([the payroll CSV](/en/reference/expenses/#the-payroll-csv)),
duplicated into this module as customers duplicated it — depguard keeps modules from
sharing it: UTF-8 with a byte order mark, `;` between cells, the decimal comma and two
decimals, dates as `YYYY-MM-DD`, CRLF after every row the last included, and RFC 4180
quoting — a cell holding `;`, `"`, CR or LF is quoted and its quotes doubled. Every
amount is the stored `numeric` as exact text, never a float, and a credit note's `0,00`
stays `0,00`.

**The formula guard is on the text columns only.** `Kind`, `Delivery`, `Customer number`,
`Buyer`, `Buyer org no`, `Currency`, `SAF-T code`, `Credits number`, `KID` and `Project` get an apostrophe in
front when they begin with `=`, `+`, `-`, `@`, a tab or a CR, so a buyer named `=cmd`
opens as text. `Number`, `Issue date`, `Due`, `Rate` and the four amounts are never
guarded: the payroll file guards every cell because none of its amounts is ever
negative, but a credit note's are, and a guarded `-1234,50` is text in a spreadsheet, not
a number.

**The cap and the headers.** A period of more than **5000 rows** is a 400 asking for a
narrower period — known before a byte is written, never a file cut short; the cap is the
customers export's. The answer is `text/csv; charset=utf-8`, with
`Content-Disposition: attachment; filename="invoices-<from>-<to>.csv"` and
`Cache-Control: private, no-store`: a period's invoices name who the business sold to and
for how much, and belong in nobody's cache.

## Stats

`GET /invoices/stats/summary?from&to` is the dashboard's Invoices card, in the envelope
every module's summary shares: `from` and `to` are instants, `to` defaulting to now and
`from` to 30 days before it, and `from` after `to` is a 400. The answer echoes the
period as `from` and `to`, and:

| Field | What it counts |
| --- | --- |
| `outstandingAmount`, `outstandingCount` | **now**: the issued invoices that are `open`, `partially_paid` or `overdue`, at their open amounts — credit notes and paid or credited invoices are never outstanding |
| `overdueAmount`, `overdueCount` | **now**: of those, the `overdue` ones |
| `issuedCount`, `issuedGrossTotal` | the invoices issued in the period |
| `issuedGrossTotalDelta` | `issuedGrossTotal` less the previous period's — an amount, not a percentage |
| `creditedCount`, `creditedGrossTotal` | the credit notes issued in the period |
| `paidAmount`, `paidCount` | the live payments whose `paidOn` is in the period |

"Now" is today's [business day](#the-business-day) from the server's clock, judged through the same state function
the list filters with. Every figure is NOK, the only currency in this phase.

**From instants to business days.** The period arrives as half-open instants `[from, to)`;
issue dates and payment dates are calendar days of the business time zone. `fromDay` is
the business day `from` falls on; `toDayExclusive` is the business day of the last
instant inside the period (`to`
less a nanosecond) **plus one day** — so a period ending now, or at the end of today,
includes today, which a bare `< toDay` would drop from every dashboard preset. A document
is in the period when `fromDay ≤ issue date < toDayExclusive`, a payment when its
`paidOn` is. **The previous period is counted in days, not in duration**: the same number
of days, `toDayExclusive − fromDay`, ending at `fromDay`. The platform's
`previousFrom` is an absolute duration, a day off the current period's length across a
daylight-saving change or for a default period that starts mid-day, and "the period of
the same length just before" is what the delta compares against. There is no timeseries.

### The 2028 buyer rule

Bokføringsforskriften § 5-1-2 first paragraph, as amended by FOR-2026-09-29-1933
(<https://lovdata.no/dokument/LTI/forskrift/2026-09-29-1933>, adopted 29 September 2026;
read with Skatteetaten's summary on 2026-11-18), keeps its first sentence — the buyer's
name, and its address or organisation number — and from **1 January 2028** adds: «Ved salg
til bokføringspliktig kjøper skal kjøpers organisasjonsnummer alltid angis. Dersom kjøper
som nevnt i § 5-1-1 nr. 7 er registrert i Merverdiavgiftsregisteret, skal
organisasjonsnummer etterfølges av bokstavene MVA.» It replaces the reverse-charge-only
sentence `reverse_charge_needs_org_number` stands on, which stays as a special case; the
MVA suffix is unchanged.

Whether the buyer is bookkeeping-obligated is the customer directory's
`CustomerBillingProfile.BookkeepingObligated` ([Customers' derived
fact](/en/reference/customers/#credit-limit-and-bookkeeping-obligation)): a person's
override, else the registry's VAT register or Register of Business Enterprises flag, else
unknown — and unknown is judged as not obligated, so § 5-1-2's address alternative still
serves it.

- **At the issue**, after `buyer_incomplete`, for an invoice on the buyer snapshot it
  writes and for a credit note on the snapshot it carries (its original's): an obligated
  buyer with no organisation number is refused **409 `buyer_org_number_required`** — *The
  buyer is bookkeeping-obligated, and from 1 January 2028 its organisation number must be
  on the invoice (bokføringsforskriften § 5-1-2)* — when the **issue date** is on or after
  `buyerOrgNumberFrom` (2028-01-01), and warned of with **`buyer_org_number_missing`** in
  the issue's `warnings` before it. A credit note reads the directory for this alone, and
  only when its snapshot has no organisation number. A
  billing run's item fails with the code, as with any issue refusal.
- **On an invoice draft**, the same judgement on today and the snapshot its issue would
  take: `buyer_org_number_missing` before the day, `buyer_org_number_required` from it.
- **A business whose obligation is unknown** — no override and no answer from the register
  — and no organisation number is warned of with `buyer_org_number_missing` from that day,
  on the draft and the issue, and **never refused**: it may well be obligated, and nothing
  here can tell. A buyer known not to be obligated, and a person, are neither warned nor
  refused.

**The MVA suffix.** § 5-1-2's last sentence has a VAT-registered buyer's organisation
number followed by *MVA*. The issue snapshots the buyer's VAT registration
(`CustomerBillingProfile.VATRegistered`, the registry record's VAT flag) as
`buyer_vat_registered` (migration `00208_invoices_buyer_vat_registered.sql`, false for
every document issued before it); a credit note keeps its original's. The PDF then prints
the buyer's *Org.nr. 923 609 016 MVA*, and the EHF writes the buyer's
`cac:PartyTaxScheme` — `cbc:CompanyID` `NO923609016MVA` under `cac:TaxScheme/cbc:ID`
`VAT` (BT-48), after the postal address and before the legal entity, as the seller's is.
A buyer outside the VAT register prints and renders as before, byte for byte; the golden
`invoice-buyer-vat-registered.xml` is green under the official validator.

The refusal is rare by construction (plan reading E8): the snapshot already carries the
organisation number of any business whose legal identity is Norwegian, and only such a
customer has a registry record. It is refused only when the buyer is *known* to be
obligated — an override `true` without an organisation number, or a business whose legal
country is wrong — and warned of when the obligation is unknown.

§ 5-2-1 fourth paragraph, from the same day — «Salgsdokument skal oversendes
bokføringspliktig kjøper» — is an attention item, not a refusal: the module cannot see a
hand-over it was not told of. `invoiceUndelivered` (below) lists an invoice to an
obligated buyer issued on or after 2028-01-01 with no delivery seven days on; recording a
manual delivery, or sending it, clears it.

### The credit limit's warning

A customer with a credit limit (`CustomerBillingProfile.CreditLimit`, NOK) is judged by
`internal/creditlimit`'s one definition, in NOK: this module's own open receivables in every
currency at their NOK — `OutstandingNOK` of the receivables it serves, `open_nok()` of each
outstanding invoice — plus `contracts.OrderBacklog`'s uninvoiced gross when Orders is on,
plus, on a draft, its own gross, each amount in another currency at today's rate
(`contracts.ExchangeRates`). A currency with no rate within seven days is listed in
`uncounted`, never added. `GET /invoices/{id}` of an invoice draft answers the figures as
`creditLimit` (`limit`, `exposureNok`, `exceeded`, `uncounted`, `ordersCounted`) and, past
the limit, the warning **`credit_limit_exceeded`**; the issue's answer carries the same
after the commit, the document now among the open ones. **It never refuses** (design
I38): a read that fails is logged and shows nothing. The refusal is Orders' at confirm
([the credit limit](/en/reference/orders/#the-credit-limit)).

### Attention

`GET /invoices/stats/attention` is the dashboard's attention list for Invoices, in the
item shape every module's `/stats/attention` shares — `id`, `type`, `title`,
`occurredAt`, `entityId` and, where an item stands for several things, `count` — the
host translating the sentence from `type` (design D12, plan reading 29). It needs
`invoices:access`. The first two types are answered to every caller; the other eight
only to a caller who also holds `invoices:payments`, and a caller without it is answered
the first two — never a 403. `sendBatchNotSent` is answered to a caller holding
`invoices:issue`. Every item is derived from the rows as they are, so nothing
is dismissed: each clears when what it is about is done. One clock read: "today" is the
request's business day.

| `type` | One item per | `entityId`, `title`, `occurredAt`, `count` | Clears when |
| --- | --- | --- | --- |
| `invoiceOverdue` | one of the **20 most overdue** issued invoices — overdue today by the state the list derives, its live Vipps reservations counted with its payments, so an invoice a capture in progress holds whole is none, as it leaves the overdue list (m14), oldest due date first — once the day after its effective due date E has come (the due date moved off a weekend or a public holiday; an invoice due on a Saturday is an item from the Tuesday) | the invoice; the buyer's name; the day after E at UTC midnight; — | it is paid or credited |
| `invoiceRefundDue` | every issued invoice whose charge payments exceed every charge less its waivers (the [charges](#charges)' `refundDue`); an invoice's principal is never owed back here — what a credit note credits beyond the open amount is the [customer's credit](#customer-credit); uncapped | the invoice; the buyer's name; when its money last moved (the latest credit note issued, payment or charge payment registered, or waiver); — | the money paid back outside Vantigo is recorded by removing the charge payment with a reason |
| `bankTransactionsOpen` | bank file with lines `pending` (matching stopped early), `exception` or `duplicate` | the file; its booking days (`2026-10-01`, or `2026-10-01 – 2026-10-07`); its upload; the open lines, as the queue counts them | every line is matched or resolved ([The exception queue](#the-exception-queue)) |
| `reminderFailed` | letter whose e-mail failed for good | the letter's invoice (the item's `id` names the letter, `reminderFailed/<letterId>`); the buyer's name; its failure; — | it is retried or withdrawn |
| `remindersHeld` | cause queued letters wait on (`held_reason`, plan reading 46): `collectionRatesOutdated` — a collection rate missing for a half-year a letter needs — or `collectionRegimeUnreviewed` — the 1988 regime past its review | the cause, as `entityId` and `title`; the oldest waiting letter's creation; the letters waiting | the rate is added or the review made, and the worker sends them |
| `reminderBatchUnposted` | print batch neither confirmed posted nor reprinted from **two days** after its posting day | the batch; its posting day; that day plus two at UTC midnight; its printed letters | it is confirmed posted or reprinted ([Paper and posting](#paper-and-posting)) |
| `paymentCaptureUnknown` | Vipps payment attempt `capture_unknown`, and one whose money Vipps shows captured but whose registration failed (`registration_failed_at`, set by the failed registration and cleared only by the registration, whatever `last_error` says later) | the attempt's invoice; the buyer's name; the authorization; — | Vipps' answer resolves it, the capture is registered, or a manager [abandons](#abandon) it |
| `paymentCaptureFailed` | attempt `capture_failed` finished in the last **14 days** whose invoice is still open (gross less credited and paid above zero) and of which no later attempt captured | the attempt's invoice; the buyer's name; its end; — | 14 days pass, the invoice is settled, or a later attempt captures |
| `paymentReservationStranded` | attempt the worker cannot carry: a reservation (`capturing`, `capture_unknown`) while `INVOICES_VIPPS_ENABLED=0` or made under a sales unit that is not the stored one (D1, I20), and an attempt **parked** for a person — a create given up after ten tries, a release Vipps refuses for good; never an attempt already a `paymentCaptureUnknown` item, so each attempt is one item | the attempt's invoice; the buyer's name; the authorization, or the creation; — | Vipps or the sales unit is back, the attempt is abandoned, or — a parked release — it is released in the portal and handed back by an abandon |
| `vippsRefundSeen` | captured attempt with a refund stored by [the refund watch](#the-refund-watch) (`refunded_amount` above zero) whose payment is still live (I6) | the attempt's invoice; the buyer's name; the capture; — | the payment is removed |
| `sendBatchNotSent` | send batch made in the last **7 days** with jobs `failed` or `uncertain` ([Send all](#send-all)) | the batch; its id; when it was made; the documents not sent | 7 days pass — its jobs are final, and the batch page says what each needs |

`invoiceUndelivered` (every caller with `invoices:access`, [the 2028 buyer
rule](#the-2028-buyer-rule)): from 2028-01-01, the **20 oldest** issued invoices issued on or
after that day and more than **seven days** ago with no delivery the module knows of — no
e-mail, no EHF transmission `queued`, `submitted`, `delivered` or `unconfirmed`, no manual
delivery not removed — whose buyer the customer directory says is bookkeeping-obligated.
The candidates are filtered in SQL before their limit of 200 to a buyer that may be
obligated — `buyer_type` business, or a buyer organisation number — so consumers'
invoices never crowd an obligated buyer's out, and the directory is asked once for all of
them (`CustomerDirectory.Customers`, `CustomerEntry.BookkeepingObligated`), never once per
row; `entityId` the invoice, `title`
the buyer's name, `occurredAt` seven days after the issue. It clears when the invoice is
sent or a delivery is recorded. Credit notes are not listed: a manual delivery cannot be
recorded on one.

`id` is `<type>/<entityId>` but for `reminderFailed` and the four Vipps types, whose id
names the attempt: `<type>/<attemptId>`. A credited invoice whose letters'
charges are still outstanding is in none of them: it owes nothing back, and the overdue
list's `charges=outstanding` covers only paid invoices — a follow-up.

## Retention and personal data

Sales documentation is kept **five years after the end of the financial year**
(bokføringsloven § 13, <https://lovdata.no/lov/2004-11-19-73/§13>). Nothing is purged in
this phase; a purge is later work. The 2027 wording of § 13 (Lov 2026 nr. 39) was not
read — **unconfirmed**. **The operator's backup of the object store is part of that
retention**: the only storage driver is `fs`, with no WORM, so the PDFs are only as safe
as the volume and its backups ([storage](/en/admin/object-storage/)).

**Payments, deliveries and transmissions are kept with the document** they hang off. A
payment registration is bookkeeping material read under the same § 13 — **unconfirmed**,
see [Payments](#payments-and-the-state-of-an-invoice) — and a delivery is the record of
when the claim was handed to the mail server, not of its receipt; none is ever deleted,
and their foreign keys refuse a document's deletion. An EHF transmission's UBL is the
sales document as it was sent, as the PDF is, and the receipt and delivered copy its
evidence stores are the record of the transmission: like the PDF, they are kept five
years after the end of the financial year, and the module never deletes an object
([Sending as EHF](#sending-as-ehf)).

**The receivables are kept with the document too** (design D19): its letters — a sent
letter is the documentation of the claim, and the evidence the bad-debt VAT relief needs
(merverdiavgiftsloven § 4-7-1) — its charge payments, waivers, manual deliveries, holds
and hand-offs; and the bank files and their lines with the payer data the bank wrote,
which are the bank's record of money received, bookkeeping material under § 13 like the
payments. Bank files, letters and their PDFs are kept five years after the end of the
financial year, as the invoice PDFs; the module deletes no object, and an anonymisation
blanks addresses and notes in them, never a row.

**The notices of received documents** (`invoices.received_documents`) are kept, and nothing
deletes them: a notice may be the only trace here of a supplier's invoice. The raw notice
may hold personal data — a sender that is a sole proprietor, say — so it is never logged and
no endpoint answers it. It names no customer, as a bank line names none, so neither a
person's export nor an anonymisation reaches it. It is part of the database and its backups;
an operator who must erase a person's data from one does it in the database.

**A timesheet is kept with its document** for the same five years: an issued
invoice's rows are part of the sales document its PDF printed, which art. 17(3)(b)
exempts from erasure, and nothing identity does to a user — renaming, disabling or
deleting them — touches a row ([The timesheet](#the-timesheet)). A draft's rows go with
the draft.

**The work a document billed is kept with it** too: an issued document's
`line_sources` and a credit note's `line_releases` are frozen with it and never deleted,
the record of which hours, expenses and milestones the invoice stamped and which its
credit notes gave back; a draft's held rows go with the draft, and so with an
anonymisation's deletion of the drafts. They name other modules' rows by id and carry
no name; a person's export does not include them.

The module fills both customer slots ([module boundaries](/en/contributing/module-boundaries/)):

- **Merging customers** (`contracts.CustomerReferenceHolder`) re-points every document of
  the absorbed customer, drafts and issued, reported as `invoices.invoices`. An issued
  document keeps its buyer snapshot — the id is not printed, the snapshot is — and its
  revision. Payments, deliveries and transmissions — and the receivables: charge
  payments, waivers, manual deliveries, letters, holds and hand-offs — and its pay links
  and Vipps payment attempts (design D19) hang off the document by id and carry no
  customer id, so they follow it and are not reported: a live link keeps working for the
  survivor's invoice, and an attempt in flight is captured and registered on it; bank
  lines hang off their file and name no customer at all. The customer's
  reminder policy is keyed by customer and is re-pointed after the documents, both
  rows locked by customer id ascending: moved when the survivor has none, merged into
  the survivor's at the stricter mode with the notes joined when both have one
  ([A customer's reminder policy](#a-customers-reminder-policy)), reported as
  `invoices.customerReminderPolicies` — 1 when the absorbed customer had one, else 0. The
  customer's credit is re-pointed too, both customers' credit locks taken first of all in
  ascending id: every movement and refund, reported as `invoices.customerCredits` and
  `invoices.creditRefunds`, with a `credit_merges` row per currency in which the absorbed
  customer held credit ([Customer credit](#customer-credit)).
- **A person's export** (`contracts.CustomerPersonalData`) hands over every issued
  document and every draft, each with its lines, a structured `buyer` — the full
  snapshot: name, type, organisation number, foreign id, GLN, Peppol id, language and
  the address with its region — the `deliveryAddress` when one is set, the references
  — among them `projectReference`, the project's code as the document snapshotted and
  printed it, when its work belongs to one project ([The project](#the-project)) — and
  both notes, and, on a credit note, `credits{number, issueDate}` naming what it
  credits. An issued document's internal note is exported too: it is immutable once
  issued, the same as every other column, and export carves out no exception for it.
  An issued document also carries its `payments` — every registration, with its paid
  date, amount, currency, reference, note and registration time, and a removed one's
  removal time and reason: a bank reference often names the payer, and a note is staff
  free text about them — its `deliveries`, each with its recipient, sent time and
  subject, and its `transmissions`, every EHF transmission of it, the oldest first,
  each with its id, document type, status, provider, the receiver's Peppol id, the
  idempotency key, the UBL's SHA-256, the time it was queued, submitted, delivered,
  failed or cancelled, a resolution's note, and the reason as the API answers it —
  e-mail addresses and participant ids redacted, never `last_error` as stored. No
  bytes are exported: not the UBL, not the evidence, not their object keys, not the
  provider's reference. A draft has none of the three. Every document that carries a
  timesheet, issued or draft, carries `timesheet` — its rows as printed, each with its
  position, person label, date, hours, work type and description — since the customer
  received it, or would; never a time entry's note. Each payment carries its `source` —
  `manual`, `ocr`, `camt054`, `vipps` or `bank_feed` — a Vipps payment its `paymentAttemptId`, the
  attempt it was captured by, and an imported one its `bankLine`: the booking day,
  the debtor's name and account and the remittance text, as the bank wrote them. An
  issued document carries its receivables (design D19): `chargePayments` (each with
  its paid date, amount, source, reference, note, registration and removal, and an
  imported one's `bankLine`), `chargeWaivers` (the letter's sequence, the kind, the
  amount, through when for interest, the reason, the note and when), `manualDeliveries`
  (the kind, the day, the note, when it was recorded and a removal), `reminders` — every
  letter in every status, with its sequence, level, whether it announces collection,
  channel, recipient (`""` for paper and once anonymised), language, status, creation,
  `sentOn`, `deadline`, `regime`, the amounts it states, `sentAt`, a failure's time and a
  withdrawal's time and reason; never its PDF's key, its Message-ID or an SMTP error,
  which may quote the address — `holds` (the kind, the note, when placed, a lift's time,
  note and whether charges stay allowed) and `collectionHandoffs` (the day, the agency
  and its reference, the note, when recorded, a withdrawal's day and reason) and
  `payAttempts` — every Vipps payment attempt of it in every state, oldest first, with
  its id, the `reference` Vipps showed the payer, the `flow` (`pay_link` or `on_site`),
  the `state`, the `amount` asked for and the authorized, captured, cancelled and
  refunded amounts, when it was created, when it expires or expired, when it was
  authorized, captured and finished, and an abandoned one's time and reason; never its
  `redirect_url` (the payer's page at Vipps, or the on-site QR's target), its
  idempotency keys, its sales unit, its PSP reference, its lease or its errors, which
  are the integration's, not the person's. Each is
  `[]` on an issued document with none; a draft has none of them. The section carries the customer's
  `reminderPolicy` — its mode, note and when it was set — when there is one; a customer
  with only a policy here has a section with no documents.
- **Anonymisation**, inside the customers module's transaction, with one clock read, in
  this order: it locks the person's documents `FOR UPDATE`, newest first — the merge
  holder's statement, the module's lock order — so a delivery insert, whose trigger
  takes the document `FOR SHARE`, waits for it; writes the marker in
  `invoices.erased_customers`; blanks the recipient of every delivery of those
  documents; blanks the note of every payment of them, live and removed; cancels every
  `queued` transmission of them that was never attempted (`submit_attempted_at` NULL),
  leased or not — a worker holding one stamps its marker only on a row still `queued`,
  so it finds the row cancelled and makes no call; deletes the drafts. Then the
  receivables, in design D19's order: every letter **in flight** — `queued`,
  `awaiting_print` or `failed` — is withdrawn `customer_anonymised`, each document's
  under the lock already held, with the hold's own write (plan reading 44); a
  **`printed`** letter is left to the posting, which re-judges it — the paper may be in
  the post already — and a letter **being sent** (queued, its facts written, under a live
  lease) is left to become sent (plan readings 9, 45); both are named at warn in the
  log with their ids, `invoices: the anonymisation left letters printed for the posting
  or being sent`, so a person can pull a printed one from the post and withdraw it by
  hand. Every letter's recipient is then blanked **in every status** — a sent one and
  one a hold withdrew earlier among them, the one write the letters' trigger allows on a
  final row (B1) — touching only a letter whose recipient is not blank already, so a
  printed paper letter, whose recipient is always blank, is never waited for. The notes
  of the charge payments, the waivers, the manual deliveries, the holds and their lifts,
  and the hand-offs are blanked. The `resolution_note` of every **resolved** bank line
  the person's payments or charge payments (live or removed) came from, when it is not
  empty, is blanked — the [lock order](#issuing)'s one named exception — and so is the
  note of every event of every line their payments came from, resolved or not (a
  reopened line's earlier `applied` event among them), but a `reversed` event's: an event
  row is locked by nothing, so the line's status does not matter. Then every **live pay
  link** of the person's documents is revoked — `revoked_at` the anonymisation's time,
  revoked by nobody — the links locked `FOR NO KEY UPDATE` in id order after the
  documents, the revoke's own order (design D19). The **payment attempts are not
  touched**, in any state: one `creating`, `created` or `authorized` may still be paid
  by the payer, and one `capturing` or `capture_unknown` may hold money Vipps has
  already taken, so none is cancelled, abandoned or released here — the payments worker
  carries each to its end, and money it captures is registered whatever became of the
  person, its note blank as any payment of theirs is; `cancelling` and every final
  state are kept as they are. No new attempt can be made: the attempts' insert trigger,
  like the links', refuses an anonymised customer's invoice. Last the customer's reminder policy is
  deleted. It reports fourteen kinds, in this order:
  - `invoices.drafts` — the drafts deleted, invoice and credit-note drafts alike, their
    line sources and timesheet rows with them by the cascade: a draft is not a sales
    document and has no retention basis, so GDPR art. 17 applies;
  - `invoices.documents`, at 0 — every issued document, its buyer snapshot, its
    timesheet and its internal note are kept under § 13; the note is immutable once issued, so
    anonymisation has no more standing to touch it than any other write does;
  - `invoices.payments` — the payment notes blanked (0 when none had one). A
    registration is kept, because it is bookkeeping material kept with the document,
    not because it holds nothing personal: its date, amount and the bank's reference —
    which often names the payer — stay, while the note, staff free text about the
    person that no retention rule needs, goes. A removed registration's
    `removal_reason` stays too: it is the audit trail kept with the registration — it
    says why a registration was withdrawn, not who the person is;
  - `invoices.deliveries` — the deliveries whose recipient was blanked: the rows stay as
    the record of when the claim was handed to the mail server, the address gone;
  - `invoices.transmissions` — the transmissions cancelled, `cancelled_at` the
    anonymisation's time: one never attempted has sent nothing, so it is not sent after
    the person is gone. Every other row is kept untouched — a `queued` one whose crash
    marker is set (its bytes may already be with the provider, so the worker settles
    it), and every `submitted`, `delivered`, `failed`, `unconfirmed` and `cancelled`
    one: the UBL is the sales document under § 13 and carries the buyer snapshot, and
    the receiver's Peppol id is an organisation's or the snapshot's own. Its resolution
    note stays, the audit trail of a person's verdict, as a payment's removal reason
    does. The insert trigger refuses any later transmission for the customer;
  - `invoices.reminders` — the letters changed: withdrawn, or their recipient blanked,
    each counted once. A sent letter is kept, its facts and its PDF with it — the claim's
    documentation and the bad-debt relief's evidence (FMVA § 4-7-1) — and its address
    goes; the PDF in the store, rendered when it was sent, keeps the address it was
    sent to, as the invoice PDFs keep the buyer;
  - `invoices.chargePayments`, `invoices.chargeWaivers`, `invoices.manualDeliveries`,
    `invoices.invoiceHolds`, `invoices.collectionHandoffs` — the rows whose note (and a
    hold's lift note) was blanked. The rows are kept with the document under § 13: a
    charge payment's date, amount, source and reference, a waiver's amount and reason, a
    delivery's day, a hold's times and verdict, a hand-off's agency and its reference
    and a removal's or a withdrawal's reason, the audit trail as for payments;
  - `invoices.bankTransactions` — the bank lines whose note, or an event's note, was
    blanked. The lines and their events are kept with the payer data the bank wrote —
    debtor name, account and text — the bank's record of money received. A line not
    resolved keeps its `resolution_note` — an open line has none (a reopen clears it) —
    and every line keeps its `reversed` events' notes: the system's own words naming
    the reversal that took its payment back, the audit trail a payment's removal reason
    is;
  - `invoices.payLinks` — the live pay links revoked: a link is a bearer token to the
    person's invoice, which no retention rule needs once they are gone, so it stops
    working; the row stays, its token only hashed and its URL sealed, as the record of
    what a letter or a PDF printed. A link revoked earlier keeps its revocation. The
    attempts are kept whole (design D19) — the record of the Vipps payments registered
    from them, kept with the document as those payments are — and hold no name or address: the reference names the invoice
    and the attempt, the `redirect_url` is Vipps' page or QR target and is never logged
    or exported, and an abandon's reason is the audit trail of a person's verdict, as a
    payment's removal reason is;
  - `invoices.customerCredits` and `invoices.creditRefunds` — the notes of the customer's
    credit movements and refunds blanked, their amounts kept: the credit is money owed,
    and a ledger posted it; the customer's credit lock is the erase's first lock;
  - `invoices.customerReminderPolicies` — the reminder policy deleted (0 or 1): staff's
    decision and note about the person, which no retention rule keeps. A later PUT for
    the anonymised customer is a 404.

  Run twice, it finds nothing and reports zeros, and the marker keeps its first time.
  The marker refuses every later send (`customer_anonymised`), blanks any delivery
  row a send racing the erase writes ([Sending a document](#sending-a-document)), and
  blanks the note of any payment registered after or racing the erase; it refuses a
  later run's letter (`customer_anonymised`), and a letter row inserted after it — a
  run item that held the invoice while the erase waited — is written with no
  recipient. A child row — a charge payment, a waiver, a manual delivery, a hold, a
  hand-off — inserted after it keeps no note, and a lift keeps no lift note. A pay link
  or a payment attempt inserted after it is refused (`invoices: the customer is
  anonymised`): the issue skips its link, and the pay page answers the invoice
  `revoked`; a Vipps payment registered after it is kept, its note blank. A queue
  action that writes a note on a line — apply, dismiss, handle-reversal,
  confirm-duplicate — locks, after the line, the invoices it applies to and those the
  line's payments and charge payments were ever registered against, in descending id,
  and when any is an anonymised customer's it writes no note, on the line or on its
  event; an erase that comes after it finds the line resolved and blanks it. The
  marker is read by this module only and never removed — anonymisation is never undone.
  `contracts.ErasedData` carries no reason field; this paragraph is where the reasons
  are written.

## What Invoices reports to other modules

This module provides three single-provider contracts. The first is
[`contracts.CustomerReceivables`](/en/reference/customers/#contractscustomerreceivables)
(`receivables.go`, `Module().Receivables`): what one customer was invoiced and owes,
for the customers module's [Customer 360](/en/reference/customers/#customer-360)
panel. Decided in
[`docs/superpowers/specs/2026-10-12-customers-receivables-design.md`](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-10-12-customers-receivables-design.md).

Two queries in `queries/receivables.sql` derive each issued document's state and open
amount exactly as the list and the stats do — the two lateral joins and
`invoices.document_state` on the business day of this module's clock, read through
`contracts.BusinessCalendar` ([The business day](#the-business-day); never `CURRENT_DATE`) — so a customer page can never disagree with
the list. The first groups the money by currency: the invoices and the credit notes
issued in the current calendar year of that day and in the year before, by issue date, and
the open amounts of the outstanding (`open`, `partially_paid`, `overdue`) and the
overdue invoices. The second counts across currencies: the outstanding and overdue
invoices, those among the outstanding with a live hold or a live hand-off, the oldest
overdue due date, the latest issue date of any document and the latest live payment.
Drafts are never read, and neither are the charges tables: the open amount is the
principal's, as everywhere here. The provider holds no transaction and never calls the
customer directory; it is given the pool and the clock and nothing else, and it fails
rather than answers zeros when a query fails.

The second is **`contracts.SalesTax`** (`sales_tax.go`, `Module().SalesTax`,
`Deps.SalesTax`): this module's VAT codes, the mapping from Products' tax categories to
them, and the seller, for a module that prices a sale before it becomes an invoice —
Orders, which requires Invoices and so reads it as always present. Decided in
[`docs/superpowers/specs/2026-11-05-orders-design.md`](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-11-05-orders-design.md)
(O7, O8). Nil when invoices is disabled.

- **`VATCodes(ctx, at)`** — every active code, as `VATCodeEntry{ID, Code, Name,
  RatePercent, Category, SAFT}`, with the rate valid on the day `at` falls on in the
  workspace's business time zone ([The business day](#the-business-day)), the rate as
  exact two-decimal text (`"25.00"`), never a float. A code with no rate period covering
  that day is left out.
- **`ForTaxCategories(ctx, ids, at)`** — `map[taxCategoryID]VATCodeEntry`, judged the
  same way. An unmapped id is absent, and so is one whose code is inactive or has no rate
  that day: absence is not an error, and there is no default
  ([Tax categories and VAT codes](#tax-categories-and-vat-codes)).
- **`Seller(ctx)`** — the seller block this module prints, read from `invoices.settings`,
  the row the issue snapshots onto a document: legal name, organisation number, VAT
  registration, Foretaksregisteret, address, e-mail, phone, bank account, IBAN, BIC and
  footer text, and `LogoStorageKey`, the logo's key within this module's storage scope
  (`branding/logo-<sha256>.<ext>`), `""` while no logo is set
  ([The logo and the phone](#the-logo-and-the-phone)). Accounting reads `Phone` already;
  nothing reads `LogoStorageKey` yet.

Every method reads this module's own tables on the pool, holds no lock and opens no
transaction, so a caller asks before it opens its own (rule 8's discipline); the
provider is given the pool and the business calendar and nothing else.

The third is **`contracts.SalesJournal`** (`sales_journal.go`, `Module().SalesJournal`,
`Deps.SalesJournal`, resolved by Compose and by `module.Workers` alike): what this module
issued and was paid, in an order a reader resumes from — the source a ledger posts from.
Decided in
[`docs/superpowers/specs/2026-11-14-accounting-design.md`](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-11-14-accounting-design.md)
(A12, R1, R6). Nil when invoices is disabled. A reader keeps its own cursors and asks
after them again until a page comes back short; a page is at most 500
(`contracts.MaxJournalPage`), and a limit below 1 is read as 1.

- **`Documents(ctx, afterNumber, limit)`** — the issued invoices and credit notes numbered
  after `afterNumber`, in number order: id, number, kind, issue and due date, customer,
  currency, the credited invoice's id and number, the totals, every line (id, position,
  net in NOK, [what it was made from](#what-a-line-was-made-from), and the SAF-T code,
  category and rate it was issued with) and every VAT summary (SAF-T code, category,
  rate, base and VAT in NOK). A credit note and its lines are answered positive, as they
  are stored; the kind says which way they go. **The number cursor never skips:** every
  path that issues a document — the issue endpoint, the billing worker
  (`issueDraft`), the quick invoice (`issueLocked`), a credit note, a settlement — takes
  its number with `AllocateNumber`, which holds the `documents` counter row from the
  allocation to the commit, so numbers become visible in order.
- **`Document(ctx, id)`** — the issued invoice or credit note with that id, as `Documents`
  answers one, read by its key; nil when there is none or it is a draft. A ledger reads a
  written-off invoice's VAT summaries through it, and a fact it retries.
- **`CreditNotesOf(ctx, invoiceID)`** — the issued credit notes of that invoice, as
  `Documents` answers them, in number order; none when it has none. A ledger shares a
  write-off's VAT correction over what the invoice's summaries less its credit notes'
  leave (accounting design R15).
- **`Facts(ctx, afterSeq, limit)`** — [the fact log](#the-fact-log) after `afterSeq`, in
  seq order, each joined to what it is about: kind, seq, the payment's, charge
  payment's or write-off's id, the business day, the invoice's id, number and customer,
  the amount in NOK, the source (`manual`, `ocr`, `camt054`, `vipps`, `bank_feed`), the
  receiving account number when it came from a bank line — a file's or the bank feed's
  (`""` otherwise) — and that line's own reference, `BankReference`: a camt.054
  transaction's or an OCR line's archive reference, a feed line's the bank's transaction
  id (`""` otherwise), which a ledger's statement line is matched by; and on a write-off's fact and a recovered payment's the write-off
  (`WriteOff`: its id, reason, VAT-correction flag and amount in NOK, and on a recovered
  payment's fact `RecoveredBeforeNOK` — the amounts of the write-off's recovered payments
  registered at a lower seq and not removed at a lower seq, "0.00" on every other fact —
  so a ledger scales each recovery cumulatively); on a `credit` or `credit_merged` fact
  (invoices phase 6 design I16) the movement or the merge (`Credit`: its kind, currency,
  signed amount and NOK, the ids of its payment, line, credit note, refund and the row it
  reverses with that row's kind, a refund's bank account, and on a merge `FromCustomerID`
  with the survivor as the fact's customer). A credit fact's customer is the one the movement
  belonged to when it was written; a refund's and a merge's facts name no invoice (0). Every
  amount is the NOK the row stored (`amount_nok`), a charge payment's alone read at its
  invoice's rate. A `bank_feed`
  payment the feed matched has no registering user and makes its facts like any other.
  A charge payment's fact, and its
  removal's, carries its amount and nothing more: it has no parts. A charge payment pays
  whatever the invoice's letters claimed, and how that divides between fees, interest and
  what was paid beyond them moves as later letters, waivers and removals change
  [the charges' allocation](#charges), so it is not a fact a ledger could post once and
  reverse exactly.
- **`OpenAt(ctx, day, afterNumber, limit)`** — a page (`contracts.OpenPage`) of the
  invoices numbered after `afterNumber`, in number order, that were issued on or before
  `day` and whose open amount at the end of that day is not zero: the gross, less the
  credit notes issued on or before the day, less the payments paid on or before it and not
  removed by the end of it in the workspace's business time zone, less the write-offs made
  on or before it and not undone by the end of it, plus what its credit notes' surplus moved
  to the customer by then less what came back. A recovered payment is not in it. Charges are
  never in it; the customer's credit is `CreditsAt`'s. The page is read in one read-only `REPEATABLE READ`
  snapshot, and its `AsOfSeq` is the highest fact seq that snapshot saw (0 when there is
  none): for every invoice numbered within the page — after `afterNumber`, up to its last
  document's number, or without end on a short page — a fact up to `AsOfSeq` is in the open
  amount as the day rule says, and a fact after it is not, whatever its day.

- **`CreditsAt(ctx, day, afterCustomerID, limit)`** — a page (`contracts.CreditPage`) of the
  customers with an id after `afterCustomerID`, in id order, whose credit at the end of `day`
  is not zero, per currency, with its NOK: the movements dated on or before the day, each
  counted for the customer it belonged to when it was written, and the balances merges moved
  by then. One snapshot with `AsOfSeq`, by `OpenAt`'s rule; a page holds every currency of
  the customers it names.

Amounts are exact two-decimal text. An amount named NOK is what the document fixed at
issue: `JournalDocument.ExchangeRate` (six decimals, `1.000000` for NOK) and `GrossNOK`
(Σ BaseNOK + Σ VATNOK), each `JournalLine.NetNOK` the issue's snapshot with `Net` in the
currency beside it, each `JournalVATSummary` its `BaseNOK`/`VATNOK` with `Base`/`VAT` in
the currency. A payment fact carries `Currency`, `Amount` and `ExchangeDifferenceNOK`
(`0.00` for NOK); a credit fact's `JournalCredit.ExchangeDifferenceNOK` is an applied
movement's payment's or a refund's difference. `OpenAt` answers `OpenNOK` by
`open_nok()`'s terms and `Open` in the currency. `contracts.ExchangeRates` (single
provider, Invoices) answers `Rate(ctx, currency, day)` by the seven-day rule; nothing
reads it yet.

### The bank feed contract

The fourth is **`contracts.BankFeed`** (`bank_feed_contract.go`, `Module().BankFeed`,
`Deps.BankFeed`, resolved by Compose and by `module.Workers` alike): the bank feed this
module holds, for a ledger's statement (accounting design A29). The one connection and
its sealed key stay this module's ([The bank feed](#the-bank-feed)); a reader holds no key
of its own. **Nil when invoices is disabled, and when `INVOICES_BANK_FEED_ENABLED` is
off** — the provider answers no contract at all, so nothing composed reaches a bank the
operator switched off.

- **`Status(ctx) (BankFeedStatus, error)`** — the connection as this module holds it, from
  its own table, no call to the bank: `Connected` (a key is stored), `Refused` (the bank
  refused it: status `unauthorized`), `Provider` and `Interval`, the cadence this module's
  own sync reads on (`INVOICES_BANK_FEED_INTERVAL`, 30 minutes by default), which a reader
  of its own keeps.
- **`Accounts(ctx) ([]bankfeed.Account, error)`** — every account the key reads, as the
  port answers it, cards and tax accounts included.
- **`Transactions(ctx, account, from, to) ([]bankfeed.Transaction, error)`** — an
  account's booked transactions, both days inclusive, as the port answers them: credits and
  debits, transfers, card purchases and internal transfers — where this module itself keeps
  only the incoming payments.

`Accounts` and `Transactions` are calls to the bank, through the same client as this
module's own (`bankFeed`): reported as `BankFeed.<Method>` contract calls, made with no
transaction open, never retried, and a 401 or 403 records the key as refused. They answer
the port's errors as they are — `bankfeed.ErrUnauthorized`, a `*bankfeed.ErrRateLimited`
with the bank's wait, any other error for a read that failed — and
`contracts.ErrBankFeedNotConnected` when no key is stored or it cannot be opened. The bank
limits the key, not a reader: while the bank's 429 to this module's own sync still holds
(`rate_limited_until` on any feed account, `BankFeedRateLimitedUntil`), `Accounts` and
`Transactions` call nothing and answer a `*bankfeed.ErrRateLimited` with the wait that is
left, so a reader backs off with the sync; the sync alone writes the wait. And while this
module's own sync holds the account's claim (`lease_until` still ahead on its
`bank_feed_accounts` row, `BankFeedAccountLeasedUntil`), `Transactions` calls nothing and
answers a `*contracts.ErrBankFeedBusy` with what is left of the claim — at most the sync's
five-minute lease — so one account is never read by two readers at once; a reader treats it
as "later", never as a failure. The contract stores nothing and changes nothing of what this module's own feed stores or
registers.

### The fact log

A document has its number; a payment does not have an order a reader can resume from —
its id is taken before its transaction commits, and a removal is an update.
`invoices.journal_facts` (migration 00180) gives them one: a row for every registration
and every removal of a payment and of a charge payment, with `seq`, `kind` (`payment`,
`payment_removed`, `charge_payment`, `charge_payment_removed`; migration 00182 adds
`write_off`, `write_off_undone`, `recovered_payment` and `recovered_payment_removed`;
migration 00197 adds `credit`, one per movement of the customer's credit, and
`credit_merged`, one per balance a merge moved, which alone may name no invoice
(`ck_journal_facts_invoice`) and carry the movement's customer as it was written,
`customer_id`), the row it is about
(`subject_id`), the invoice, and the day — a registration's `paid_on` in
`business_date`; a removal's moment in `removed_at`, whose business day the provider
takes, since this schema cannot read the workspace's time zone. Exactly one of the two is
set, and one fact of each kind exists for a row (`ux_journal_facts_subject`).

- **Written by the database.** Four deferred constraint triggers
  (`tr_payments_journal_registered`, `tr_payments_journal_removed` and the two on
  `charge_payments`, `DEFERRABLE INITIALLY DEFERRED`) write the row when the transaction
  commits: an insert is a registration, an update that sets `removed_at` a removal, and a
  row inserted already removed writes both. Each writes the row as the statement that
  queued it left it, so a registration removed in its own transaction writes its
  registration and then its removal; a savepoint rolled back takes its facts with it.
  Every path that registers or removes — a person, a bank line matched or applied, a
  reversal, a Vipps capture — writes its fact without knowing it.
  Migration 00182 names a recovered payment's facts `recovered_payment` and
  `recovered_payment_removed` (the trigger reads the row's `kind`), and adds two more
  deferred triggers on `write_offs` (`tr_write_offs_journal_made`,
  `tr_write_offs_journal_undone`): a write-off is `write_off` on its `written_off_on`, its
  undoing `write_off_undone` at `undone_at`, whose business day the provider takes.
- **Numbered at commit.** `seq` comes from the counter row `journal`, beside `documents`
  in `invoices.counters`, made by the first fact. The deferred trigger takes it last thing
  before the commit and holds it for that instant, so two transactions take their seqs in
  the order they commit and a seq is visible before the next is taken: a reader paging by
  seq never passes a fact that commits later with a lower one, and a transaction that
  rolls back gives its seq back. A bank line paying several invoices takes it after every
  invoice lock it needs, so it cannot deadlock on it.
- **Append-only.** `tr_journal_facts_immutable` refuses every update and delete.
- **History.** The migration numbered what was there before it in one order, the order it
  happened in: every registration at its `registered_at` and every removal at its
  `removed_at`, payments and charge payments together, a registration before a removal at
  the same moment, then by id. A removal that came before a later registration keeps its
  place. A company that turns the ledger on later finds its whole history. It takes
  `invoices.payments` and `invoices.charge_payments` in SHARE ROW EXCLUSIVE mode first, so
  no payment can commit between the backfill and the triggers that record the next — not
  one registered by a server still running the release before, nor by the bank feed's
  sync: reads go on, writes wait for the migration's commit.
- **Kept.** The migration's Down refuses while the log holds a fact: a Down never deletes
  bookkeeping.

### What a line was made from

Every line is issued with three more snapshots, written by the statement that already
writes its VAT (`SnapshotLine`), while the document is still a draft —
`refuse_issued_child_change` refuses them after, as it refuses every write:

| Column | Is |
| --- | --- |
| `line_kind` | `hours`, `expense`, `milestone` (a project's work), `settlement` (energy), `order_line`, `subscription_period` (an order allocation's), `deduction` (an a-konto deducted), `manual` (made from nothing), or `mixed` (sources of more than one kind) |
| `tax_category_id` | the product's tax category in Products, for a line billing an order line with a product; the From orders wizard and the billing run read it through the product catalog when they make the draft and keep it on the held row (`line_sources.tax_category_id`); a catalog that cannot be read is logged and the draft is made without it |
| `project_id` | the project every source of the line belongs to; none when they are several or there are none |

They are read from the line's sources — an energy settlement's covering all its lines —
and a credit note's line takes its original line's. A source of a kind the statement does
not know fails the issue (`ck_lines_line_kind`) rather than call the line `mixed`. A draft made before migration 00180
gets them at its issue like any other; a line issued before it has none, and a reader
falls back to its VAT code.

## Permissions

No built-in role holds any of these; Owner has the wildcard. Phase 4 adds no key (design
D1): it gives each of the five what fits it, and the catalog's descriptions, which an
administrator reads when building a role, say so.

| Key | Sensitive | What it allows |
| --- | --- | --- |
| `invoices:access` | no | Use the app; read every invoice, credit note, PDF, payment and delivery, an invoice's charges, charge payments, waivers and manual deliveries, every document's EHF state and transmissions and download their UBL, the journal, the CSV export and the stats; read the collection rates, the reminder settings, the payment settings, the bank feed's connection and a customer's reminder policy; the overdue list, and an issued invoice's letters, next action, hold and hand-off, and a sent letter's PDF; an invoice's pay link (its id and when it was made, not its address) and its Vipps payment attempts; the day's Vipps payments, their CSV and whether the day is reconciled (marking it is `invoices:payments`; [The day's Vipps payments](#the-days-vipps-payments)); the attention items about overdue invoices and refunds due ([Attention](#attention)); the billing runs and their items ([Billing runs](#billing-runs)); the send batches and their jobs ([Send all](#send-all)). |
| `invoices:create` | no | Create, edit and delete drafts; preview a draft; list the uninvoiced work, with its people and rates, and make a draft of it, or add it to one; refresh a draft's work and see whether it is still fresh; turn a draft's timesheet on or off; list what earlier invoices have left to deduct ([Invoicing work](#invoicing-work)); list a customer's consumption due and its settlements, and make a draft of them, or add them to one ([Invoicing consumption](#invoicing-consumption)); make and cancel a billing run — one that issues also needs `invoices:issue` ([Billing runs](#billing-runs)). |
| `invoices:issue` | yes | Issue a draft — and so mark the work it bills invoiced in its modules — and create a credit-note draft, whose issue releases the work it returns; send an issued document by e-mail, and see where each send went; send it as EHF, cancel a transmission never attempted and resolve an unconfirmed one; record that an invoice was handed over or posted, and remove such a record with a reason ([The delivery fact](#the-delivery-fact)); make an invoice's pay link on demand or revoke it, and read its address and QR code while payment on site is available ([Pay links](#pay-links)); ask for a Vipps payment on site, read the request and cancel it ([Paid on site — kontantsalg](#paid-on-site--kontantsalg)); send many documents at once — chosen on the list, or a billing run's — download those left for printing and confirm them posted, and see the attention item of a Send all with documents not sent ([Send all](#send-all)). |
| `invoices:manage` | yes | The seller record and its Peppol id, the series start, the KID agreement, the VAT code each kind of work is invoiced at, the two VAT codes energy lines take, the timesheet's default and person label, VAT codes and their rates, the VAT code each Products tax category maps to ([Tax categories and VAT codes](#tax-categories-and-vat-codes)), the access point's credentials, the Vipps credentials and the payment settings, abandoning a stuck Vipps payment attempt ([Abandon](#abandon)), the format a bank account's files are imported in, the bank feed — connecting the bank, listing its accounts, switching the feed on or off for one, disconnecting ([The bank feed](#the-bank-feed)), the collection rates (add one ahead of a release, delete one nothing has relied on) and the reminder settings, the regime's review among them. |
| `invoices:payments` | yes | Register a payment against an issued invoice, and remove a registration with a reason; keep an overpayment as the customer's credit, by hand or from the queue, apply credit to an invoice, and record and remove a refund ([Customer credit](#customer-credit)); import bank files and read the imported files and their accounts; work the exception queue — apply, dismiss, handle a reversal, confirm a duplicate, treat one as distinct, reopen ([The exception queue](#the-exception-queue)); set a customer's reminder policy — whether, and with what charges, they are reminded; register a payment of an invoice's reminder charges and remove one, and waive charges ([Charges](#charges)); preview and make reminder runs and read them ([Runs](#runs)), see the address each letter goes to, print paper letters, confirm them posted or reprint them, and withdraw or retry a letter ([Letters](#letters)); hold a disputed invoice and lift the hold, record a hand-off to a collection agency and withdraw it, and export the collection file ([Holds and the hand-off to collection](#holds-and-the-hand-off-to-collection)); mark a day's Vipps payments reconciled ([The day's Vipps payments](#the-days-vipps-payments)); the attention items about the bank lines, the letters, the print batches and the Vipps payments ([Attention](#attention)). |

**The quick invoice needs `invoices:create` and `invoices:issue` both** ([The quick
invoice](#the-quick-invoice)): it creates a draft and issues it in one step, so it asks
for what each step asks for apart; paying it on site asks nothing more.

**Vipps adds no key either** (design D1's 4C rows). Making or revoking a pay link and
asking for a payment on site are `invoices:issue`: they hand the sale over, as sending
does, and register no money by hand — the payments worker registers what Vipps
captured. Reading the day's Vipps payments is `invoices:access`, and marking a day
reconciled `invoices:payments`, credit control's. The Vipps credentials, the payment
settings — the kontantsalg acknowledgement among them — and abandoning a stuck attempt
are `invoices:manage`: each changes what every payment does, and an abandon releases a
reservation only after a person has checked the payment in the Vipps portal. The pay
page's three operations are anonymous, each rate-limited ([The pay page](#the-pay-page)).
The catalog's descriptions, which the role editor shows, say each of these.

**Why reminders are `invoices:payments` and not `invoices:issue`.** A reminder is not a
sales document and takes no number; it is credit control — what the company says it is
owed, the very reason `invoices:payments` is sensitive. A manual delivery is
`invoices:issue`: handing the sale over belongs to whoever issues and sends it, and it
registers no money. The reminder settings, the rates and an account's import format
change what every letter and every import does, so they are `invoices:manage`.

`invoices:payments` is sensitive because a registration changes what the company says it
is owed, and a wrong one is corrected only by a removal that stays on record.

**Sending is under `invoices:issue`**: whoever may create bookkeeping material may hand
it over, and a reader with `invoices:access` alone may download it, as before, and sees
each send's time and subject but not its address. Sending also needs an installation
that can send — a channel chosen under [the sending channel](#the-sending-channel) that can send. `GET /meta` answers
`mailAvailable`, `capabilities.canSend` — `invoices:issue` and `mailAvailable` — and
`capabilities.canRegisterPayments`, so no client re-derives either rule. It answers
`remindersEnabled`, the reminder settings' switch, and `capabilities.canRunReminders`,
`invoices:payments`.

**Sending as EHF is under `invoices:issue` too** ([Sending as EHF](#sending-as-ehf)),
and needs an installation that can: `GET /meta` answers `ehfAvailable` — `INVOICES_EHF_ENABLED` on, the Peppol lookup
enabled (`PEPPOL_LOOKUP_ENABLED`; a send that cannot re-check its receiver does not
send), an access-point credentials row stored and the seller's Peppol id set, all four
([configuration](/en/admin/authentication/#transport-storage-and-modules)) —
`capabilities.canSendEhf`, `invoices:issue` and `ehfAvailable`, and
`accessPointCredentialsRejected`, whether the provider refused the stored key. A refused
key is reported beside `ehfAvailable`, never folded into it. `receivedDocumentNotices` is
how many events are kept in `invoices.received_documents` ([Workers](#workers)) — notices, not
distinct documents — and nothing of them, for every caller of meta. Meta asks the Peppol network
nothing; the receiver is re-checked when a document is sent.

**Invoicing work adds no permission** (design D10). The view and the wizard are
`invoices:access` and `invoices:create`: whoever builds the invoice sees the hours, the
people and the rates it will state, as every issued PDF shows them to `invoices:access`.
The stamp and the release run under `invoices:issue`, through the invoiced-work
holders, and **not** under the source modules' own rights — neither Projects' financial
rights, nor Time's approver, nor Expenses' project rights is asked: an issue marks
invoiced whatever its draft holds, and a credit note releases whatever it returns. The
app shows the card "Uninvoiced work" on a customer's Invoices tab and the project's
Invoicing tab only to a caller holding both `invoices:access` and `invoices:create`,
with the invoices module mounted, and offers "Invoice the chosen work" on a customer's
card only for an active customer, as it offers "New invoice". The source modules' badge
"Invoiced by invoice n" is a link to the invoice only for a caller who may open it —
the invoices module mounted and `invoices:access` — and plain words otherwise.

**Invoicing consumption adds none either** (design D7). Its two views and its wizard are
`invoices:access` and `invoices:create`, and Energy's own permissions are not asked:
whoever builds the invoice sees the metering points, the kWh and the prices it will
state. The stamp and the release run under `invoices:issue` through Energy's holder.

**Billing runs add none either** (design D10). Making and cancelling a run are
`invoices:access` and `invoices:create`, the wizard's; a run that issues also asks
`invoices:issue` of its creator when it is made, a 403 without it. Reading the runs and
their items is `invoices:access`. The worker then acts as the creator and does not ask
again ([The billing worker](#the-billing-worker)).

**Creating a draft in the app also needs `customers:view`**: the directory has no
search, so the buyer picker reads the customers module's own list. The API takes a
customer id and checks nothing more; the app hides "New invoice" without it.

## Endpoints

All under `/api/v1/invoices`, every one behind `invoices:access` but the pay page's three, which are `anonymous` ([The pay page](#the-pay-page)). The access rules are
`permission:invoices:access` and, with the key under "Also needs",
`permission:invoices:access+invoices:create`, `permission:invoices:access+invoices:issue`,
`permission:invoices:access+invoices:manage` and
`permission:invoices:access+invoices:payments`; the quick invoice needs two keys,
`permission:invoices:access+invoices:create+invoices:issue`.

| Operation | Also needs | Refusals |
| --- | --- | --- |
| `GET /meta` | | |
| `GET /settings/consumer-provider` | `invoices:manage` | |
| `PUT /settings/consumer-provider` | `invoices:manage` | 400 on the field; 503 `efaktura_unavailable`, a kept certificate that cannot be opened |
| `DELETE /settings/consumer-provider` | `invoices:manage` | 409 `transmissions_active` |
| `POST /settings/consumer-provider/verify` | `invoices:manage` | 409 `efaktura_unavailable`, nothing stored; 503 `efaktura_unavailable` |
| `PUT /settings/avtalegiro` | `invoices:manage` | 409 `kid_agreement_missing`, `avtalegiro_agreement_missing`, `avtalegiro_kid_space_taken` |
| `GET /customers/{customerId}/efaktura-lookup` | | |
| `POST /customers/{customerId}/efaktura-lookup` | `invoices:issue` | 404; 409 `efaktura_person_only`; 502 `efaktura_lookup_failed`; 503 `efaktura_unavailable` |
| `POST /{id}/send-efaktura` | `invoices:issue` | [Sending as eFaktura](#the-send) |
| `GET /avtalegiro/mandates` | | |
| `POST /avtalegiro/mandates/{mandateId}/resolve` | `invoices:payments` | 400; 404; 409 `mandate_resolved` |
| `GET /settings` | | |
| `PUT /settings` | `invoices:manage` | 400 on the field (both mod-11 checks, IBAN mod-97, BIC, "Only NOK in this phase", the Peppol id, the KID pair, a next number the KID length does not fit, any of the three required-nullable fields absent, `workVatCodes` absent, a work VAT code unknown, or changed to an inactive one, `timesheetDefault` or `timesheetPersonLabel` absent or null, a label other than `initials`, `number` or `name`, an `energyVatCodes` code unknown, or changed to an inactive one, a `phone` that breaks Customers' rule); 409 `series_locked`, or a stale revision (no code) |
| `PUT /settings/logo` | `invoices:manage` | 400 `logo_unsupported_type`, `logo_too_large`, `logo_too_wide`, `logo_too_small` or `logo_invalid`; 503 `storage_unavailable` |
| `DELETE /settings/logo` | `invoices:manage` | 404, no logo set |
| `GET /settings/logo` | | 304 with a matching `If-None-Match`; 404, no logo set or its object gone; 503 `storage_unavailable` |
| `GET /settings/access-point` | `invoices:manage` | none: 200 with `hasCredentials: false` when nothing is stored |
| `PUT /settings/access-point` | `invoices:manage` | 400 on `provider`, `legalEntityId` or `apiKey` (blank, too long, or omitted while none is stored); 409 `transmissions_active` on a provider switch; 503 `ehf_unavailable`, a kept key that cannot be opened |
| `DELETE /settings/access-point` | `invoices:manage` | 409 `transmissions_active` |
| `POST /settings/access-point/verify` | `invoices:manage` | 409 `ehf_unavailable`, no credentials; 503 `ehf_unavailable`, a stored key that cannot be opened |
| `GET /settings/reminders` | | |
| `GET /settings/tax-category-vat-codes` | | |
| `PUT /settings/tax-category-vat-codes/{taxCategoryId}` | `invoices:manage` | 400 on `taxCategoryId` (not positive) or `vatCodeId` (no such code, or an inactive one) |
| `DELETE /settings/tax-category-vat-codes/{taxCategoryId}` | `invoices:manage` | none: 204 whether or not a mapping existed |
| `GET /settings/vipps` | `invoices:manage` | none: 200 with `hasCredentials: false` when nothing is stored |
| `PUT /settings/vipps` | `invoices:manage` | 400 on `msn`, `clientId`, `clientSecret` or `subscriptionKey` (blank, too long, or omitted while none is stored); 409 `payment_attempts_active`, a change of `msn` while an attempt is live (new keys of the same `msn` are not refused); 503 `payments_unavailable`, a kept key that cannot be opened |
| `DELETE /settings/vipps` | `invoices:manage` | 409 `payment_attempts_active` |
| `POST /settings/vipps/verify` | `invoices:manage` | 409 `payments_unavailable`, no credentials; 503 `payments_unavailable`, Vipps switched off or keys that cannot be opened |
| `GET /settings/payments` | | |
| `PUT /settings/payments` | `invoices:manage` | 400 on the field (absent, null but for the URLs, a URL not absolute https or too long, pay links without both URLs, on-site turned on without `acknowledgeKontantsalg`); a stale revision (no code); 409 `public_url_missing`; 409 `payments_unavailable`, a feature turned on without credentials |
| `PUT /settings/reminders` | `invoices:manage` | 400 on the field (`revision` too; absent, null but for `inkassolov2026From`, the wrong type, out of its bounds, `regimeReviewedThrough` more than a year ahead); a stale revision (no code) |
| `GET /collection-rates` | | |
| `POST /collection-rates` | `invoices:manage` | 400 on the field (`kind`, `validFrom` not after today, not after the latest printed or sent letter, or off 1 January and 1 July for a half-yearly kind, `value` out of its bounds or past two decimals, `sourceRef`); 409 `collection_rate_exists` |
| `DELETE /collection-rates/{id}` | `invoices:manage` | 404; 409 `collection_rate_in_force` (seeded, in force or past, or used by a printed or sent letter) |
| `GET /customers/{customerId}/reminder-policy` | | |
| `GET /overdue` | | 400 paging; 409 `too_many_overdue` |
| `POST /reminder-runs` | `invoices:payments` | the preview (narrowed by `customerId`, `dueBefore`): 409 `too_many_overdue`; the run: 400 on `items`; 409 `reminders_disabled`, `collection_rates_outdated` (with `kind`, `halfYear`), `collection_regime_unreviewed`, `bank_import_stale` (with `lastBookedOn`) |
| `GET /reminder-runs` | `invoices:payments` | 400 paging |
| `GET /reminder-runs/{id}` | `invoices:payments` | 404 |
| `GET /reminders` | | 400 paging, an unknown `status` or `channel` |
| `GET /reminders/{id}/pdf` | | 404; 409 `reminder_not_sent`; 500 a missing or altered stored object; 503 `storage_unavailable` |
| `POST /reminders/{id}/withdraw` | `invoices:payments` | 400 on `reason`; 404; then under the letter's lock 409 `reminder_not_withdrawable` (sent, withdrawn, or being sent) |
| `POST /reminders/{id}/retry` | `invoices:payments` | 404; then under the letter's lock 409 `reminder_not_failed` |
| `GET /reminder-print-batches` | `invoices:payments` | 400 paging |
| `POST /reminder-print-batches` | `invoices:payments` | 400 on `reminderIds` (none, over 200, one twice, an unknown id) or `postOn` (before today, more than 7 days on); 503 `storage_unavailable`; 409 `reminder_not_awaiting_print` (naming the letter) — all before anything is written |
| `GET /reminder-print-batches/{id}/pdf` | `invoices:payments` | 404 no batch, or none of its letters printed or sent; 503 `storage_unavailable`, a letter's logo could not be read |
| `POST /reminder-print-batches/{id}/posted` | `invoices:payments` | 400 `postedOn` after today; 404; then under the batch's lock 409 `print_batch_closed`, `reminder_posted_early`, `reminder_posted_late` |
| `POST /reminder-print-batches/{id}/reprint` | `invoices:payments` | 404; then under the batch's lock 409 `print_batch_closed` |
| `PUT /customers/{customerId}/reminder-policy` | `invoices:payments` | 400 on `mode` or `note`; 404 the customer has no document here, or is anonymised |
| `GET /vat-codes` | | |
| `POST /vat-codes` | `invoices:manage` | 400 on the field, a duplicate code on `code` |
| `PUT /vat-codes/{id}` | `invoices:manage` | 404; 400; 409 `vat_code_in_use`, a stale revision |
| `POST /vat-codes/{id}/rates` | `invoices:manage` | 404; 400 on `ratePercent` or `validFrom`; 409 `rate_change_in_past` |
| `DELETE /vat-codes/{id}/rates/{rateId}` | `invoices:manage` | 404; 409 `rate_period_not_latest`, `rate_period_last`, `rate_period_in_use` |
| `GET /work` | `invoices:create` | 400 neither or both of `customerId` and `projectId`; 409 `work_unavailable`, `projects_unavailable`; 404 an unknown project |
| `POST /from-work` | `invoices:create` | 400 on the field (`customerId`, `sources`, `sources[i]`, `grouping`, `revision`, `deliveryTo`, `invoiceId`, `vatCodes.<kind>`, `note`, `lines` — the document total too large); 404 the target; 409 `invoice_issued`, `too_many_sources`, the customer gates, `projects_unavailable`, `source_not_for_customer`, `source_not_selectable`, `source_not_invoiceable`, `source_changed`, `mixed_currency`, `currency_not_nok`, `too_many_lines` (with `suggestedGrouping`), a stale revision, `source_held_elsewhere` (with `heldBy`) |
| `GET /consumption` | `invoices:create` | 400 no `customerId`, a `through` that is no date; 409 `consumption_unavailable` |
| `GET /consumption/settlements` | `invoices:create` | 400 no `customerId`, a `through` that is no date; 409 `consumption_unavailable` |
| `POST /from-consumption` | `invoices:create` | 400 on the field (`customerId`, `settlementIds`, `settlementIds[i]`, `invoiceId`, `revision`, `note`, `vatCodes.energy`, `vatCodes.energyExempt`, `lines` — the document total too large); 404 the target; 409 `invoice_issued`, `too_many_sources`, `consumption_unavailable`, the customer gates, `source_not_for_customer`, `source_not_invoiceable`, `settlement_blocked`, `cadence_not_allowed`, `currency_not_nok`, `no_consumption_due`, `too_many_lines`, a stale revision, `source_held_elsewhere` (with `heldBy`) |
| `GET /from-orders/due` | `invoices:create` | 400 none or more than one of `customerId`, `orderId` and `every`, more than 100 customers or 5 000 orders, one named twice; 409 `orders_unavailable`; an order in another currency than the settings' is answered `blocked` `currency_not_supported` |
| `POST /from-orders` | `invoices:create` | 400 on the field (`lines` — none or more than 5 000, a document total too large —, `lines[i].orderId`, `lines[i].lineId` — not positive or named twice —, `lines[i].quantity`); 409 `orders_unavailable`, `too_many_sources`, `order_blocked`, `line_not_invoiceable`, `allocation_exceeds_open`, `vat_code_inactive` (each with `orderLineId`), the customer gates, `currency_not_nok`, `too_many_lines`, `source_held_elsewhere` — nothing written and nothing left allocated |
| `POST /billing-runs` | `invoices:create`, and `invoices:issue` when `issue` | 400 on the field (`source`, `combine` — with consumption —, `through`, `customerIds` — none or more than 5 000 —, `customerIds[i]` — not positive, twice, or unknown to the customer directory); 403 `issue` without `invoices:issue`; 409 `consumption_unavailable`, `orders_unavailable`, `billing_run_active` (with `runId`), `too_many_customers`, `no_consumption_due`, `no_orders_due` |
| `GET /billing-runs` | | 400 paging |
| `GET /billing-runs/{id}` | | 400 paging, an unknown `status`; 404 |
| `POST /billing-runs/{id}/cancel` | `invoices:create` | 404; 409 `billing_run_finished` |
| `POST /send-batches` | `invoices:issue` | 400 `send_batch_empty`, `send_batch_too_large`; 429 `send_batch_rate_limited` (500 documents per 10 minutes per principal); 404 an unknown run; 409 `billing_run_not_finished`; 202 with the batch and its jobs ([Send all](#send-all)) |
| `GET /send-batches` | | `billingRunId` required: the run's batches |
| `GET /send-batches/{id}` | | 404 |
| `GET /send-batches/{id}/print.zip` | `invoices:issue` | 404 (none awaiting print); 500 a missing or altered stored PDF; 503 `storage_unavailable` |
| `POST /send-batches/{id}/posted` | `invoices:issue` | 400 on `postedOn` (before the batch's day, after today); 404 |
| `POST /quick` | `invoices:create` and `invoices:issue` | 400 on the field (`customerId`, `lines` — none, more than ten, or the document total too large — `lines[i].<field>`, `deliveryDate`, `paymentTermsDays`, `yourReference`, `note`); 409 the customer gates and every code under [Issuing](#issuing), nothing left behind; 409 `request_id_reused`, a `requestId` used before with another body, with `invoiceId`, the invoice it issued (the same body is 200 with the first's invoice); 503 `storage_unavailable` |
| `GET /` | | 400 paging, status, kind, state, `from` after `to` (`projectId` filters on the document's project) |
| `POST /` | `invoices:create` | 400 on the field (`sources` and `refreshSources` included; a deduction line's `quantity`, `unitPrice`, `discountPercent`, `deductsInvoiceId`, `vatCodeId`, `sources`); 409 the customer gates, `deduction_duplicated` (with `linePosition`) |
| `GET /{id}` | | 404 (an invoice draft's work is judged fresh — `source_changed`, `source_not_invoiceable` — only for a caller holding `invoices:create`) |
| `PUT /{id}` | `invoices:create` | The body's phase 3 fields: each line's `sources` (`[{kind, id}]`, required on a draft that holds work) and `deductsInvoiceId`, `refreshSources` and `timesheet`. 404; 400 (a line's `sources` against the work the draft holds, at most 5 000; a deduction line's fields as on `POST /`; on a credit note a line's `deductsInvoiceId`, or a quantity of the other sign than the line it credits; `timesheet: true` on a credit-note draft; a settlement's lines not consecutive (`lines[i].sources`), a discount on a correction line, a unit price past its decimals (eight on a line billing a settlement or an order allocation, four otherwise; a credit line's past its original's), more than 500 lines after a refresh rebuilt them (`lines`)); 409 `invoice_issued`, the customer gates, a stale revision, `invoice_changed` (`refreshSources`), `deduction_duplicated` (with `linePosition`), `line_holds_order_allocation` (with `linePosition`, `sourceKind`, `sourceId`), on a credit-note draft `invoice_written_off` (under the original's lock) |
| `DELETE /{id}` | `invoices:create` | 404; 409 `invoice_issued` |
| `POST /{id}/issue` | `invoices:issue` | 400 a body that does not decode (none, or an `issueDate` that is no calendar day); 404; 409 every code under [Issuing](#issuing); 503 `storage_unavailable`. `useCredit` is never a refusal: a credit that could not be applied is the warning `credit_not_applied` |
| `POST /{id}/credit` | `invoices:issue` | 404; 409 `invoice_draft`, `credit_note_not_creditable`, `invoice_fully_credited`, `invoice_written_off` (under the original's lock) |
| `GET /{id}/pdf` | | 404; 409 `invoice_draft`; 500 a missing or altered stored object, or a render that fails; 503 `storage_unavailable` |
| `GET /{id}/preview.pdf` | `invoices:create` | 404; 409 `invoice_issued`; 503 `storage_unavailable`, the settings' logo could not be read |
| `GET /{id}/deductible` | `invoices:create` | 404; 409 `invoice_issued`, `credit_note_deducts_nothing` |
| `POST /{id}/payments` | `invoices:payments` | 400 a body that does not decode; 404; 409 `credit_note_no_payments`, `invoice_draft`; 400 on the field, `keepRestAsCredit` on a recovered payment; 409 `invoice_settled`, `payment_exceeds_open` (with `openAmount`) |
| `POST /{id}/payments/{paymentId}/remove` | `invoices:payments` | 400 on `reason`; 404 the document, or a payment not its own; 409 `payment_removed`, `credit_exceeds_balance` (with `balance`) |
| `POST /{id}/apply-credit` | `invoices:payments` | 400 on `amount`, `paidOn` or `Idempotency-Key`; 404; 409 `credit_note_no_payments`, `invoice_draft`, `invoice_settled`, `credit_exceeds_open` (with `openAmount`), `credit_exceeds_balance` (with `balance`), `idempotency_key_reused` |
| `GET /customers/{customerId}/credit` | | 400 on `page` |
| `POST /customers/{customerId}/credit/refunds` | `invoices:payments` | 400 on `refundedOn`, `amount`, `currency`, `bankAccount`, `reference` or `note`; 409 `credit_exceeds_balance` (with `balance`) |
| `POST /customers/{customerId}/credit/refunds/{refundId}/remove` | `invoices:payments` | 400 on `reason`; 404 not the customer's refund; 409 `refund_removed` |
| `POST /{id}/charge-payments` | `invoices:payments` | 400 a body that does not decode; 404; 409 `credit_note_no_payments`, `invoice_draft`; 400 on the field; 409 `no_charges_outstanding`, `charge_payment_exceeds_outstanding` (with `chargesOutstanding`) |
| `POST /{id}/charge-payments/{chargePaymentId}/remove` | `invoices:payments` | 400 on `reason`; 404 the document, or a charge payment not its own; 409 `payment_removed` |
| `POST /{id}/charges/waive` | `invoices:payments` | 400 on `waivers`, `reason` or `note`; 404; 409 `credit_note_no_reminders`, `invoice_draft`; 404 a letter not the document's; 409 `charge_not_claimed` |
| `POST /{id}/manual-deliveries` | `invoices:issue` | 404; 409 `credit_note_no_reminders`, `invoice_draft`; 400 on `kind`, `deliveredOn` or `note` |
| `POST /{id}/manual-deliveries/{deliveryId}/remove` | `invoices:issue` | 400 on `reason`; 404 the document, or a delivery not its own; 409 `delivery_removed`, `delivery_relied_on` |
| `POST /{id}/pay-link` | `invoices:issue` | 404, judged under the lock; then 409 `credit_note_no_payments`, `invoice_draft`, `customer_anonymised`, `pay_links_unavailable`, `pay_link_exists` |
| `POST /{id}/pay-link/revoke` | `invoices:issue` | 404 the document, or no live link |
| `POST /pay/read` | anonymous; 60 per client per 10 minutes | 400 without a token; 404 an unknown token |
| `POST /pay/attempts` | anonymous; 10 per client per 10 minutes | 400 on `acceptTerms` or `token`; 404; 409 with `reason`: `invoice_settled`, `invoice_fully_credited`, `invoice_handed_off`, `payment_in_progress`, `amount_out_of_range`, `pay_links_unavailable`; 409 `payments_unavailable` (no credentials), `too_many_attempts` (five live attempts of the link); 503 `payments_unavailable` (keys unreadable, refused or replaced; in a payer's words); 502 `provider_failed` |
| `GET /pay/attempts/{reference}` | anonymous; 400 per client per 10 minutes | 400 without `nonce`; 404 unless the nonce is the attempt's |
| `POST /{id}/payment-requests` | `invoices:issue` | 400 on `flow`; 409 `on_site_payments_unavailable`; 404; then under the lock 409 `on_site_payments_unavailable`, `credit_note_no_payments`, `invoice_draft`, `buyer_identity_missing`, `payment_request_active`, `invoice_settled`, `invoice_fully_credited`, `invoice_handed_off`, `payment_in_progress`, `amount_out_of_range`, `too_many_attempts`, `payments_unavailable` (no credentials); 503 `payments_unavailable` (keys unreadable, refused or replaced); 502 `provider_failed` |
| `GET /{id}/payment-requests/{attemptId}` | `invoices:issue` | 404 unless an on-site attempt of the invoice |
| `POST /{id}/payment-requests/{attemptId}/cancel` | `invoices:issue` | 404 unless an on-site attempt of the invoice; 409 `payment_request_active` |
| `POST /payment-attempts/{id}/abandon` | `invoices:manage` | 400 on `confirmNotCaptured` (not true) or `reason` (blank, too long); 404; 409 `attempt_not_abandonable` (its detail says why: the state, money captured and registered, a payment Vipps still holds, one handed back to the worker, or Vipps unreadable while money may have moved); 502 `provider_failed`, Vipps could not be read ([Abandon](#abandon)) |
| `POST /{id}/hold` | `invoices:payments` | 400 on `note`; 404; 409 `credit_note_no_reminders`, `invoice_draft`; then under the lock 409 `invoice_on_hold` |
| `POST /{id}/hold/lift` | `invoices:payments` | 400 on `chargesAllowed` (absent or not a boolean) or `note`; 404; 409 `invoice_not_on_hold` |
| `POST /{id}/collection` | `invoices:payments` | 400 on `handedOn` (missing or after today), `agency`, `agencyReference` or `note`; 404; 409 `credit_note_no_reminders`, `invoice_draft`; 400 on `handedOn` before the issue date; then under the lock 409 `invoice_settled`, `invoice_handed_off`, `invoice_not_delivered` (unless `acknowledgeNotDelivered`) |
| `POST /{id}/collection/withdraw` | `invoices:payments` | 400 on `withdrawnOn` (missing or after today) or `reason`; 404; 409 `invoice_not_handed_off`; 400 on `withdrawnOn` before the hand-off's `handedOn` |
| `POST /{id}/send` | `invoices:issue` | 429 `rate_limited`; 503 `mail_unavailable`; 400 on `message` (past 2,000 characters, or a control character); 404; 409 `invoice_draft`, `customer_anonymised`; 400 on `recipient`; 409 `no_invoice_email`; 503 `storage_unavailable` (the PDF or the logo); 500 a directory that fails, a missing or altered stored object or logo, a render that fails, or a sent mail whose row could not be written; 502 `mail_failed` |
| `POST /{id}/send-ehf` | `invoices:issue` | 429 `rate_limited`; 503 `ehf_unavailable`; 404; 409 `invoice_draft`, `customer_anonymised`, `no_peppol_id`, `buyer_reference_missing`, `ehf_already_sent`; 503 `storage_unavailable`; 500 a missing or altered stored PDF, a render that fails or breaks an invariant; 409 `ehf_invalid` (with `rules`); 502 `peppol_lookup_failed`; 409 `peppol_not_receivable` (with `peppolRegistered`, `peppolCanReceive`); 500 a missing or altered reused UBL; 503 `storage_unavailable`; then under the lock 409 `customer_anonymised`, 503 `ehf_unavailable` when the credentials vanished, 409 `ehf_already_sent` |
| `POST /{id}/transmissions/{transmissionId}/cancel` | `invoices:issue` | 404 the document, or a transmission not its own; 409 `transmission_not_cancellable` |
| `POST /{id}/transmissions/{transmissionId}/resolve` | `invoices:issue` | 400 on `outcome` (not `delivered` or `failed`) or `note` (empty, over 500); 404 the document, or a transmission not its own; 409 `transmission_not_resolvable` |
| `GET /{id}/transmissions/{transmissionId}/ubl` | | 404 the document, or a transmission not its own; 500 a missing or altered stored UBL; 503 `storage_unavailable` |
| `POST /bank-files` | `invoices:payments` | 400 on `file` (the part, the format, the file's own rules); 409 `bank_account_unknown`, `bank_file_duplicate` (with `bankFileId`, `uploadedAt`, `uploadedBy`); 503 `storage_unavailable`; then under the accounts' lock 409 `bank_import_format_mismatch`, `bank_file_duplicate` |
| `GET /bank-files` | `invoices:payments` | 400 paging |
| `GET /bank-files/{id}` | `invoices:payments` | 404 |
| `POST /bank-files/{id}/match` | `invoices:payments` | 404 |
| `GET /bank-transactions` | `invoices:payments` | 400 paging, an unknown `status` or `reason`, `from` after `to` |
| `POST /bank-transactions/{id}/apply` | `invoices:payments` | 400 on `allocations`, `allocations[n].invoiceId`, `allocations[n].amount`, `allocations[n].chargesAmount` or `note`; 404; 409 `bank_transaction_not_open`, `bank_transaction_not_applicable`; then under the locks `bank_transaction_reversed`, `allocation_not_an_invoice`, `payment_exceeds_open` (with `invoiceId`, `openAmount`), `charge_payment_exceeds_outstanding` (with `chargesOutstanding`), `paid_before_issue`, `allocation_exceeds_transaction` |
| `POST /bank-transactions/{id}/dismiss` | `invoices:payments` | 400 on `note`; 404; 409 `bank_transaction_not_open`, `bank_transaction_not_applicable` |
| `POST /bank-transactions/{id}/keep-as-credit` | `invoices:payments` | 400 on `invoiceId` or `note`; 404; 409 `bank_transaction_not_open`, `bank_transaction_not_applicable`; then under the locks `bank_transaction_reversed`, `allocation_not_an_invoice`, `paid_before_issue`, `allocation_exceeds_transaction` |
| `POST /bank-transactions/{id}/handle-reversal` | `invoices:payments` | 400 on `removePayments`, `removePayments[n].paymentId`, `reverseCredits`, `reverseCredits[n].creditId`, `noPayment` or `note`; 404; 409 `bank_transaction_not_open`, `bank_transaction_not_applicable`, `reversal_payment_required`; then under the locks 404 a payment not its invoice's or a credit not a line's overpayment, 409 `payment_removed`, `credit_exceeds_balance` |
| `POST /bank-transactions/{id}/confirm-duplicate` | `invoices:payments` | 400 on `note`; 404; 409 `bank_transaction_not_open`, `bank_transaction_not_applicable` |
| `POST /bank-transactions/{id}/treat-as-distinct` | `invoices:payments` | 404; 409 `bank_transaction_not_applicable`, `bank_transaction_not_open`; then under the lock `bank_transaction_reversed` |
| `POST /bank-transactions/{id}/reopen` | `invoices:payments` | 404; 409 `bank_transaction_not_applicable`, `bank_transaction_applied`, `bank_transaction_reversed` |
| `GET /bank-accounts` | `invoices:payments` | |
| `PUT /bank-accounts/{account}/format` | `invoices:manage` | 400 on `format`; 404 an account never imported; 409 `bank_feed_enabled` |
| `GET /bank-feed` | | |
| `PUT /bank-feed` | `invoices:manage`; 10 per client per 10 minutes | 400 on `provider`, `apiKey`; 409 `bank_feed_disabled`; 422 `bank_feed_credential_rejected`; 503 `bank_feed_unavailable` |
| `DELETE /bank-feed` | `invoices:manage` | |
| `GET /bank-feed/accounts` | `invoices:manage`; 60 per client per 10 minutes | 409 `bank_feed_disabled`, `bank_feed_not_connected`; 422 `bank_feed_credential_rejected`; 503 `bank_feed_unavailable` |
| `PUT /bank-feed/accounts/{account}` | `invoices:manage`; 60 per client per 10 minutes | 400 on `account`, `startDay`; 404 switching off an account never switched on; 409 `bank_feed_not_connected`, `bank_feed_disabled`, `bank_feed_account_not_offered`, `bank_account_unknown`, `bank_feed_key_changed`; 422 `bank_feed_credential_rejected`; 503 `bank_feed_unavailable` |
| `GET /journal` | | 400 `from` or `to` missing or not a calendar date, `from` after `to`, paging |
| `GET /export.csv` | | 400 `from` or `to` missing or not a calendar date, `from` after `to`, more than 5000 rows |
| `GET /vipps-payments` | | 400 `date` missing or not a calendar date |
| `GET /vipps-payments.csv` | | 400 `date` missing or not a calendar date |
| `POST /vipps-payments/reconciliations` | `invoices:payments` | 400 on `day` or `note`; 409 `day_not_over`, `day_already_reconciled` |
| `GET /collection-export.csv` | `invoices:payments` | 400 neither or both of `handedFrom`/`handedTo` and `invoiceId`, one date alone, `handedFrom` after `handedTo`, more than 500 `invoiceId`s or one that is not an issued invoice, more than 500 rows |
| `GET /stats/attention` | | none: the items for `invoices:payments` are left out for a caller without it |
| `GET /stats/summary` | | 400 `from` after `to` |

## What comes next

**Phase 6 is under way**
([design](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-11-17-invoices-phase6-design.md),
[plan](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/plans/2026-11-17-invoices-phase6-plan.md)).
Delivery A, branding, is done: the seller's logo and phone on the PDF and the reminder
letters, an HTML mail with the logo inline, and a personal message on a send
([The logo and the phone](#the-logo-and-the-phone), [Sending a document](#sending-a-document)),
on migration `00193_invoices_branding.sql`. Delivery B-1, the customer's credit, is done:
an overpayment kept as credit by hand or from the queue, a credit note's surplus moved to
the customer, credit applied and refunded, the NOK each payment brought, and the credit
facts a ledger posts ([Customer credit](#customer-credit)), on migration
`00197_invoices_credit.sql` (Accounting's side `00198_accounting_customer_credit.sql`).
Delivery B-2 is done too: one bank line matched across several invoices by the references
it names ([The automatic split](#the-automatic-split)) and small differences rounded off
under a tolerance ([Small differences](#small-differences)), on migration
`00200_invoices_split.sql`. Delivery C is done too: documents and payments in a foreign
currency at Norges Bank's rates ([Foreign currency](#foreign-currency)), on migration
`00203_invoices_currency.sql`. Delivery D, eFaktura and AvtaleGiro through Mastercard
Payment Services, is built and ships switched off
([Sending as eFaktura](#sending-as-efaktura)), on migration `00201_invoices_efaktura.sql`
and Customers' `00202_customers_date_of_birth.sql`; it goes live when Vantigo's
submitter agreement is in place and the operator turns it on. eFaktura and AvtaleGiro
are NOK only. Delivery E-1, send all, is done: a selection on the list or a billing run's
documents sent in one go, each by its customer's channel, by the `invoices-send` worker
([Send all](#send-all)), on migration `00205_invoices_send_jobs.sql`; scheduled billing
runs (design §13) are unblocked by it. Delivery E-2 is done: [the 2028 buyer rule](#the-2028-buyer-rule) with the buyer's
MVA suffix, and [the credit limit's warning](#the-credit-limits-warning), with the
attention item `invoiceUndelivered`, on Customers' migration
`00207_customers_credit_limit_bookkeeping.sql` and `00208_invoices_buyer_vat_registered.sql`.
Orders' NOK equivalent in its analysis through `contracts.ExchangeRates`, a charge
payment in currency, a currency bank account and unrealised revaluation at year-end are
later.

**Phase 5 is complete.** Its delivery D
([plan](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/plans/2026-10-27-invoices-energy.md))
invoices consumption one customer at a time through the **From consumption** wizard
([Invoicing consumption](#invoicing-consumption)), on migration
`00078_invoices_energy.sql`; delivery E
([plan](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/plans/2026-10-27-invoices-billing-runs.md))
added **billing runs** — every customer with consumption due through a date, or the
ones named, drafted and, when asked, issued by the `invoices-billing` worker in the
wizard's and the issue's own code paths, split by metering point, with the **Billing
runs** pages ([Billing runs](#billing-runs)) — on migration
`00079_invoices_billing_runs.sql`; `module.Workers` resolves the `Projects`,
`Billable*` and `Consumption` slots for it. Left out of the phase on purpose (design
D12): sending a run's documents in one go ("send all"), a run on a schedule, advance
invoicing and a-konto for energy, gjennomfakturering, strømstøtte and Norgespris, a
line's own period in EHF, a VAT code per component, a reason per line within one VAT
summary row, and eFaktura and AvtaleGiro.

**Phase 4 is complete.** Its second pull request, 4C
([design](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-10-06-invoices-payments-reminders-design.md),
D13–D19), built the payments port and its Vipps MobilePay adapter, the public host and
pay links, the public pay page, payment attempts and the `invoices-payments` worker
that reserves, captures and registers them, abandon and the refund watch, the quick
invoice, and on-site payment as a kontantfaktura with the day's list and its
reconciliation — on migration `00046_invoices_payments_port.sql`. **Webhooks are not
supported yet**: the integration polls, and the public host's allowlist names no
webhook path (design open question 1; [Vipps payments](#vipps-payments)).

Phase 4's first pull request built receiving payments from the bank — OCR giro and
camt.054 files matched on KID, the exception queue — and chasing them: collection
rates, the reminder settings and a customer's policy, the rules engine, charges kept
apart from the principal, reminder runs, the letters by e-mail and on paper, holds and
the hand-off to collection, the overdue list and attention. **Not phase 4** (design
D20), though the earlier roadmap named some of them: overpayment set off against the
next invoice, customer credit balances and refunds as a flow — an overpayment is
refused or queued, a refund due is only shown as a figure and an attention item, and
a refund made outside Vantigo is recorded by removing the registration with a reason —
and rounding off small differences.

Left out of phase 4 on purpose (design D20): an export of payments or charges for the
accountant; bank APIs and direct file delivery; camt.053 and the reconciliation of
movements that are not customers' payments; the Vipps Report API and settlement
reconciliation (a payout is dismissed as `vipps_payout`); MobilePay markets, other
providers, cards, push messages and long-living payments; the creditor's own
betalingsoppfordring (inkassoloven § 10); the § 19 regulation's egeninkasso fees; an
agreed B2B interest rate; interest on fees; the chapter 2 cost caps; letters as EHF or
eFaktura, and SMS; a letter for charges alone; an agency API and an automatic hand-off;
a group-level reminder policy; the B2B 60-day term check; several KID lengths on one
agreement; a holiday calendar of the installation's own; automatic webhook
re-registration; a "paid" stamp or receipt on the PDF; and anything of a kassasystem —
counter sales, receipts, X and Z reports.

Left out of phase 3 on purpose (design D13, D16):

- **The 2028 buyer org-number rule** — since delivered by phase 6's E-2 ([the 2028
  buyer rule](#the-2028-buyer-rule)). From 2028-01-01 bokføringsforskriften § 5-1-2,
  as amended by FOR-2026-09-29-1933, reads "Ved salg til bokføringspliktig kjøper skal kjøpers
  organisasjonsnummer alltid angis", where the issue's `buyer_incomplete` still accepts
  a complete address or an organisation number. The customers directory knows no
  "bokføringspliktig" fact to tell such a buyer apart, so the rule is in the invoices
  backlog.
- **Utlegg.** A cost paid on the customer's behalf and passed on outside the VAT base
  (merverdiavgiftsloven § 4-1 (2) a) is not supported: every re-billed cost is a sale at
  the chosen code, and no line text says "utlegg" ([VAT codes for
  work](#vat-codes-for-work)).
- **Several attachments.** The timesheet is part of the one PDF; a separate timesheet
  file or forwarded receipts would be further EHF attachments, waiting on whether
  Storecove's regeneration keeps even the one (below).
- **Construction's § 8-1-2a** progress rules, ten-year timelists and retention money.
- Also: `PrepaidAmount` and the VAT-free payment request; a line's own invoice period
  and accounting cost, BT-12, BT-18 and BT-128; mixed-currency invoices; a product's or
  billing line's own VAT default; adding work to a credit note; and a permission of its
  own for invoicing work.

Open in phase 2: whether the PDF embedded in the submitted UBL survives Storecove's
regeneration is unproven until the tagged sandbox test (`go test -tags storecove
./internal/invoices/accesspoint/`) has run against Storecove with a sandbox key; and the
Peppol artefacts are pinned at `v3.0.20`, with 3.0.21 adopted — a pin bump, the goldens
re-validated — the day OpenPEPPOL tags it.

Left out of phase 2 on purpose: receiving e-invoices (2030; another module), the Peppol
Invoice Response and status beyond the four states, Storecove's push webhooks, a second
provider, running as one's own access point, eFaktura and AvtaleGiro, several KID
lengths on one agreement and a KID per customer, a unit-code column or picker, foreign
currency in the EHF, VAT category K, Schematron at runtime, resending a `delivered`
document, sending a draft, bulk sending, the document-level allowance and the corrected
invoice (type 384).

Left out of 1B on purpose: editing a payment (remove it and register it again), a
payment in another currency than the document's, a payment against a credit note, one
payment allocated across several invoices, an idempotency key, HTML mail, a logo, an
editable template or a personal message in the mail, sending through an outbox or a
worker, honouring `communications.suppressions`, bulk sending, a "paid" stamp on the PDF
(the PDF is immutable), timeseries and attention stats (attention came in phase 4), per-currency stats, a public-body
fact on the directory, user display names on payments and deliveries (ids only), and a
purge of anything.

## Events

Five events go onto the [domain-events outbox](/en/contributing/platform-packages/#the-domain-events-outbox): two for the
[virtual employees](/en/reference/agents/) (design V30), and two that wake a ledger's reader of
[`contracts.SalesJournal`](#what-invoices-reports-to-other-modules) (accounting design A12) — the contract is the source, the
event only makes the reader prompt — and `invoices.customer_credit.changed`, which wakes the same reader for the customer's credit. A charge payment, and its removal, wakes no reader: it has no event, and its facts are read
on the reader's next pass. A payload carries ids, numbers, amounts and dates and never personal
data: no buyer name, address or e-mail, and none of a payment's free text (`reference`, `note`).

| Event (v1) | When | Payload |
| --- | --- | --- |
| `invoices.invoice.overdue` | An issued invoice's state became overdue (`invoices.document_state` on the business day, the overdue list's and the stats'). Published **once for each invoice** | `invoiceId`, `number`, `customerId`, `dueDate`, `day`, `currency`, `grossTotal` |
| `invoices.payment.received` | A payment is registered against an invoice, by a person, a matched or applied bank line, or a Vipps capture. Its removal is `invoices.payment.removed` | `paymentId`, `invoiceId`, `number`, `customerId`, `amount`, `currency`, `amountNok` (the NOK it brought; added in v1, being additive), `paidOn`, `source` (`manual`, `ocr`, `camt054`, `vipps`), `registeredAt` |
| `invoices.payment.removed` | A payment registration is removed, by a person or as a reversal the bank reported. Published **once for each payment** | `paymentId`, `invoiceId`, `number`, `customerId`, `amount`, `currency`, `paidOn`, `source`, `removedAt` (the moment; its business day is the removal fact's day) |
| `invoices.customer_credit.changed` | A movement of a customer's credit is written, by any path, or a merge moved a balance — one for each of its two customers ([Customer credit](#customer-credit)) | `customerId`, `currency`, `balance` (after it) |
| `invoices.document.issued` | An invoice or a credit note is issued, by any path | `documentId`, `number`, `kind` (`invoice`, `credit_note`), `customerId`, `issueDate`, `grossTotal` (positive on a credit note too), `currency` |
| `invoices.efaktura.transmission_changed` | An eFaktura transmission is queued or moves (submitted, delivered, failed, unconfirmed), by the send or the `invoices-efaktura` worker, on the transaction that moved it | `transmissionId`, `invoiceId`, `status`, `paymentType` (`efaktura`, `both`) |
| `invoices.avtalegiro.claim_changed` | An AvtaleGiro claim is made or moves (accepted, rejected, cancel_requested by a credit note's issue, cancelled, back to accepted when a cancellation is refused) | `claimId`, `invoiceId`, `status`, `amount`, `dueDate` |
| `invoices.send_job.finished` | The `invoices-send` worker ended one document of a Send all, on the transaction that wrote the outcome ([Send all](#send-all)) | `jobId`, `batchId`, `invoiceId`, `channel` (`email`, `ehf`, `efaktura`, `print`, or empty when none was tried), `state` (`sent`, `handed_over`, `awaiting_print`, `skipped`, `failed`, `uncertain`), `code` (empty when none) |

**`invoices-overdue-events`** (every 15 minutes) selects the issued invoices that are overdue on the business day and not yet
in `invoices.overdue_announced`, `FOR UPDATE OF` the invoice row with `SKIP LOCKED` so replicas share the work, and for each writes
its row in `overdue_announced` and publishes the event in the same transaction, up to 200 a pass. **`payment.received`** is published
by a trigger on `invoices.payments` (`tr_payments_received`, migration 00150), because four write paths register payments, two of
them without the transaction in hand; every one holds the invoice `FOR UPDATE` and the event commits with the payment or not at all.
**`payment.removed`** is published the same way, by `tr_payments_removed` (migration 00180), an `AFTER UPDATE` trigger whose
condition is `removed_at` going from null to a value; two paths remove a payment, each holding the invoice `FOR UPDATE`, and no
reason or note goes into the payload. **`document.issued`** is published from Go by the issue itself (`issueLocked`), on its
transaction and under the document's lock, as the last write before the pay link: every path that issues runs it, and a refused
issue publishes nothing. The aggregate of the two payment events is the payment, and of `document.issued` the document. Any insert into `invoices.payments` publishes, whichever path made it: the trigger cannot know the path. The overdue worker announces only an invoice that fell due in the last seven days, and migration 00150 marks the invoices already past due when it runs as announced, so a backlog of old invoices does not wake every follow-up at once.

## Agents and the customer scope

An agent (a virtual employee) reads invoices through the same API, and the operations dispatcher ties each
call to the customer of its run ([module boundaries rule 18](/en/contributing/module-boundaries/)).
Two operations declare `x-vantigo-customer-scope`:

| Operation | Scope |
| --- | --- |
| `GET /invoices` (the list) | `param: customerId`: the query filter is the run's customer, filled in when left out and refused when it names another |
| `GET /invoices/{id}` (one invoice) | `resource: customerId`: the answer is dropped, as a `customer_scope` error, when the invoice's customer is not the run's |

A run with no customer reads neither. No other operation declares a scope, so none can be allowed to an
agent's role.

## Assistant tour targets

The Assistant can point at these controls in a guided tour ([the registry](/en/reference/assistant/#guided-tours)). The package registers them in `apps/invoices/frontend/src/assist-targets.json`, exports them as `assistTargets` (`@vantigo/invoices-ui/assist-targets`) and marks each control with `data-assist="<key>"`; a test of the package fails when a key has no marker or a marker has no key. A route with `{…}` is a record's screen.

| Key | Route | Control |
| --- | --- | --- |
| `invoices.invoices.new` | `/invoices` | New invoice |
| `invoices.invoices.customer` | `/invoices` | Customer |
| `invoices.invoices.create-draft` | `/invoices` | Create the draft |
| `invoices.invoice.add-line` | `/invoices/{invoiceId}` | Add a line |
| `invoices.invoice.save` | `/invoices/{invoiceId}` | Save |
| `invoices.invoice.issue` | `/invoices/{invoiceId}` | Issue |
| `invoices.settings.logo` | `/invoices/settings` | Upload logo |
| `invoices.send.message` | `/invoices/{invoiceId}` | Message (the Send dialog) |
| `invoices.send.efaktura` | `/invoices/{invoiceId}` | Send as eFaktura |
| `invoices.settings.efaktura` | `/invoices/settings` | eFaktura and AvtaleGiro |
| `invoices.avtalegiro.mandates` | `/invoices/settings` | AvtaleGiro agreements without a customer |
| `invoices.settings.tolerance` | `/invoices/settings` | Rounding tolerance |
| `invoices.invoice.credit` | `/invoices/{invoiceId}` | Use credit |
| `invoices.queue.keep-as-credit` | `/invoices/payments` | Keep the rest as credit |
| `invoices.customer.credit` | `/customers/{customerId}` | Customer credit |
| `invoices.settings.currencies` | `/invoices/settings` | Currencies besides NOK |
| `invoices.invoice.currency` | `/invoices/{invoiceId}` | Currency |
| `invoices.invoice.rate` | `/invoices/{invoiceId}` | Use another rate |
| `invoices.payment.amount-nok` | `/invoices/{invoiceId}` | Received in NOK (the Register payment dialog) |
| `invoices.invoices.select` | `/invoices` | Choose documents (the list's checkboxes) |
| `invoices.invoices.send-all` | `/invoices` | Send all (the selection bar) |
| `invoices.billing-run.send-all` | `/invoices/billing-runs/{runId}` | Send all (a finished run) |
| `invoices.send-batch.print` | `/invoices/send-batches/{batchId}` | Download for printing |

## API keys

The public pay page's operations (`postInvoicesPayRead`, `postInvoicesPayAttempts`,
`getInvoicesPayAttemptsByReference`) are `x-vantigo-api: never`: they answer the customer
who holds the page's token, not an application. So are the settings that decide where money
goes or who sends for the business — the seller's settings with its bank account
(`putInvoicesSettings`), Vipps, the access point, the eFaktura and AvtaleGiro provider
(`putInvoicesSettingsConsumerProvider`, which names the creditor account), the bank feed and
its accounts, a bank account's file format, and the exchange rates' writes
(`putInvoicesExchangeRatesByCurrencyByDay`, `deleteInvoicesExchangeRatesByCurrencyByDay`,
`postInvoicesExchangeRatesFetch`), which set what a document in currency is booked at — so
a leaked key can never redirect a payment or move a rate. Reading the rates
(`getInvoicesExchangeRates`) stays callable. See [integration
users](/en/admin/authentication/#integration-users), and the marks' rules in [module
boundaries](/en/contributing/module-boundaries/#the-rules).
