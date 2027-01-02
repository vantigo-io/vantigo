---
title: Customers
description: Customer cards, contacts, follow-ups and the customer 360 view.
sidebar:
  order: 10
sources:
  - apps/customers/frontend
  - apps/host/frontend/src/routes/customers/-customer-360-panel.tsx
  - apps/host/frontend/src/routes/customers/-customers-list.tsx
  - apps/host/frontend/src/routes/customers/-import-pages.tsx
  - apps/host/frontend/src/routes/customers/import.index.tsx
  - apps/host/frontend/src/routes/customers/import.$importId.tsx
  - apps/host/frontend/src/api/customer-overview.ts
  - apps/host/frontend/src/catalogs/customer.ts
---

The **Customers** app holds the companies and people you do business with, the
people you talk to at each of them, and what has happened between you. Its sidebar
has three areas: **Customers** (needs `customers:view`), **Contacts** (needs
`customers:contacts-view` or `customers:associations-view`) and **Follow-ups** (needs
`customers:timeline-view`). What each screen lets you change depends on further
permissions, named with the task they gate and gathered under [Permissions](#permissions).

## Finding a customer

**Customers** lists every customer in a table, with cards above it: **Total
customers**, **Active** and **New last 30 days**, and — with
`customers:legal-identity-view` — **Business**, **Private**, **Missing legal
identity** and **Countries**.

- **Search** matches the name, the customer number and the customer's own email and
  phone. With `customers:legal-identity-view` it also matches the legal name and
  organisation number; with both `customers:contacts-view` and
  `customers:associations-view` it also matches a linked contact's name and email.
  See [the list endpoint and search](/en/reference/customers/#the-list-endpoint-and-search).
- **Status** is **All open** by default: every active and disabled customer. Pick
  **Archived** to see archived customers; they are hidden otherwise.
- **Type** narrows to **Business** or **Private**; **Owner** to **Mine** or
  **Unassigned**; **Tag** to one tag; **Group** to one group or **No group**.
- Click the **Number**, **Name** or **Created** header to sort by it: once ascending,
  again descending, a third time to drop the sort.

Every filter and the sort live in the page address, so a filtered list can be
bookmarked or sent to a colleague. Click a row to open the customer; the pencil at
the end of the row opens the edit form directly. **No customers found.** means nothing
matched the filters.

## Creating a customer

Press **Create new customer** (`customers:create`; also a quick action in the search
spotlight). The form asks for:

- **Customer type**: **Business** or **Private**. It is not editable later in this
  form — see [Changing the type](#changing-the-type).
- **Name**. For a business, typing searches Brønnøysundregistrene by company name or
  organisation number; pick a hit and the customer gets that legal name and
  organisation number as its legal identity, attributed to Brønnøysundregistrene. Keep
  typing instead and the name is saved on its own, without an identity. The lookup
  needs `customers:lookup-view` and saving an identity `customers:legal-identity-manage`;
  the form says so under the field. For a private person it is the person's full name.
- **Email** and **Phone**, the customer's own; edited afterwards from the customer page.
- **Status**: **Active**, **Disabled** or **Archived**.

Press **Create customer** and the new customer's page opens.

While you type, **Existing customers with a similar name** lists up to three customers
whose name contains what you typed — a nudge to look before creating a duplicate,
never a block.

If the organisation number already belongs to another customer, the save is refused
with **Legal identity already in use**, naming the customers that carry it (when you
hold `customers:view`). Open one of them instead, or press **Create anyway** when two
customers really do share an identity — two departments of one company, say. With
`customers:merge` the warning also points to **Merge…** as the way to bring two
records together. The rule is
[the duplicate-identity guard](/en/reference/customers/#the-duplicate-identity-guard).

## The customer page

The header shows the name, the legal identity as badges (legal name, organisation
number, country, type and source — or *Legal identity is not available to this
account* without `customers:legal-identity-view`), the status, the type and the
customer number. Beside them are the actions **Edit customer**, **Change type**,
**Merge…**, **Archive customer** or **Restore customer**, **Personal data** (private
persons only) and **Open in inbox**, each shown only with the permission it needs.

A row of tabs — **Overview**, **Energy**, **Projects**, **Invoices** and **Orders** —
appears when more than one is available to you. The four module tabs show that module's
own panel for this customer and need the module on and a permission in it
(`energy:metering-points-view`, `projects:access`, `invoices:access`, `orders:access`).
The **Orders** tab shows the customer's open quotes and orders with **New quote** and
**New order** ([the customer's Orders tab](/en/user/orders/#the-customers-orders-tab)).
The **Invoices** tab shows the customer's invoices and, for a customer who ever had any,
the card **Customer credit** — what the company owes the customer from an overpayment or a
credit note, every movement of it, and **Record refund**
([the customer's credit](/en/user/invoices/#the-customers-credit)).

**Overview** opens with the **Customer 360** panel: **Open projects**, **Unbilled
hours**, **Expenses ready to invoice**, **Outstanding**, **Invoiced this year** and
**Last activity** — each tile present only when its module is on and for you — plus a
table of open projects (**Code**, **Name**, **Status**, **Last work**) and **See all …
open projects** when there are more. **Outstanding** is what the customer still owes
on issued invoices, with how many invoices that is, how many are overdue and the
oldest due date, and any on hold or at collection; **Invoiced this year** is this
calendar year's invoices less its credit notes, with last year's figure beneath. Both
need the Invoices module and `invoices:access`, and come with a **See invoices** link
to the customer's Invoices tab. A customer with a [credit limit](#billing) also gets
the tile **Credit limit** — its exposure against the limit, *NOK 112 500 of NOK
100 000*, with **Over the limit** or **Within the limit**, and any order amount in a
currency with no exchange rate (*Not counted: DKK 50*), under the same Invoices module and
`invoices:access`.
The rule is
[Customer 360](/en/reference/customers/#customer-360). Under it come the cards of
the next sections: **Relationship**, **Contact & addresses**, **Registry**,
**Billing**, **Contacts**, **Attachments** and **Timeline**.

A banner at the top says when the customer is archived, merged into another, scheduled
for anonymisation or anonymised. A merged-away or anonymised customer is read-only, and
every editing action disappears from its page.

## Editing, archiving and restoring

**Edit customer** (`customers:update`) opens the creation form reduced to **Name** and
**Status**. **Disabled** keeps the customer in the lists but blocks it for invoicing —
see [Statuses](/en/reference/customers/#statuses). The duplicate-identity warning
applies here too, with **Save anyway** as the override.

If somebody else saved the customer while your form was open, the save is refused with
**Customer changed**: press **Reload** to load their version — your typed changes are
discarded — and save again. The same alert appears in every form that edits the
customer row (contact details, owner, group, billing).

**Archive customer** (`customers:delete`) asks *Archive {name}? It is kept, but hidden
from most lists until restored.* An archived customer is still reachable from other
modules and refused a new invoice. **Restore customer** (`customers:update`) sets it
active again without a confirmation.

## Changing the type

**Change type** (`customers:update`) turns a business into a private person or the
reverse, through a confirmation that spells out what it does: contacts, the timeline
and everything linked to the customer are kept; a legal identity is removed, since it
belongs to the old type; forms and figures treat the customer as the new type from
then on. Confirm with **Change to private** or **Change to business**. The rule is
[Customer type vs. legal identity type](/en/reference/customers/#customer-type-vs-legal-identity-type).

## Owner, group and tags

The **Relationship** card shows who owns the relationship, which group the customer is
in and how it is tagged. With `customers:update` each has a control:

- **Owner**: search for a colleague and pick them, or **Clear owner**.
- **Group**: one of the installation's groups, or **No group**. A group can carry a
  default payment term, which the Billing card shows the customer inheriting.
- **Tags**: pick existing tags, or type a new name and choose **Create "…"** to create
  and attach it in one go.
- **Brand**: the brand this customer's documents start in. See [Brand](#brand).

The vocabularies are managed from the customer list (`customers:update`). **Manage
tags** beside the Tag filter renames a tag, gives it a **Colour** or deletes it, which
removes it from every customer that carried it. **Manage groups** beside the Group
filter creates a group with a **Group name** and an optional **Default payment terms
(days)**, edits it, or deletes it — refused while any customer belongs to it. The rules are
[Owner and tags](/en/reference/customers/#owner-and-tags) and
[Groups](/en/reference/customers/#groups).

## Brand

A workspace can have several [brands](/en/admin/branding/#several-brands), and a customer
can have a default one, so that its invoices and orders start in the right look and name.
On the **Relationship** card, **Brand** says which brand a new document for this customer
starts in and where that comes from:

- *"…, chosen for this customer"*: the customer has a brand of its own.
- *"…, from the group …"*: the customer has none, and its group does.
- *"…, the workspace default"*: neither does.

With `customers:update`, **Brand for this customer** is a list of the published brands. Pick
one to give the customer its own, or the first row, **Use the group's brand, or the workspace
default**, to clear it. A group has the same choice under **Manage groups** (**Default brand**):
every member without a brand of its own then starts in the group's.

If a chosen brand is archived later, nothing is lost and nothing is blocked: the customer
takes the next brand in the order, the card says that the chosen one is archived, and the
choice is shown in the list as *"(archived)"* until you change it. Restoring the brand ends
the fall-back. Whoever writes a document can still pick another brand for that one document;
the customer's brand is only where it starts.

A brand changes the look and the name on a document: the logo, the brand name and the title.
It does not change who the seller is: the legal name, organisation number, VAT registration
and bank account stay the single [invoice settings](/en/user/invoices/). Anonymising a
customer keeps its brand, since a brand is not personal data.

## Contact details and addresses

**Contact & addresses** shows the customer's own **Email**, **Phone** and **Website**;
**Edit contact details** (`customers:update`) changes them.

For a private customer the card also shows **Date of birth**: *Used to find the customer
for eFaktura. Never printed.* **Edit** (`customers:update`) sets or clears it — a past
date from 1900 on. Only a person has one: changing the customer to a business clears it,
and anonymising the customer blanks it. With eFaktura set up, the customer's **Invoices**
tab shows whether the person was found for eFaktura, with **Check eFaktura**
([Sending as eFaktura](/en/user/invoices/#who-can-get-efaktura)).

Addresses are listed below by type — **Invoice**, **Postal**, **Delivery**,
**Visiting** — and the primary one of each type carries a **Primary** badge. **Add
address** asks for **Address type**, an optional **Label**, **Address line 1** and
**2**, **Postal code**, **City**, **Region** and **Country**; a
Norwegian address needs a four-digit postal code and a city. Tick **Primary … address**
to make it the primary of its type. The first address of a type is primary whatever
you tick, and you cannot untick the only or primary one — press **Make primary** on
another row instead. **Delete address** asks first and cannot be undone.

When the Registry card has a record and the customer has no address of that type yet,
**Use the registry's business address** and **Use the registry's postal address**
open the form pre-filled from Brønnøysundregistrene, as a visiting or postal address;
nothing is saved without a click. See [Addresses](/en/reference/customers/#addresses).

## The registry card

For a business customer whose legal identity is a Norwegian organisation number, and
with `customers:legal-identity-view`, the **Registry** card shows what
Brønnøysundregistrene says: **Organisation form**, **Industry**, **Employees**, **VAT
registered**, **Registered in the Register of Business Enterprises** (once the record
has been read since that line was added), **Founded**, contact details, **Parent organisation**, **Business
address** and **Postal address**, and when the record was fetched. Red badges flag a
company that is **Bankrupt**, **Under liquidation**, **Under compulsory liquidation**
or **Deleted**.

**Refresh** (`customers:legal-identity-manage`) reads the register again; any
difference is written to the timeline as a **Registry change** event, and the card
says how many changes to look for. If the register calls the company something else,
**The registry has another name** offers **Update legal name**. See
[Registry record](/en/reference/customers/#registry-record).

## Billing

The **Billing** card shows the billing profile: **Invoice email**, **Reminder email**,
**Payment terms**, **Currency**, **Default bill rate**, **Document language**, **Invoice
delivery**, **Reminder delivery**, **Peppol ID**, **GLN** and **Buyer reference**. An
empty field reads *Not set — the invoicing default applies*, with a hint saying what
is used instead (the customer's own email, the group's payment terms, an EHF recipient
derived from the organisation number). **Before you invoice this customer** lists what
would stop an invoice: EHF without a Peppol ID or organisation number, email without
any address, eFaktura on a business, no invoice address.

Editing needs `customers:billing-manage`. Delivery methods are **Email**, **EHF**,
**eFaktura** (private customers only) and **Paper**. **Check EHF** asks the Peppol network whether
the customer can receive EHF invoices and keeps the answer with its date; when it can
and EHF is not yet chosen, **This customer can receive EHF invoices** offers **Use
EHF**. See [Billing profile](/en/reference/customers/#billing-profile) and
[Peppol lookup](/en/reference/customers/#peppol-lookup).

### Credit limit

**Credit limit (NOK)** in the billing profile is what Orders checks a customer against: an
order that would take the customer past it is stopped at **Confirm**, and so is a change
that raises a confirmed order past it, until someone who manages the Orders settings
overrides it. Nothing else is stopped by it — invoices only warn. Write it in NOK as digits,
with at most two decimals (*100000* or *100 000,50*); *1,000* or *1.000* is refused as
unclear. Leave it empty for no limit. Setting or raising it needs
`customers:billing-manage`. The card shows it, and the customer's **Credit limit** tile on
**Overview** compares it with the **exposure**, in NOK: what the customer owes on issued
invoices — an invoice in euro at its NOK value — plus what its confirmed orders hold that
is not yet invoiced, VAT included, an order in another currency at today's exchange rate.
An order in a currency with no rate in the last week is not guessed: it is named beside
the figure as *Not counted*. Equal to the limit is within it.

Orders warns on a draft order that would pass it and stops the confirm until someone who
manages the Orders settings overrides it with a reason ([the customer's credit
limit](/en/user/orders/#the-customers-credit-limit)). Invoices only warns, on a draft and
when it is issued: an invoice is never refused for it.

### Bookkeeping-obligated

**Bookkeeping-obligated** says whether the customer must keep accounts under the
Bookkeeping Act (*bokføringspliktig*). Vantigo reads it from the register: a business
that is in the VAT register or in the Register of Business Enterprises is obligated. A
customer the register knows nothing about — a private person, a foreign business — is
*unknown*, which counts as not obligated. The card says which, *from the register* or *by
decision*.

When the register is wrong for this customer, choose **Yes, whatever the register says**
or **No, whatever the register says** and give the **Reason for the decision**; **As the
register says** goes back. It matters from **1 January 2028**: an invoice to a
bookkeeping-obligated buyer must then carry the buyer's organisation number, and Invoices
refuses one without it ([Issuing](/en/user/invoices/#issuing)). Before that day it warns.

## Contacts and their roles

A contact is a person. A customer's **Contacts** card lists the people linked to it
with their **Roles**, **Email** and **Phone** — a dimmed value is the contact's own,
inherited because none is set for this customer.

**Add contact** searches existing contacts by name, phone or email. Pick one, or choose
**No contact found — create "…" as a new contact** and fill in **First name** and
**Last name** (plus **Middle name**, **Prefix**, **Suffix**, **Phone**, **Email**).
Then describe the connection:

- **Title**, such as *CEO*.
- **Roles**: **Billing** (who gets the invoice and the reminder), **Project** (who is
  spoken to day to day) and **Decision maker** (who approves), each with a **Primary**
  switch. The first contact given a role is its primary; switching **Primary** on for
  another contact moves it. It cannot be switched off on the primary holder — make
  another contact primary instead, and the form says so.
- **Phone at this customer** and **Email at this customer**, used for this customer
  instead of the contact's own.

A connection needs a title or at least one role. The pencil on a row opens **Edit
connection — {name}**; the remove icon detaches the contact after a confirmation,
keeping both. See [Contacts and associations](/en/reference/customers/#contacts-and-associations).

### Messenger on a contact

When Communications has a Messenger channel and you have `communications:conversations-view`,
each contact in the **Contacts** card has a Messenger icon beside the name once a person on a
Facebook Page is linked to it, and a **Messenger** menu in its row with:

- **Write on Messenger** — opens a box for the first message; **Send** then starts the
  contact's conversation on that Page, or continues the open one, and takes you to it in the
  Inbox. Messenger only lets a Page write first while the person's window is open (24 hours
  after they last wrote, 7 days if the Page has Meta's Human Agent permission), so the item
  is disabled once it has passed, and says that the contact must write to the Page first
  and that you should send them your Messenger link. Writing needs `communications:conversations-reply`, and the item is not shown without it.
- **Copy Messenger link** — makes a link, `https://m.me/…`, for that Page and copies it. It
  is the way a contact is linked in the first place: when the contact opens it and writes to
  the Page, Vantigo links them. The link is valid for 90 days. **Send it only to the contact
  it names**: whoever opens it is linked to that contact, so a link passed on can link the
  wrong person (it never replaces a link the person already has; the conversation then says
  so). Needs `communications:conversations-manage`.
- **Unlink from Messenger** — removes the link. Needs `communications:conversations-manage`.

The menu shows only what you may do: with `communications:conversations-reply` alone, **Write on
Messenger**; with `communications:conversations-manage` alone, the link and **Unlink**; with
neither, no menu. It is there also on a customer that has been merged into another, whose card
is otherwise read-only.

With several Pages, the menu has a heading for each. A person is linked in
Communications, and you can link them from the conversation as well:
[Link the person to a contact](/en/user/communications/#link-the-person-to-a-contact). A
deployment without Communications, or a user without `communications:conversations-view`,
sees none of this.

**Contacts** in the sidebar lists every contact with **Name**, **Phone**, **Email** and
**Customers**, searchable by name, phone or email; **Create new contact** creates one
without a customer, the pencil edits it, the bin deletes it outright. A contact's page
has **Edit contact** and a **Customers** card mirroring the customer's Contacts card,
with **Add customer**. Contacts need `customers:contacts-view` to see and
`customers:contacts-manage` to change; the links `customers:associations-view` and
`customers:associations-manage`.

## What an agent remembers

When a virtual employee has kept notes about the customer, the customer page shows a collapsed section,
**What Hanna remembers**, below the attachments, with the number of notes. It shows for those who hold
`customers:view` and `agents:view`, and not at all when nothing is remembered or the Virtual employees
module is off. Open it to read each note with its date. Someone who also holds `agents:manage` has a
**Delete the note** button beside each one; it asks first, and what is deleted is gone. A note is a short
fact the agent wrote down from this customer's conversations and reads before it answers the next one, so
delete one that is wrong. An agent keeps at most 50 notes about a customer; when the section says
**full**, the agent keeps no more until you delete one that is out of date. More in [Virtual employees](/en/user/agents/#what-an-agent-remembers).

## The timeline

The **Timeline** card is the customer's history, newest first: automatic events the
system writes (customer created, owner changed, contact linked, registry change,
merged and so on) and manual entries you add. Each entry shows its type, a **Manual**
or **Automatic** badge, when it happened, who recorded it, and the details; **Load
more** fetches older entries. Reading needs `customers:timeline-view`. Narrow it with
the **Source** switch (**All**, **Manual**, **Automatic**), **Event types** and an
**Occurred on** range; **Reset** clears them.

When the Orders module is on, the timeline also shows **Quote sent**, **Quote accepted**,
**Order confirmed** and **Order cancelled**, each with a link to the quote or order in the
Orders app. They are recorded as the system.

**Add event** (`customers:timeline-manage`) records a moment: **Type** (**Call**,
**Meeting**, **Email**, **Note**, **Other** or **Registry change**), **Date** (not in
the future), an optional **Time**, a **Description**, an optional **Source URL**
shown as **Open source** on the entry, and a follow-up (next section). The time you
type is in your own time zone, which the label names — **Time (Europe/Oslo)** — and
which you choose under [Choose your time
zone](/en/user/getting-started/#choose-your-time-zone); the entry shows it to each
reader in theirs, with no zone after it. The **Date**, and the "not in the future"
it is checked against, are the business time zone's (set under [Workspace
administration](/en/user/workspace-administration/#workspace-settings)), and the date
must be the day your time falls on there: 23:30 on 30 June in London is 1 July in
Oslo, so with an Oslo workspace that entry is dated 1 July. An entry saved before is
left as it is, and editing only its description never asks for a new date or moves
its time, whatever zone you read it in. The menu on a
manual entry offers **Edit**, **Revision history** and **Delete**. Every saved version
is kept, and **Revision history** lists them as **Revision 1**, **Revision 2** and so
on with who changed it and when. If an entry changed under you, the save is refused
with **This event changed**. See [The timeline](/en/reference/customers/#the-timeline).

The menu on a manual entry also offers **Attach file…**, which puts a file on that
entry — the email behind an **Email** entry, the minutes of a **Meeting**. The entry
then lists its files under its text, each a download, with a cross to remove it. See
[Attachments](#attachments).

## Attachments

The **Attachments** card is the customer's documents: a signed contract, an NDA, a
scanned letter — and, listed with the entry they belong to, the files put on timeline
entries. Reading needs `customers:timeline-view`; without it the card shows *Could not load
attachments*. Each
row shows the file's name, its size and the day it was uploaded, and **On: Email ·
12 Oct 2026** for one on an entry (or **On a deleted entry: …** when the entry was since
deleted; the file stays). Click the name to download it, named as it was uploaded.

**Add attachment** (`customers:timeline-manage`) takes a **PDF, JPEG, PNG or HEIC** file
of at most **10 MB**; the picker offers nothing else, and a file whose contents are not
what its name says is refused — *An attachment must be a PDF, JPEG, PNG or HEIC file, and
its contents must match the type and file name it is sent under*. Word and Excel files are
not taken: export a contract to PDF first. A customer holds at most **200** attachments,
on the customer and on its entries together; the 201st is refused, and the message says
so: *A customer carries at most 200 attachments … Remove one first.* Every upload and every removal is recorded on the timeline as **Attachment
added** or **Attachment removed**, with your name and the file's. **Delete** on a row asks
first and removes the file for good.

A merged-away or anonymised customer still shows its files, and nothing can be added or
removed. See [Attachments](/en/reference/customers/#attachments).

## Follow-ups

A follow-up is a date on a manual timeline entry: what you promised to do next, and
optionally who will do it. In the entry form, set **Follow up on** — it may be in the
future — and then **Assigned to**; the assignee cannot be chosen before the date, and
clearing the date clears the assignee.

The entry then shows **Follow up {date}**, the assignee or **Unassigned**, and
**overdue** in red once the date has passed. **Mark done** ticks it off, after which it
reads **Followed up {date}**; **Reopen** takes that back. Both need
`customers:timeline-manage`.

**Follow-ups** in the sidebar is what is on your plate across every customer, oldest
due date first, with **Due**, **Customer**, **Description** and **Assigned to**.
**Assigned to** filters to **Me** or **Unassigned**; **State** to **Open**,
**Overdue**, **Done** or **All**; archived customers' follow-ups appear only under
**Done** and **All**. With `customers:timeline-manage` each open row has **Mark
done**. The page needs `customers:view` as well as `customers:timeline-view`, because
every row names a customer. See [Follow-ups](/en/reference/customers/#follow-ups).

**Overdue** under **State**, and the dashboard's items for overdue follow-ups and
follow-ups due today, count today in the business time zone (set under [Workspace
administration](/en/user/workspace-administration/#workspace-settings)), the same day
for everyone: a follow-up due Monday is overdue from midnight on Tuesday there,
wherever you are.

## Export and import

**Export** (`customers:view`) downloads the list as you see it — the current search,
filters and sort, every page — as a semicolon-separated CSV. The legal identity's
columns are included only with `customers:legal-identity-view`, and more than 5000
customers is refused with a request to narrow the filter.

**Import** brings in your existing customers from another system or a spreadsheet. It
needs `customers:import` and `customers:view`; what the import may write needs the
same permissions as writing it by hand (see the table below). Press **Import** on the
customer list to open **Import customers**.

1. **Upload the file.** Drop a CSV file on the page or choose one. Semicolon, comma
   and tab separated files are all read, in UTF-8 or the Windows (ANSI) encoding an
   older Excel saves, with the first row as the column names. A file may be up to
   50 MB and 100 000 rows; split a larger one and import it in several runs.
   **Download template** gives you a header with every column you may import.
2. **Map columns.** Choose **What to do with the rows**: **Create new customers**,
   **Update existing customers** or **Create and update**. When updating, choose how
   to **Find the customer by**: **Customer number** or **Organisation number**. Each
   column of your file is listed with its first values; choose under **Imported as**
   which customer field it becomes, or leave it **Not imported**. Vantigo suggests a
   field for common names such as *Kundenr*, *Org.nr*, *E-post* or *Postnummer*, and
   remembers the choices you made for a file with the same columns. When your file
   has an organisation number column, Vantigo suggests **Create and update** and
   finding the customer by **Organisation number**, even if the file also has a
   customer number — another system's customer numbers are not Vantigo's. When your file
   lacks a field every customer needs, use **Add a value for every row** to set one
   value for all of them — a country, a status, a currency, or a group or tag that
   marks the batch. The **Preview** shows the first rows as they will be read, with
   any problem marked. Your choices are saved as you make them.
3. **Check file.** Every row is tried exactly as the import would, without saving
   anything. A progress bar shows how far it has come, and **Stop** cancels it. The
   result is **Rows**, **Would be created**, **Would be updated**, **Would be
   skipped** and **Have errors**, with each problem by **Row** and **Column**. A row
   that repeats an earlier row's organisation number with the same values in every
   mapped column is the same customer listed again — a supplier's file lists a
   customer once for every metering point — and is skipped with *Same customer as row
   N.*, not counted as an error. A repeat with a different value in a mapped column
   is an error. Below the problems, **Will be created** and **Will be updated** list
   what each of those rows would write: its **Name**, its **Organisation number** and
   its **Postal address** on one line — on an update, the address the customer keeps,
   or **Will be removed** when your file's blank address cells remove it. A value
   Vantigo filled in, in part or in whole, from Brønnøysund
   rather than your file is marked **From Brønnøysund**, so you can see what the
   register adds before you import. **Change mapping** takes you back to step 2.
4. **Import** saves the rows, after a confirmation that says how many customers will
   be created and updated. You can leave the page and come back: the import runs in
   the background, and the page shows its progress. **Stop** keeps the rows already
   saved and does not attempt the rest; pressed before the import has started, it
   checks the file again instead. When it is done the page shows **Created**,
   **Updated**, **Skipped** and **Failed**, and lists the new customers as links and
   the skipped rows with the row each repeats. Skipped rows are not in the failed
   rows file. The page and the list of recent imports update by themselves as the
   import works, with no reload; if the live connection is unavailable they refresh
   every few seconds, as before.

**Organisation numbers fill in the rest.** When a row has a Norwegian organisation
number for a business, Vantigo looks up what the row leaves out in Brønnøysund: a new
customer with no name gets the name the company is registered under, and a postal
address that is missing, or missing a part such as the street or the postal code,
gets the company's registered postal address (or its business address when it has no
postal address). What your file gives always wins: only blank parts are filled, and
an address already on a customer is never replaced; a customer being updated only
has its address looked up when the address is incomplete. When Brønnøysund knows the
organisation, the identity is marked as coming from Brønnøysund with its registered
name, and the **Registry** card is filled for a customer the import creates, or one
whose organisation number the import changes. If Brønnøysund does not know the
organisation number, or cannot be reached, the row is checked as it would be without
it and, when it still lacks a name, or has an incomplete address, it fails with an
error on the organisation number saying why. The **Preview** does not
look anything up, so it may show problems the check will fill in.

When rows fail, **Download failed rows** gives you exactly those rows, with your own
columns and an error column in front. Fix them and upload that file: your mapping is
suggested again. On an update, only the mapped fields change; a blank cell in a
mapped column clears that field, and a customer's name is never cleared. **Recent
imports** on the import page lists earlier imports to pick up or delete; they are
removed automatically after 30 days. The customers an import created stay. Every
rule is in [Export, and import from a
file](/en/reference/customers/#export-and-import-from-a-file).

## Merging duplicates

When two records are the same customer, open the one to keep and press **Merge…**
(`customers:merge`). In **Merge a duplicate into {name}**, search for the duplicate by
name or number. The dialog explains what happens: the duplicate's contacts, addresses,
timeline, tags and attachments — and what Projects, Energy, Communications and Products hold for
it — move to this customer; its own details stay readable in this customer's timeline; and it is
archived. This customer keeps every detail of its own.

**Merge** is held back, and the dialog says why, when the two are of different types
(change one first) or this customer is archived (restore it first); the server also
refuses a duplicate already merged away. Afterwards the dialog lists what moved. The
merged-away customer stays reachable under its old number with a banner, **Merged into
#… …**, linking to this customer; it can no longer be edited or restored. See
[Merging duplicates](/en/reference/customers/#merging-duplicates).

## Personal data

For a private person, **Personal data** (`customers:personal-data`) gathers the actions
the GDPR asks for:

- **Export personal data** downloads everything held about the person as one JSON
  file, its attachments listed by name — download each from the **Attachments** card
  while the person is not yet anonymised; the file itself carries no bytes.
- **Schedule anonymisation…** chooses the day on which the person's name, legal
  identity, contact details, addresses, contacts, correspondence, attachments and the
  content of every timeline entry are removed; the customer number, the dates and what happened
  when are kept for bookkeeping. There is no default day: choose one after every
  retention period under Norwegian bookkeeping rules has passed. The customer must be
  archived first — the item is greyed out with *Archive the customer first* until it
  is — and a merged-away person is scheduled on the customer that absorbed them.
- Once scheduled, the page shows **Anonymisation scheduled for {date}** and the menu
  offers **Change anonymisation date…** and **Cancel anonymisation**; restoring the
  customer cancels it too.

An anonymisation cannot be undone. Afterwards the page shows **Anonymised on {date}**,
nothing on it can be changed, and only the export remains. See
[Personal data and anonymisation](/en/reference/customers/#personal-data-and-anonymisation).

## Permissions

| To | You need |
| --- | --- |
| See the list, a customer page, its billing profile and the 360 panel; export | `customers:view` |
| Create a customer | `customers:create` |
| Edit, restore, change the type, set owner, group, brand and tags, manage tags and groups, edit contact details and addresses | `customers:update` |
| Archive a customer | `customers:delete` |
| See the legal identity and the Registry card | `customers:legal-identity-view` |
| Save a legal identity, refresh the registry record, update the legal name | `customers:legal-identity-manage` |
| Look up a company in Brønnøysundregistrene | `customers:lookup-view` |
| See contacts / create, edit and delete them | `customers:contacts-view` / `customers:contacts-manage` |
| See a customer's contacts / link, edit and unlink them | `customers:associations-view` / `customers:associations-manage` |
| Read the timeline and follow-ups; see and download attachments | `customers:timeline-view` |
| Add, edit and delete timeline entries; set and tick follow-ups; add and delete attachments | `customers:timeline-manage` |
| Edit the billing profile, check and use EHF | `customers:billing-manage` |
| Import customers | `customers:import` and `customers:view`; creating and updating need `customers:create` and `customers:update`, and the legal identity and billing fields their own keys |
| Merge a duplicate | `customers:merge` |
| Export personal data and schedule an anonymisation | `customers:personal-data` |

The full list, with what each key guards on the server, is
[Permissions](/en/reference/customers/#permissions).

## Show me how

The [Assistant](/en/user/assistant/#show-me-how) can walk you through two things here. Ask "how do I create a customer?" and press **Show me**: the tour points at **Create new customer**, the customer type, the name and **Create customer**. Ask "how do I add a contact?" while you are on a customer and it points at **Add contact**, the search field of the dialog and the button that adds the contact. Ask "how do I set a credit limit?" and it points at **Credit limit (NOK)** and **Bookkeeping-obligated** in the billing profile.
