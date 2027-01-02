---
title: Invoices
description: Invoicing work, consumption and orders, billing runs, drafting, issuing and sending invoices, credit notes, payments, write-offs, the journal and the export.
sidebar:
  order: 50
sources:
  - apps/invoices/frontend
  - apps/host/frontend/src/routes/customers/-customer-invoices-tab.tsx
  - apps/host/frontend/src/lib/invoice-access.ts
  - apps/host/frontend/src/routes/invoices
  - apps/host/frontend/src/routes/pay.tsx
  - apps/host/frontend/src/lib/public-paths.ts
  - apps/host/frontend/src/lib/dashboard-helpers.ts
  - apps/host/frontend/src/catalogs/dashboard.ts
---

The Invoices app issues the sales documents of your bookkeeping: a draft becomes a
numbered invoice or credit note the moment it is issued, gets a PDF, and from then on
never changes. The app has seven areas in its sidebar: **Invoices**, **Quick invoice**
(shown only to someone who holds both `invoices:create` and `invoices:issue`), **Invoice
journal**, **Overdue** (the overdue invoices and their reminders), **Billing runs**
(shown with `invoices:create`), **Payments** (the
bank's files and the exception queue, and the day's Vipps payments, shown only with
`invoices:payments`) and **Invoice
settings**. Amounts are in NOK unless the settings turn another currency on
([Currencies and exchange rates](#currencies-and-exchange-rates)). An invoice is
handed over as a PDF — by download or by e-mail — or as an EHF e-invoice over the Peppol
network, once your installation is set up for it
([what the law asks](/en/reference/invoices/#the-law-in-one-page)).

Opening the app at all needs `invoices:access`; the other permissions are named where
they apply and summed up under [Permissions](#permissions).

When Invoices refuses something, it says why in words, in your language. That includes
the refusals of Vipps payments, pay links and the quick invoice, which Invoices already
names in words ahead of those features.

## Before the first invoice

Nothing can be issued until the company itself is described. Until then the list shows
**The seller is not complete** to anyone who may issue.

### The seller record and the number series

Open **Invoice settings** in the sidebar (shown only with `invoices:manage`; without it
the page says *Changing the invoice settings needs invoices:manage*). Under **The
seller**, the list **What issuing needs** ticks off what is filled in: **Legal name**,
**Organisation number**, **Address**, **Postal code**, **City** and **Bank account**. A
last, informative line says whether sending is set up — *Sending is set up: documents go
out from the channel chosen under Sending* or *Sending is disabled, or the chosen channel
cannot send, so documents cannot be sent by e-mail. Issuing does not need it.* Where
documents are sent from is chosen on the **Sending** card, [below](#choosing-where-documents-are-sent-from).

Fill in the fields and click **Save**:

- **Legal name**, **Organisation number** (nine digits with a valid check digit),
  **Address**, **Address line 2**, **Postal code**, **City**, **Country** (a two-letter
  code such as NO) and **E-mail** — the address replies to sent invoices go to.
- **Phone**, optional: printed in the seller block after the e-mail. At most 30
  characters — digits, spaces and + - ( ) . — with at least one digit.
- **Bank account** (eleven digits with a valid check digit), and **IBAN** and **BIC**
  for buyers abroad.
- **Default payment terms (days)**, 0 to 365: the terms a new draft starts with when
  the customer's billing profile names none.
- **Rounding tolerance**, 0 to 100 NOK: *Amounts left this small after a payment are
  rounded off as a small difference. 0 turns it off.* See [small
  differences](#small-differences-rounded-off). It starts at 0.
- **Registered for VAT (prints MVA after the number)** and **Registered in
  Foretaksregisteret** — both print on the document as the regulation asks.
- **Logo**, optional, described [below](#the-logo).
- **Footer text**, printed at the bottom of every document.
- **The number series starts at** — the number the first document gets. It locks the
  moment anything is issued, and the field then reads *Locked: documents are issued
  from this series*.

Below **The seller** the page has two more cards, **E-invoicing** and **KID**, described
next. The **Save** button at the bottom of the page saves the seller, the Peppol id and
the KID agreement together; the access point has a save button of its own.

If a colleague saved the settings while you were editing, the form says **The settings
changed** and offers **Reload**; your unsaved edits are dropped, never merged.

#### The logo

Above **Footer text**, the **Logo** block shows the logo the documents print, or *No
logo is uploaded*. Click **Upload logo** and choose a PNG or JPEG file of at most 512 KB,
at most 2,000 pixels on its longer side and at least 16 on its shorter. It is saved at
once, without **Save**; *Logo uploaded* confirms it. **Remove logo** takes it away again.
Both need `invoices:manage`. A file that breaks a rule is refused in words — *A logo is a
PNG or a JPEG file*, *A logo is at most 512 KB*, and so on — and nothing is saved.

The logo is printed top left on the invoice and the credit note, fitted inside 45 × 20 mm
with its proportions kept, with the title beside it; the e-mail a document is sent with
shows it at the top. It is taken, like the rest of the seller record, when a document is
issued: invoices and credit notes issued from now on carry the logo, and so do the
reminder letters for them and their e-mails. Documents already issued, and their
reminder letters, keep the logo they were issued with — or none, when they were issued
without. Removing or replacing the logo changes nothing issued. A draft's preview shows
the logo as it is now. The EHF e-invoice carries no logo.

Uploading or removing the logo leaves the rest of the form alone: edits you have not
saved yet stay, and **Save** still saves them.

If the logo's file has gone missing from the document store, the block says so — *The
logo's file is no longer in the document store, so new documents are issued without it.
Upload the logo again.* — and documents are issued without a logo until you do. Uploading
the same file again restores it, for the documents issued with it too.

### Set up e-invoicing

EHF is the Norwegian e-invoice: the document as data your customer's system reads, with
the PDF inside, delivered over the Peppol network. Vantigo hands it to an **access
point**, a provider that carries it onto the network; Storecove is the one Vantigo
supports. Getting a Storecove account and its key is an administrator's job
([E-invoicing administration](/en/admin/e-invoicing/)); entering them here needs
`invoices:manage`, like the rest of the page.

The card **E-invoicing** — *Send documents as EHF over the Peppol network, through an
access point* — starts with **What e-invoicing needs**:

- **Peppol id 0192:974760673** with a tick when the seller's Peppol id is set, or *The
  seller's Peppol id is missing: enter it, or the organisation number it is derived
  from.* This line is about e-invoicing only: issuing never waits for it.
- An informative line: *Sending as EHF is available*, or *Sending as EHF is not
  available. It needs e-invoicing switched on by the operator, the Peppol lookup
  enabled, the access point's credentials and the seller's Peppol id.* The first two
  are the operator's settings, not this page's.

**Peppol id** is your address on the Peppol network, the one EHF invoices are sent from.
Left empty, it is `0192:` and the organisation number — the field shows that as its
placeholder, and saving fills it in. A Norwegian business needs nothing else here; a
`0192` id must be your own organisation number. It is saved with the page's **Save**,
and a change applies to every EHF sent from then on, documents issued earlier included.

Under **Access point** the card shows what is stored:

- **Provider** is **Storecove**, the one provider so far.
- **Legal entity id** is the Storecove legal entity the documents are sent as, a whole
  number the administrator gets from Storecove; once saved, the field shows it.
- **API key** is Storecove's key. It is stored encrypted and never shown again: once one
  is stored the card shows **Key stored**, the field stays empty, and typing a new key
  replaces it. Leave the field empty to keep the stored key.

Click **Save access point**; the message says *The access point is saved*. **Verify**
and **Remove the credentials** stay greyed out until a key is stored. Click **Verify**:
Vantigo asks Storecove with the stored key and answers one of three ways —

- *The access point accepted the key.* You are done.
- *The access point refused the key. Check it and save it again.*
- *The access point could not be reached, or the key does not reach this legal entity.
  Check the legal entity id, or try again later.*

If Vantigo cannot read the stored key at all — the installation's secret was changed —
Verify says *No key is stored, or the stored key can no longer be read here. Enter the
key again.*: enter the key again and save it.

**Remove the credentials** asks first — **Remove the access point's credentials?** —
because the stored key is deleted and cannot be shown again, and nothing can be sent as
EHF until a key is saved again; confirm with **Remove the credentials**. The removal is
refused while a document is still on its way — *A document is still on its way through
this access point. Wait until it is delivered or failed before removing or switching the
credentials.* Replacing the key with a new one is never refused.

If Storecove refuses the stored key while documents are being sent, the **Access point**
part of the card shows a red **The access point refused the key**, with the date it
happened when that is known: *The provider refused the stored API key. Documents wait in
the queue until a valid key is saved.* Save the right key soon — the alert goes as soon
as you do, and each waiting document goes out when it is next due, within the hour —
because a document still queued 48 hours after it was sent is taken out of the queue as
**Failed** (or **Unconfirmed**, when Storecove may have it) and needs a person ([the
states](#following-it-on-the-e-invoice-card)).

**eFaktura and AvtaleGiro**, for private customers, are set up on a card of their own
([Set up eFaktura and AvtaleGiro](#set-up-efaktura-and-avtalegiro)).

### Agree a KID with the bank

A KID is the payment reference your bank matches an incoming payment by. To use one, ask
your bank for a KID agreement (OCR giro) on the account in the settings: the bank
registers a **length** and a **check digit** method for it. Enter exactly what the bank
registered on the card **KID** — *The customer identification your bank agreed for
incoming payments* — and click the page's **Save**:

- **KID length**: 4 to 25 characters, the check digit included.
- **Check digit**: **MOD10 (recommended)** or **MOD11**. Under MOD11 a number whose check
  would be 10 gets a `-` as its check digit, which some payers find odd; that is why
  MOD10 is the common choice.

Give both or neither (*Choose both the length and the check digit, or neither.*). Without
an agreement the card says *No KID agreement: invoices carry their number as the payment
reference.*

With an agreement the card previews the next one, from the next invoice number the
server reports, such as *Next KID: 0010017 (invoice 1001)*: the invoice number
zero-padded to the length less one, then the check digit. Two
warnings can appear:

- In red, *Invoice 1042, the next to be issued, does not fit in 4 characters with its
  check digit. Choose a longer KID.* — the save is refused until it fits.
- In yellow, whenever the saved agreement leaves too little room, *The next invoice
  number leaves fewer than two digits of room in the KID's length. Ask the bank for a
  longer KID before the numbers outgrow it.*

What changes: every invoice issued from then on gets a KID. It is printed as **KID** in
the PDF's payment block, the e-mail asks the buyer to pay quoting it instead of the
invoice number, and an EHF carries it as the payment reference. A credit note never gets
one, and an invoice issued before the agreement keeps none — an EHF without a KID carries
no payment reference at all, so the buyer's system never mistakes the invoice number
for one.

Changing or clearing the agreement later is allowed. Once documents are issued, the card
reminds you: *Issued invoices keep the KIDs computed under the agreement they were issued
with. Ask the bank to keep the old length valid until they are paid.* A length the
next number does not fit in is never saved (the red warning above). Issuing stops only
when the invoice numbers outgrow a length that fitted when it was saved — *The next
invoice number no longer fits the KID agreement's length. Change the KID agreement in
the settings.* The yellow headroom warning is there so that never comes as a surprise.

### Currencies and exchange rates

An invoice is in NOK unless you turn another currency on. NOK stays the currency of your
books: an invoice in euro is booked in NOK at the rate it was issued at.

On the card **Currencies** — *Invoices in another currency need the IBAN and BIC. Rates
come from Norges Bank each business day after 16:30; a rate you enter is never
overwritten.* — choose the currencies under **Currencies besides NOK**. The list is the
currencies Norges Bank publishes a daily rate of. Turning one on is saved at once:

- Vantigo first fetches the currency's last 30 days of rates from Norges Bank.
- It is refused when the seller record lacks the **IBAN** or the **BIC** — a customer
  abroad pays to them — and when no rate within 7 days of today could be found. Enter a
  rate yourself (below) and turn it on again.

For each currency the card shows when its rates were last fetched, or why the last fetch
failed, and its last seven rates with where each came from (**Norges Bank** or
**Entered**). **Fetch now** fetches at once. To use a rate of your own for a day — Norges
Bank did not publish one, or you agreed another — fill in **Day** and **Rate (NOK per
unit)** and click **Enter a rate**. A rate you enter replaces Norges Bank's for that day
and is never overwritten by a fetch; remove it with the bin to go back to Norges Bank's,
which Vantigo fetches for that day at once. An invoice issued at a rate you entered prints
it as the agreed rate.

Turning a currency off keeps every document already in it: open drafts can still be
issued.

### AvtaleGiro and the KID

AvtaleGiro identifies the payer by a KID fixed in their agreement, so each customer has
one of its own — the **customer KID**: the digit 9, the customer number padded to the
length less two, then the check digit. So that no invoice's KID ever equals a customer's,
turning AvtaleGiro on reserves the KID's first digit: from then on an invoice number may
use the length less two digits, and every invoice KID begins with 0. The switch is
refused — *The KID has no room for the AvtaleGiro customer KIDs. Agree a longer KID with
the bank.* — when the next invoice number would not fit, or an issued invoice's KID
already begins with 9; ask the bank for a longer KID first. The yellow warning about
the KID's room counts the reserved digit while AvtaleGiro is on
([Sending as eFaktura](#sending-as-efaktura)).

### VAT codes

Lower on the same page, **VAT codes** lists every code with its **Code**, **Name**,
**Category**, **SAF-T code** and **Rate today**. Vantigo seeds the Norwegian codes
(3 at 25 %, 31 at 15 %, 32 at 11.11 %, 33 at 12 %, and the 0 % codes 5, 51, 52, 6
and 7), so most businesses need to change nothing here.

- **Add a VAT code** asks for the code, name, SAF-T code, category and an exemption
  reason, and for the first **Rate %** and the day it is **Valid from**.
- The pencil (**Edit VAT code …**) edits the code, its name, its exemption reason and —
  until lines carry it — its category and SAF-T code; the box **Offered for new lines**
  takes a code out of the editor's list without touching the lines that already carry
  it. Once lines carry a code, *its category and SAF-T code are fixed*: deactivate it
  and create a new one instead.
- **Rate periods** shows a code's rates as dated periods. Give a **New rate %** and the
  day it is **Valid from** and click **Change the rate from this date**; the previous
  period closes the day before. Only the latest period can be removed, and only while
  it still lies in the future. A rate cannot be changed from a day on or before an
  issued document's date ([the rules](/en/reference/invoices/#endpoints)).

### Products' tax categories

The card **Products' tax categories**, under **VAT codes**, says which VAT code each tax
category in Products is invoiced at. It lists every category with a **VAT code** list
beside it.

- Choose a code in a category's list and it is saved at once; there is no **Save** to
  click. The list offers the codes offered for new lines, and a category's own code
  when it has since been taken out of the list, marked *(no longer offered)*.
- Clear the list (**Remove the VAT code of …**) and the category has no VAT code again.
- A category with no VAT code has none: *there is no default*. Orders will not confirm
  an order line in such a category until it has one.
- Taking a code out of the list (the box **Offered for new lines** above) is not
  refused while a category uses it, but the category then counts as having no VAT code
  until you choose another one for it.

The names come from Products. They need the Products module switched on and the
permission `products:tax-categories-view`; without them the card says so, and lists
the categories that already have a VAT code by their id, as **Tax category 4**. A
category Products no longer has stays listed, marked *(no longer in Products)*, so you
can remove its VAT code ([the mapping](/en/reference/invoices/#tax-categories-and-vat-codes)).

### Work to invoice

The card **Work to invoice** on the same page — *The VAT code each kind of work is
invoiced at, and whether new invoices carry a timesheet* — holds what a draft made from
work starts with ([Invoicing work](#invoicing-work)). It is saved with the page's
**Save**.

- **VAT code for hours**, **VAT code for expenses** and **VAT code for milestones**: the
  code each kind of work's lines get. All three are code 3 (25 %) until you change them.
  The lists offer the codes offered for new lines, and the one saved when it has since
  been taken out of the list, marked *(no longer offered)*; choose another before you
  invoice work of that kind. While the seller is not registered for VAT, every kind of
  work is invoiced at code 7 instead, whatever the card says.
- **Attach a timesheet to new invoices**: whether a new invoice draft carries a
  timesheet in its PDF unless you choose otherwise. Off until you turn it on.
- **How the timesheet names each person**: **Initials (KN)** — the default; a second
  "KN" becomes "KN2" — **Person 1, Person 2**, numbered in the order they appear on the
  timesheet, or **Full name**. *A timesheet shows the customer your employees' work.
  Initials say the least; as their employer, tell them.* The label is applied when a
  timesheet's rows are written, and an issued invoice's timesheet never changes
  ([the timesheet](/en/reference/invoices/#the-timesheet)).

### Consumption to invoice

The card **Consumption to invoice** on the same page — *The VAT code an electricity line
is invoiced at: the standard rate, and the exemption for households in Nord-Norge* —
holds the two codes a draft made from consumption starts with
([Invoicing consumption](#invoicing-consumption)). It is saved with the page's **Save**.

- **VAT code for electricity**: the code of every line of an ordinary metering point —
  the power, the grid, the taxes. Code 3 (25 %) until you change it.
- **VAT code for exempt electricity (Nord-Norge)**: the code of every line of a household
  in Nordland, Troms or Finnmark, which pays no VAT on electricity (mval. § 6-6). Vantigo
  seeds code **5N** for it — *Fritatt – kraft til husholdninger i Nord-Norge 0 %*, with
  the legal reason printed on the PDF — and it is the default (code 5 where 5N could not
  be added).

Energy decides which of the two a metering point takes, from its household use and
postal code, and shows it on the point's page. While the seller is not registered for
VAT, every energy line is invoiced at code 7 instead, whatever the card says
([VAT codes for energy](/en/reference/invoices/#vat-codes-for-energy)).

## Finding a document

**Invoices** in the sidebar lists every draft and issued document: drafts first, then by
number, newest first. Each row shows the **Number** (or *Draft*), the **Kind**, the
**State**, the **Customer**, the **Issue date**, the **Due date**, the **Total**, what
is still **Open** on an issued invoice, under **EHF** where an issued document
stands as an e-invoice: *Not sent*, *Queued*, *Submitted*, *Delivered*, *Failed*,
*Unconfirmed* or *Cancelled* ([what each means](#following-it-on-the-e-invoice-card)) —
a draft's is blank — and under **Project** the code of the project the document's work
belongs to, when all of it belongs to one. Click a row's number to open it, or a
project's code to list only that project's documents: the list then says *Project
P-41*, and the cross beside it (*Clear the project filter*) shows them all again.

Narrow the list with the chips and fields above it:

- **Status**: *Any status*, *Draft* or *Issued*.
- **Kind**: *Any kind*, *Invoice* or *Credit note*.
- **State**: *Any state*, *Open*, *Partially paid*, *Overdue*, *Paid* or *Credited*.
  Only an issued invoice has one of these states; drafts and credit notes never match
  the filter. On a phone the chips become a drop-down.
- **Customer** — a search of the customers, archived ones included, since their
  documents are kept. The field is shown when you also hold `customers:view`.
- **Search** by *Number or buyer*, and **Issued from** / **Issued to** for a range of
  issue dates.

The states are judged on the day you look, not stored: *Open* until the due date,
*Overdue* from the day after it, *Partially paid* once something is registered,
*Paid* when nothing is open, *Credited* when credit notes cover the whole invoice
([how the state is derived](/en/reference/invoices/#payments-and-the-state-of-an-invoice)).

## Creating a draft

Click **New invoice** at the top of the list. The button needs `invoices:create` and
`customers:view`, because the buyer is picked from the Customers app. Pick the
**Customer** — only active customers are offered — and click **Create the draft**. The
draft opens in the editor at once.

What the draft starts with comes from the customer's billing profile in Customers
([the Customers guide](/en/user/customers/)): **Your reference** is the profile's buyer
reference and the payment terms are the profile's, or the settings' default when the
profile has none. **Our reference** is prefilled with your own name, and the delivery
is set to today until you change it.

The draft can be refused when the customer was merged into another (*invoice that one
instead*), is archived, is blocked for invoicing, or no longer exists — the same checks
run again on every save and at issue ([the customer gates](/en/reference/invoices/#drafts)).

To invoice hours, expenses or milestones, start from the work instead: the draft is made
with its lines ([Invoicing work](#invoicing-work)). To invoice an order, start from the
order ([Invoicing orders](#invoicing-orders)).

### A draft in another currency

With a currency turned on ([Currencies and exchange rates](#currencies-and-exchange-rates)),
the draft shows **Currency**. A new draft takes the currency of the customer's billing
profile when that currency is on, else NOK; a draft whose customer's profile is in another
currency says so. Beside it the draft shows the rate it is totalled at, such as *EUR/NOK
11,7234 · Norges Bank 16.11.2026*: Norges Bank's rate of the issue date, or of the latest
business day before it, taken again when you issue. **Use another rate** takes a rate you
agreed with the customer, with **The rate's day**; leave it empty to go back to Norges
Bank's. The totals add **VAT in NOK** and **Total in NOK**. A draft that holds order
lines, work or a-konto deductions keeps the currency it was made in. Work, consumption
and the quick invoice are always in NOK.

### The brand of a document

Every invoice is printed in a brand ([Branding](/en/admin/branding/#where-else-a-brand-applies)):
its logo, and the brand's name kept on the document's record. A new draft starts in the
customer's **default brand**; a customer without one takes its group's, and a customer with
neither the workspace's default brand ([Customers: Brand](/en/user/customers/#brand)). The
invoice a billing run, the quick invoice or a wizard makes starts the same way.

An invoice made from orders ([Invoice from orders](#invoicing-orders)) starts in the orders'
brand ([Orders: the brand of a quote or an order](/en/user/orders/#the-brand-of-a-quote-or-an-order)),
when every order on it was confirmed in the same one and that brand is still published; orders
of different brands, or an order whose brand has been archived since, leave the choice to the
customer's default order, and the archived case says so in the notice below.

To print one document in another brand, pick it in **Brand** in the editor. The field
offers the published brands, the default first, and the choice applies to this document
only; it does not change the customer. A save without touching the field leaves the brand
as it is, and changing the customer moves a brand you did not pick to the new customer's
default. Under the field a line says that the seller's legal name, organisation number and
bank account stay the same in every brand: a brand changes the look of the document, never
who sends it.

When the brand the draft would use has been archived since, a yellow notice says so — *The
brand chosen for this customer is archived or no longer published* — and the invoice is
issued in the next brand in the order, unless you pick another here. A draft's preview
shows the brand's logo as it is now.

When you issue the invoice, the brand's name and logo are copied onto it. The PDF, the
reminder letters and the e-mails then print that copy for good: renaming or archiving the
brand, changing its logo or running a campaign in it changes nothing already issued, and
a campaign's look never appears on a document. A credit note keeps its invoice's brand.
Open an issued invoice and its details say *Brand: …*.

The logo is the brand's **wordmark** when it has one, otherwise its mark for light
backgrounds. A brand with neither prints the seller's logo from the invoice settings
([the logo](#the-logo)); so does an invoice issued when the brand's logo could not be read.

## Invoicing work

The hours approved in Time, the expenses ready to invoice in Expenses and the billing
milestones ready to invoice in Projects become invoice lines here, without retyping:
you choose the work, Vantigo writes the lines, and the issue marks that work invoiced in
the app it came from ([how it works](/en/reference/invoices/#invoicing-work)).

### Where the uninvoiced work is

- On a customer's page, the **Invoices** tab starts with the card **Uninvoiced work** —
  *Approved hours, billable expenses and ready milestones not yet on an invoice. Choose
  what to invoice.* — listing the work of every project billed to that customer, above
  the customer's documents.
- On a project's page, the **Invoicing** tab — the last one, after **Time** and
  **Expenses** — shows the same card for that one project. A project that bills no
  customer says *This project bills no customer, so its work cannot be invoiced from
  here.* On the **Economy** tab, the invoice plan links to it: **Invoice the work**.

Both need `invoices:access` and `invoices:create`, with the Invoices module on. When no
module that records work — Time, Expenses or Projects — is switched on, the customer's
card is not shown at all, and the project's tab says *No module that records billable
work — Time, Expenses or Projects — is switched on.* When nothing waits, the card says
*Nothing to invoice*.

### Reading the card

The work is grouped per project — a heading such as *P-41 · Apollo*, with the badge
**Fixed price** or **Not billable** when the project is one — and within a project in up
to three tables:

- **Hours**: **Date**, **Person**, **Work type**, **Hours** with the rate they are billed
  at (*4 h at NOK 1,200.00*) and **Amount**. A work type with a multiplier is billed at
  its own rate.
- **Expenses**: **Date**, **Kind** — **Outlay**, **Mileage** or **Supplier invoice** —
  **Description** (a supplier invoice's starts with the supplier and its invoice number),
  **Distance** for mileage, and **Amount**, the price for the customer with any markup.
- **Milestones**: **Date**, the day it became ready to invoice, **Milestone**,
  **Description** and **Amount**.

A row that cannot be chosen is greyed, and **Why not** says why:

| Why not | What it means |
| --- | --- |
| *Fixed-price project: the hours are shown, not invoiced* | A fixed-price project invoices its milestones; its hours are there to compare against the plan. |
| *The project is not billable* | The project bills nobody — it may have changed since the work was approved. |
| *Not in NOK* | Vantigo invoices in NOK only. |
| *The project bills no customer* | On a project's tab: the project has no customer to invoice. |
| **On draft 12** or **On invoice 1042** | A draft already holds it, or an invoice has invoiced it. The link opens that document. |

Below the tables, *Ready to invoice: NOK 48,500.00* is what can be chosen, per currency.
The card also warns, without stopping anything:

- on a project, *Some of this project's work was delivered more than a month ago; the
  law asks for the invoice within a month of delivery*;
- on a supplier invoice, *A supplier invoice with this supplier and number is already
  invoiced, or appears twice here. Check it is not billed twice*;
- at the top, *Not all the work is listed: there is more than one read can show. Invoice
  some of it, or list up to an earlier date, to see the rest.*

### Make a draft of it

Tick the rows to invoice, or the box at the head of a table to choose all of its rows.
The line beside the button counts what you chose —
*3 chosen: NOK 14,500.00*. Click **Invoice the chosen work**. On a customer's tab the
button is offered only for an active customer, as **New invoice** is: never for one that
is archived, blocked for invoicing, merged or anonymised.

The dialog **Invoice the work** repeats what is chosen and asks:

- **Lines** — how the work is grouped into lines, each choice with the number of lines it
  would make (*— 3 lines*): **One line per project** (the default), **Per work type**,
  **Per person**, **Per day** or **Itemised**, one line per entry. *Hours at different
  rates are always separate lines, and every milestone is a line of its own*; expenses are
  one line per kind of expense, except itemised. The lines are written in the customer's
  language — "Konsulenttimer, Apollo, september 2026" or "Consulting hours, Apollo,
  September 2026" — and can be edited afterwards like any line
  ([the line texts](/en/reference/invoices/#from-work-to-a-draft)).
- **Attach a timesheet to the PDF** — shown when hours are chosen: *One row per hour
  entry: the date, the person, the work type and the hours — never the entry's note.* It
  starts as the settings say for a new draft, and as the draft has it when you add to one
  ([the timesheet](#the-timesheet)).
- **VAT code for hours**, **VAT code for expenses**, **VAT code for milestones** — one for
  each kind chosen, starting at the codes on the card **Work to invoice** in the
  settings, or code 7 for every kind while the seller is not registered for VAT. A
  re-billed expense takes the code chosen here, never the VAT on its receipt. Vantigo has
  no "utlegg": a cost passed on to the customer is a sale like any other.
- **Delivered from** and **Delivered to** — *Left empty, the delivery runs from the work's
  first day to its last.*
- **Note** — printed on the invoice. Left empty, when some of the work was given back by a
  credit note before, the draft gets a note naming what it replaces — *Erstatter faktura
  1001, kreditert med kreditnota 1002* or *Replaces invoice 1001, credited by credit note
  1002*, in the customer's language — which you can change on the draft.
- **Put the work on** — **A new draft**, or one of the customer's invoice drafts, listed
  as *Draft 12 — NOK 9,000.00*. When the customer has more than 100 drafts, the field
  says *Only 100 of the customer's drafts are listed; the others are not offered here.*

Click **Create draft**, or **Add to draft 12**. The draft opens. A new draft takes the
customer's reference and payment terms as **New invoice** does. Added to a draft, the
work comes after the lines the draft already has; the draft keeps its own header and
note, its delivery period stretches to cover the new work unless you gave one, and the
timesheet is as the box said.

### When the wizard refuses

Nothing is made, and the dialog says *Could not invoice the work* and why:

- *Some of this work is already on another draft or an issued invoice*, with a link to
  that document — someone took it meanwhile.
- *Some of the chosen work changed since it was listed. Read the work again and choose.*
- *Some of the chosen work can no longer be invoiced: it was unapproved, invoiced
  elsewhere, or its module is off. Read the work again.*
- *Some of the chosen work is on a fixed-price or non-billable project, so it cannot be
  invoiced.*
- *Some of the chosen work belongs to a project that does not bill this customer.*
- *The chosen work is in more than one currency, and one invoice is in one currency*, or
  *The chosen work is not in NOK, the only currency this module invoices in.*
- *Work is invoiced per project, and the Projects module is switched off.*
- *One document holds at most 5 000 pieces of work. Choose fewer, or make another draft.*
- *Grouped this way the work makes more than 500 lines. Choose a coarser grouping* — and
  the dialog switches to the finest grouping that fits, saying, for instance, *“Per day”
  fits in 500 lines, so the lines are now grouped that way.*
- The customer is merged, archived, blocked for invoicing or gone, as for **New
  invoice**; or the draft you were adding to was saved by someone else meanwhile.

When the refusal is about the work, the alert names it — *The work refused: …* — and
the list is read again, so work that is no longer there to invoice drops out of what you
chose. Check the choice and click the button once more.

## Invoicing consumption

When the Energy module is on, the electricity a customer used becomes invoice lines
here: Energy prices each metering point's consumption per billing period — a
*settlement*, by the spot prices and the tariffs — and Vantigo writes one line for every
price element of it, in the customer's language, and marks the settlement invoiced when
the invoice is issued ([how it works](/en/reference/invoices/#invoicing-consumption)).
Like invoicing work, it needs `invoices:access` and `invoices:create`.

### Where the consumption due is

On a customer's page, the **Invoices** tab shows the card **Consumption** — *Metering
points with billing periods that have closed and are not invoiced yet.* — below
**Uninvoiced work**. With the Energy module switched off the card is not shown. One row
per supply:

- **Metering point** (its GSRN) and **Address**;
- **Billing** — **Monthly**, **Quarterly** or **Yearly**, as the supply period is set
  up in Energy;
- **Billed through** — the last day already invoiced, or *Never billed*;
- **Due periods** — how many closed billing periods are not invoiced;
- **Status** — *Ready to invoice*, or why the first due period cannot be billed yet:
  *The billing period is still open*, *No tariff applies*, *No consumption in the
  period*, *Readings are missing*, *Spot prices are missing* or *Spot prices are still
  preliminary*. Fix it in Energy — give the supply a tariff, import the readings or the
  prices — and the card shows it ready next time; nothing has to be done here.

When nothing waits, the card says *No consumption to invoice*. The card only reads:
nothing is settled until you open the wizard.

### Make a draft of it

Click **From consumption** (offered only for an active customer). The dialog **Invoice consumption** asks:

- **Billing periods ending on or before** — today unless you change it. *Every billing
  period closed by this day and not invoiced is settled and listed.* Changing the day
  settles again.
- **The settlements**, per metering point, headed by its ID and address (*707057500012345678 · Storgata 1, 9008 Tromsø*): each
  billing period with its kWh, its amount and its lines — the power, the grid's day and
  night, the capacity per month, the fees and the taxes — and *Correction* on one that
  corrects a period invoiced before. *The consumption is partly estimated* when some
  readings were estimated. Every settlement that can be invoiced is ticked; untick the
  ones to leave for later. One that cannot be chosen says why: what blocks it, the
  document that already holds it (**On draft 12**, **On invoice 1042**), or *A yearly
  supply of a person, who is billed at least quarterly* — a consumer must be billed at
  least every quarter, so change the supply's cadence in Energy.
- **VAT code for electricity** and **VAT code for exempt electricity (Nord-Norge)** —
  starting at the codes on the card **Consumption to invoice** in the settings, or code
  7 for both while the seller is not registered for VAT. Each line takes one of the two
  by its metering point. Each is asked only when a ticked settlement has a line it applies to.
- **Note** — *Printed on the invoice. Left empty, a note naming the invoice it replaces
  is suggested when the consumption was credited before.*
- **Put the consumption on** — **A new draft**, or one of the customer's invoice
  drafts.

Click **Create draft**, or **Add to draft 12**. The draft opens; added to a draft, the
message says *The consumption is added to the draft*.

### What the draft looks like

- **A line per price element**, in the customer's language — "Strøm (dag),
  707057500012345678 Storgata 1, 9008 Tromsø, oktober 2026" or "… October 2026": the
  element's own name, the day or night band or the month where it applies, the metering
  point, its address and the period. The quantity is the kWh, the months or the years,
  and the unit price can have up to eight decimals, so that every line's amount is
  exactly the amount Energy settled.
- **A correction** — a period invoiced before whose readings or prices changed since — is
  billed as the difference: one line per changed element, *1 stk* at the difference (or
  *-1 stk* when it is a refund), its text starting "Korreksjon" / "Correction" and
  giving the difference in kWh and the invoice that billed the period, *tidligere
  fakturert 1042* / *previously invoiced 1042*. The invoice as a whole must still total
  more than zero.
- **The delivery period** runs from the first settled day to the last.
- **The PDF** prints, above each metering point's lines, a block with the **Metering
  point ID**, **Address**, **Price area**, **Contract**, **Period** and **Consumption**
  in kWh — with the correction's difference beside it — and *The consumption is partly
  estimated* where it is. An invoice to a private person ends with *Electricity prices
  can be compared at strømpris.no. Complaints can be made to Elklagenemnda,
  elklagenemnda.no* (in Norwegian for a Norwegian customer). As EHF, every line carries
  the metering point ID.

Under each line the editor shows the settlement it bills — the metering point, the
period, the kWh and the amount.

### Editing a draft of consumption

Edit the lines as on any draft ([The work on a draft](#the-work-on-a-draft)), keeping
two things in mind:

- **A settlement's lines stay together.** You may change their text, quantity or price,
  remove some of them or move them as a block, but not put other lines between them:
  Save refuses that. Removing every line of a settlement gives it back — uninvoiced again
  after **Save**, as work is. A correction line takes no discount.
- **Refresh work** settles the draft's consumption again and writes its lines anew from
  Energy's current figures, in place of the lines you edited; a settlement that can no
  longer be invoiced is dropped and named as released. When readings or prices changed
  after the draft was made, the lines and **Worth a look** say the work changed: refresh,
  or the issue will refuse it.

### Issuing and crediting it

**Issue** as any invoice. The issue marks each settlement invoiced in Energy, where the
metering point's **Settlements** card then shows the invoice's number. It is refused,
naming the line, when a settlement changed since the draft was made, can no longer be
invoiced, or now belongs to another customer: refresh and issue again. The Projects
module does not need to be on for a draft of consumption alone.

**Credit** a consumption invoice as any other. A settlement is given back — uninvoiced
again, settled afresh the next time — only once every one of its lines has been returned in full — by this credit note or the ones before it; a line of 0.00 need not be. Returning only some of them leaves the settlement invoiced until the rest are. Readings or
prices that change after a period was invoiced need no credit note: Energy drafts a
correction of the difference by itself, and it shows up in the wizard.

### When the wizard refuses

Nothing is made, and the dialog says *Could not invoice the consumption* and why: the
Energy module is switched off; *A chosen settlement cannot be billed yet*; *A chosen
settlement is of a yearly supply to a person, and a consumer is billed at least
quarterly*; *Nothing is left to invoice through this day*; a chosen settlement is
already on another document, belongs to another customer, can no longer be invoiced or
is not in NOK; the settlements make more than 500 lines with the draft's own (choose
fewer, or make another draft); or the customer cannot be invoiced, as for **New
invoice**. When the refusal is about one settlement, the alert names it — *The
settlement refused: …*.

### Run billing for every customer

A **billing run** invoices the consumption of every customer who has some due — or of
the customers you name — in one go: Vantigo makes one invoice per customer, exactly as
**From consumption** would, and, if you ask, issues it
([how it works](/en/reference/invoices/#billing-runs)). It needs `invoices:create`, and
`invoices:issue` to issue the invoices. Only one run goes at a time.

1. Open **Billing runs** in the sidebar and click **New billing run**.
   With the Orders module on, choose under **What to invoice**: **Consumption**, as
   described here, or **Orders**, which also takes subscriptions
   ([A billing run of orders](#a-billing-run-of-orders)).
2. **Billing periods ending on or before** — today unless you change it.
3. Tick **Issue the invoices** to have each invoice issued as soon as it is made, or
   leave it to get drafts only, to look over and issue yourself. The choice is offered
   only if you may issue.
4. **Customer ids** — leave it empty to bill every customer with consumption due
   through the day, or write the ids of the customers to bill only them.
5. Click **Start the run**. It opens on its own page and works through the customers in the
   background; the page follows it as it goes, and so does the list of **Billing runs**,
   by themselves and with no reload. If the live connection is unavailable they refresh
   every few seconds instead.

The run is refused, and nothing is made, when the Energy module is off, when another run
has not finished, when nothing is due through the day, or when more than 5 000 supplies
are due — name the customers then, in more than one run.

**The run's page** shows what it invoices, the day, whether it issues, its status — **Queued**, **Running**,
**Done** or **Cancelled** — and how many customers ended each way, then one row per customer,
which you can filter by outcome:

- **Drafted** or **Issued** — the invoice it made, as a link. A customer with too many
  lines for one invoice gets more than one, split by metering point.
- **Skipped** — the customer could not be invoiced, and the row says why in words, as
  the wizard would: nothing was due; or *What is left to invoice through the run's day is on
  draft invoices already. Issue or delete those drafts.* — an earlier run or someone made
  drafts that nobody has issued, and no run takes that consumption until they are issued or
  deleted; or a metering point is not ready yet — the row
  names the metering point, for instance when its billing period is still open, its
  readings or spot prices are missing, or it is a yearly supply of a person — or one
  metering point alone makes more than 500 lines, or there are more than 5 000
  settlements to invoice. Fix it in
  Energy and invoice the customer later, from the card or in a new run.
- **Failed** — the invoice was made but could not be issued (the reason is given); the
  draft stays and is linked, to fix and issue by hand. A customer that kept running
  into an error is failed too, after three tries.

An invoice the run made stays an ordinary invoice: a draft can be edited or deleted —
a deleted one is no longer listed on the run — and an issued one is credited as any
other.

**Cancel the run** stops a run that has not finished: the customers not yet reached are
**Cancelled**, and the one being invoiced at that moment finishes. What was made stays.

**Sending is not part of a run.** Once the run is done, **Send all** on its page sends
every document it issued, each the way its customer gets invoices
([Sending many documents at once](#sending-many-documents-at-once)). You can also send each
from the document, by e-mail, as EHF or as eFaktura.

## Invoicing orders

When the Orders module is on, a confirmed order becomes invoice lines here: you choose
the orders, how much of each line to invoice, and whether a customer's orders share one
invoice. The draft **holds** the quantities it bills, so they are not offered twice; the
issue marks them invoiced on the order, and a credit note gives them back
([how it works](/en/reference/invoices/#invoicing-orders)). It needs `invoices:access`
and `invoices:create`; Orders' own permissions are not asked.

### Invoice from orders

Open the wizard from the order — **Invoice** on a confirmed order in Orders
([Invoice an order](/en/user/orders/#invoice-an-order)) — or with **From orders** beside
**New invoice** at the top of the invoice list, offered while the Orders module is on.
**Invoice from orders** has three steps:

1. **Orders.** From an order, it is chosen already. Otherwise **Add a customer** — one or
   more — and every order of theirs with lines left to invoice is listed with its number,
   **Your ref.** and **Delivery** date, ticked. Untick the ones to leave for later. An
   order that cannot be invoiced now is greyed out and says why: *A draft order: confirm it
   before invoicing it.*, *The order is on hold.*, or — for an order in a currency that
   is neither NOK nor turned on in the invoice settings — *The order is in a currency not
   turned on in the settings.*
2. **Lines.** Each chosen order's lines, with **Left to invoice**, **To invoice**,
   **Remaining after**, the unit price and the **Amount**. **To invoice** starts at all
   that is left. Lower it to invoice part of a line — **part invoicing**: what remains
   stays on the order, to invoice later. Set it to 0 to leave the line out. The foot sums
   the lines chosen.
3. **Invoices.** **One invoice per order**, or **Combined per customer** — a combined
   invoice (*samlefaktura*): a customer's orders share one invoice when they agree on
   currency, your reference, project, payment terms and delivery address — an invoice
   states one place of delivery, and an address written with other spaces or capitals is
   the same place. The step previews the invoices it will make, and says what kept two
   of a customer's orders apart — *Kept apart from the customer's other invoice by its
   delivery address.*

A customer's **subscriptions** are listed beside their orders, with the periods due
today — *Subscription 3001 – January 2027, February 2027*
([Subscriptions](/en/user/orders/#subscriptions)). A subscription's periods are invoiced
whole: on the **Lines** step each period is a line of its own, *Support – January 2027*,
with no quantity to lower; untick the subscription to leave it for later. On
**Combined per customer** a customer's orders and subscriptions share one invoice where
they agree, as orders do.

Choose **Create the drafts**. One draft opens at once; several are listed — *Draft 1042:
order 2210* — to open and check one by one. Nothing is issued yet.

### What the draft looks like

- **A line per order line** you chose, with the order line's text, the quantity you
  invoiced, its unit, its price — up to eight decimals, exactly the order's — its
  discount and its VAT code. Under the line the editor shows the order line it bills.
  An order invoiced in full on one invoice totals what the order does, to the øre.
- **On a combined invoice** each order's lines open with a text line, *Ordre 2210, Deres
  ref. PO-1* — *Order 2210, your ref. PO-1* for a customer invoiced in English — 1 × 0.00.
- **The header** takes the orders' **Your reference** (else the customer's buyer
  reference), their payment terms, the order number as **Order reference** when the
  invoice holds one order, the latest delivery date of the orders (today when none has
  one), the delivery address when every order has the same complete one, and the
  orders' project.
- **A subscription's period** is a line with the subscription line's text and the period —
  *Support, januar 2027* — and the header's delivery is a **Delivery period** from the
  first period's first day to the last one's last. A pro-rated first period — and a last
  period pro-rated to the subscription's end, which runs to the end date (*Support,
  1.–15. aug. 2026*) — bills its share at a unit price of up to eight decimals, with no
  discount. On a combined
  invoice a subscription's lines open with *Abonnement 3001* (*Subscription 3001* in
  English).

### Editing, deleting, issuing and crediting it

- **Edit it** as any draft, with one rule: a line billing an order keeps the order line's
  quantity, unit price, discount and VAT code — those fields are locked, and only its
  description can be changed. To invoice another quantity, remove the line and invoice
  the order again. Removing a line gives its quantity back to the order at **Save**, and
  the order offers it to invoice again.
- **Delete the draft** and every quantity it held goes back to the orders at once. Should
  Orders not answer at that moment, Vantigo gives it back by itself within the next hour
  or so. A draft you keep holds its quantities for as long as it exists.
- **Issue it** as any invoice. The issue marks the lines invoiced on the orders: each
  order's **Invoices** card lists the invoice. It is refused, naming the line, when the
  order line changed since the draft was made — someone released its draft allocations in
  Orders, say, or the order was put on hold — or when the line no longer bills what the
  order allocated. Delete the draft and invoice the order again.
- **Credit it** as any invoice. Each line a credit note returns in full — by itself or
  with the credit notes before it — gives its quantity back to the order, to invoice
  again.

The Projects module does not need to be on for an invoice of orders, even when the order
names a project.

### A billing run of orders

A billing run can invoice **orders and subscriptions** instead of consumption: every order
line left to invoice and every subscription period due, of every customer — or of the
customers you name — in one go. It can also take only the one or the other: subscriptions
on the first of the month, say, and orders every Friday.

1. **Billing runs** → **New billing run**, and under **What to invoice** choose
   **Orders**.
2. **Orders, subscriptions or both** — **Orders and subscriptions** unless you choose
   **Orders only** or **Subscriptions only**. What the run does not take is left as it is:
   it is still offered in **Invoice from orders**, and a later run can take it. An order
   with no delivery date is always due, so choose **Subscriptions only** when open orders
   should wait.
3. **Orders delivered and periods due on or before** — today unless you change it. Every
   order line left to invoice of an order delivered by this day, or with no delivery date,
   and every subscription period due by this day, is invoiced in full. The field is named
   after what you chose.
4. **Combine a customer's orders and subscriptions (combined invoice)** — ticked, they share
   one invoice where they agree on currency, your reference, project, payment terms and
   delivery address; unticked, each order and each subscription gets its own.
5. **Issue the invoices** and **Customer ids** as for consumption, then **Start the run**.

A subscription is invoiced for every period due through the run's day — its first day on or before it when billed in advance, its last when in
arrears — and none starting more than twelve months ahead. The list of **Billing runs** and
the run's page say what each run invoices.

An order on hold or still a draft is left out. So is an order in a currency that is neither
NOK nor turned on in the invoice settings: the customer's row names it — *Orders 2212 (EUR) are in a
currency not turned on in the settings …* — and is **Skipped** with *The currency is not
turned on in the settings.* when nothing else was due. An order in a currency that is turned
on is invoiced in it, on an invoice of its own. The run is
refused when the Orders module is off, or when nothing of what you chose is due — *No
customer has subscription periods left to invoice through that day.* A customer's row is
**Skipped** with the reason in words when
nothing of theirs is left — *What the customer has left to invoice is on draft
invoices already. Issue or delete those drafts.* when drafts hold it — or an order or a
line cannot be invoiced. A customer the run retries after an interruption is invoiced
in full: what the interrupted attempt had taken is given back first.

Once the run is done, **Send all** on its page sends the invoices it issued
([Sending many documents at once](#sending-many-documents-at-once)).

### When the orders wizard refuses

Nothing is made, and the page says *Could not invoice the orders* and why, naming the
order and line when it is about one — *Order 2210, line 3: …*:

- *The Orders module is switched off, so no orders can be invoiced.*
- *The order is a draft or on hold, and cannot be invoiced now.*
- *That is more than is left to invoice of the line. Lower the quantity.* — someone
  invoiced part of it meanwhile.
- *The line can no longer be invoiced: it is invoiced already, or its order changed.*
- an order is in a currency not turned on in the settings (choose only the orders the wizard offers), the line's VAT code is no longer offered, an invoice would have
  more than 500 lines (choose fewer lines, or one invoice per order), or the customer
  cannot be invoiced, as for **New invoice**.

## Editing and deleting a draft

The editor shows the draft under the heading **Invoice — Draft** with its buyer, its
delivery, its references, its lines and its notes. Changes are kept in the browser until
you click **Save**; while there are unsaved changes a line says *Save the changes before
previewing or issuing*.

- **Customer** can be changed to another active customer, never cleared.
- **Delivery** is **A day** with a **Delivery date**, or a **Delivery period** with
  **Delivered from** and **Delivered to** — both ends, or Save waits. Without a delivery
  the draft can be saved but not issued (*A delivery date or period is needed before the
  document can be issued*). Tick **Delivered somewhere other than the buyer's address**
  to give a place of delivery, which prints on the document only then.
- **Your reference** (the buyer's; while empty the field notes that an EHF e-invoice
  will need it), **Our reference**, **Order reference** and **Payment terms (days)**,
  0 to 365. The due date is the issue date plus the terms, fixed at issue. When the
  customer is invoiced by EHF — their billing profile prefers it, or they have a Peppol
  id — and both **Your reference** and **Order reference** are empty, a yellow warning
  beside the references says *This customer is invoiced by EHF, which needs your
  customer's reference or an order reference. Add one before issuing: neither can change
  afterwards.* Take it seriously: an issued document without either can never be sent
  as EHF, only credited and issued again.
- **Lines**: **Add a line**, then its **Description**, **Quantity** (up to three
  decimals), **Unit**, **Unit price** (up to four decimals, eight on a line billing electricity consumption or an order), **Discount %** and **VAT
  code** from the codes offered for new lines; the **Amount** is the line's net. The
  arrows move a line, the bin removes it. A line whose code has since been taken out of
  the list still shows it, marked *(no longer offered)*.
- Below the lines, the totals per VAT rate, **Total excluding VAT**, **VAT** and
  **Total**. While you edit they are *an estimate*; the saved draft's totals are the
  server's, computed with the rates in force today.
- **Note** is printed on the document; **Internal note** never is.

A box named **Worth a look** lists the draft's warnings: the customer is invoiced in
another currency, the delivery ended more than a month ago, a line's VAT code has no
rate today. A warning never stops a save, but the last one would stop the issue
([the warnings](/en/reference/invoices/#drafts)).

**Preview** opens the draft as a PDF in a new tab, watermarked *UTKAST — ikke et
salgsdokument* and without a number; it is held back while there are unsaved changes.
**Delete** asks *Delete the draft?* and reminds you that nothing was issued, so no
number is lost. Both need `invoices:create`; without it the editor is read-only.

If someone else saved the draft meanwhile, the editor says **The draft changed** and
offers **Reload**, which drops your unsaved edits for the latest version.

### The work on a draft

A draft made from work keeps that work on its lines: under each line the editor lists
what it bills — *Hour entry 4211 · 3 Sep 2026 · 7.5 · NOK 9,000.00*, *Expense …* or
*Milestone …* — and, on an issued invoice, whether each is *Invoiced* or *Released*. While
the draft holds the work, no other draft can take it. When all the work belongs to one
project, the draft says *Project: P-41* under the customer: the code is printed on the
PDF as *Prosjekt* / *Project*, carried in the EHF, kept by the issued invoice and its
credit notes, shown in the list's **Project** column, and the last column of the
accountant's export ([the project](/en/reference/invoices/#the-project)).

- **Edit a line's text, quantity or price** as on any draft: the work stays with the
  line. A line whose amount no longer matches its work says so in orange under the line
  and under **Worth a look** — *A line's amount differs from the work it bills* — which is
  allowed: a write-down, a rounding.
- **Remove a line** to give its work back: after **Save**, the work is uninvoiced again,
  and **Worth a look** says *The save released work from this draft* and *Released:*
  with the work named. Deleting the draft gives all its work back.
- **Change the customer** only knowing that it gives all the work back: the editor says
  *Changing the customer releases the work this draft holds: it becomes uninvoiced again
  when you save.*
- **Refresh work**, above the lines, reads the work again from Time, Expenses and
  Projects: new figures are taken, and work that can no longer be invoiced is dropped
  and named as released. It is greyed while you have unsaved changes (*Save the changes
  before refreshing the work*); when it is done, *The work is refreshed*. If someone else
  saved the draft in between, the refresh is refused (*The invoice changed; try again*):
  try again.
- When work has changed since it was added, or can no longer be invoiced — an entry
  unapproved, a milestone moved back — the line and **Worth a look** say so: *Work on this
  draft has changed since it was added; refresh the work, or the issue will refuse it*,
  or *Work on this draft can no longer be invoiced; refresh the work to drop it, or the
  issue will refuse it.*

Work arrives on a draft only from the card **Uninvoiced work**, never by editing a line.

### The timesheet

Every invoice draft has the card **Timesheet**, with the box **Attach a timesheet to the
PDF**. Ticked, the invoice's PDF carries, after the invoice itself and on pages of its
own, every hour entry the draft bills — **Date**, **Person**, **Work type**,
**Description** (the task, or else the project's name, or else the work type) and
**Hours** — with a total per person and one in all. It never shows the note a person
wrote on an entry. The rows are written when the draft is saved, and the card lists them
then; until you save it says *The timesheet's rows are written when the draft is saved*,
and on a draft with no hours, *The draft holds no hours for the timesheet*. Each save keeps
the timesheet to the hours the draft still bills, **Refresh work** writes it again, and
unticking the box removes it. **Preview** shows it; once the invoice is issued, the
timesheet is part of it and never changes, whatever later happens to a user. A credit
note has no timesheet.

A timesheet tells the customer who worked on what. Telling your employees that their
hours are shown to customers is the employer's job — the privacy notice of GDPR art. 13 —
which is why initials are the default and the full name is a choice made on the card
**Work to invoice** ([the timesheet](/en/reference/invoices/#the-timesheet)).

## Issuing

Click **Issue** in the draft's header — offered with `invoices:issue`, after a save, and
only while the installation has a document store (*This installation has no document
store, so nothing can be issued*). The dialog **Issue the invoice** warns that *this
assigns the next number and cannot be undone* and shows the **Issue date**: today, or a
choice between today and the last day of the previous month when the regulation allows
backdating ([the issue date](/en/reference/invoices/#the-law-in-one-page)). Click
**Issue**.

"Today" is the day in the workspace's business time zone, set under [Workspace
administration](/en/user/workspace-administration/#workspace-settings), not in your
browser: an invoice issued at 00:30 is dated the day that has begun there. The same day
decides when an invoice falls overdue, which reminders are due and the latest day a
payment or a delivery can be recorded on.

The draft becomes **Invoice 1001** — the next number in the one series invoices and
credit notes share — and a message says *Issued as number 1001*. Everything on it is now
fixed: the lines, the VAT per rate at the issue date's rates, the due date, and a copy
of the buyer as the customer was at that moment and of the seller as the settings were.
Later changes to the customer or the settings never reach an issued document. If the
delivery ended more than a month earlier the issue still succeeds and reminds you to
*mind the one-month deadline next time*.

An issue is refused, and the number given back, when the seller record is incomplete,
the draft has no lines or no delivery, the buyer has neither a complete address nor an
organisation number, a line's VAT code is no longer offered or has no rate on the issue
date, the lines do not match the seller's VAT registration, a reverse-charge line lacks
the buyer's organisation number, or the chosen date is not allowed that day. Each
refusal is said in the dialog ([every refusal](/en/reference/invoices/#issuing)).

**From 1 January 2028**, an invoice or a credit note to a buyer that is
**bookkeeping-obligated** — as the customer's billing profile says, from the register or
by decision ([Bookkeeping-obligated](/en/user/customers/#bookkeeping-obligated)) — must
carry the buyer's organisation number (bokføringsforskriften § 5-1-2). Without it the
issue is refused: *The buyer is bookkeeping-obligated, and from 1 January 2028 its
organisation number must be on the invoice.* Before that day the draft and the issued
invoice warn of it instead. Add the organisation number to the customer's legal identity,
or correct the decision on the customer, and issue again
([the 2028 buyer rule](/en/reference/invoices/#the-2028-buyer-rule)). A business the
register has said nothing about is only warned of, from that day, never refused.

A buyer in the VAT register is printed with *MVA* after its organisation number — *Org.nr.
923 609 016 MVA* — and an EHF carries the same, as the regulation asks. It is taken from
the register when the invoice is issued.

**Over the credit limit.** When the customer has a [credit
limit](/en/user/customers/#credit-limit) and its open invoices and confirmed orders, with
this draft, are above it, the draft warns: *The customer's open invoices and confirmed
orders, with this invoice, are above its credit limit. You can still issue it.* The issue
is never refused for it, and the issued invoice warns the same way.

**Use the customer's credit.** When the customer has [credit](#the-customers-credit) in
the invoice's currency, the dialog offers **Use the customer's credit** — *The customer has
NOK 500.00 in credit. It is applied to the invoice once it is issued* — unticked. Tick it
to apply the credit as soon as the invoice is issued: as much of it as the invoice's total
takes, registered under **Payments** with the source **Customer credit**. The issue never
waits for it: if the credit cannot be applied, the invoice is issued all the same and a
message says *the customer's credit could not be applied to it*; use it from the invoice
instead. It needs `invoices:payments` as well as `invoices:issue`, and is not offered on a
quick invoice or in a billing run.

**Issuing a draft made from work** also marks that work invoiced — the hours, expenses
and milestones its lines bill — in the same step, so they leave the uninvoiced work for
good. The issue is refused, naming the line, when a piece of work on it can no longer be
invoiced (*Work on line 2 can no longer be invoiced*), has changed since it was added,
has already been marked invoiced, belongs to a project that no longer bills this customer
or that is now fixed-price or non-billable — and also when the Projects module is switched
off, since the work then cannot be checked, or when the draft was saved by someone else
while you issued. Nothing is issued and no number is used: refresh the work or edit the
line, and issue again ([the write-back](/en/reference/invoices/#the-write-back)).

An invoice in another currency is refused when the seller record lacks the IBAN or the
BIC (*An invoice in another currency is paid to the IBAN and BIC. Fill in both in the
settings first.*) and when no rate within 7 days before the issue date is found (*No
exchange rate within 7 days was found.*). Its PDF states every amount in its currency,
prints the rate and the VAT in NOK per rate and in total — the law asks for the VAT in
NOK — and leads the payment block with the IBAN and the BIC. It gets no Vipps pay link.

## The quick invoice

The quick invoice is for a job finished on site, on a tablet or a phone. Open **Quick
invoice** in the sidebar; it is offered to someone who holds both `invoices:create` and
`invoices:issue` (with `invoices:access`). Anyone without them who opens its address
meets the **Access denied** page; the screen's own *Not allowed* is shown only if your
permissions change while you are signed in. Choosing the customer needs
`customers:view`; without it the screen shows no form and says so. Then:

1. Choose the **Customer** by searching for it (this needs `customers:view`). The
   customer's address on file is shown beneath — the primary invoice address, else the
   primary postal one. A customer who is not registered yet can be made on the spot with
   **New customer**: the name, whether it is a business or a private person, and the
   address, which becomes the customer's primary invoice address. **New customer** is
   offered with `customers:create` and `customers:update`.
2. Enter one to ten lines — description, quantity, unit, unit price and VAT code. **Add a
   line** stops at ten. **Your reference** is optional.
3. Click **Issue**.

The invoice is created and issued in one step, numbered in the same series as every
other, with the customer's terms and a due date. Because you hand it over there and
then, Invoices also records it as **handed over** on the issue day, under your name;
that record is the delivery a later reminder relies on
([recording a delivery](#recording-a-delivery)). The screen then says *Invoice n is
issued and recorded as handed over* and offers **Download PDF**, **Open the invoice** and
**New quick invoice**. While payment on site is off, the PDF is only downloaded, never
opened on the screen, and the screen shows no pay link: showing a customer on site what
they can pay is a cash sale. With payment on site on, **Show the PDF** opens it too.

If anything stops the invoice — a field that is not filled in right, a customer who
cannot be invoiced, a buyer without a complete address or an organisation number, a VAT
code that cannot be used, or anything else that refuses an ordinary issue — nothing is
kept: no draft is left behind and no number is used. The screen says why in words, on
the line it concerns where there is one, and offers **Open the customer** when the
buyer's address or organisation number is missing. Correct it and issue again. If the
connection drops after you chose **Issue**, the screen says *No answer came back* and
offers only **Try again**, which sends the same quick invoice again and never makes a
second one — you get the one already issued. The form cannot be changed while it is
being sent; changing it after a lost answer makes a new invoice, as the screen warns. If
the invoice was already issued from this form — the first answer was lost and something
else was sent — the screen says *An invoice was already issued from this form* and
offers **Download PDF**, **Open the invoice** and **New quick invoice**; nothing more is
issued from it.

A quick invoice the customer pays later — by bank with the KID, or through a pay link
they open after you have left — is an ordinary credit sale. Paid on site with Vipps, or
with the pay link or its QR code shown to the customer there, it is a cash sale
(*kontantsalg*), which Invoices allows without a cash register only as a cash invoice
(*kontantfaktura*) naming the buyer, through payment on site
([taking a payment on site](#taking-a-payment-on-site)). While payment on site is
available to you, the screen offers **Issue and take payment with Vipps** beside a
one-line reminder that this is a cash sale, and only for a customer whose address is on
file. It issues the invoice and makes a Vipps QR code for the customer in one go, shown
full screen as on the invoice page: the customer scans it and approves, the screen
follows the payment until it is registered, and **Close** opens the invoice. If the QR
cannot be made — payment on site is off, the buyer is not named with an address or an
organisation number, Vipps refuses — the invoice is issued all the same and the screen
says *The invoice is issued, but no Vipps payment request was made*, with the reason;
when the request failed for no stated reason, take the payment from the invoice page.
**Try again** after a lost connection never makes a second QR code: while the customer
has not answered, the one already made is shown again; once they have approved it, the
screen follows that payment and offers no cancel; and when the earlier QR code cannot be
shown, the screen offers **Cancel it and make a new one**
([the quick invoice](/en/reference/invoices/#the-quick-invoice)).

## Downloading the PDF

An issued document's page offers **Download PDF**. The file is named after the document
and the buyer's language — `faktura-1001.pdf` or `invoice-1001.pdf`, `kreditnota-1002.pdf`
or `credit-note-1002.pdf` — and is the one PDF rendered and stored at issue, served
exactly as stored every time ([the PDF](/en/reference/invoices/#the-pdf)). Anyone with
`invoices:access` can download it.

An invoice with a KID shows it in the payment block, as **KID**, and asks the buyer to
pay with it instead of the invoice number ([the KID agreement](#agree-a-kid-with-the-bank)).

If the store could not be reached at issue, the page says *The PDF could not be stored
when the document was issued. It is stored the first time it is downloaded* — the first
download, or the first send, stores it.

## Crediting an invoice

To reverse an issued invoice, in full or in part, open it and click **Credit** — offered
with `invoices:issue` while the card **Credit notes** still shows something *Left to
credit*. Vantigo makes a **Credit note — Draft** that copies the invoice: its buyer as
the invoice named it, its delivery and references, and every line.

In a credit-note draft you may only take away: remove lines, lower a **Quantity** or a
**Unit price**, and edit descriptions and notes. The customer, the delivery, the
references and the VAT codes stay as the invoice had them, and a credit note has no
payment terms. Keep every line for a full reversal; remove or lower lines for a partial
one. Then **Issue the credit note** as you issue an invoice.

The credit note takes the next number in the same series and is listed under **Credit
notes** on the invoice, which links back with *Credit note for invoice 1001*. The
invoice's **Open** amount falls by the credit note's total; when credit notes cover the
whole invoice its state becomes **Credited**. A credit note after a payment is allowed:
what it credits beyond what was still open becomes [the customer's credit](#the-customers-credit),
and the invoice reads nothing open — never a negative amount. The credit moves right after
the issue; should that fail, Vantigo moves it within five minutes. Remove the payment
later and the credit comes back to the invoice, as far as the customer still has it. The
draft warns, and the issue
refuses, a credit note larger than what the invoice or a line has left; a credit note
cannot itself be credited ([credit notes](/en/reference/invoices/#credit-notes)). **A
written-off invoice is not credited**: while its write-off stands, **Credit** is refused,
and so is saving or issuing a credit-note draft of it — *This invoice is written off. Undo
the write-off first, then credit it.* Undo the write-off, then credit the invoice.

**Crediting an invoice made from work** gives the work back — the hours, expenses and
milestones a line billed become uninvoiced again, ready for a new invoice — only when the
credit note returns that line **in full**: its whole quantity, at the invoice's own unit
price and discount, counting the credit notes issued before it. A line credited in part,
or at a lower price, keeps its work invoiced until the rest of the line is returned; a
milestone comes back whole or not at all. The credit-note draft's card **Work this credit
note gives back** lists, as the draft stands, the work its issue would give back — *When
it is issued, this work becomes uninvoiced again and can be invoiced anew* — or says *As
it stands, issuing it gives no work back: only a line credited in full, at its own price,
releases its work.* Once it is issued, the invoice's lines show that work as *Released*,
and it is back on the card **Uninvoiced work**. A new invoice may bill the released work
again; it does not have to name the credit note, and the wizard suggests a note saying
what it replaces ([release on credit](/en/reference/invoices/#release-on-credit)).

## Final settlement

A large job is often invoiced **on account** (*a konto*) as it goes — an ordinary invoice
for each instalment, typically a milestone — and closed with a **final settlement**: an
invoice for the whole that deducts what the a-konto invoices already billed. A settlement
is an ordinary draft with one **deduction line** per earlier invoice and VAT code:

- the line names the earlier invoice it deducts, an issued invoice of the same customer
  in the same currency — never a draft, a credit note or another customer's;
- its **Quantity** is **-1** and its **Unit price** the amount deducted, above 0, with
  no discount; its amount prints with a minus, "-125 000,00", and lowers the total;
- its **VAT code** is one the earlier invoice has a line at, and it is taxed at the rate
  that invoice was issued with — so a rate change since, or a code no longer offered,
  does not change it. The text proposed is *Tidligere fakturert a konto, faktura 985* /
  *Previously invoiced on account, invoice 985*. A settlement can itself be deducted
  later, but not at a VAT code where it deducts earlier invoices.

To add them, click **Deduct earlier invoices** above the lines of an invoice draft. The
dialog lists, per VAT code, what each of the customer's issued invoices has left to
deduct — **Invoice**, **Issue date**, **VAT code**, **VAT %** and **Left to deduct** —
*A deduction is taxed at the earlier invoice's rate.* Tick the rows to deduct and give
each an amount under **Deduct**: more than 0 and at most what is left, which is also what
it starts at. A pair the draft already deducts says *Already on this draft*. Click **Add
the deduction lines**: each becomes a line *Previously invoiced on account, invoice 985*
or *Tidligere fakturert a konto, faktura 985* — in the customer's language from their
billing profile, else yours —
quantity -1 at the amount, with a link **Deducts an earlier invoice** under it. The
quantity, the discount and the VAT code of a deduction line cannot be edited; its price
and text can. **Save** the draft to keep them. When no earlier invoice has anything left,
the dialog says *No earlier invoice of this customer has anything left to deduct.*

A deduction may take no more than the earlier invoice has **left** at its VAT code: what
it billed there, less what credit notes gave back of it and what earlier settlements
deducted. A draft past that says so under **Worth a look** (*A deduction takes more than
the earlier invoice has left at its VAT code*), and the issue is refused naming the line.
A settlement must come to **more than zero**: one that deducts as much as it bills, or
more, is warned about and cannot be issued — a fixed price billed in full on account ends
with its last a-konto invoice. Two deduction lines for the same invoice and VAT code are
refused when you save; keep one.

The PDF lists the invoices deducted under the references (*Fratrukket a konto: Faktura
985 av 01.08.2026*), and the EHF names each of them as a preceding invoice. **Crediting a
settlement** reverses its deductions too — the credit note copies them as minus lines —
and gives the earlier invoices back what was deducted; a credit note of the deductions
alone, below zero, is refused. **Crediting an a-konto invoice that a settlement
deducted** is refused beyond what the settlement left of it: credit the settlement first
([a-konto and the final settlement](/en/reference/invoices/#a-konto-and-the-final-settlement)).

## Registering payments

Money received is registered by hand, on the issued invoice's page under **Payments**.
Each registration needs `invoices:payments`. Vantigo can also take in the bank's own
files of incoming payments — OCR giro and camt.054, imported by someone with
`invoices:payments` ([bank files](/en/reference/invoices/#bank-files-and-the-exception-queue);
the bank agreement and the download are on [Payments from the bank](/en/admin/payments/)).
An imported file's payments are matched to your invoices on their KID: a payment that
carries the KID of an issued invoice, paid to the account that invoice printed, is
registered against it — the open amount first, any reminder charges with the rest — paid
on the day the bank booked it, with the KID as its reference and the person who imported
the file as the one who registered it. Every payment records where it came from:
registered by hand, or taken from a line of an OCR giro or camt.054 file. A payment
matching cannot place — no KID, a KID no invoice carries, more than is left to pay, or
one that may repeat a payment already registered — is kept for a person and not
registered. Someone with `invoices:payments` deals with it in the exception queue on the
**Payments** page ([importing payments from the bank](#importing-payments-from-the-bank),
[the exception queue](#the-exception-queue)): apply it to one or more invoices and their reminder charges, with suggestions — an invoice whose number is in
the payment's text, one whose open amount it equals, one of the customer who paid from the
same account before; dismiss it as not a customer payment, with a note; for a reversal,
remove the payment the bank took back; confirm a duplicate or keep it as a payment of its
own; keep the rest of it as the customer's credit; or reopen it. What a payment leaves
unapplied stays visible on its line. A payment dismissed because its invoice was
credited or already paid, or because it was more than was owed, stays unapplied too: the
money is owed back, and the refund is made outside Vantigo — or keep it as [the
customer's credit](#the-customers-credit) instead. Once a reversal has taken a
payment back, the line it came from is never applied or reopened again.
Nor is the same payment in another file of the bank's, or a copy of the line: those are
held back for a person, never registered by themselves. A reversal that named the wrong
payment cannot be undone; register that payment again by hand.

Click **Register payment** — offered while something is left to pay — and fill in:

- **Paid on**: the day the money arrived, prefilled with today; on or after the issue
  date and not after today.
- **Amount**: prefilled with the open amount; more than 0. More than the open amount is
  refused, with the open amount named — unless you tick **Keep the rest as credit**,
  offered once the amount is above what is open: the payment then takes what is open and
  the rest becomes [the customer's credit](#the-customers-credit). On an invoice with
  nothing left to pay, money is not registered here at all; keep it as credit from [the
  exception queue](#the-exception-queue).
- **Reference** (the bank's or the payer's) and **Note**, both optional.

Click **Register**. The table lists each payment's **Paid on**, **Amount**, its
**Source** — **By hand**, **OCR giro** or **camt.054**, a bank's payment naming its
**Bank line**, linked to **Payments** for someone with `invoices:payments` — its
**Reference**, **Note** and when it was **Registered**, and the totals gain **Paid** and
**Open** — the total less what is credited and paid. A payment of exactly the open
amount makes the invoice **Paid**; a smaller one makes it **Partially paid**, or leaves
it **Overdue** when the due date has passed. An invoice whose open amount is
[written off](#writing-an-invoice-off) is **Written off**. A credit note takes no payment
([payments and the state](/en/reference/invoices/#payments-and-the-state-of-an-invoice)).

A wrong registration is never edited: click **Remove** beside it, give a **Reason** in
the dialog **Remove the payment**, and confirm. *The payment stays on the invoice,
struck through with the reason. A removal cannot be undone; register the payment again
if it was right after all.* Removing a payment of the customer's credit gives the credit
back; removing one whose rest was kept as credit takes that credit back, and is refused —
*That is more than the customer's credit* — while it is used: remove what used it first.

### A payment of an invoice in another currency

On an invoice in another currency, **Register payment** asks for the amount in the
invoice's currency and **Received in NOK**, proposed at today's rate. What arrived in NOK
rarely matches the NOK the invoice was booked at; the dialog says the difference, such as
*Currency gain NOK 12,40*, and it is booked as a currency gain or loss. The payment that
brings the invoice to zero clears what is left of it in NOK exactly. Reminder charges of
an invoice in another currency are not registered as payments.

## The customer's credit

A customer has **credit** when they paid more than they owed or a credit note credited more
than was left to pay: money the company owes them, kept per currency and never below zero.
Credit grows when you **keep the rest as credit** — of a payment by hand, or of a bank line
in [the exception queue](#the-exception-queue) — and when [a credit note's
surplus](#crediting-an-invoice) moves to the customer. It is used on a later invoice or
paid back.

**Use it on an invoice.** An issued invoice with something open says *The customer has
NOK 300.00 in credit* above **Payments** while the customer has credit in its currency.
Click **Use credit** (with `invoices:payments`): the dialog **Use the customer's credit**
offers the lesser of the credit and what is open, and today as **Applied on**. Click **Use
credit**. The invoice shows it as a payment with the source **Customer credit**; no money
moves. More than the credit, or more than is open, is refused in words. When you issue an
invoice, **Use the customer's credit** does the same [as soon as it is issued](#issuing).

**See it.** The customer's **Invoices** tab shows the card **Customer credit** for a
customer who ever had any: *The customer has NOK 300.00 in credit*, and every movement —
an overpayment of an invoice, a credit note beyond what was open, credit used on an invoice,
a refund, a reversal — each with its day, amount and what it came from, the newest first.
The account a refund left and the bank line a movement came from show only to someone
with `invoices:payments`.

**Pay it back.** Vantigo moves no money: pay the customer from your bank, then record it.
On the card **Customer credit** click **Record refund** (with `invoices:payments`), and
fill in **Paid back on** (not after today), the **Amount** — at most the credit — **Paid
from account**, the company's account the money left (11 digits), and an optional
**Reference** and **Note**. Click **Record refund**. A refund recorded by mistake is removed
with **Remove refund** and a reason: it stays on the card, struck through, and the credit
comes back. Refunds are in NOK in this version.

A merge of two customers adds the absorbed customer's credit to the survivor's. When a
customer is anonymised the credit keeps its amounts and loses its notes
([customer credit](/en/reference/invoices/#customer-credit)).

Credit is kept per currency. A refund of credit in another currency asks for **What left
in NOK** too; the difference against what the credit was booked at is a currency gain or
loss.

## Writing an invoice off

When an invoice will not be paid, give up what is left of it. Under **Payments** click
**Write off** — offered while something is open — and fill in:

- **Written off on**: prefilled with today; on or after the issue date and not after today.
- **Reason**: **Loss (konstatert tap)**, **Rounding** for a small difference, or **Other**.
- **Take the VAT back (mval. § 4-7)**: only for a loss that is konstatert. The books then
  take the invoice's VAT back on the VAT return.

Click **Write off**. The whole open amount is written off: the invoice becomes **Written
off**, is no longer open or overdue, and is never reminded. The write-off is shown under
**Payments** with its day, amount and reason. A write-off is refused while a Vipps payment
of the invoice is being completed.

**Undo write-off**, with a reason, opens the invoice again; the write-off stays on the
invoice, struck through with the reason. It can always be undone — the books record the
undoing in their first open month — except while money recovered after it stands: remove
those payments first.

Money that arrives after a write-off is not an ordinary payment: click **Register
recovered payment** on the write-off. The amount is prefilled with what is left to
recover, and at most that. The invoice stays written off; the payment is listed as
**Recovered after write-off**, and the write-off shows what has been recovered. A bank
payment of a written-off invoice — from a bank file or from the bank feed — is never
registered on its own, not even towards its reminder charges: it waits in [the exception
queue](#the-exception-queue) as **The invoice is written off: register it as recovered**.
Register it here as recovered, then dismiss the line as **Not a customer payment** with a
note. A written-off invoice cannot be credited until the write-off is undone.

### Small differences, rounded off

When the **Rounding tolerance** under **Invoice settings** is above 0, a payment that
leaves an invoice open by a little — more than 0 and at most the tolerance — has the rest
written off by itself, in the same moment, with the reason **Rounding**. That holds for a
payment you register by hand and one matched or applied from a bank file or the bank
feed, when the payment covered at least 95 % of what was open just before it — so a test
transfer of a krone or an instalment never closes an invoice. It never holds for a Vipps
payment, which pays the amount exactly, for money recovered after a write-off, for credit
used, or for an apply that leaves money of the bank line unapplied. The write-off is shown under
**Payments** as *Rounded off automatically*, with no one as the one who made it, and posts
to the books as a rounding write-off made by hand does. Say the tolerance is 5: an invoice
of 1 000 paid 997 is paid, and 3 is rounded off; paid 994 it stays partly paid. A change
of the tolerance applies from the next payment on. Remove the payment — or let a bank
reversal take it back — and its rounding is undone with it, *payment removed*.

An invoice closed by a rounding write-off — automatic or made by hand — reads **Paid**,
not **Written off**: a small difference is not a loss. If the customer later pays the
difference, the bank line waits in [the exception queue](#the-exception-queue) as
**Nothing is left to pay**, and **Keep the rest as credit** keeps it as the
customer's credit; it is never registered as recovered. **Undo write-off** undoes an
automatic one as any other.

Writing off, undoing and registering a recovered payment need `invoices:payments`. With
[Accounting](/en/user/accounting/#how-sales-arrive-from-invoices) on, each posts itself,
and an issued invoice's page shows **In the books:** with a link to each of its vouchers —
a credit note's page its own — the first twenty, and a button such as **3 more** for the
rest.

## Importing payments from the bank

Open **Payments** in the sidebar. It is shown only to someone with `invoices:payments`
(a reader with `invoices:access` alone does not see it), and it has four parts:
**Import a bank file**, **Bank accounts**, **Imported files** and **The exception
queue**.

**Where the files come from.** The bank gives you OCR giro files under an OCR/KID
agreement, or camt.054 notifications of incoming payments; download them from the online
bank ([Payments from the bank](/en/admin/payments/) says which agreement and where). Never
edit a file by hand.

**Import a file.** Under **Import a bank file**, choose the file in **Bank file** and click
**Import**. The whole file is checked first, and nothing of it is imported if any of it is
wrong. The page then says why, under *The bank file was not imported*: the file is not an
OCR giro or camt.054 file, is too large or breaks its own rules (with where in the file);
an account it names is neither your **Bank account** nor one an issued invoice printed;
the account's files are imported in the other format; or there is no document store to
keep the file in. A file imported before is refused too, naming the earlier import — its
file number, when it was uploaded, and whether by you or another user — with a link, **Open file**, to it.

**What the result says.** After an import, **The import's result** counts the file's
**Payments in the file**: those **Matched to invoices**, with the amount registered as
payments; those **In the exception queue**, with the amount waiting there; those
**Already imported, kept as duplicates** — payments an earlier or overlapping file had
brought; those **Not yet matched**; and those **Ignored**, by kind — card information in
an OCR file, debits that are not reversals, entries not booked, amounts of zero. Each
matched payment is registered against its invoice — the open amount first, any reminder
charges with the rest — on the day the bank booked it, with the KID as its reference and
you as the one who registered it. **Open the file** shows the file's own page, with every
payment it brought.

**One payment for several invoices.** A payment without a KID — or with a KID no invoice
carries, or that is more than its invoice has open — is read for the invoices it names
before it is queued: the KIDs and the invoice numbers in its message, in every reference
of a camt.054 line, and in a bank-feed line's text. An invoice number counts only as a
word of its own — *Faktura 10023 og 10024*, *Fakt 10023/10024* — never as part of an
amount (*1 250,00*, *NOK 10023*), a date or an account number. When those are two or more
open invoices of one customer, none credited in full or written off, whose open amounts
add up to the payment exactly, it is registered against each of them in full, the
earliest due first, and the file's page shows it **Split across invoices automatically**
with each invoice under it. Reminder charges are never paid this way. Anything else — two
customers, a sum that differs by an øre — leaves the payment in the queue as before, with
the invoices it named among the suggestions.

**Match the rest.** Matching runs right after the import, one payment at a time. If it
stops early, the file stays imported and some of its payments are **Not yet matched**:
click **Match the rest** — in the result, on the file's row under **Imported files**, or
on the file's page — and you are the one registering them. The result then shows what
that matching registered and queued.

**Imported files** lists every file, newest first: its format, when it was uploaded and
whether by you or another user, the booking days it covers, and its payments counted — matched, in the queue,
duplicates and not yet matched.

**The format of each account.** **Bank accounts** lists every account a file was imported
for: its format — **OCR giro** or **camt.054**, set by the account's first file — its latest
file and latest booking day, and, after a change, the earlier format with its cutover. A
file of the other format for an account is refused. To switch an account — say from OCR
giro to camt.054 — someone with `invoices:manage` (and `invoices:payments`, which opens
**Payments**) clicks **Change the format** beside it,
chooses the **New format** and clicks **Change the format**. The dialog explains the
**cutover** first: Vantigo records the latest booking day of the account's payments in the
old format, and holds back a payment of the new format booked on or before that day as a
possible duplicate, since the old format may already have brought it in. Make the change
once the last file in the old format is imported. Without `invoices:manage` the formats
are shown, and the page says that changing one needs it.

An account the bank feed reads (Workspace admin › **Integrations** › **Bank**,
[below](#connecting-the-bank)) shows the format **Bank feed**. Files are no longer imported
for it, and **Change the format** does not offer **Bank feed**: only switching the feed on
sets it. While the feed is on for the account, a change of format is refused, saying so;
switch the feed off first, then change the format back to the files.

### Connecting the bank

Instead of importing files, an account can be read from the bank itself. Today that bank is
**Folio**. Someone with `invoices:manage` opens the avatar menu › **Workspace admin** ›
**Integrations** › **Bank**:

1. Under **Connection**, choose the **Bank** — **Folio** — paste the **API key** created in
   the bank, and click **Connect**. The key is checked with the bank first and saved only if
   the bank accepts it; afterwards only its last four characters are shown. The card says
   what a key can do: it reads every account and transaction of the company, and it cannot
   move money — a payment made with it is a draft until a person signs it with BankID.
2. Under **Accounts**, the bank's accounts are listed as the bank answers them now. Pick the
   **Start day** — today or earlier, at most 13 months back; nothing booked before it is
   read, so payments already registered are not registered again — and turn on the switch. Only the seller's **Bank account**, or one an
   issued invoice printed, can be switched on, and never a card account; the row says why
   when one cannot.
3. The account's format becomes **Bank feed**. An account that had **OCR giro** or
   **camt.054** keeps the old format as its earlier one, with its cutover, as a change of
   format does.

From then on the account's payments come in by themselves: see
[Payments fetched from the bank](#payments-fetched-from-the-bank). Each account's row shows
its status, when it was last read and, when the bank's answer was refused, why.

**Replace the key** saves a new key the same way, and brings back an account the bank had
refused the old key for. **Disconnect** removes the key and switches every account off;
the bank files, the payments registered from them and each account's format stay. When the
installation allows no bank feed, the page says so and the **Connect** button stays
disabled; an account the feed is switched on for is still listed, so it can be switched
off ([Payments from the bank](/en/admin/payments/#the-bank-feed)).

### Payments fetched from the bank

An account the bank feed reads needs no file. Every 30 minutes or so Vantigo asks the bank
for the account's incoming payments of the last days, and each one is matched on its KID
as a file's payment would be: one that names an issued invoice is registered at once, and
the rest go to [the exception queue](#the-exception-queue). Payments out of the account —
salaries, suppliers — card purchases and transfers between the company's own accounts are
only counted, never kept.

- **Fetch now**, beside **Import** on **Payments** (and on the Bank page, for someone with
  `invoices:payments`), asks for every account at once; the payments arrive within a
  minute. An account read in the last two minutes is not asked again, and one the bank
  asked to wait is asked when the bank allows. Under the buttons each account the feed reads shows its status and when it was
  last read.
- Each fetch that brought new payments is listed among the files as **Bank feed · Folio**,
  with its counts, and opens like a file. A payment the bank shows again on a later fetch is
  recognised and not registered twice.
- Where a file names who uploaded it, and a line or a payment who registered it, a payment
  the feed registered by itself says **the bank feed**. One you apply from the exception
  queue is registered by you.
- A payment without a KID waits in the queue as **No KID**, with the suggestions, for one
  click to apply it.
- **The bank sending a payment back**: the bank marks no reversals, so money returned
  arrives as a payment out, which the feed does not keep. The payment stays registered
  until someone removes it with a reason.
- A payment that cannot be matched at all — its KID names an invoice in another currency,
  say — waits in its batch; the rest are still matched, and the account's row on the Bank
  page says which payment it is.

When the bank refuses the key, cannot be reached three times in a row, or answers a fetch
Vantigo cannot take, the account's status says so on the Bank page, and the dashboard's
**Needs attention** list tells everyone with `invoices:manage` — *The bank refused its API
key*, *The bank feed cannot read the account ending …* or *The bank feed refused a batch
for the account ending …* — leading to the Bank page. Nothing is registered from a refused
fetch, and **a refused account reads nothing meanwhile**: the same answer is refused at
every read. The way out, for someone with `invoices:manage` on the Bank page, is to switch
the account off and then either switch it on again with a **Start day** after the
transaction the page names — register that payment by hand if it was one — or go back to
importing the account's bank files (**Change the format** under **Payments**).

**The books read the same connection.** With Accounting on, a bank account in the books can
take its whole statement from this connection — debits, card purchases and transfers
between your own accounts too, which Invoices does not keep — without a second key
([Accounting › The bank feed as the source](/en/user/accounting/#the-bank-feed-as-the-source)).
The payments Invoices registers from the feed or from a bank file are then matched to the
books' statement lines by the bank's own reference. A customer payment is always registered
here, in Invoices, never coded in Accounting
([why](/en/user/accounting/#why-customer-payments-are-registered-in-invoices)).

**A genuine second payment that looks like a repeat.** A payment is held back as **A
possible duplicate**, and not registered, when a payment from **another file** to the
same account, booked on the same day, of the same amount and with the same KID is
already registered — because that is what one payment looks like in two of the bank's
files: an intraday and an end-of-day notification, or an OCR giro and a camt.054 file of
the same day. So a customer who really does pay the same amount twice on one day with
the same KID, the two payments arriving in different files, has the second one queued.
Check the account statement; if both payments are real, find the line in the exception
queue and **Apply** it — to the invoice, its reminder charges or another invoice — as you
would any other payment. Two such payments in the same file are both registered.

## The exception queue

**The exception queue**, at the foot of **Payments**, holds the payments matching could
not place, from a file or [from the bank feed](#payments-fetched-from-the-bank), and the
duplicates — what waits for a person. It opens on **In the queue**;
the duplicates are under the status **Duplicate**. Filter it by **Status**, **Reason**
and **File** (type to find a file; it offers the latest 500 files and says so when there
are more), or tick **Only payments with an
unapplied rest** to see the payments applied in part, matched and since removed, or
dismissed as money owed back. Each line shows the day the bank booked it, its KID or else
its text, the debtor and their account, the amount, what is applied — each payment linked
to its invoice, a removed one struck through — what is unapplied, and its state and reason.
**Details** shows what happened to the line, each step with when, and whether by you,
another user or the bank feed, the
invoices it may pay, and, for a possible duplicate, the line it may repeat: that line's
file, booking day and payments, and whether the bank reversed a payment of it.

Each reason in plain words, and what to do:

| Reason | What it means | What to do |
| --- | --- | --- |
| **The KID is not valid** | the KID's check digit is wrong | **Apply** it by hand, or dismiss it |
| **No invoice has this KID** | another system's or another agreement's KID | **Apply** it, or dismiss it |
| **The invoice is credited** | the KID's invoice is credited in full | **Not a customer payment**, with a note: the money is owed back, and refunded outside Vantigo |
| **Nothing is left to pay** | the invoice is paid, and the payment is more than its reminder charges | **Keep the rest as credit**, or **Not a customer payment** with a note |
| **More than is owed** | more than the open amount and the charges | **Keep the rest as credit**: what is open is paid and the rest is the customer's credit; or **Apply** what is owed to the invoice and its charges, the rest unapplied |
| **No KID** | the payment carries no KID | **Apply** it to one or more invoices from the suggestions |
| **A negative amount** | an OCR line with a minus sign | **Not a customer payment**, with a note |
| **A reversal** | the bank took a payment back | **Handle reversal** |
| **A Vipps payout** | a payout from Vipps, not a customer's payment | **Not a customer payment** |
| **Paid before the invoice was issued** | booked before the KID's invoice was issued | **Apply** it after checking, or dismiss it |
| **Paid into another account** | not into the account the invoice printed | **Apply** it after checking, or dismiss it |
| **A possible duplicate** | the account's cutover, or the same payment already registered from another file | **Confirm duplicate**, or **Apply** it as a payment of its own |
| **Its payment was removed** | a matched payment whose registrations were all removed, reopened | **Apply** it again, or dismiss it |
| **The invoice is written off: register it as recovered** | the KID's invoice is [written off](#writing-an-invoice-off) | **Register recovered payment** on the invoice, then **Not a customer payment** with a note |
| status **Duplicate** | an earlier or overlapping file brought the same line | **Confirm duplicate**, or **Treat as distinct** |

**Apply.** The dialog **Apply line …** opens with the invoices the payment may pay — the
one its KID named, and the suggestions: an invoice whose number is in the payment's text,
one whose open amount is the payment's amount, an open invoice of a customer who paid from
the same account before — filled in order, each with up to its open amount, until the
payment runs out. Add another with **Add an invoice by its number**, or remove one. For
each invoice enter the **Principal** and the **Charges** — the reminder charges — it pays;
a payment can pay the charges alone of an invoice that is already paid. The total below
says how much is applied and how much stays unapplied, and allocations that add up to more
than is left of the payment are refused in the dialog before anything is sent. Click
**Apply**. A refusal is said in words and nothing is applied: an amount over an invoice's
open amount names the invoice and that amount, a charge payment over the charges
outstanding names what is outstanding, and an invoice issued after the bank booked the
payment cannot be paid by it. What is not applied stays visible on the line.

**Keep the rest as credit.** For a line that is more than its invoice had open, or that
arrived for an invoice already paid: the dialog **Keep the rest of line … as credit**
applies what the invoice — the one its KID names — has open as a payment, and keeps the
rest as the invoice's customer's [credit](#the-customers-credit), with an optional
**Note**. Click **Keep the rest as credit**. The line is resolved, and its applied list
names the credit (*Invoice 1001, kept as credit: NOK 300.00*). A line kept as credit is
not reopened while its credit stands; a reversal of it takes the credit back.

**Not a customer payment.** For a Vipps payout, a payment refunded outside Vantigo or
another system's KID: say what it is, or what was done about it, in the **Note**, and
click **Dismiss**.

**Handle reversal.** The dialog offers the payments the reversal may take back — those
registered from bank lines of the same account and amount, booked on or before it; it
reads the latest 500 such lines of each kind and says so when there are more — an older
payment is then not offered — and says so when they could not be read, rather than that
there are none. Tick
the one it reverses — a payment, or credit a line kept for the customer (*Credit kept from
invoice 1001*) — or choose **No payment is removed; the note says why** and write the
note, then click **Handle the reversal**. Each chosen payment is removed with the reason
"Reversed by the bank", each chosen credit is taken back — refused while the customer has
used it — and the line it came from is never applied again. A payment removed here goes
as it would from the invoice: the credit kept beside it is taken back (refused while the
customer has used it), and an invoice it reopens gets back what a credit note had moved
to the customer's credit. A payment made from the customer's credit is no bank's to take
back: remove it on the invoice. Without a
payment or a note the reversal is refused, in words. A reversal that names the wrong
payment cannot be undone: register that payment again by hand.

**Duplicates.** **Confirm duplicate**, with an optional note, keeps the line and registers
nothing. **Treat as distinct** makes a duplicate row a payment of its own, back in the
queue as a possible duplicate, ready to **Apply**; it is refused when the bank reversed a
payment of the line it repeats, since that money went back.

**Reopen.** A resolved line — or a matched one whose payments were all removed — goes back
to the queue with **Reopen**, with its reason. It is refused while a payment registered from
the line still stands (remove it on the invoice first); a line the bank reversed a payment
of is never offered it.

Every action is checked again as it is made: a line someone else dealt with meanwhile is
refused, in words, and nothing changes.

A bank line is in NOK. A line whose KID names an invoice in another currency is never
paid automatically: it waits as *The invoice is in another currency*. **Apply** asks, for
that invoice, the amount it pays in the invoice's currency and the line's share in NOK;
**Keep as credit** pays it the same way and keeps what is left of the line as the
customer's credit in NOK.

## Reminders

Vantigo sends reminders for overdue invoices: letters with the fee, the compensation and
the late interest the law allows, by e-mail or on paper
([reminders](/en/reference/invoices/#reminders)). What they claim is kept apart from what
the invoice itself is for, and every figure in a letter is fixed on the day it is sent.

**An invoice's letters.** An issued invoice's page has a **Reminders** card. At its top it
says what comes next, as Vantigo judges it today: *Next: a reminder*, *Next: a debt
collection notice* or *Next: hand the invoice to a collection agency* — a suggestion;
Vantigo never does it itself — from a day, with the letter as it would go today: its total,
its deadline, its fee, compensation and interest. Or it says why no letter goes — the
invoice is on hold, handed off, the customer is not to be reminded, reminders are switched
off, a letter is on its way, the last letter's deadline has not passed, no delivery by the
due date is recorded, a collection rate is missing for a half-year, or the regime is not
reviewed — and why a letter claims less than it might, such as *No fee: fewer than 14 days
have passed since the last letter.* Below it, each letter by its number: a **Reminder**,
a reminder announcing the hand-off to collection, or a **Debt collection notice**; how it
goes (**E-mail**, with the address, or **Paper**); its status — **Queued**, **Awaiting
print**, **Printed, not confirmed posted** (with its print batch), **Sent**, **Failed** or
**Withdrawn** — with why a queued letter waits, why a failed one failed, and why and by whom
one was withdrawn; its date, deadline and total. A printed or sent letter's **PDF** is
downloaded beside it by anyone who can read the invoice. Someone with `invoices:payments`
can **Withdraw** a letter not yet sent, with a reason — a printed one may already be in the
post, so pull it first; one being e-mailed at that moment is refused — and **Send again** a
failed one.

**The overdue list and reminder runs.** Vantigo judges every overdue invoice: what comes
next, with the letter as it would go today, and whether the bank data is recent enough to
trust. Someone with `invoices:payments` previews a run and then makes it: the letters are
created, by e-mail to the customer's reminder address or on paper, and their figures are
fixed when they are sent. Both are under **Overdue**
([Overdue invoices and reminders](#overdue-invoices-and-reminders); the reference's
[overdue list](/en/reference/invoices/#the-overdue-list) and
[runs](/en/reference/invoices/#runs)).

**Paid on the deadline.** A payment ordered on a letter's deadline is on time, and the
bank may book it days later. An OCR giro file says when a payment was ordered; a camt.054
file does not, so a payment from one is judged by the day it was booked. The default
grace of 3 days after a deadline, before the next letter, covers a payment ordered on the
deadline and booked after an ordinary long weekend; Easter can take longer, and the
confirmation a run asks for when the latest bank file is old is the guard then. With a
grace of 1 day such a payment could draw a second fee that is never waived: keep the
grace at 3 days or more when your bank files are camt.054.

**Previewing part of the list.** A preview can be narrowed to one customer or to invoices
due before a day, as the overdue list can — and must be, when more than 5 000 invoices are
overdue.

**How a letter by e-mail is sent.** Vantigo sends the e-mailed letters itself, in the
background, one at a time. Each is judged again on the day it goes: its date, its deadline
— at least 14 days on — its fee and its interest are that day's, not the run's, and a
letter that would leave after midnight is judged again on the new day; an invoice
paid, put on hold or handed off meanwhile gets no letter, and the letter is withdrawn with
the reason. The letter is a PDF, attached to a short e-mail in the customer's language, sent
from the channel chosen under **Sending**, with replies going to your invoicing e-mail.
When sending is disabled, or the chosen channel cannot send, the attempt fails with *Sending
is disabled in Invoice settings, or the chosen channel cannot send.* and is tried again once
a channel is chosen — within the 48 hours after which a letter that cannot go is failed. A letter whose rates or regime review are
missing waits, and goes once they are in place. A letter the mail server keeps refusing
fails after 48 hours; it can then be sent again or withdrawn from the **Reminders** card
([letters](/en/reference/invoices/#letters), [the worker](/en/reference/invoices/#the-worker)).

**Letters on paper.** A paper letter goes when it is posted. Someone with
`invoices:payments` prints the letters awaiting print for the day they will be posted —
today or up to a week ahead — and each is judged for that day: its date, its deadline and
its fee are the posting day's. A letter that cannot go that day is left out and named:
withdrawn meanwhile, waiting for a rate or the regime review, or no longer due — the
invoice paid, put on hold or handed off. The batch's letters come as one PDF, which can be
downloaded again. Once the batch is in the post, confirm it was posted that day, and its
letters are sent; a fee the day no longer supports — the invoice paid, put on hold or
handed off since printing — is waived. Posted on another day, the batch must be printed
again for the day it goes. A batch confirmed posted, or reprinted, while it is still being
printed keeps the letters already printed in it; the rest are named and wait for another
batch. This is done under **Overdue** → **Paper letters**
([Printing and posting paper letters](#printing-and-posting-paper-letters); the
reference's [paper and posting](/en/reference/invoices/#paper-and-posting)).

An invoice whose AvtaleGiro debit the bank has accepted waits for it: its first letter
is not sent until a business day after the due date has passed unpaid, and until then
its next action is **Waiting** with the reason AvtaleGiro
([Sending as eFaktura](#sending-as-efaktura)).

### Overdue invoices and reminders

**Overdue** in the sidebar lists every overdue invoice to anyone with `invoices:access`,
each judged as of today. A row shows the invoice, the customer — marked **On hold**,
**Handed off**, **Reminded without charges**, **Not reminded** or **Not delivered by the
due date** when that applies — the due date, the days overdue, what is open, the charges
outstanding, the interest a letter today would claim, the last letter and its status, and
what comes next: a **Reminder**, a **Debt collection notice** or **Hand off to
collection** from a day, **Waiting** until a day, or **Blocked** — each with its reasons in
words, the same ones the invoice's **Reminders** card gives. Filter by customer, next
action and due date; **Also paid invoices with charges outstanding** adds the paid
invoices whose fee or interest is still owed. More than 5 000 overdue invoices must be
narrowed by customer or due date.

Above the list stands the bank data's freshness: *Bank data booked up to …*, or **The
bank data is old** when the latest booking imported — or the earliest day the bank feed
read any of its accounts through — is older than the reminder settings' stale limit,
always when there is neither, and whenever an account the bank feed reads is not read yet,
is **Refused**, **Failing** or **Key refused**, or holds a payment it could not match,
since payments may be missing. Letters judged on old bank
data may claim charges on invoices already paid. When an account is imported as OCR giro,
a note says payments without a KID never reach such a file: **register the payments
without a KID by hand first, then make the run**.

With `invoices:payments`, **Send reminders** opens the preview of a run, narrowed to the
customer and due date the list is filtered by. It shows every letter as it would go today:
its kind, how it goes and to whom — on paper when the customer wants e-mail but has no
reminder address, or when sending is disabled or the chosen channel cannot send, each said
beside it — its
deadline, its total with the fee, compensation and interest, and why it claims less than
it might. Every letter is chosen to begin with; untick those not to send. Below them are
the invoices that get no letter today, with why, and above them the warnings: a collection
rate missing for a half-year, or the regime review lapsed. When the bank data is old and a
chosen letter claims a charge, tick **The bank data is old: make the run with its charges
anyway** — or import the latest bank file first; letters without charges are never held
back by it. **Send N letters** makes the run, at most 500 letters at a time. It says how
many letters were made, names each invoice it skipped — paid since the preview, another
letter on its way, put on hold, or the customer anonymised — and links to the run's own
page: its letters with their status, counted, where a letter not yet sent can be
withdrawn and a failed one sent again. The runs are listed under the overdue list. Every
refusal is said in words; a missing collection rate names the rate and the half-year.

**Bad-debt relief in the VAT return.** One of the grounds on which a claim counts as
finally lost for VAT is that it is a customer receivable not paid six months after its due
date, despite **at least three reminders at normal intervals and the activity on the
creditor's part that the circumstances call for**
([merverdiavgiftsforskriften § 4-7-1 first paragraph b](https://lovdata.no/forskrift/2009-12-15-1540/§4-7-1));
the paragraph's other grounds include collection that has failed. A debt collection notice
counts as one of the three reminders
([KMVA 8156](https://www.skatteetaten.no/en/rettskilder/type/vedtak/klagenemnda-for-merverdiavgift/kmva-8156/)).
With the default settings Vantigo sends two letters before it suggests the hand-off. For
three, set **Reminders before the debt collection notice** to 2 in the reminder settings:
under the 1988 act the third letter is the debt collection notice, which needs **Send a
debt collection notice** on; under the new act it is the reminder announcing the hand-off.
Three letters are reached only once a delivery on or before the due date is recorded:
without one, Vantigo sends at most two reminders, both without charges, and the invoice is
marked **Not delivered by the due date** on **Overdue**. Letters alone may not be enough:
in KMVA 8156 the VAT appeals board (Klagenemnda for merverdiavgift) faulted two debt
collection notices that were never followed by collection, so record what else you did to
recover the claim. The letters on each invoice's **Reminders** card are the record of what
was sent.

### Printing and posting paper letters

**Overdue** → **Paper letters** (with `invoices:payments`) lists the letters awaiting
print, each with its invoice and the run that made it, all chosen to begin with. Choose the
**Posting day** — today or one of the next 7 days — and **Print N letters**: each letter
is judged for that day, and its date, deadline and fee are that day's. The answer names
the batch, with **Download the batch** for its PDF, and every letter left out and why —
withdrawn or printed in another batch meanwhile, waiting for a collection rate or the
regime review, or withdrawn because the invoice was paid, put on hold or handed off since.
A letter left out for a rate or the review stays awaiting print.

**Print batches** lists the batches with their posting day and state: **Printed, not
confirmed posted**, **Posted on** a day, or **Reprinted**; each batch's PDF can be
downloaded again. Once the batch is in the post, **Confirm posted** and choose the day it
went — today or an earlier day; a later day is never offered. Only its posting day is
accepted: posted on another day, the confirmation is refused in words and offers
**Reprint**, which returns its letters to awaiting print, to be printed for the day they
go. A batch for a later day offers no confirmation until that day. A confirmed batch's
letters are sent; the answer names each letter whose fee or compensation was waived as
claimed in error, and why — the invoice paid, put on hold or handed off since printing —
and any letter withdrawn since printing, which was not sent.

### Charges

The invoice page's **Reminder charges** card shows what the letters claim, apart from the
invoice's own open amount: **Claimed** — the fees and the compensation the sent letters
claimed, and the latest letter's interest — **Waived**, **Paid** and **Outstanding**, and
**Charges owed back** when a charge was paid and then waived (the refund is made outside
Vantigo). When late interest is on, it also says the interest accrued to today — a figure
only; a letter claims it. Below, every charge payment, a removed one struck through with its
reason, and every waiver ([charges](/en/reference/invoices/#charges)).

Someone with `invoices:payments` clicks **Register a charge payment** while charges are
outstanding: **Paid on** (today, on or after the issue date and not after today) and
**Amount** — prefilled with the charges outstanding, and never more: an overpayment is
refused with the outstanding named — with a **Reference** and a **Note**. A charge payment
pays the fees and the compensation first, the oldest letter first, then the interest. A
wrong one is removed with a reason, as a payment is. A payment of the invoice itself is
registered on the **Payments** card; a bank payment that covers both is split in the
exception queue.

### Waiving a charge

Click **Waive** on the **Reminder charges** card (`invoices:payments`) and tick what to
release: the fee or the compensation of a sent letter — the letter's whole charge — or the
interest the latest letter claimed, which is waived as an amount: what it claimed and is
still unpaid, nothing accrued since. Choose the **Reason** — *The objection was upheld*,
*Claimed in error* or *Goodwill* — and add a note. A waiver is never removed. The waivers
list each charge with its letter, the amount, the reason and who waived it and when; an
interest waiver names the day its letter claimed the interest through, and a waiver the
bank match made says *Paid by the deadline after all*. A charge that is not claimed, or is
waived already, is refused in words. The letters themselves are history and keep what they
said.

### Recording a delivery

A reminder may claim a fee, compensation or interest only on an invoice delivered by its due
date: by e-mail, as EHF, or recorded by hand. When you handed the invoice over or posted it,
click **Record a delivery** on the **Deliveries** card (`invoices:issue`), choose **Handed
over** or **Posted**, the day — from the issue date to today — and a note, and click
**Record**. The card lists the records under **Recorded by hand**, with who recorded each. A
mistaken record is removed with a reason and stays, struck through; Vantigo refuses the
removal while a reminder's charge rests on that delivery alone — waive those charges as
*Claimed in error* first ([the delivery fact](/en/reference/invoices/#the-delivery-fact)).
Without a delivery by the due date, only fee-free reminders go, and neither a debt
collection notice nor the hand-off.

### A disputed invoice

When the customer disputes an invoice, someone with `invoices:payments` clicks **Put on
hold** on the **Dispute** card and says what is disputed. While it is held no reminder goes,
the late interest keeps running, and payments are still registered. Letters not yet gone
are withdrawn; a printed letter — it may be in the post — and one being e-mailed at that
moment are not, and the page names them under **Letters that were not withdrawn**, each
printed one with **Withdraw** once you have pulled it.

**Lift the hold** asks *Was the objection obviously groundless?* The answer starts at
**No — it had reasonable grounds**: every fee and compensation claimed on the invoice is
then waived (the objection upheld), and none is claimed on it again — the card says so
afterwards. Only **Yes — it was obviously groundless** keeps the charges. Late interest is
not a cost and runs on either way
([holds](/en/reference/invoices/#holds-and-the-hand-off-to-collection)).

### Handing an invoice to collection

Vantigo does not send claims to a collection agency; it records that you did. On the
**Collection** card (`invoices:payments`), **Export for the agency** downloads this
invoice's collection file — the amount owed apart from the fees and interest, and what was
waived in a column of its own. Then click **Hand off to collection** and give the day it
was handed over (not before the issue date, not after today), the **Collection agency** and
**The agency's case number**. An invoice with no delivery recorded by its due date is
refused in words: if it was delivered, click **It was delivered: record the delivery**;
otherwise tick **Hand it off anyway, without a delivery by the due date** and hand it off
again. As with a hold, the letters not yet gone are withdrawn and the printed ones named.

While it is handed off no letter goes, and payments are still registered: the
**Payments** card says *Report every payment you receive directly to the agency.* When the
claim comes back, **Withdraw the hand-off** with the day and the reason; letters may follow
again.

### Reminder settings, the regime and rates

Under **Invoice settings** (`invoices:manage`) the **Reminders** card sets when reminders go
and what they claim; a change applies to the letters made afterwards:

- **Offer reminders** — off, no letter is made.
- **First reminder, days after the due date** (1 to 60), **Each letter's deadline, in days**
  (14 to 60 — the law asks at least 14), **Grace days after a deadline** (1 to 10) and
  **Reminders before the debt collection notice** (0 to 2).
- **Send a debt collection notice** — your own inkassovarsel, under the 1988 act only.
- **Charge to a person** (the reminder fee or nothing) and **Charge to a business** (the
  reminder fee, the business compensation or nothing — never both), and **Claim late
  interest**.
- **Bank data is old after, in days** (1 to 30): a run that claims charges on older bank
  data asks you to confirm it.
- **The collection-law regime**: the new debt collection act takes effect on a day not yet
  set, and from that day no letter carries a fee. **The new act applies from** stays empty
  until the day is known. **Regime reviewed through** is the last day a fee or a notice is
  made under the 1988 act without anyone having looked again — at most a year ahead; the card
  says who reviewed it last. Past it, fee-bearing letters and notices wait.

If a colleague saved the settings while you edited, the card says **The reminder settings
changed** and offers **Reload**.

The **Collection rates** card lists the **Late interest rate**, the **Business
compensation** and the **Inkassosats** as dated rows that Vantigo's releases fill in, each in
force from its day until the next of its kind; the row in force today is marked **In force**.
**Add a rate** adds a row ahead of a release: its kind, the day it takes effect — after
today and after the latest printed or sent letter, and on 1 January or 1 July for the
interest rate and the compensation — its value within the kind's bounds (interest 0.01 to
30 percent; compensation 100 to 2 000 and inkassosats 100 to 5 000 kroner) and the
regulation. A row of the same kind and day is refused in words. Your own rows not yet in
force that no letter used can be deleted; a release's rows never. When a release brings
another value for a row a manager added, the card warns and marks the row with the
release's value ([collection rates](/en/reference/invoices/#collection-rates)).

### A customer's reminder policy

A customer's **Invoices** tab ends with the **Reminder policy** card: **Normal** (letters as
the reminder settings make them), **No charges** (letters without a fee, compensation or
interest) or **No reminders** (no letter at all; the customer's overdue invoices are still
listed), with a note and who set it. Anyone with `invoices:access` reads it; someone with
`invoices:payments` changes it and clicks **Save**. A customer with no invoice or draft
here, or one anonymised, takes no policy, and the card says so. When two customers are
merged the stricter policy wins.

An invoice in another currency is reminded of as any other, but its letters claim
neither a reminder fee nor the compensation — both are NOK amounts written for
Norwegian debtors. Late-payment interest is still computed, in the invoice's currency.

## Sending a document by e-mail

### Choosing where documents are sent from

Documents and reminder letters go out to your customers from **a channel you choose**,
never from the mail server the administrator set up for Vantigo's own mail. Open
**Invoice settings** and find the **Sending** card, **Documents and reminders are sent
from**: a list with each mail channel of [Communications](/en/user/communications/#set-up-a-channel)
— its name, its address and a badge with its provider, **SMTP** or **Microsoft 365** — and
**Disabled**. Choose one and click **Save** with the rest of the settings (it needs
`invoices:manage`, like the rest of the page).

- A channel marked **Cannot send** — an SMTP channel without stored credentials, or a
  Microsoft 365 channel while its provider is off — is shown but cannot be chosen anew.
  One that is already chosen stays selected, and sends nothing until it is mended.
- A channel that has been deactivated, or is gone, reads **Disabled — the channel no longer
  exists**. Nothing is sent until you choose another; the setting is never changed behind
  your back.
- **Disabled**, which is where a new installation starts, sends nothing by e-mail: the
  **Send** button is not there, and a customer who wants reminders by e-mail gets paper
  letters instead. Issuing never needs a channel, and sending as EHF is a separate setting.
- With no channels yet the card says so and points to **Channels** in Communications.

### Sending

Open an issued invoice or credit note and click **Send**. The button needs
`invoices:issue` and a channel chosen under **Sending** that can send; otherwise the button
is not there, and the settings page says so.

The dialog **Send by e-mail** opens with the **Recipient** prefilled from the
customer's invoice e-mail in their billing profile — the address as it is today, not as
it was at issue. Change it to send the document elsewhere; only *a bare e-mail address,
such as faktura@example.no* is accepted. When the customer has no invoice e-mail, or the
address could not be read, the field starts empty and you enter one.

Above the field the dialog shows what you should know before sending. Two are red and
cannot be missed: **The customer expects EHF** and, from 1 January 2027 for a Norwegian
business, **An e-invoice is required** — an e-mailed PDF does not meet the e-invoicing
duty; when the document could go as EHF instead, the first says so
([e-mail or EHF](#when-the-customer-expects-ehf-but-you-e-mail)). The rest are notes: the
buyer is a Norwegian business (before 2027), or the customer prefers eFaktura or paper.
None of them stops the send. On an invoice that is
partly paid or credited a note says the e-mail asks only for the outstanding amount; on
a settled one, that it says nothing is due.

Below the recipient, **Message** takes an optional personal message of up to 2,000
characters — *Shown above the standard text in the e-mail.* It goes in as you type it,
after the greeting, line breaks kept, and is never a template: the next send starts
empty.

Click **Send**. The mail goes at once, from the chosen channel's address under the seller's
name, with the stored PDF attached and a short text — *Faktura 1001 fra <seller>* or *Invoice 1001 from <seller>* in the buyer's
language — asking for the open amount to the seller's account, marked with the invoice's KID when
it has one and with its number otherwise; replies go to the e-mail
in the settings ([the texts](/en/reference/invoices/#sending-a-document)). The e-mail is
both plain text and a simple formatted version that says the same, with the logo the
document was issued with at the top when it has one. A message
confirms *Sent to …*, and the **Deliveries** card on the document gains a row with
**Sent**, **To** and **Subject**, and the personal message under the subject — collapsed
to its first line, **Show the message** opens it. The **To** column and the message are
shown only to people with `invoices:issue`; others see when and under which subject each
send went. When the customer is anonymised, the address and the message are removed from
the row.

A send is refused when the customer has been anonymised (*The customer has been
anonymised and is not contacted again*), when there is no address, when the document
store is unavailable, or after more than 60 sends in ten minutes from one place. When
sending is disabled or the chosen channel cannot send, the dialog says *Sending is disabled
in Invoice settings, or the chosen channel cannot send.* — choose a channel as above. If the
mail server does not confirm the send, the dialog says *The mail server did not confirm
the e-mail. Nothing was recorded; it may still have arrived. Check with the customer
before sending again.* A row under **Deliveries** means the mail server accepted the
mail, not that it arrived: a bounce goes to the channel's own mailbox and is not
recorded here. Sending the same document again is allowed and logged again.

## Sending as EHF

Sending as EHF hands an issued invoice or credit note to the customer's own system over
the Peppol network, with its PDF inside. It needs `invoices:issue` and an installation
set up for it — the card **E-invoicing** in the settings says *Sending as EHF is
available* ([Set up e-invoicing](#set-up-e-invoicing)) — and a document issued to a
customer who had a Peppol id at the time.

### Send an invoice as EHF

Open the issued document. Which button comes first depends on the customer:

- When the customer's billing profile prefers EHF — or the customer has a Peppol id and
  no preference — and the document can be sent, **Send as EHF** is the page's main
  button, beside **Download PDF**, and **Send** (by e-mail) stands beside it as the
  second choice.
- Otherwise **Send as EHF** sits on the card **E-invoice (EHF)**, offered while the
  document can be sent.

When it cannot be sent, the card says why, in the same words a refused send would use
(below) — or, when the installation is not set up, *This installation cannot send EHF
yet: see E-invoicing in the invoice settings.*

Click **Send as EHF**. The dialog names where the document goes — *To Peppol id
0192:…*, the id the document was issued with — and the document and its amount, and
explains what happens: *Before the document is queued, the Peppol network is asked
whether the receiver accepts this kind of document. An access point then delivers it,
and the E-invoice card follows it.* If the document has already gone by e-mail, a note
says *This document has already been sent by e-mail*; sending it as EHF as well is
allowed. Click **Send as EHF** in the dialog. The message *Queued for sending as EHF*
confirms it, and the card shows **Queued**.

A send can be refused; the dialog then says *Could not send as EHF* and why:

- *The document was issued to a buyer without a Peppol id, so it cannot be sent as EHF.
  Send it by e-mail, or credit it and issue it again once the customer has one.* The
  document keeps the customer as they were at issue, so adding the Peppol id to the
  customer afterwards does not help this document.
- *EHF needs the buyer's reference or an order reference, and the document has neither.
  Credit it and issue it again with one.* This is the trap the draft warns about.
- *The document is already on its way as EHF, or delivered. Cancel or resolve that
  transmission first.*
- *The document's EHF breaks a Peppol rule, so it cannot be sent as EHF*, followed by
  *The rules it breaks:* — a line in VAT category K is said in words (*A line is in VAT
  category K (intra-community supply), which is not sent as EHF*), any other rule by its
  official id. Send such a document by e-mail.
- *The receiver does not accept this document as EHF on the Peppol network. Send it by
  e-mail instead*, with what the network answered: *The receiver is not registered on
  the Peppol network*, or *The receiver is registered on the Peppol network, but does
  not accept this kind of document* — some receivers take invoices but not credit
  notes.
- *The Peppol network could not be asked whether the receiver accepts EHF. Try again.*
- That e-invoicing is unavailable on this installation: the operator's switch or the
  Peppol lookup is off, or the access point's credentials or the seller's Peppol id are
  missing or can no longer be read. Someone with `invoices:manage` looks at
  **E-invoicing** in the settings.
- *The document store is unavailable*, *The customer has been anonymised and is not
  contacted again*, or more than 60 sends as EHF in ten minutes from one place.

### Following it on the E-invoice card

Every issued document has the card **E-invoice (EHF)** beside **Deliveries**. It
shows the latest state in words, with when it was queued, submitted, delivered or
failed, and — to people with `invoices:issue` — the provider's reference and the reason
a transmission failed. Below, **Transmissions** lists every attempt, newest first, with
when it was **Queued**, its **Status** and the **Receiver**.

| The card says | What it means for you |
| --- | --- |
| **Not sent** | *Not sent as EHF yet.* |
| **Queued** | Vantigo holds it and hands it to the access point within seconds. Until Vantigo first tries to hand it over, it can be cancelled. |
| **Submitted** | The access point has it and is delivering it. Nothing to do: Vantigo hears from the provider and checks with it, after five minutes, again after fifteen, then hourly. |
| **Delivered to the receiver's access point** | The receiver's access point confirmed it got the document. That is the strongest proof Peppol gives — not that someone has read or approved it. The document cannot be sent as EHF again. |
| **Failed** | It was not delivered: the access point refused it, the receiver has left the network, or it sat in the queue for two days without reaching the provider. Read the reason, fix what it names, and send again — **Send as EHF** is offered once more — or send by e-mail. |
| **Unconfirmed – needs a check with the provider** | Vantigo cannot tell whether it arrived: the provider took it but has not confirmed delivery in seven days, or the hand-over was cut off and the provider may or may not have it. A new send waits until a person resolves it. |
| **Cancelled** | Someone cancelled it before it was handed over. It can be sent again. |

**Cancel the transmission** is offered on a queued row to people with `invoices:issue`,
until Vantigo has tried to hand the document to the access point; then the button goes,
and the outcome decides. If the hand-over starts while you click, the answer is *The
transmission may already have reached the access point, so it can no longer be
cancelled* — wait for its outcome instead.

**Resolve** is offered on an unconfirmed row. First check with the provider: look the
submission up in Storecove by the provider reference on the card, or by when it was
queued — or ask whoever in your company holds the Storecove account — and see whether it
was delivered to the receiver's access point or failed. If the provider cannot tell, ask
the customer whether they received the invoice. Then, in **Resolve the unconfirmed
transmission**, choose the **Outcome**, **Delivered** or **Failed**, write **What the
provider said** (1 to 500 characters) and click **Resolve**: *The transmission is
resolved*, and the row shows the note as *Resolved: …*. **Delivered** closes it.
**Failed** lets you send the document again, and that send carries the very same EHF, so
that if the first one did arrive after all, the customer has two copies of one document,
never two different ones. Vantigo also keeps asking the provider about an unconfirmed
transmission once a day for thirty days, and resolves it on its own — delivered, or
failed if Storecove's event says so — if the provider finally answers; the row's note
then says the provider resolved it, and a send after such a failure carries a fresh EHF.

**Download EHF (XML)** on each row downloads the EHF exactly as Vantigo stored it when
it was queued, named like the PDF with the transmission's number added —
`invoice-1001-1001.xml` or `faktura-1001-1001.xml` — to anyone with `invoices:access`. The
access point rebuilds the EHF it delivers from this file; the copy it actually delivered
is kept with its receipt in the installation's document store.

### When the customer expects EHF but you e-mail

E-mail stays possible for every document, and neither channel stops the other. When the
customer's billing profile prefers EHF and the document can be sent as EHF, the dialog
**Send by e-mail** shows the red **The customer expects EHF**: *This customer expects
EHF, and this document can be sent as EHF. An e-mailed PDF does not meet the
e-invoicing duty.* Close it and use **Send as EHF** instead, unless you have agreed
otherwise with the customer. When the document is already on its way as EHF, or
delivered, the e-mail dialog notes *This document is already on its way as EHF, or
delivered*; an e-mail then sends the customer a second copy.

## Sending as eFaktura

eFaktura puts an invoice in a private customer's online bank, where they approve it with
a click — and, when they have an **AvtaleGiro** agreement with you, the bank also
debits it on the due date. Vantigo sends both through Mastercard Payment Services (MPS),
with Vantigo as the submitter and your company as the issuer. It needs `invoices:issue`,
an installation the operator has set up for it
([eFaktura and AvtaleGiro](/en/admin/e-invoicing/#efaktura-and-avtalegiro-through-mastercard-payment-services)),
and your own eFaktura agreement with your bank, entered under **eFaktura and
AvtaleGiro** in the settings (below).

### Who can get eFaktura

eFaktura is for persons. Vantigo finds the person at MPS by the customer's phone,
e-mail, date of birth, name and invoice address — never by a national identity number,
which Vantigo does not hold. The more of these the customer has, the better the
match: two of phone, e-mail and date of birth are enough on their own; with only one,
the name or the address must match as well. The date of birth is set on the customer's
**Contact & addresses** card (Customers).

The answer is kept for seven days and asked again before a send when it is older. On
the customer's **Invoices** tab the card **eFaktura** shows it — **Found**, **Not
found**, **Blocked** (the person has blocked eFaktura from you) or **Ambiguous** (more
than one person matches) — with when it was checked. **Check eFaktura** asks again now.
A person found is sent to when they accept everything in their bank, or have an eFaktura
agreement with you.

### Set up eFaktura and AvtaleGiro

In **Invoice settings**, the card **eFaktura and AvtaleGiro** (`invoices:manage`) holds
your agreements as your bank registered them at MPS:

- **eFaktura agreement** and **AvtaleGiro agreement**: **None**, **Pending** or
  **Active**. Sending as eFaktura needs the first **Active**.
- **Name in the online bank**, at most 40 characters, the name the bank shows the
  invoice under.
- **AvtaleGiro short name**, at most 10 characters, and **AvtaleGiro account**, the 11
  digits the debits are paid into — both needed for AvtaleGiro.

Click **Save**, then **Verify**: *Verified*, *Refused* or *Not reached*. When the card
says *This installation is not set up to send eFaktura yet*, the operator has not turned
it on. The card also shows how many eFaktura were sent each month — MPS and the bank
charge per invoice, and those fees are your company's.

**AvtaleGiro** is a switch on the same card. Turning it on needs the KID agreement
([below](#avtalegiro-and-the-kid)) and an active AvtaleGiro agreement with its account,
and is refused when your KID has no room for the customer KIDs. While it is on, every
person's invoice prints a line under the payment details — *AvtaleGiro: opprett avtale i
nettbanken med KID 9…* — the KID the customer creates their AvtaleGiro agreement with in
their online bank. Vantigo reads the agreements from MPS once a day. One whose KID names
no customer is listed under **AvtaleGiro agreements without a customer**: type the
customer's id and click **Assign to customer** (`invoices:payments`). The agreement's KID
carries the customer number it was made for; assigning it to a customer with another
number needs **The KID names another customer number** ticked and a reason, which is
kept. Only a person who is not merged away or anonymised can be assigned one.

### Send an invoice as eFaktura

Open the issued invoice and click **Send as eFaktura**, shown when the invoice can go.
The dialog explains: *The invoice goes to the customer's online bank. When the customer
has an AvtaleGiro agreement and the due date leaves the bank time, it is collected by
AvtaleGiro too.* Click **Send as eFaktura**. The message says *Queued for sending as
eFaktura.*, and either *AvtaleGiro goes with it.* or why not:

- *the customer has no active AvtaleGiro agreement*;
- *the due date is too close for the bank* — AvtaleGiro needs the due date at least
  four days after the next working day, counted from 14:00;
- *the amount is above the customer's AvtaleGiro limit*.

The eFaktura then goes alone, and the customer pays it in their bank.

A send can be refused, and the dialog says *Could not send as eFaktura* and why: the
due date must be at least three days and at most twelve months ahead; the invoice must
be in NOK and carry a KID; *The customer cannot be sent eFaktura*, with whether they were
not found, block you, have no agreement with you or match more than one person; or the
invoice is already sent as eFaktura.

**Credit notes** cannot be sent as eFaktura — the network carries none. The dialog says
*Credit notes cannot be sent as eFaktura. Send it by e-mail or post.* Issuing a credit
note on an invoice with an AvtaleGiro debit asks for the debit to be stopped: until 14:00
the day before the due date the bank stops it, and the card says **stopped**; after that
it is too late — *It was too late to cancel the debit. A surplus becomes the customer's
credit.*

The same happens when the invoice is **settled another way** while its debit is still
coming — paid by hand, with the customer's credit, by a bank payment applied from the
queue or split across invoices, rounded off or written off: Vantigo asks the bank to stop
the debit within a minute or so. If it is too late, the debit still comes, but it never
pays the invoice twice: what the invoice no longer has open is kept as the customer's
credit, and the debit is marked **paid**. A debit from the bank feed waits in the queue
for **Keep the rest as credit**.

### Following it on the eFaktura card

The card **eFaktura** beside **E-invoice (EHF)** shows the state — **Queued**,
**Submitted**, **In the online bank**, **Failed**, **Awaiting confirmation** or
**Cancelled** — every send with whether it went with AvtaleGiro, and the AvtaleGiro
debit: *sent to the bank*, *will be debited*, *refused*, *being cancelled*, *stopped*,
*paid* or *not paid*, with its amount and due date. *The bank notes that the amount is
above the customer's limit* when the bank flags it. A debit is paid when the bank's file arrives
and its KID — the customer's AvtaleGiro KID — matches the debit due that day with that
amount; Vantigo then registers the payment and marks the debit **paid**. A debit with a
customer KID that fits no debit waits in the exception queue as *No invoice has this KID*.

A debit no bank file has paid five business days after its due date is *not paid*,
and the invoice is then reminded of as any other; a debit that comes later still pays
it.

**Awaiting confirmation** means Vantigo handed the eFaktura over but never heard back,
or MPS has given no outcome for seven days. Vantigo keeps asking MPS once a day, by the
send's own reference, for 37 days, and settles it on its own when MPS answers — failed,
if MPS never received it. A person can settle it sooner: check with your bank or MPS,
then click **Resolve** on the row, choose **Delivered** or **Failed** and write what you
learned. An AvtaleGiro debit the bank had not yet accepted is then stopped on Vantigo's
side; if the bank does debit it after all, the payment waits in the exception queue for
a person.

An invoice with an AvtaleGiro debit the bank will make is not reminded of until a
business day after the due date has passed unpaid; the reminder says *waiting* with the
reason AvtaleGiro until then.

## Sending many documents at once

**Send all** sends many issued documents in one go, each the way its customer gets
invoices ([how it works](/en/reference/invoices/#send-all)). It needs `invoices:issue`.

### Choose documents on the list

On **Invoices**, tick the box in front of each document to send, or the box in the
header row to choose every document on the page. Your choice stays while you page and
filter. A bar above the list says *N selected*, with **Send all** and **Clear**. A
draft can be chosen, but it is not sent: the bar says *1 draft is not sent: it is listed
as skipped.* At most 500 documents go in one Send all.

Click **Send all**. The dialog asks *Send N documents?* and explains: *Each goes by the
customer's chosen channel, or by eFaktura, EHF, e-mail or print as Vantigo picks. A
document already delivered is skipped.* Click **Send N documents**, and the Send all's own
page opens.

### Send a whole billing run

When a [billing run](#run-billing-for-every-customer) is **Done** or **Cancelled** and
has issued invoices, its page has **Send all** at the top. It sends every document the
run made. Below the customers, the card **Sending** lists the run's Send alls, each a
link to its page.

### How each document is sent

Vantigo picks the way for each document when it sends it, not when you click:

1. **The customer's chosen way first.** A customer whose billing profile says EHF,
   eFaktura, e-mail or paper gets exactly that. If that way refuses — no Peppol address,
   not found for eFaktura, no invoice e-mail — the document **Fails** with the reason,
   and nothing else is tried. Sending it another way is your call, from the document.
2. **A person without a choice** gets eFaktura if they are found for it, else e-mail
   when they have an invoice e-mail, else the document is left for **printing**.
3. **A business without a choice** gets EHF if its Peppol address takes the document,
   else e-mail.
4. **A credit note** never goes as eFaktura; it takes the next way.
5. **From 1 January 2027 a Norwegian business is never e-mailed** — any buyer whose
   organisation number is on the document, whatever the customer is registered as: an
   e-mailed PDF is no longer a lawful invoice to it. Without EHF, its document is **Skipped** with
   *A Norwegian business cannot receive EHF, and from 2027 an e-mailed PDF is not a lawful
   invoice to it.* Send it from the document once it can receive EHF.

eFaktura is never chosen while your installation cannot send it.

A document already delivered — e-mailed, sent as EHF or eFaktura, recorded as handed
over or posted, or left for printing or posted by an earlier Send all — is **Skipped** with
*Already delivered*, and so is one another Send all is sending right now. A document an
earlier Send all may have e-mailed — **Uncertain**, or **Failed** because the mail server
did not confirm it — is skipped too, with *An earlier Send all may have e-mailed it*. So
running Send all again, on a billing run or a selection, never sends a document twice. To
send one a second way, use the document's own **Send** buttons.

If the person who clicked **Send all** is no longer active, or no longer holds
`invoices:issue`, by the time a document's turn comes, it is **Skipped** with *The person who
asked for it is no longer active or no longer may send documents.* At most 500 documents
are sent in 10 minutes by one person or one integration.

### Follow a Send all

Its page counts the documents by outcome, shows a progress bar while they go, and
updates by itself. Each row names the document, the customer, the way it went and the
outcome:

- **Sent** — e-mailed;
- **Handed over** — queued as EHF or eFaktura; the document's own card follows it from
  there;
- **Awaiting print** — left for you to print and post;
- **Posted** — printed and marked posted;
- **Skipped** or **Failed** — with the reason in words;
- **Uncertain** — see below.

A way that is down for a moment — the Peppol network or the eFaktura provider not
answering, the document store unavailable — is tried again a few times by itself before
the document fails.

**Uncertain** means the server stopped while it was e-mailing the document, or the mail
server took the e-mail but its delivery could not be recorded. The e-mail may or may not
have gone. Vantigo never sends it again
by itself. Check with the customer, and send it from the document if it did not arrive.
A Send all with failed or uncertain documents is on the dashboard as *Send all N: M
documents not sent* for seven days.

### Print and post

When documents are **Awaiting print**, the page has **Download for printing**: one ZIP
with each document's PDF exactly as it was issued, named by its number. Print and post
them, then click **Mark as posted** and choose the day they went in the post. Each
invoice then has a delivery of kind *posted* on that day, as **Record a delivery** would
record it, and the rows say **Posted**.

## Vipps and pay links

Invoices takes payments with Vipps MobilePay: a pay link on an issued invoice that the
customer pays from their phone, and payment on site, where the customer scans a QR code
at the counter. A manager (`invoices:manage`) sets it up first, on two cards in
**Invoice settings**: **Vipps** and **Pay links and payment on site**.

### Set up Vipps

Vipps needs the company's agreement with Vipps MobilePay for integrated payments and the
keys of its **sales unit** from the Vipps business portal. On the **Vipps** card, fill
in **Sales unit (MSN)** — up to ten digits — **Client id**, **Client secret** and
**Subscription key**, and click **Save Vipps**. Enter all four the first time. Later you
may enter only what changes: a key field you leave empty is not sent, and the stored key
is kept. The keys are never shown again, not even to you; the card says **Keys stored**
once they are.

**Verify Vipps** asks Vipps whether it accepts the keys and the sales unit, and says
*Vipps accepts the keys and the sales unit*, *Vipps refused the keys* (enter them
again) or *Vipps could not be reached* (try again later). When Vipps refuses the keys at
any time, Invoices remembers it — the card says **Vipps refused the keys** and when —
and offers no Vipps payment until new keys are stored or a verify succeeds. Pay links
and payment on site that were left switched on then work again by themselves, without
being turned on or acknowledged again.

While a Vipps payment is in progress you cannot switch to another sales unit (MSN), nor
**Remove the Vipps keys**: Invoices still needs that sales unit to finish the payment.
New keys of the same sales unit — a new client id, client secret or subscription key —
can always be saved, so keys Vipps has refused can be replaced at any time.

### Pay links and payment on site

Two switches on the **Pay links and payment on site** card decide what Vipps is used
for. Anyone with `invoices:access` may read them; changing them needs
`invoices:manage`. Click **Save payment settings** after a change. If someone else saved
them meanwhile, your changes are not saved: the card says so and shows the settings as
they are now, for you to make your change again.

- **Pay links** put a link to a pay page on issued invoices. They need the **Sales terms
  address** and the **Privacy notice address** — both `https` addresses, which Vipps
  and the pay page show the customer — stored Vipps keys, and a pay page reachable from
  the internet, which your operator sets up (`PUBLIC_BASE_URL`); without it Invoices
  refuses to turn pay links on, and says so.
- **Payment on site** lets you take a Vipps payment from a customer standing in front of
  you. That is a cash sale (*kontantsalg*): the invoice is then a cash invoice
  (*kontantfaktura*) and must meet the rules for one. Turning it on needs the box
  *I have read the notice, and payment on site will be used only as it allows*;
  Invoices records who ticked it and when — the card says when — and forgets it when
  payment on site is turned off again.

While either switch is on, the card shows the kontantsalg notice in full, since showing
a customer a pay link on site is the same cash sale. It reads:

> **Payment on site is a cash sale (kontantsalg)**
>
> - Taking a Vipps payment from a customer standing in front of you is a cash sale
>   (kontantsalg), even though the customer gets an invoice: paying with Vipps counts as
>   cash.
> - Without a cash register (kassasystem), a cash sale is allowed only under the
>   bookkeeping regulation (bokføringsforskriften) § 5-4-1 third paragraph: for a
>   business that mainly sells on credit to customers it identifies, with a cash invoice
>   (kontantfaktura) for each sale.
> - A shop or counter sale needs a product-declared cash register (produkterklært
>   kassasystem). Do not turn payment on site on for such sales.
> - Name the buyer truthfully. Vantigo checks that a name and an address or an
>   organisation number are there, not that they are right.
> - Showing a customer on site an invoice's pay link or its QR code is the same cash
>   sale. That is why the app shows them on screen only while payment on site is on.

Both switches need stored Vipps keys to be turned on. Whether each is actually available
— switched on by your operator, keys not refused, the setting on — is what the Invoices
app goes by; a switch that is on but not available is explained on the card, with
`PUBLIC_BASE_URL` among the reasons for pay links.

### The pay link on an invoice

While pay links are available, every invoice you issue gets a pay link, and its PDF
prints **Pay with Vipps** (**Betal med Vipps** on a Norwegian invoice), the link and a
QR code of it under the payment details, so a customer reading the invoice at home can pay it from their phone.
The PDF is made once, when the invoice is issued, and never changes: an invoice issued
before pay links were turned on has no link in its PDF.

The link also travels with the invoice when you **send it by e-mail** — the e-mail says
*You can also pay with Vipps* (*Du kan også betale med Vipps* on a Norwegian invoice)
with the link — and with every **reminder letter**,
which adds that the link pays the invoice itself, while fees and interest are paid to
the account with the KID, or the invoice number when there is none. When you e-mail an
invoice that has no link, sending it makes one first. A quick invoice handed over on
site gets a link at issue only when payment on site is turned on; otherwise it gets one
when you e-mail it.

An issued invoice shows a **Pay link** card while it has a link or one could be made,
with the day the link was made. Someone with `invoices:issue` can **Revoke the link**
(Invoices asks first) and **Make a pay link** again: a revoked link no longer pays the
invoice, and e-mails and letters stop carrying it — a PDF made earlier keeps printing
it. The link itself, its QR code and **Copy link** are shown only to someone with
`invoices:issue`, and only while payment on site is turned on: showing a customer the
link where you stand is a cash sale (*kontantsalg*) too. Otherwise the card says that
the link travels with the e-mail and the letters, and why it is not on screen.

### What the customer sees on the pay page

The link opens the installation's **pay page** in the customer's browser. It works
without signing in, and on a phone as well as on a computer. Step by step:

1. **The invoice.** The page shows the seller's name and organisation number, the
   invoice number, the invoice date and the due date, the **Amount to pay** and the
   **KID**, with a line saying that the customer can pay by bank with the KID instead.
   It never shows the customer's own name or address. The page is in the customer's
   language as the invoice names it, Norwegian or English, and the customer can switch
   between **Norsk** and **English** at the top.
2. **The terms.** Links to your **Sales terms** and **Privacy notice**, and a box to
   tick: *I accept the seller's sales terms and privacy notice*. Without the tick,
   **Pay with Vipps** (*Betal med Vipps*) only asks for it.
3. **Vipps.** **Pay with Vipps** opens Vipps at once, where the customer approves the
   payment.
4. **Back on the pay page.** Vipps sends the customer back, and the page waits for
   Vipps to confirm: it checks every two seconds for the first minute, then every five
   seconds, for up to ten minutes, and only while the page is in view; when a check
   fails it waits longer each time, up to a minute, and when it has asked too often it
   stops and offers **Check again**. It then says **the payment went through and the
   invoice is paid**, that it **did not go through**, or that it was **cancelled or timed
   out** — with **Try again** in the same browser. If Vipps has not confirmed after ten
   minutes, the page says so and that the customer must not pay again; **Check again**
   asks once more. Opened in another browser than the one that started the payment,
   the page shows only the payment's outcome.

The link's code is taken out of the address bar as soon as the page has read it, so it
is not shown there or in a screenshot of the page; the browser tab keeps it for as long
as it is open.

The page cannot start a payment when the invoice is already paid or credited, when it
is with a collection agency (the customer is told to contact the agency), when the link
was revoked, when Vipps payments are not available, when a Vipps payment of the invoice
is already being completed, or when the amount open is below 1.00 or above
650 000.00 — the page says which, in plain words, and points to paying by bank with the
KID. At most five Vipps payments of one link can be in progress at once; the sixth payer
is asked to try again later, and revoking the link and making a new one starts afresh. A
link that names no invoice, and a customer who tries too often in a short while, are
told so too.

Every Vipps payment started for an invoice is listed on its **Vipps payments** card,
whether it came from the pay page (**Pay link**) or was taken **On site**: its reference
at Vipps, its state — *Waiting for the customer*, *Approved by the customer*, *Being
taken*, *Paid*, *Outcome unknown*, *Could not be taken*, *Cancelled*, *Expired* and the
like — its amount, and what Vipps reported: approved, taken, released, refunded in the
Vipps portal, and what it holds on the invoice while it is being completed. An abandoned
one says when and why.

### Taking a payment on site

When the job is done and the customer wants to pay there and then, someone with
`invoices:issue` clicks **Take a Vipps payment now** on the invoice: the customer scans
a QR code with the Vipps app and approves the payment, and Vantigo registers it on the
invoice by itself. The button is shown only while payment on site is available and
something is open. The screen shows the QR code full size and follows the payment until
it is paid, cancelled or expired; a QR code lives ten minutes and is never printed.

A payment at handover is a cash sale (*kontantsalg*) — paying with Vipps counts as cash
— even though the customer gets an invoice. A business may take cash sales without a
cash register (*kassasystem*) only by writing a cash invoice (*kontantfaktura*) for each
one, and only if it mainly sells on credit to customers it knows: a shop or counter
sale needs a declared cash register. So Vantigo only lets you take a payment on site
when:

- payment on site is turned on, with the kontantsalg notice acknowledged by a manager
  ([pay links and payment on site](#pay-links-and-payment-on-site));
- the invoice is issued — never a draft or a credit note — and names the buyer, with an
  address or an organisation number, and the customer has not been anonymised. Name the
  buyer truthfully: Vantigo checks that the details are there, not that they are right.
  When they are missing, the screen says so and offers **Open the customer**;
- the payment is for the whole amount still open, and no other payment on site of the
  invoice is in progress. A payment request Vantigo gave up on blocks a new one until a
  manager abandons it ([when a Vipps payment needs you](#when-a-vipps-payment-needs-you)).

There is no way to take a payment without an invoice, for an unnamed customer, or as a
receipt only. Showing the customer the pay link or its QR code on site is the same cash
sale, which is why the link is only shown on screen while payment on site is on. A
customer who pays later, at home, makes an ordinary credit sale.

**Cancel the request** stops a request the customer has not approved; one they approved
is completed and registered. If the screen loses the QR code — the connection dropped —
click **Take a Vipps payment now** again: while the customer has not answered, the same
QR code is shown again (*The request already open is shown again*). One the customer has
approved is followed until it is paid, with no way to cancel it — the money may be on its
way. One still being made, or whose code is gone, is offered **Cancel it and make a new
one**; one that is already over is offered **Take a Vipps payment now** afresh. A request that cannot be cancelled — Vipps has
not confirmed it, or the customer approved it — is said so; if it stays, someone with
`invoices:manage` abandons it on the invoice's **Vipps payments** card.

### The day's Vipps payments and reconciliation

The **Payments** area has two tabs: **Bank files** and **Vipps**. The **Vipps** tab lists
**one day's Vipps payments** — today by default; **Previous day**, **Next day** and the
**Day** field move it — with every payment Vipps took on that day: when it was
registered, the invoice, the buyer, the amount, whether it was paid **On site** or
through a **Pay link**, and any refund made since, with the day's count and totals per
way. **Download CSV** gives the same day as a file for a spreadsheet. A payment is
listed on the day Vipps took the money, as in the Vipps settlement, even when Vantigo
registered it later. Pay-link payments are included, since Vantigo cannot know where the
customer was when they paid. A refund is shown beside its payment and does not change
the totals, and a payment removed since stays listed and counted: the totals are what
Vipps took that day. The day's payments are readable with `invoices:access`; the Payments area
itself is shown to `invoices:payments`.

Once a day is over, someone with `invoices:payments` compares it with the Vipps
settlement, clicks **Mark the day reconciled**, adds a **Note** if something needed
explaining, and clicks **Mark reconciled**. The record keeps the totals as they were
then, and who recorded it and when; the tab shows it in place of the button, and it can
never be changed or recorded twice. A payment registered later for that day — one Vipps
took that day that Vantigo learned of late — shows in the list beside the record. Today
cannot be reconciled until it is over, and the tab says so.

### When a Vipps payment needs you

Vantigo completes Vipps payments on its own: it takes what the customer approved and
registers it as a payment of the invoice. A few cases need a person, and each shows in
the dashboard's **Needs attention** list for those with `invoices:payments`, leading to
the invoice:

- **A payment whose capture's outcome is unknown.** Vipps has not said for a week whether
  the money was taken, or the money was taken and could not be registered. Look the
  payment up in the Vipps business portal by its reference (shown on the invoice). If it
  was captured there, Vantigo registers it as soon as Vipps answers; if it was not,
  release it in the portal and have someone with `invoices:manage` click **Abandon** on
  the invoice's **Vipps payments** card, give a **Reason** and tick *I have checked in
  the Vipps portal that nothing was captured*, then **Abandon the payment**. Vantigo reads Vipps before it lets
  go: money Vipps shows captured is registered instead, and a payment Vipps still holds
  is refused until it is released. The amount it held on the invoice is then free for
  another payment.
- **A failed payment.** Vipps refused to take the money (for lack of funds, say).
  Nothing was taken and the invoice is open; the customer pays another way. The item
  goes after 14 days, or once the invoice is paid.
- **A stranded payment.** Vipps is switched off on this installation, or the payment was
  made under another sales unit, or Vantigo gave up on a payment request (on site, it
  blocks a new request for that invoice) or on releasing what was not taken. Switch
  Vipps back on, or check the payment in the portal and have a manager abandon it.
- **A refund made in the Vipps portal.** For 30 days after a payment Vantigo checks it
  with Vipps once a day. When it sees a refund made in the portal, it removes nothing:
  remove the Vipps payment from the invoice, and register the part the company kept, if
  any. The item goes when the payment is removed.

## Checking the journal

**Invoice journal** in the sidebar is the proof the bookkeeping regulation asks for:
every issued document in number order, and the check that the series has no gaps. It
needs `invoices:access`. The range **Issued from** / **Issued to** starts as the current
month; change either date.

At the top, the check in words: *No documents were issued in this range, so there is
nothing to check*, or *No gaps between 1001 and 1042*, or the red **The number series is
broken** with the *Missing numbers*. A second red alert, **The counter and the documents
disagree**, means a number was taken without a document. Neither happens in normal use —
a refused issue gives its number back and an issued document is never deleted — so
either means the data was changed outside Vantigo: find the cause and document it
([the journal](/en/reference/invoices/#the-journal)).

Below it, **Totals per VAT code** over the whole range (**SAF-T code**, **Category**,
**Rate %**, **Basis**, **VAT**) with *Net · VAT · Total*, and the documents a page at a
time: **Number**, **Kind** (a credit note reads *Credit note for 1001*), **Issue date**,
**Customer**, **Total excluding VAT**, **VAT** and **Total**. A credit note is shown
negative, so the totals are the period's net sales.

## Exporting the period for the accountant

On the journal, **Export CSV** downloads the range shown as `invoices-<from>-<to>.csv`.
The file has one row per document and VAT rate — a credit note's amounts negative —
with fixed English columns: Number, Kind, Issue date, Delivery, Due, Customer number,
Buyer, Buyer org no, Currency, SAF-T code, Rate, Base, VAT, Base NOK, VAT NOK, Credits
number, KID and Project — import the KID column as text, or the spreadsheet drops its
leading zeros. It opens in a spreadsheet as Norwegian systems expect: `;` between cells, the
decimal comma, UTF-8 ([the CSV export](/en/reference/invoices/#the-csv-export)).

A range of more than 5000 rows is refused — *The export would hold more than 5000 rows;
narrow the period* — before anything is written, never cut short.

## The dashboard card

**Home** shows an **Invoices** card to everyone with `invoices:access`. Its figure is
**Outstanding**: the open amount, right now, of every invoice that is open, partially
paid or overdue. Under it, *N overdue (amount)* appears only while something is overdue,
and the percentage *issued vs previous period* compares the total invoiced in the
dashboard's selected period (7, 30 or 90 days, 12 months or a custom range) with the
period of the same length before it ([the stats](/en/reference/invoices/#stats)). The
card has no chart; clicking it opens the list.

The dashboard's **Needs attention** list carries Invoices' items too, each leading to the
page that deals with it: *An invoice to … is overdue* (the 20 most overdue) and *Money is
owed back to … on an invoice* — reminder charges paid and then waived; what a credit note
credits beyond what was open is [the customer's credit](#the-customers-credit) instead —
for everyone with `invoices:access`; with
`invoices:payments` also the bank lines waiting in the exception queue, per file; a
reminder that could not be sent; the reminders waiting for a collection rate or for the
review of the collection-law regime, which lead to **Overdue**; and a print batch not
confirmed posted two days after its posting day, with the number of printed letters
still in it, which leads to **Paper letters**; and the Vipps payments that need a person,
each leading to its invoice — *A Vipps payment from … needs a check: whether the money
was taken is unknown*, *… could not be taken*, *… is stuck and needs a person* and *… was
refunded in the Vipps portal*
([When a Vipps payment needs you](#when-a-vipps-payment-needs-you)); and with
`invoices:manage` the bank feed's accounts that need a manager, each leading to
**Workspace admin** › **Integrations** › **Bank** — *The bank refused its API key: the
account ending … is not read*, *The bank feed cannot read the account ending …* and *The
bank feed refused a batch for the account ending …*
([Payments fetched from the bank](#payments-fetched-from-the-bank)). From 1 January 2028
there is also *…'s invoice was issued more than 7 days ago and has not been sent*, for
everyone with `invoices:access`: an invoice to a bookkeeping-obligated buyer must be sent
to it (bokføringsforskriften § 5-2-1), and Vantigo lists one issued that day or later with
no e-mail, no EHF and no recorded delivery a week on. Send it, or record how it was handed
over, and it goes. An invoice a Vipps
payment in progress covers in full is not listed as overdue
([attention](/en/reference/invoices/#stats)).

## A customer's invoices

A customer's page in the Customers app has an **Invoices** tab (shown when the Invoices
module is on and you hold `invoices:access`): the same list, filtered to that customer,
with each document's state and open amount. Its **New invoice** button makes the draft
for that customer — *delivered today until you change it* — and opens the editor; it is
offered with `invoices:create` and `customers:view`, and only on an active customer,
never an archived, disabled, merged or anonymised one. Above the list, the card
**Uninvoiced work** shows the customer's work not yet invoiced to whoever holds
`invoices:create` as well ([Invoicing work](#invoicing-work)). Below it, the card
**Customer credit** shows the customer's credit and its movements, for a customer who ever
had any, with **Record refund** for `invoices:payments`
([The customer's credit](#the-customers-credit)), and the card
**Reminder policy** says whether the customer is reminded and charged, changed with
`invoices:payments` ([A customer's reminder policy](#a-customers-reminder-policy)).

## Retention and anonymised customers

Nothing issued is ever deleted, by anyone: an issued document, its payments, its
delivery log and its EHF transmissions are bookkeeping material kept five years after the
end of the financial year, and the PDFs and EHF files live in the installation's document
store, whose backups are part of that retention ([retention](/en/reference/invoices/#retention-and-personal-data)). When
two customers are merged, their documents follow the surviving customer but keep the
buyer printed on them. When a person is anonymised in Customers, their drafts are
deleted, the recipient of every send is blanked — the **To** column then reads
*(anonymised)* — the notes on their payments are emptied, and an EHF still waiting in
the queue that Vantigo never tried to hand to the access point is cancelled; the issued documents, with the
buyer they name and their timesheets, stay. Their reminder letters still on their way —
queued, waiting to be printed, or failed — are withdrawn, and every letter's address is
blanked, a sent one's too; a letter already printed is left for you to pull from the
post and withdraw by hand — it still shows as printed on the invoice's **Reminders**
card, and your administrator's server log names it. The notes on charge payments, waived
charges, recorded deliveries, holds and hand-offs are emptied, and so are the notes on
the bank lines the customer's payments came from; a line handled in the exception queue
afterwards keeps no note either. The
letters, the bank lines and their payer details stay, as the bank's and the claim's
record. Every live pay link of theirs is revoked, so a link on a PDF or a letter no
longer pays — the pay page says the link is no longer valid — and no new one is made.
Their Vipps payments are kept, and a payment already under way is left to finish: money
Vipps takes for it is still registered on the invoice. No document is sent to an
anonymised customer again, though a credit note can still be issued, naming the buyer
the original named.

## Permissions

No built-in role holds these; an Owner holds everything
([permissions](/en/reference/invoices/#permissions)).

| You want to | You need |
| --- | --- |
| Open the app, read every document, download PDFs and EHF files, see payments, sends and EHF states, read the journal, export the CSV, see the dashboard card, read the overdue list, see an invoice's reminders, charges, deliveries, hold and hand-off and download a letter's PDF, read a customer's reminder policy, the collection rates and the reminder settings, see the dashboard's notices about overdue invoices and reminder charges owed back, see an invoice's pay link and Vipps payments, list the day's Vipps payments and download them as CSV | `invoices:access` |
| Create, edit, preview and delete drafts | `invoices:create`, and `customers:view` to pick the buyer |
| See the uninvoiced work — its hours, people and rates — on a customer's Invoices tab or a project's Invoicing tab, make a draft of it or add it to one, refresh a draft's work, turn its timesheet on or off, deduct earlier invoices; see a customer's consumption due and make a draft of it, or add it to one; invoice orders with **From orders**; make, follow and cancel billing runs | `invoices:create` (and `invoices:issue` for a run that issues the invoices) |
| Issue a draft — which marks its work invoiced in Time, Expenses and Projects, its consumption in Energy and its order lines in Orders, without asking for their permissions — make a credit note, send a document by e-mail or as EHF, see where each send went, cancel or resolve an EHF transmission, record a delivery by hand or remove one, make or revoke a pay link and see its address and QR code while payment on site is offered, take a Vipps payment on site | `invoices:issue` |
| Register a payment or remove one with a reason; keep the rest of a payment or a bank line as the customer's credit, use credit on an invoice, record and remove a refund of it; import bank files, **Fetch now** from the bank feed, and use **Payments** and its exception queue; set a customer's reminder policy; preview and make reminder runs, print paper letters, confirm a batch posted or reprint it; withdraw a letter or send a failed one again; register a charge payment, remove one, waive a charge; put an invoice on hold and lift the hold, record a hand-off to a collection agency and withdraw it, export the collection file; mark a day's Vipps payments reconciled; see the dashboard's notices about bank lines, letters, print batches and Vipps payments | `invoices:payments` |
| Make a quick invoice — created and issued in one step, recorded as handed over — and take payment for it with Vipps on the spot | `invoices:create` and `invoices:issue` |
| Edit the seller record, the number series, the Peppol id, the access point, the KID agreement, the VAT codes, the cards **Work to invoice** and **Consumption to invoice**, the collection rates and the reminder settings, the regime's review among them; change a bank account's file format under **Payments**, which also needs `invoices:payments` to open; set up Vipps and the payment settings, acknowledge kontantsalg, abandon a stuck Vipps payment; connect the bank, switch its accounts on and off, and disconnect it, under **Workspace admin** › **Integrations** › **Bank** | `invoices:manage` |

Payments and reminders add no permission of their own. Reminders, the exception queue,
holds and hand-offs need `invoices:payments`, not `invoices:issue`: a reminder is not a
sales document but credit control — what the company says it is owed. Recording a
delivery by hand is part of handing the sale over, so it is `invoices:issue` — and so
are a pay link and a payment taken on site, which hand the sale over and register no
money by hand: Vantigo registers what Vipps took.

## Show me how

The [Assistant](/en/user/assistant/#show-me-how) can show you how to make and issue an invoice. Ask "how do I create an invoice?" and press **Show me**: the tour points at **New invoice**, the customer, **Create the draft**, and then, on the draft, **Add a line**, **Save** and **Issue**.
