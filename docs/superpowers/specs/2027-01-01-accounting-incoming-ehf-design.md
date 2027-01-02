# Accounting — incoming EHF supplier invoices (phase 2, first part)

Revision 1, 2027-01-01. Status: **approved by the owner on 2027-01-02, with every
recommended answer of §16.** Decisions are numbered E*n*. The implementation plan is
`docs/superpowers/plans/2027-01-01-accounting-incoming-ehf-plan.md`. Abbreviations: `srv/`
is `apps/server/internal/`, `mig/` is `srv/db/migrations/`. BT-*n* and BG-*n* are the
business terms of Peppol BIS Billing 3.0.

## 1. Purpose

A supplier sends an invoice as EHF. It arrives in Accounting with nobody retyping it,
becomes a draft supplier invoice, is matched to the purchase order it bills where that is
certain, and a person checks it and posts it. **Nothing posts itself and nothing is paid
by this feature.**

### 1.1 The duty

| From | What | Source |
| --- | --- | --- |
| 2027-01-01 | A business with a bookkeeping duty **sends** e-invoices to others with one. In practice this applies when the buyer is registered as a receiver (ELMA or a similar SMP). A PDF may be used only when the buyer is not registered. | [Skatteetaten, the duty](https://www.skatteetaten.no/bedrift-og-organisasjon/starte-og-drive/rutiner-regnskap-og-kassasystem/pliktig-efaktura/) |
| 2027 to 2029 | Other structured formats (EDIFACT, E2B) are allowed when the parties agree. | same |
| 2028-01-01 | The buyer's organisation number is always on the sales document. | same |
| 2030-01-01 | A business must be able to **receive** e-invoices, and keep its books in an electronic accounting system. | same, and [Skatteetaten, the regulations](https://www.skatteetaten.no/en/rettskilder/type/uttalelser/uttalelser/forskrifter-til-lovendringer-om-digital-bokforing-og-e-fakturering/) |

Two consequences:

- **Receiving is not a legal duty until 2030.** The reason to build it first is
  commercial: once a customer registers as a receiver, its Norwegian suppliers must send
  EHF, and its invoices stop coming as PDFs. A receiver without working software loses
  invoices.
- The repository's research of 2026-10-03 calls the format regulation *pending*. It was
  laid down on 2026-09-29: EHF Billing, Peppol BIS Billing, and the two self-billing
  formats, each 3.0 or later.

## 2. What exists today

Read from the code on 2027-01-01.

- **The access point.** `srv/invoices/accesspoint` is a port with **one adapter,
  Storecove**: `Submit`, `NextEvent`, `AckEvent`, `Evidence`, `Verify`. It has no way to
  receive. The key is sealed in `invoices.access_point_credentials`, one row, under the
  secrets purpose `invoices/access-point-credential`.
- **The event queue.** Status is polled from Storecove's queue by the worker
  `invoices-ehf-events`, never pushed. The queue belongs to the whole account. The worker
  reads it only while a transmission awaits an outcome (`AnyAwaitingEvents`) and
  **acknowledges every event it reads**, those it does not understand included (§3).
- **Supplier invoices.** `accounting.supplier_invoices` with `draft`, `posted` and
  `reversed`; lines with an account (required), a tax code, an amount net or gross; files
  in the object store. Post needs a file and lines whose gross equals the total to the
  øre. The same supplier, kind and number twice is refused
  (`ux_supplier_invoices_number`). A payment is registered by hand after the bank took it.
- **Suppliers.** Unique by country and organisation number; one bank account (11 digits)
  and one IBAN, written only with `accounting:post`; a default account and tax code.
- **The match is built** (the roadmap still calls delivery D *next*). Purchasing suggests
  orders from the digit runs in the invoice's `reference`, and a person allocates lines.
  Differences are warnings; posting is never held.
- **`contracts.SupplierInvoices.CreateDraft`** lets another module make a draft, and
  requires a named person.

Where the specs differ from this, the code is followed:

| Spec or roadmap | The code |
| --- | --- |
| "The access point port gains receiving" (accounting §12) is the whole of the work | The port is the small part. The queue, the key and the account are Invoices', and the queue is emptied by Invoices |
| An inbound EHF's order number lands in `reference` "and the match needs no change" (purchasing P36) | True for the *suggestion*. **Match all received** pairs invoice lines with order lines by position, whatever they say. That suits a draft made from the order, and is wrong for a supplier's own lines (E21) |
| Accounting computes VAT per line | An EHF computes it per VAT category, so the two can differ by some øre and Post refuses the invoice (E14) |

## 3. A fault that exists now, and should be fixed first

An installation that has followed `admin/e-invoicing.md` has created a legal entity at
Storecove and given it its Peppol identifier, step 1.2. By Storecove's API document a
legal entity *advertises* the document type `invoice` by default, which is what makes it a
**receiver**. If so:

1. suppliers' systems see a registered receiver, and from today must send EHF to it;
2. Storecove puts a notice of each received document on the account's queue;
3. `invoices-ehf-events` reads the notice while waiting for an outgoing invoice's outcome,
   does not recognise it, logs nothing and deletes it.

The customer would never learn that the invoice came. Point 3 is certain from the code.
Points 1 and 2 are read from Storecove's documentation and are **not verified** against an
account (§17).

**E1 — The fix is its own small pull request, ahead of everything else** and independent
of this design's approval: the worker stores a received document's notice before it
acknowledges it (E4), and logs a warning. The administration page says that the
identifier may make the company a receiver, and how to check.

## 4. Where the code lives

- **E2 — The port moves to the platform, as the roadmap assumes.** `srv/accesspoint` holds
  the interface and its values, `srv/accesspoint/storecove` the adapter, and
  `…/storecove/storecovetest` its fake: the shape of `bankfeed`, `bankfeed/folio` and
  `foliotest`. Module-boundaries rule 1 forbids Accounting to import
  `invoices/accesspoint`, and rule 2 forbids `contracts` to. A package of interfaces,
  values and adapters with no SQL is exactly what rule 1 allows on the platform.
- **E3 — The move alone is not enough, so Invoices stays the owner of the connection.**
  There is one key, one legal entity and one queue for both directions. Two modules
  emptying one queue would delete each other's events, and a module may not read
  another's tables (rule 4). So:
  - Invoices keeps the credentials and remains the **only** reader of the queue;
  - it fills a new read-only slot, `contracts.ReceivedDocuments`, which Accounting's
    worker reads. This is the bank feed's pattern (`contracts.BankFeed`).

```go
type ReceivedDocuments interface {
    // Status: connected, refused, receiving switched on. No call to the provider.
    Status(ctx context.Context) (ReceivedDocumentsStatus, error)
    // After answers the notices with an id above cursor, in id order. No call out.
    After(ctx context.Context, cursor int64, limit int) ([]ReceivedNotice, error)
    // Fetch asks the provider for the document, as the sender sent it.
    Fetch(ctx context.Context, noticeID int64) (ReceivedDocument, error)
}
```

  Accounting already requires Invoices, so no new module dependency appears. The slot is
  read-only: Accounting keeps its own cursor and writes nothing of Invoices'. It is nil
  when Invoices is off or `INVOICES_EHF_ENABLED=0`.

Alternatives set aside: a second credential in Accounting (two readers of one queue); a new
*e-documents* module owning both directions (clean, but it moves a working sender for no
gain today); Invoices storing the supplier's invoices itself (purchases are Accounting's).

## 5. Receiving

- **E4 — Notices** (amended 2027-01-02, after the review of PR 1). Table
  `invoices.received_documents`: `id`, `provider`, `event_id`, `kind`, `provider_ref` (empty
  when the notice names no document), `legal_entity_id`, `received_at`, `raw_notice`. Unique
  on `(provider, event_id)` only, with a plain index on the reference: two different notices
  may name one document, and a unique reference would lose the second. The raw event is always
  kept, and whole; only the adapter's read limit of 20 MiB bounds it. `legal_entity_id` is the
  entity configured here when the notice was read, and no evidence of whom the document was
  for (E10). The worker **inserts first and acknowledges after the commit**. A repeat of an
  event is a no-op. A failed insert is not
  acknowledged, and is read again.
- **E5 — Poll, not push.** Storecove is the only provider in the code, and both modes
  exist there. Polling needs no public address (many installations have none), no webhook
  authentication, and is what the sender already does. A webhook is a later option behind
  the same port. A second provider maps its own listing to `NextEvent` and `Received`.
- **E6 — The port gains** `Kind` (`submission`, `received`, `other`) and `DocumentRef` on
  `Event`, and `Received(ctx, ref) (ReceivedDocument, error)`. By the public copy of
  Storecove's API document the call is `GET purchase_invoices/{guid}/original`, which
  answers JSON with the document in Base64. `received_documents/{guid}/…` is marked there
  as experimental and for orders only. The sandbox decides (§17). Redirects stay refused
  and the key goes only to the operator's host.
- **E7 — A switch.** **Receive e-invoices** on the access-point card, `receive_enabled`,
  default **off**, `invoices:manage`. On, the queue is read every 30 seconds whether or not
  something outgoing waits. Off, a notice that is met is still stored (E1). The card also
  asks the Peppol registry, through `srv/peppol`, whether the company is registered for
  invoices and credit notes, and shows the answer: *Registered*, *Registered, but
  receiving is off here* (a warning), or *Not registered*.
- **E8 — Accounting's worker, `accounting.received`,** every minute:
  1. copies new notices into its own rows (`waiting`) and moves its cursor, in one short
     transaction;
  2. claims one due row at a time under a lease, fetches it with no transaction open;
  3. writes the original to the object store, then stores hash, parsed fields, lines and
     state in one transaction under the claim;
  4. tries to make the draft (§8).

  One document that cannot be fetched never holds up the next.

| What happens | What is done |
| --- | --- |
| Network error, timeout, 5xx, object store down | retried after 1 minute, doubled, at most 6 hours, without end; shown as *Waiting* with its age |
| 429 | waits as long as the provider asks; not counted |
| 401, 403 | waits an hour; Invoices' flag *the access point refused the key* is set |
| 404 | retried for 7 days, then *Could not be fetched*, for a person, with the provider's reference |
| Larger than the limit, unreadable or unsupported | not retried; *Needs you* with the reason; the original is kept whenever it was fetched |
| The process dies between steps | the lease runs out and the step is repeated; the unique keys make that harmless |

- **E9 — Upload.** A person can also upload an EHF file (XML) in the inbox. It takes the
  same path from step 3. It serves a file received by e-mail, an installation with no
  Storecove account, and our own testing.

### 5.1 Authenticity

- The document is fetched from the provider over TLS with our key, at an address only the
  operator can set. There is no inbound endpoint to forge a call to.
- Peppol vouches for the **access points**. It does not vouch that an invoice is owed, nor
  that the account in it is the supplier's. **Every field of an EHF is an unchecked claim
  by a stranger**, and the screens treat it so.
- **E10 — The recipient must be us.** The legal entity must be the configured one, read from
  the raw notice and not from the row's `legal_entity_id`, which only says what was configured;
  and the buyer's organisation number (BT-47, or the endpoint BT-49) the seller record's.
  Otherwise the state is *Needs you* with `wrong_recipient`, and no draft is made.

### 5.2 Duplicates

Three levels, none of which discards anything silently:

1. the same provider reference: one received invoice, however many notices name it (E4);
2. the same bytes, by SHA-256: `duplicate_file`, linked to the first;
3. the same supplier, kind and number on an invoice not reversed: `duplicate_invoice`,
   linked to it. Typically somebody typed it in from a PDF. The person either discards the
   EHF or **attaches it to that draft**. If that invoice is posted already, the original and
   its files are attached to its voucher, which takes attachments after posting today.

## 6. Keeping the original

- **E11 — The XML is stored byte for byte** at `accounting/received/<id>/<sha256>.xml`, is
  immutable, and is never deleted by the app, a discarded invoice's included. Deleting a
  draft returns its received invoice to the inbox and leaves the original:
  `ObjectKeyInUse` also asks `received_invoices`.
- Accounting material is kept five years after the end of the financial year, readable and
  printable (bokføringsloven § 13). The sources read do not say in terms that the XML must
  be kept unchanged; keeping it is the safe reading and costs little.
- A draft's files are the original XML and each embedded document (BG-24), so posting puts
  them on the voucher as today.
- **Embedded documents** are extracted when they are of the six types BIS allows (PDF, PNG,
  JPEG, CSV, XLSX, ODS) and their first bytes agree where the type has a signature. Others
  stay in the XML and are named on the page. At most 50 files and 20 MB decoded in all.
  They are served as today's files are: as downloads, `nosniff`, sandboxed.
- **A link in the invoice (BT-124) is never fetched**, and is shown as text, not as a link.
- Storecove re-creates documents it *sends*. Whether `original` is untouched on receipt
  must be verified (§17).

## 7. Reading the XML safely

**E12 — A pure package, `srv/accounting/ehfin`:** bytes in, a value or a typed refusal out;
no clock, network, database or files. It does not reuse `invoices/ehf` (another module's,
and written for our own trusted output), and follows `bankstmt/camt053.go`, which already
reads a stranger's XML.

| Threat | Rule |
| --- | --- |
| Entity expansion, external entities | Go's decoder fetches none; any `DOCTYPE` or other declaration is refused outright; `Strict` is on |
| Size | 20 MiB of XML; the provider's JSON answer at most 28 MiB, a limit for this call alone |
| Shape | depth 32, 500,000 elements, 64 attributes per element, 10,000 invoice lines; text outside attachments 64 KB per element |
| Encoding | UTF-8 only; control characters are removed from text that is shown |
| Numbers | exact decimals, never floats; no exponents; an amount at most 2 decimals, a quantity, price or rate as many as fit in 64 characters, since BIS sets no limit there; dates strict `YYYY-MM-DD` |
| Confusion by prefix | elements are matched by namespace, never by prefix |
| A parser that panics or hangs | a panic is recovered and recorded as *unreadable*; a 10-second deadline, which is no refusal: the caller retries, since a busy machine is not a fault in the document; fuzz-tested |
| Memory | at most 640 MiB allocated in all for one document, 192 MiB of it held |
| Hostile text | rendered by React as text; CSV goes through the existing formula guard; logs carry ids, never content |

Accepted: a UBL 2.1 `Invoice` or `CreditNote` with a BIS Billing 3.0 `CustomizationID`.
Self-billing and other formats are kept as `unsupported_document`. The full Schematron is
not run, since it needs Java here and the access points validate. Vantigo checks what it
relies on: the lines, allowances and charges make the total without VAT, and with the VAT
they make the total with it. Each VAT category's taxable amount is what belongs to it: less
than 1 apart for S, L and M, exact for the others (BR-S-08, BR-IG-08, BR-IP-08, BR-Z-08 and
so on). Its VAT is the taxable amount at its rate, less than 1 apart (BR-CO-17, BR-S-09), and
nothing for Z, E, AE, K, G and O. Each line's net is its quantity at its price per base
quantity, with its charges and allowances, within 0.02 (PEPPOL-EN16931-R120). If not:
`totals_do_not_add_up`, and no automatic draft. These are reported, never a refusal.

Known limits:

- Only the exact `CustomizationID` is read, so *forward billing* (grid rent on an energy
  invoice) is `unsupported_document`. Whether to read it is the owner's decision, later.
- The VAT category codes and the tax scheme are not checked by the reader. The mapping sends
  an unknown code, or a scheme other than VAT, to a person (the plan's PR 5).
- An element Vantigo does not read is held to the same limits as one it does, so a large one,
  such as a signature above 64 KB, refuses the whole document.

## 8. From EHF to draft

- **E13 — The inbox.** Every document is a row in **Received invoices**. A draft is made
  **automatically** when nothing is in doubt. Otherwise the row says *Needs you* and why,
  and a person clicks **Make draft** after filling in what is missing. The reasons are
  codes, and the screen translates them.

A draft needs a supplier, and an account on every line; both are `NOT NULL` today, and stay
so. That is why an unknown supplier's invoice waits in the inbox instead of being a draft
with holes in it.

### 8.1 The supplier

In order: the seller's organisation number (BT-30, scheme 0192); else the number in the VAT
number (BT-31, `NO…MVA`); else a Norwegian endpoint (BT-34); else an identifier a person has
linked before (`supplier_identifiers`, for foreign suppliers). **Never by name alone**: a
name only suggests.

- **Unknown:** `supplier_unknown`. **Create supplier** opens the form filled from the
  invoice and from Brønnøysund. The bank account is *not* filled in (E17).
- **Inactive or anonymised supplier, or identifiers that point to two suppliers:** a person.

### 8.2 Accounts, VAT and lines

- **Account:** the supplier's default, else `account_missing`, with the account of the
  supplier's last posted invoice suggested.
- **Lines:** one draft line per invoice line, with the line's net; document allowances and
  charges as lines of their own. Above 200 lines, a draft's most, they are summed per VAT
  category and rate. All the original lines stay on the received invoice.
- **Tax code:** the supplier's default when its rate agrees with the line, else:

| Category | Code |
| --- | --- |
| S at 25, 15, 12 or 11.11 % | 1, 11, 13, 12: the active input code with that rate on the invoice date |
| Z, E, O | 0 |
| AE, K, G, or S at any other rate | none is guessed: `tax_code_unclear` |
| S, with no VAT number for the seller | none is guessed: `seller_vat_missing`, since VAT charged by a business that is not registered is not deductible |

  Our own company not being VAT-registered: no code, and the line is entered with its VAT.
  Whether VAT is deductible (representation, cars) cannot be read from an invoice and stays
  the person's check.
- **E14 — The VAT on the invoice is the VAT that is posted.** Draft lines gain an optional
  `vat_amount`. The mapping spreads each category's stated VAT over its lines so the sum is
  exact. `computePurchaseLine` uses it when it is within one øre per line of its own figure,
  and the purchase rule's version becomes 2. Changing the line's amount, entry or code
  clears it. Without this, ordinary invoices would fail to post for an øre.
- **Rounding** (BT-114): its own line on the role account `rounding`, no code.
- **A late invoice:** Post uses the invoice date and refuses a locked period, as today. The
  page says so at once (`period_locked`), rather than at Post. Booking it on a later date is
  not part of this feature.
- **Already paid** (BT-113): the draft is the full invoice; a warning says what the supplier
  counts as paid.

### 8.3 Credit notes and negative invoices

- BIS makes a receiver support both forms. A `CreditNote`, or an `Invoice` with a negative
  total, becomes `credit_note` with the signs turned, and the other way round.
- The credited invoice is BT-25. If exactly one **posted** invoice of that supplier has the
  number, it is linked. None, several or a draft: a warning, and no link. The balance is
  judged at Post as today (`credit_note_exceeds_balance`).

### 8.4 Currency

The draft is in the invoice's currency. The rate is suggested from
`contracts.ExchangeRates`, Norges Bank's on the invoice date, which no module reads yet.
No rate there: `exchange_rate_missing`, and the person enters it.

### 8.5 KID

- BT-83 goes into `kid` when it is a valid KID: 2 to 25 digits, the last a MOD10 or MOD11
  check digit (`-` allowed for MOD11). Otherwise it is shown as *payment reference* and the
  draft carries a warning; a wrong KID is never stored as one.
- Several payment means: the first domestic credit transfer is used, and all are shown.
  Card and direct debit are shown as *already paid or drawn by the supplier*.

## 9. Bank accounts and fraud

A changed account number on an otherwise correct invoice is the classic fraud, and an EHF
makes it look official. Three rules:

- **E15 — The register is never changed by an invoice.** Not at arrival, not at draft, not
  at posting.
- **E16 — Every draft says how its account compares** (Norwegian numbers and NO IBANs are
  compared as the same account):

| `payee_status` | When | Shown |
| --- | --- | --- |
| `matches` | the register's account, or one confirmed before for this supplier | nothing |
| `unconfirmed` | any other account, a supplier with none registered, or a payee other than the seller (factoring, BG-10) | a red notice with both numbers: *Call the supplier on a number you already have. Do not use the one on the invoice.* |
| `confirmed` | a person confirmed it | who, when and how |
| `none` | the invoice names no account | nothing |

- **E17 — Confirming** is a separate act, `accounting:post`, with a required note on how it
  was checked. It is recorded in `supplier_confirmed_accounts`, append-only, and a tick may
  also update the register. Creating a supplier from an invoice does not confirm its account.
- **Posting is not blocked.** Booking a debt moves no money, and holding it would leave the
  books wrong. **The payment feature must refuse to pay an `unconfirmed` invoice**; the
  draft stores the payee's account, BIC and name so that it can. Until then, registering a
  payment shows the notice.

Other warnings: the seller's organisation is deleted or bankrupt in Brønnøysund, the
endpoint's organisation differs from the seller's, and a first invoice from a new supplier.

## 10. Matching to purchase orders

Purchasing owns the match, and Accounting does not learn about orders.

- **E18 — What Accounting passes on.** `contracts.SupplierInvoiceLine` gains an optional
  `Source`: quantity, UN/ECE unit, unit price, the seller's and the buyer's item numbers,
  GTIN and the order line reference (BT-129 to BT-132, BT-146, BT-155 to BT-157). Draft lines
  point at their received line (`received_line_id`), which the form sends back unchanged.
  The draft's `reference` is the order reference (BT-13), else the buyer reference (BT-10).
- **E19 — A proposal per line.** Purchasing finds the order by number among that supplier's
  sent orders, as today, and pairs lines by, in order: the order line reference, GTIN, our
  SKU, the supplier's item number, and last a unique line with the same quantity and net
  price. A pair stands only if it is unique both ways. Quantities are proposed only when the
  units agree.
- **E20 — The match is made automatically, as `provisional`, only when all of it is
  certain:** one order, every line paired by an identifier (not by price), same currency and
  unit, and nothing above what is received and not invoiced. Otherwise the panel shows the
  proposal and **Use the proposal**. A provisional match changes no stock and no books, can
  be undone, and is fixed at posting. Credit notes are never matched automatically.
- **E21 — Match all received** refuses an invoice whose lines have a `Source`, and points
  to the proposal.
- **Deviations** are warnings, as now: invoiced over received, over ordered, price differs,
  currency differs. New: `unit_differs`, `line_not_on_order`, and `order_not_found` when the
  invoice names an order number the supplier has no sent order for. Posting is not held.
- **How:** Accounting publishes `accounting.supplier_invoice.drafted.v1` (ids only) on the
  draft's transaction. Purchasing's handler queues the invoice in its own schema, and a
  worker reads the invoice and matches outside the delivery: rule 23's shape, as
  `purchasing.invoice-posted` has it.
- A match holds the line's position. When a draft's lines are changed after a match, a match
  whose position no longer carries the same received line is released and the panel says so.

## 11. Data model

Migrations take the next free numbers, which the coordinator assigns. All are additive, so
the previous release keeps working on the schema.

| Table | What |
| --- | --- |
| `invoices.received_documents` | the notices (E4) |
| `invoices.access_point_credentials` | `+ receive_enabled boolean DEFAULT false` |
| `accounting.received_cursor` | one row: the last notice copied |
| `accounting.received_invoices` | `id`; `source` (`peppol`, `upload`); `notice_id`, the first that named it; `provider_ref`, unique per provider where there is one; `state`; `reasons text[]`; `object_key`, `sha256`, `size_bytes`; the parsed header (kind, number, dates, currency, totals, seller, buyer, order and buyer reference, payment reference, payee account, BIC and name, credited number); `supplier_id`, `supplier_invoice_id`; attempts, next attempt, lease, last error; received, fetched and discarded (by, at, why); `revision` |
| `accounting.received_invoice_lines` | position, text, quantity, unit, price, net, VAT category and rate, item numbers, order line reference; also allowances and charges |
| `accounting.received_invoice_files` | the embedded documents: key, name, type, size, hash |
| `accounting.supplier_identifiers` | scheme and identifier → supplier, by whom, when |
| `accounting.supplier_confirmed_accounts` | supplier, account, payee name, note, by whom, when |
| `accounting.supplier_invoices` | `+ received_invoice_id, payee_account, payee_bic, payee_name, payee_status`, all nullable |
| `accounting.supplier_invoice_lines` | `+ vat_amount, received_line_id`, nullable |
| `purchasing.invoice_match_requests` | the queue of E20 |

**States of a received invoice:** `waiting` → `open` (needs a person) or `drafted`;
`open` → `drafted` or `discarded`; `drafted` → `open` when its draft is deleted;
`discarded` → `open` by **Restore**. *Posted* and *paid* are read from the supplier
invoice, never stored twice. Reverse and copy carries the new columns to the copy.

**Who made an automatic draft?** `created_by_user_id` is `NOT NULL`, and making it nullable
would break the previous release's reads. An automatic draft carries the zero UUID and its
`received_invoice_id`; the page says *Received by EHF*. Whoever posts is named as today.

**Room for what comes next.** A second person's approval is a table of its own beside
`draft` and needs no new state here. Payment files read `payee_*` and `kid`.

**Personal data.** A sole proprietor's received invoices join the supplier's export. Erasure
follows the supplier's: after the retention period, the received rows' names, contact fields
and text are blanked and the objects go to a deletion worker.

## 12. Permissions and API

No new permission keys.

| Operation (`/api/v1/accounting`) | Permission |
| --- | --- |
| `GET /received-invoices` (`state`, `supplierId`, paging), `GET /received-invoices/{id}` | `accounting:read` |
| `GET /received-invoices/{id}/original`, `GET …/files/{fileId}` | `accounting:read` |
| `POST /received-invoices` (upload; multipart, rate-limited) | `accounting:post` |
| `POST …/{id}/draft` (supplier, accounts, codes, rate, `rememberIdentifier`, `revision`) | `accounting:post` |
| `POST …/{id}/attach` (to an existing draft), `…/discard` (reason), `…/restore`, `…/retry` | `accounting:post` |
| `POST /supplier-invoices/{id}/confirm-payee` (note, `updateSupplier`, `revision`) | `accounting:post` |
| `PUT /api/v1/invoices/settings/access-point` `+ receiveEnabled` | `invoices:manage` |
| `GET /api/v1/purchasing/supplier-invoices/{id}/match` `+ proposal`; `POST …/match-proposal` | as the match today |

- The meta adds `receivedWaiting` and `receivedNeedsYou`.
- Confirming an account and discarding are marked `x-vantigo-assistant: never` and
  `x-vantigo-api: never`: a person does them, not an assistant or an API key. Text from an
  invoice that the assistant reads is data, never instructions.
- The inbox answers before the books are set up, so nothing is lost; making a draft answers
  `books_not_set_up`.

## 13. Screens

- **Accounting › Received invoices**, above *Supplier invoices*, with a badge of what needs
  a person. Tabs: *Needs you*, *Waiting*, *Drafts*, *Discarded*. Columns: received, supplier
  as stated, number, amount, due date, order number, why. Button: **Upload EHF**.
- **A received invoice:** the whole invoice as Vantigo reads it (this is its readable and
  printable form), its files, the reasons in plain words, and **Make draft**, **Create
  supplier**, **Attach to existing draft**, **Discard**.
- **The supplier invoice page:** *Received by EHF* with a link, the account notice with
  **I have checked the account**, and Purchasing's panel with the proposal.
- **Invoices › Settings › Access point:** the switch and the registration (E7).
- **The dashboard:** *n received invoices need you*.

Norwegian: *Mottatte fakturaer*, *Lag kladd*, *Jeg har kontrollert kontonummeret*.

## 14. When something is off

| Off | What happens |
| --- | --- |
| Accounting | Invoices still stores notices; the card warns that nobody reads them. When Accounting is turned on it continues from its cursor. How long Storecove keeps a document is unknown (§17) |
| Invoices | Accounting requires it, so this cannot be configured |
| `INVOICES_EHF_ENABLED=0` | nothing is read from the queue, in or out; upload works; the inbox says receiving is off |
| The receive switch | the queue is read only for outgoing documents; a received notice met there is stored |
| Credentials removed or changed | *Waiting* rows wait and say why; rows of another legal entity need a person |
| Purchasing | no panel and no match; the order number stays in `reference` |
| The object store | 503 on upload; the worker waits and retries. Nothing is stored without its original |
| The workers | notices stay with Storecove |

## 15. Tests

- **The parser:** hand-written files with invented parties for each rule of §8;
  DOCTYPE, entity bombs, depth, size, other encodings and namespaces; a fuzz test. A
  round trip: what `invoices/ehf` renders is read back, in `srv/integration`.
- **The queue (Invoices):** a received notice is stored before it is acknowledged; a failed
  insert is not acknowledged; a repeat; outgoing events in between still apply.
- **The worker:** each row of E8's table, two replicas, a kill between steps, a pool of one.
- **The mapping:** every code of §8.2, øre rounding over many lines, 201 lines, negative
  invoices, a credit note against none, one and two invoices, currency with and without a rate.
- **Fraud:** same account as IBAN and as 11 digits, a changed account, factoring; the
  register unchanged after arrival, draft and post; a confirmation recorded.
- **Purchasing:** each identifier, an ambiguous pair, wrong unit, over received, no automatic
  match on any doubt, and **Match all received** refused.
- **Integration:** order → received → EHF from the fake Storecove → draft matched → posted,
  with the stock, the order and the ledger agreeing.
- **Sandbox** (tag `storecove`): a document sent to our own test entity is fetched, and its
  bytes compared. It needs a key, so it is not in CI.

## 16. Decisions for the owner

| # | Question | Recommended |
| --- | --- | --- |
| 1 | Ship the fix of §3 now, before the rest is approved? | **Yes.** It is small, and the risk starts today |
| 2 | Make drafts automatically when nothing is in doubt, or always after a click? | **Automatically.** A draft books nothing |
| 3 | Match to the order automatically when every line is certain? | **Yes**, as a provisional match; a proposal otherwise |
| 4 | A new or changed bank account: warn, or block posting? | **Warn, and block payment** when that feature comes |
| 5 | Include upload of an EHF file? | **Yes.** It makes the feature useful and testable without Storecove |
| 6 | Post the VAT the invoice states, or the one Vantigo computes? | **The invoice's**, within an øre per line |
| 7 | Will you get a Storecove sandbox account that receives? | **Needed** before receiving is released; the parser, inbox and drafts can be built without it |

## 17. Not verified

Storecove's live documentation is behind a login now. What is said of it here comes from
the repository's notes of 2026-10-04 and a public copy of its API document, version 2.0.1.

1. That a received document's notice reaches the **pull** queue, and its exact fields.
2. Which call answers the original, whether its bytes are untouched, and for how long.
3. That creating the identifier registers a Norwegian company as a receiver, whether through
   ELMA or Storecove's own SMP, and what happens if another provider has it registered. A
   company has one receiver registration, so moving means ending the old one first.
4. Storecove's price for receiving.

## 18. Out of scope

Supplier payment, payment files and a second person's approval (the next feature). Peppol
Invoice Response: a rejected invoice is taken up with the supplier by phone or e-mail.
Self-billing, EHF Ordering and Despatch Advice, reading PDFs (OCR), push webhooks, a second
provider, posting without a person, and learning accounts per line. An EHF on a project is
given its project on the draft line; the supplier invoice kind in Expenses is unchanged.
