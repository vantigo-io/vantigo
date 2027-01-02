---
title: "Customers module"
description: "Customers, legal identity, contacts, the timeline, addresses, the billing profile, Brreg and Peppol lookups, GDPR and permissions."
sources:
  - apps/server/internal/customers
  - apps/customers/frontend
  - openapi/customers.yaml
  - apps/server/internal/contracts/directory.go
  - apps/server/internal/db/migrations/00212_customers_brand.sql
  - apps/server/internal/db/migrations/00202_customers_date_of_birth.sql
  - apps/server/internal/contracts/events_customers.go
  - apps/server/internal/db/migrations/00207_customers_credit_limit_bookkeeping.sql
  - apps/server/internal/contracts/agent_memory.go
---
The Customers module is where every other module finds out who the work is for: a
customer's name, number, legal identity, contacts and activity history, served under
`/api/v1/customers/*` (`apps/server/internal/customers`, schema `customers`). It is the
hub Energy's supply periods, Projects' projects and Communications' conversations all
point back to, through `contracts.CustomerDirectory` — never by reading the `customers`
schema directly.

It is **not a sales CRM**. There is no pipeline, no deal stage, no lead scoring, no
email/calendar sync and no marketing automation, and none of that is planned inside
this module (see [What comes next](#what-comes-next) and
[ROADMAP.md](https://github.com/vantigo-io/vantigo/blob/main/ROADMAP.md#customers)). What it does hold — a timeline with generated
and manual entries, contacts with per-relationship roles, archival instead of delete —
is closer to what a light ERP customer card needs than to what a CRM offers, and it
stops well short of a CRM on purpose.

Customers depends on nobody but identity (`contracts.UserDirectory`, to name who wrote
a timeline entry) and its own Brønnøysundregisteret (Brreg) lookup. No other module is
a dependency of it: the [Customer 360](#customer-360) overview reads the project
directory, time's actuals, the project expenses and the invoices module's
receivables when those modules are on — through their contracts, never their
schemas — and leaves their sections out when they are not.

## Domain model

- **Customer** — `id` (generated, never reused), `customerNumber` (assigned from an
  internal counter on create, unique, never changes), `name`, `status`
  (`active`/`disabled`/`archived`), `type` (`business`/`person`), an optional
  **legal identity**, and `revision` — the optimistic-concurrency token, see
  [Revision and concurrency](#revision-and-concurrency). `type` defaults to `business`
  on create; changing it later is its own operation
  (`PUT /customers/{id}/type`), not part of the general update, because it rarely
  makes sense for a customer with history and the UI confirms it separately.
- **Legal identity** — country, type, id, name and source, all five set together or
  none at all (never a partial identity). See [Legal identity and its
  validation](#legal-identity-and-its-validation).
- **Contact** — a person: first/last name, optional middle name, prefix, suffix,
  phone and email. A contact is not owned by any one customer.
- **Customer–contact association** — the many-to-many link, carrying `title`
  (free text, e.g. "CEO" — what this person is called at this customer, nullable)
  and a phone/email that **override** the contact's own for this relationship
  only. The typed roles that answer "who gets the invoice" live beside it, one
  row per role in `customers.customer_contact_roles`, with exactly one primary
  contact per role. See [Contacts and associations](#contacts-and-associations).
- **Contact info** *(on the customer itself, not to be confused with a Contact
  above)* — `email varchar(255)`, `phone varchar(30)`, `website varchar(2048)` on
  `customers.customers` itself, all nullable: what reaches the customer, not one of
  its contacts. See [Contact info, addresses and the billing
  profile](#contact-info-addresses-and-the-billing-profile).
- **Address** — a row in `customers.customer_addresses` (`id`, `customer_id` FK
  `ON DELETE CASCADE`, `type`, `label varchar(100)`, `line1 varchar(255) NOT NULL`,
  `line2 varchar(255)`, `postal_code varchar(20)`, `city varchar(100)`, `region
  varchar(100)`, `country varchar(2) NOT NULL`, `is_primary boolean NOT NULL`,
  `created_at`, `updated_at`) — any number per customer, typed `postal`/`invoice`/
  `delivery`/`visiting`, at most one primary per type. See [Contact info, addresses
  and the billing profile](#contact-info-addresses-and-the-billing-profile).
- **Billing profile** — eleven nullable columns on `customers.customers` itself
  (`invoice_email`, `reminder_email`, `payment_terms_days`, `currency`, `language`,
  `invoice_delivery`, `reminder_delivery`, `peppol_id`, `gln`, `buyer_reference`,
  `default_bill_rate`):
  every column NULL means "not decided here — whoever invoices (or, for the
  rate, whatever prices the hours) uses its own default". See [Contact info,
  addresses and the billing profile](#contact-info-addresses-and-the-billing-profile).
- **Owner** — `owner_user_id` on `customers.customers` itself, naming one user of
  this installation or nobody; no foreign key to identity. See [Owner and
  tags](#owner-and-tags).
- **Tag** — a vocabulary word (`customers.tags`, unique case-insensitively) a
  customer's own set (`customers.customer_tags`) draws from; off the customer row,
  so a tag change carries no `revision`. See [Owner and tags](#owner-and-tags).
- **Group** — a vocabulary word (`customers.customer_groups`, unique
  case-insensitively) a customer belongs to at most one of, on `group_id` on
  `customers.customers` itself (so it shares the row's `revision`), carrying a
  default payment term every member inherits. See [Groups](#groups).
- **Timeline entry** — one row per customer event, generated or manual, each with its
  own revision history. See [The timeline](#the-timeline).

`SafeCustomerResponse` — what `GET`/`POST`/`PUT` on a customer return — always carries
a `timelineSummary` (entry count, most recent `occurredOn`) even to a caller with no
`customers:timeline-view`: it is the "sanitized activity summary"
`customers:view`'s own description promises, not a timeline read. The full
`identity` block is only populated when the caller holds `customers:legal-identity-view`;
otherwise it is simply absent from the response, not empty. Since the invoice-ready
customer branch, `SafeCustomerResponse` also always carries `contactInfo` (each of
`email`/`phone`/`website` independently nullable) — unlike `identity`, this is
never gated: it is shown to any caller with plain `customers:view`, the same
permission the endpoint already needs. The billing profile is **not** part of
`SafeCustomerResponse` — see [Billing profile](#billing-profile) for why.

## Statuses

`active`, `disabled` and `archived`, case-insensitively accepted and stored lower-case.

- **`disabled` means blocked for invoicing.** It is accepted, stored, shown and
  filterable here, and nothing in this module behaves differently because of it; the
  Invoices module gives it its meaning ([Invoices](/en/reference/invoices/#drafts), Business
  Central's "blocked for invoicing" the model): creating, saving and issuing an
  invoice for a disabled customer is refused with 409 `customer_blocked`. It never
  blocks a credit note, a PDF or a read — an invoice already issued must stay
  correctable. Projects still accepts a project against an archived or disabled
  customer: "a project can outlive the relationship that started it" (design decision
  D3). An **archived** customer — a merged-away and an anonymised one included — is
  refused a new invoice likewise (`customer_archived`, and `customer_merged` naming
  the survivor), and is still read, shown and credited: the billing profile carries
  the customer's `Status` and `MergedInto` for exactly these gates.
- **Customers are archived, never deleted.** `DELETE /customers/{id}` sets
  `status: "archived"`; it is idempotent (archiving an already-archived customer
  writes nothing and emits no second event) and requires `customers:delete`.
- **A merged-away customer is archived too** ([Merging duplicates](#merging-duplicates)):
  `merged_into_customer_id` names the customer that absorbed it, and its response
  carries `mergedInto`.
- **An anonymised customer is archived too** ([Personal data and
  anonymisation](#personal-data-and-anonymisation)): a private person whose scheduled
  day came, its response carrying `anonymisation.anonymisedAt`. It cannot be restored —
  every write answers 409 `customer_anonymised` — and restoring a customer that is only
  *scheduled* calls the schedule off.
- **Restoring** an archived customer is `PUT /customers/{id}` with `status: "active"`
  (or any other status) — there is no dedicated "restore" endpoint. It needs
  `customers:update`, the same permission any other edit does. A customer merged away
  cannot be restored: like every other write to it, the PUT answers 409
  `customer_merged` ([Merging duplicates](#a-merged-away-customer-is-read-only)).
- Archived customers are still returned by every lookup that finds a customer by id —
  `GetCustomer`, the `CustomerDirectory`, the contact-association endpoints — so a
  reference held elsewhere (an energy supply period, a project) never breaks. The
  list endpoint hides them unless asked (see below).

## Customer type vs. legal identity type

A customer's `type` (`business`/`person`) and its legal identity's own `type` field
are two different things that are cross-checked against each other: a Brreg business
identity on a private-person customer, or a person identity on a business customer,
is never a consistent record, so every write that would create that mismatch is
refused with a 400 keyed `identity.type` (or bare `type` on the dedicated
legal-identity endpoint). Changing the customer type when it already carries an
identity of the old type removes the identity in the same request, recorded as an
ordinary `customer.updated` event alongside `customer.type_changed`.

## Legal identity and its validation

Every field of a legal identity — `country`, `type`, `id`, `name`, `source` — is
independently validated and every failure reported together (never short-circuited on
the first one), keyed `country`/`type`/`id`/`name`/`source` (or `identity.<field>`
when the identity is nested inside a create/update body rather than the dedicated
`.../legal-identity` endpoint).

| Field | Rule |
| --- | --- |
| `country` | Non-blank; must be an assigned **ISO 3166-1 alpha-2** code (249 codes, embedded in Go, no external dependency), case-insensitive, stored lower-case. User-assigned codes (`xk`, `aa`, …) and the unofficial `uk` alias for `gb` are deliberately not accepted. |
| `type` | Non-blank. Only `person`/`business` are conventional; any other non-blank value is accepted here (an inventory oddity carried over from the original implementation) — it is `identityTypeMismatch`, not this field's own validator, that enforces agreement with the customer's `type`. |
| `id` | Non-blank, at most 50 UTF-16 code units, trimmed and lower-cased — **except** when `country` is `no`: for `type` `business` it must be a Norwegian **organisasjonsnummer** (whitespace stripped, then exactly nine digits whose last is the mod-11 check digit — weights 3 2 7 6 5 4 3 2; a remainder that would produce check digit 10 is invalid outright — stored as the nine digits); for `type` `person` it must **not** be a Norwegian national identity number (below). |
| `name` | Non-blank, at most 255 UTF-16 code units, trimmed, case preserved. |
| `source` | `brreg` or `manual`. |

**A Norwegian national identity number is refused, never stored.** For `country` `no`
and `type` `person`, an `id` that is a fødselsnummer or a D-number — once spaces,
hyphens and full stops are taken out, eleven digits whose two mod-11 check digits pass
(weights 3 7 6 1 8 9 4 5 2 for the tenth, 5 4 3 2 7 6 5 4 3 2 for the eleventh; a
D-number is the same number with its first digit raised by four) — is a 400, "A
Norwegian national identity number is never stored here", keyed like every other
identity error: `id` on `PUT .../legal-identity`, `identity.id` in a create or update
body, the `legalId` column of a CSV row. Only the check digits decide — the date is not
read as a date — so every kind of number the register issues is caught, and the
sentence names no number back. Any other person identifier (a passport number, a
foreign id, a customer reference) stays free text under the plain rule above.
Datatilsynet's advice for ordinary customer administration is not to hold the number
at all, and this module promised from its foundation never to be a fødselsnummer
field; phase 6 delivery C made the promise a rule
([Personal data and anonymisation](#personal-data-and-anonymisation)). An identity
stored before the rule is not re-validated (below), and is cleared by an
anonymisation like every other identity.

**Validation applies to writes only.** A row already stored is never re-validated —
older data that predates a rule can sit there unchanged — and a `PUT` that omits
`identity` leaves whatever the customer already had untouched (the endpoint's own doc
comment says omitting it "removes" the identity; no test exercises that claim, and the
code — the port's ground truth — does not do it: use `DELETE .../legal-identity`
instead).

## Contacts and associations

A contact is a person record independent of any customer; the many-to-many
association is what links one to a customer, carrying a `title` and an optional
phone/email that overrides the contact's own for that relationship. Deleting a
contact removes every association it has, each recorded as a
`customer.contact_removed` event against the customer it was attached to, all
inside one transaction with a row lock on the contact and on every customer it is
attached to.

Ten operations in total: list/create/get/update/delete a contact, list a
contact's customers, list a customer's contacts, attach/update/detach an
association. See the [API](#api) table for exactly which permission gates which.

### The title

`customers.customers_contacts.title` is free text and nullable. It was called
`role` until migration `00025` renamed it, and it was answered under that name on
the wire for one delivery longer; the deprecated `role` alias was **removed** with
phase 4 delivery C, while nothing was live, so `title` is now the only name the
contract has. The frozen exchange corpus still sends `{"contactId": N, "role":
"CEO"}` and still validates, because no schema here sets
`additionalProperties: false` — an unknown key is ignored. A request that sends
only `role` therefore names no title at all, and with no roles either it is
refused by the rule below.

A request with **neither a title nor at least one role** is refused (400, field
`title`, `A contact needs a title or at least one role`): an association that
says nothing about the person is not worth having. On an update, "at least one
role" counts the roles the association keeps — `roles` omitted means "leave them
alone", so changing only a phone number on an association with three roles is
not suddenly a request that says nothing.

### Typed roles, and one primary per role

`customers.customer_contact_roles(customer_id, contact_id, role, is_primary,
created_at)` holds one row per role a contact has at a customer. The vocabulary
is three values, defined in Go and nowhere else:

| role | answers |
| --- | --- |
| `billing` | who gets the invoice (and the reminder) |
| `project` | who is spoken to day to day |
| `decision_maker` | who approves |

Not a yaml `enum:` (a contract enum answers a 400 this module cannot word) and
not a database `CHECK` (which would turn a widened list from a value change into
a migration — the same reasoning migration `00024` gives for a tag's colour).
A role outside the three is a 400 on `roles`: `A contact role must be one of
'billing', 'project' or 'decision_maker', but was '…'`. A role named twice in
one request is a 400 on `roles` too: two contradictory primary flags for one
role is not something to resolve silently.

**The primary rule is the addresses' primary rule, verbatim**, with
`(customer_id, role)` where addresses have `(customer_id, type)` — see
[Addresses](#addresses) for the mechanism, because it is the same mechanism and
not a second one:

1. **The application layer, as the mechanism.** Every write that touches roles —
   attach, update, detach, and the contact delete — locks the customer row
   `FOR NO KEY UPDATE` first (`LockCustomer`) and does everything else inside
   that transaction. Within it, **demote happens before promote, and delete
   happens before promote.**
2. **The database, as the last word.** The partial unique index
   `ux_customer_contact_roles_primary` on `(customer_id, role) WHERE is_primary`
   (migration `00025`) enforces the invariant if the ordering above were ever
   wrong. It is the backstop, not the mechanism.

The rest of the invariant's shape: the **first** contact given a role is its
primary whatever the request says. `primary: true` on another contact demotes the
current one in the same transaction. An **explicit** `primary: false` on the
contact that is the only or the primary holder is **refused** (400, field
`roles`) — there is always a primary while anyone holds the role. A contact
**losing** a role it was primary for is not refused the way clearing the flag
is: it promotes the **longest-standing** remaining holder (`created_at`, then
`contact_id`), which is why `created_at` is never rewritten by a demotion or a
promotion — seniority in a role is what decides succession. Detaching a
contact, and deleting one (whose cascade removes the association and its role
rows), run that same promotion for every role the contact was primary for.

Two checks decide that refusal, not one: a request that would clear the only or
primary holder's flag is refused before the update handler's no-op shortcut can
run at all — against the read taken before any lock, so a client is never told
its `primary: false` was applied when it changes nothing else — and `applyRoles`
refuses the same way again under the customer row's lock, against what the lock
actually found; that second check is the **authoritative** one, the first exists
only so the shortcut above it cannot let a refusal through unnoticed.

The contact delete is the one write here that locks more than one customer row:
it locks every customer the contact is attached to, in ascending `customer_id`
order (which is why `ListAssociationsForContact` has an `ORDER BY`), so two
concurrent deletes of two contacts sharing two customers cannot deadlock with
each other. It can still deadlock with a concurrent **attach**, which takes the
customer row's lock before the contact row's while the delete takes them the
other way round — the delete cannot reverse its order, because reading the
contact's associations is what tells it which customers to lock. Both writes
therefore retry a serialization failure or deadlock up to three times
(`contactRoleWriteAttempts`), the same treatment the tag set replace gets for the
same kind of cycle. Reading is not the same as locking, either: the delete reads
the contact's associations once before any customer row is locked, only to learn
which customers to lock, and that read is thrown away; the read that actually
decides what gets recorded and who gets promoted happens a second time, under
every one of those locks, which is the only read here that can be trusted — the
first is additive, not authoritative.

**That breadth has a cost, and it is inherent.** Every one of those
`FOR NO KEY UPDATE` locks is held for the whole transaction, so deleting a
contact shared by hundreds of customers stalls every other write to all of those
customers' roles, addresses and tags until it commits. It cannot be narrowed to
one customer at a time: each removed association's roles have to be *read* under
its own customer's lock — that is what the second read above is — and the
promotions they cause are decided from that read, so releasing a lock before the
transaction ends would put the decision back on a snapshot nothing is holding
still. Deleting a contact is a rare, deliberate act on a record attached to a
handful of customers in practice; if that ever stops being true, the answer is to
detach first and delete a contact that is attached to nothing, not to loosen the
lock.

Roles ride on the association's **own** endpoints; there are no new paths.
`POST /customers/{id}/contacts` takes `roles` as the roles to give (none when
omitted), `PUT /customers/{id}/contacts/{contactId}` takes it as the **complete**
set to hold — omitted means unchanged, and unchanged is resolved against the set
the customer row's lock finds at write time, not the one read earlier to shape
validation, so a concurrent write in the window between the two is not silently
discarded; `[]` means none — and both list shapes answer `roles` in the fixed
order `billing, project, decision_maker`.

**`roles` is the only field on that PUT an omission leaves alone.** The PUT is a
full replace of the association, so an omitted `title`, `phone` or `email` clears
it: now that the free text is no longer the only thing an association can say,
`PUT /customers/{id}/contacts/{contactId}`
with `{}` against an association that holds a role is a valid request — the kept
roles satisfy the title-or-role rule — and it answers 200 with the title, phone
and email gone, plus a `customer.contact_relationship_updated` event recording
them as cleared. A client that means to change one field sends the others back
(the UI's edit modal seeds itself from the association it read, so it does).

Inside a `roles` array, **`primary` is three-valued**, and the three values are
three different instructions:

| `primary` | on a role the contact already holds | on a role it does not hold yet |
| --- | --- | --- |
| omitted | leave the flag exactly as it is | the first-holder rule: primary if nobody holds the role, otherwise not |
| `true` | become the primary, demoting whoever holds it | become the primary, demoting whoever holds it |
| `false` | **refused** if this contact is the primary holder; otherwise stays non-primary | join as a plain member — unless nobody holds the role, in which case the first-holder rule still makes it primary |

The omitted case is what makes "the complete set of roles" a writable field at
all. A client rebuilding the set from a checkbox group states which roles it
wants, not who should be primary for each; reading an omitted flag as `false`
would turn "also give this contact billing" into "and stop being the primary
project contact" — and because clearing a primary flag is *refused* rather than
applied, the request would fail for something it never said. So an omitted flag
asks for nothing, and only an explicit `false` is the refusal.

The association endpoints' existing permissions cover roles — a role is part of
the association — so this delivery adds no permission key.
`GET /customers/{id}/contacts` keeps its contact-name order: "the primary
billing contact" is found by scanning the list, which is what the UI does. A
directory accessor (`CustomerDirectory.PrimaryContact`) is one added method the
day Invoices asks for it, and not before.

**What the agents remember** (virtual employees design V27).
`GET /customers/{id}/agent-memory` answers `{agents: [{agentId, agentName, full, notes: [{id, text, createdAt}]}], canDelete}`
from `contracts.AgentMemory` (`Deps.AgentMemory`, provided by the agents module, nil when it is off). The
operation's access is `customers:view`; the contract performs no authorization, so the handler asks for
`agents:view` itself and answers an empty list — never a 403 — for a caller without it, for a customer
nothing is remembered about and when the slot is nil, and the contract is not asked in the first two. It is
asked once, outside any transaction. `canDelete` is `agents:manage`; a note is deleted with
`DELETE /api/v1/agents/memory/{noteId}`, which is the agents module's. 404 for a customer that does not
exist. Customers stores nothing of it.

**The Messenger channels of a contact** (Communications' Messenger design N22).
`GET /customers/{id}/contacts` gives each association a `channels` array when
Communications is on (`Deps.ContactChannels`, `contracts.ContactChannels`) **and** the
caller holds `communications:conversations-view`; otherwise the key is absent and the
answer is as it was. The contract performs no authorization, so this is where it is
decided, and Communications is asked **once for the whole list**, after the read-only
transaction has closed, never inside it. An entry is one active Messenger channel,
linked to the contact or not — `{channelId, type, name, linked, participantId?,
lastInboundAt?, replyWindowClosesAt?}` — so that a contact that nobody on a Page is linked
to yet can still be given its Messenger link. The participant's id is Communications' own
and names the person for *Write on Messenger* and *Unlink* (both Communications'
endpoints, called by the page); **the person's page-scoped id never leaves Communications**
and is not in the answer. `replyWindowClosesAt` is Communications' reading of the window,
the Human Agent extension included, absent once it is closed. Customers stores nothing
of it, and a customer merge moves no link: the association moves, the contact keeps its id
(see [Contacts on Messenger](/en/reference/communications/#contacts-on-messenger)).

**Association writes touch no `revision`.** `customers_contacts` and
`customer_contact_roles` are off the customer row, exactly as addresses and tags
are, so no write here takes a revision, accepts one or bumps one.

## Contact info, addresses and the billing profile

The invoice-ready customer branch gave a customer its own contact details, a typed
list of addresses and a billing profile, and let other modules read all three
through the directory. None of it changed `PUT /customers/{id}` — name, status and
legal identity are still what that endpoint replaces. The new data is written
through three sub-resources instead, the way legal identity and type already were:

| Operation | Access |
| --- | --- |
| `PUT /customers/{id}/contact-info` | `customers:update` + `customers:view` |
| `GET /customers/{id}/addresses`, `POST /customers/{id}/addresses` | read: `customers:view`; create: `customers:update` + `customers:view` |
| `PUT /customers/{id}/addresses/{addressId}`, `DELETE /customers/{id}/addresses/{addressId}` | `customers:update` + `customers:view` |
| `GET /customers/{id}/billing-profile` | `customers:view` |
| `PUT /customers/{id}/billing-profile` | `customers:billing-manage` + `customers:view` |

**Why sub-resources, not a wider `PUT /customers/{id}`.** A full-replace PUT over
optional fields cannot tell "absent" from "clear" without nullable-wrapper types,
and `PUT /customers/{id}`'s own recorded exchange corpus
(`openapi/testdata/exchanges/customers.jsonl`) is frozen — every change to an
existing schema had to be additive, so an old recorded body could not suddenly be
asked to mean something new. A sub-resource PUT sidesteps that: it is a full
replace of one self-contained thing, every field present or null, and oapi-codegen's
generated `*string`/`*int32` fields already collapse "the key was missing" and
"the key was `null`" into the same nil pointer — none of the three validators below
ever has to tell the two apart.

Reading any of the three needs only `customers:view`, same as the rest of the
customer card: an address and an invoice email are what a customer card is for in
every system this module was benchmarked against. **Writing the billing profile
needs its own permission, `customers:billing-manage`**, deliberately narrower than
`customers:update` — payment terms and delivery channel decide when and how money
arrives, and the person who may rename a customer is not thereby the person who may
give it 90 days' credit.

### A person's date of birth

`date_of_birth` (migration `00202_customers_date_of_birth.sql`) is an optional date on
`customers.customers`, held to persons by `ck_customers_date_of_birth` (`date_of_birth IS
NULL OR type = 'person'`); `SetCustomerType` clears it in the same update when a person
becomes a business. It is its own sub-resource, `GET` and `PUT
/customers/{id}/date-of-birth` (`customers:update` and `customers:view`): a past date on
or after 1900-01-01, 400 `date_of_birth_person_only` on a business, the revision guard and
the read-only refusals of a merged-away or anonymised customer, no timeline event.
Anonymisation blanks it; the personal-data file carries it. `contracts.CustomerBillingProfile`
answers it as `DateOfBirth`, beside `Phone` (the customer's own), which Invoices finds a
person for eFaktura by ([Sending as eFaktura](/en/reference/invoices/#the-consumer-lookups));
it is never printed. A merge reports `invoices.consumerLookups` and
`invoices.avtalegiroMandates` among the kinds it moved.

### Contact info

`email`, `phone` and `website` live on `customers.customers` itself, one email/
phone/website reaching the customer, not one of its contacts. Each is
independently nullable; a blank or whitespace-only request value is stored as
NULL, not a validation error.

| Field | Rule |
| --- | --- |
| `email` | Trimmed, at most 255 UTF-16 code units, one and only one `@` with a non-empty local part and a domain containing a `.` that is not trailing, no embedded whitespace. Stored as typed — **not** lower-cased, unlike a Contact's own email. |
| `phone` | Trimmed, at most 30 UTF-16 code units, only digits, spaces and `+ - ( )`, and at least five digits. |
| `website` | Trimmed, at most 2048 UTF-16 code units, an absolute `http`/`https` URL (the same shape the timeline's `sourceUrl` field checks) — the same length limit as `sourceUrl`, checked independently since this module's own wording for it is its own, not a shared function. |

The email shape check (`hasValidEmailShape`) is now **one function shared with
Contacts**: a review fix folded the two modules' near-identical inline checks into
one, so a tab character or a trailing dot on the domain is rejected the same way
whichever endpoint validates it. Only the message text and the no-lower-casing
normalization stay specific to a customer's own contact info.

`PUT /customers/{id}/contact-info` is a full replace of all three fields: (1)
validate every field independently, every error reported together, keyed
`email`/`phone`/`website`; (2) 404 if the customer does not exist; (3) 409 if a
supplied `revision` disagrees with the row just read — checked *before* the no-op
comparison, so resubmitting the current contact info with a stale revision is
still a conflict; (4) a no-op (all three fields unchanged) writes nothing at all —
no revision bump, no `updated_at` move, no timeline event; (5) otherwise the
write, revision-guarded the same way `PUT /customers/{id}` is, and recorded as
`customer.contact_info_updated`. `POST /customers` accepts an optional nested
`contactInfo` (same validation, errors keyed `contactInfo.<field>`) so a customer
can be created complete in one call; `PUT /customers/{id}` does not carry it —
contact info is edited through its own sub-resource from then on.

### Addresses

`customers.customer_addresses`: any number of `postal`, `invoice`, `delivery` or
`visiting` addresses per customer (`label` tells two addresses of the same type
apart, e.g. two `delivery` addresses), at most 50 per customer (400 beyond that,
checked under the customer row's lock so two concurrent creates can never both
slip in as the 50th and 51st).

**One primary per (customer, type).** The invariant is kept in two layers:

1. **The application, under a lock.** Every address write locks the customer row
   `FOR NO KEY UPDATE` first (`queries/addresses.sql`'s `LockCustomer`), then does
   everything else — read, demote, promote, insert/update/delete — inside that
   same transaction. Address writes carry no revision of their own and never touch
   `customers.customers`' own columns, so the customer lock, not a revision guard,
   is what serializes two concurrent writers on the same customer's addresses.
   Within the lock, **demote happens before promote, and delete happens before
   promote**: setting a different address primary always demotes the type's
   current primary first (`demoteCurrentPrimary`), and deleting a primary address
   deletes the row before promoting the oldest remaining one of that type
   (`promoteOldestOfType`) — never the other order, since a transient state with
   two primaries of one type, even for a moment inside the same transaction, would
   violate the index below.
2. **The database, as the last word.** A partial unique index,
   `ux_customer_addresses_primary` on `(customer_id, type) WHERE is_primary`
   (migration `00018`), is what actually enforces the invariant if the
   application-layer ordering above were ever wrong — it is the backstop, not the
   primary mechanism.

The rest of the invariant's shape: the **first** address of a type is primary
whatever the request says. Setting `isPrimary: true` on a different address of the
same type demotes the old one in the same transaction. `isPrimary: false` on the
address that is currently the only or primary one of its type is **refused** (400,
field `isPrimary`) — there is always a primary while any address of the type
exists. A type change re-evaluates *both* types: leaving a type as its primary
promotes the oldest remaining address there (if any, since this one no longer
counts); landing in a new type is primary if it is the first address there, or if
`isPrimary` was requested (demoting that type's own current primary first).
**Deleting** the primary address is not refused the way a `PUT` clearing it would
be — it promotes the oldest remaining address of the same type instead, since a
delete of the last address of a type simply makes the invariant vacuous. A "make
primary" that demotes a different address, or a delete that promotes one, records
only **one** timeline event — for the address the request actually named — never
two.

`country` uses the same ISO 3166-1 alpha-2 list the legal identity does. A
Norwegian address (`country = "no"`) additionally needs a four-digit `postalCode`
and a non-blank `city`; every other country accepts `postalCode`/`city` as free
text. `label`/`line2`/`postalCode`/`city`/`region` are all optional — blank or
absent both mean "not set", never a validation error on their own.

**Address writes do not touch `customers.customers`' `revision` at all** — they
neither bump it nor accept one: an address is small, and last-writer-wins on one
is acceptable (the controller ruling). They record `customer.address_added`,
`customer.address_updated` or `customer.address_removed` instead.

**The invoice address** anyone needs — the directory's `BillingProfile` and the
billing profile's own `no_invoice_address` warning alike — is resolved as:
**primary `invoice`, else primary `postal`, else none.** Because at most one
primary per (customer, type) can ever exist, that resolution is a priority pick
between at most two candidate rows, never an arbitrary one among many.

### Billing profile

Eleven nullable columns on `customers.customers` — ten from migration `00019`,
`default_bill_rate` from `00028` — every one meaning "not decided here — whoever
invoices (or, for the rate, whatever prices the hours) uses its own default" when
NULL:

| Field | Rule |
| --- | --- |
| `invoiceEmail`, `reminderEmail` | Contact info's email rule. Kept separate from each other and from the customer's own contact-info email because reminders cannot travel as EHF or eFaktura — the reminder channel is its own decision. |
| `paymentTermsDays` | Integer, 0–365 inclusive. NULL means "not decided here" — and, from [Groups](#groups) on, a customer whose group carries a default inherits that instead; `groupDefault` on this sub-resource says which group and what it gives, and the effective value is the profile's own, else the group's, else nothing. |
| `currency` | Three-letter ISO 4217 code, upper-cased (the shape only — not checked against the set of actually-assigned codes, the same rule Projects' own currency field uses). |
| `defaultBillRate` | The customer's default hourly bill rate, quoted in the profile's own `currency` — one currency per customer, never a pair of its own the way a project has. Greater than zero, at most two decimals, at most 9999999999.99 (`numeric(12,2)`, the scale every rate in the chain has). **A rate needs the currency**: a body with `defaultBillRate` and no `currency` is a 400 on `defaultBillRate`, and since the PUT is a full replace, clearing the currency while sending the rate is the same error. Omitted or null clears it. It is the customer step of [Time's rate chain](/en/reference/time/#the-rate-chain), between the project default and the person card. |
| `language` | `nb` or `en` — the languages a document can be produced in. |
| `invoiceDelivery` | One of `email`, `ehf`, `efaktura`, `paper`. |
| `reminderDelivery` | One of `email`, `paper` — a narrower set than `invoiceDelivery`'s, since a reminder can never travel as EHF or eFaktura. |
| `peppolId` | `<4-digit scheme>:<identifier>` (e.g. `0192:923609016`); identifier 1–50 characters of `[A-Za-z0-9-]`. For scheme `0192` (Norway's organisasjonsnummer scheme) the identifier must additionally be a valid Norwegian organisation number (the same mod-11 check the legal identity uses); every other scheme's identifier is accepted on shape alone. |
| `gln` | 13 digits (whitespace stripped first) with a valid GS1 mod-10 check digit. |
| `buyerReference` | At most 100 characters — the default "deres referanse". |

**There is one cross-field rule and deliberately no others.** The one is the rate's:
`defaultBillRate` needs `currency`, because a number with no currency to be quoted in
prices nothing. Beyond it, no "EHF needs a Peppol id", no
"eFaktura only makes sense for a business". A profile is filled in over time, field
by field, and whether a customer *can actually be invoiced* a given way is
Invoices' question to ask at send time, not this module's to gatekeep at save
time. What `GET .../billing-profile` gives instead is a computed, never-stored
`warnings: string[]`, recomputed at read time in this fixed order:

| Warning | Raised when |
| --- | --- |
| `ehf_without_recipient` | `invoiceDelivery` is `ehf`, there is no explicit `peppolId`, **and** `derivedPeppolID` — the one predicate this check and the directory's own `PeppolID` resolution rule (`BillingProfile`, further down) now share — finds nothing to derive: the identity's own `country` must be `no`, the **customer's own** `type` (not the identity's — a legacy row can hold `legal_type` `NULL`) must be `business`, and the identity's `id` must itself pass the Norwegian organisation-number check, so a malformed or pre-validation legacy `id` derives nothing and still raises the warning. |
| `email_without_address` | `invoiceDelivery` is `email`, there is no `invoiceEmail`, **and** no contact-info `email` either. |
| `efaktura_for_business` | `invoiceDelivery` is `efaktura` and the customer's `type` is `business`. |
| `no_invoice_address` | The customer has no primary `invoice` address and no primary `postal` address either — the same resolution rule addresses use throughout. |
| `ehf_recipient_not_registered` | `invoiceDelivery` is `ehf` **and** the last [Peppol lookup](#peppol-lookup) on record for the participant this profile would look up now says `not_registered`, or `registered` without `canReceiveInvoice`. |
| `ehf_available` | Not a problem — an offer. The last Peppol lookup on record says `registered` with `canReceiveInvoice`, and `invoiceDelivery` is anything but `ehf` (unset counts as "anything but `ehf`"). |

Both of the last two read `peppolLookup` (below) rather than making a network
call of their own: `GET`/`PUT .../billing-profile` never touch the Peppol
network — only `POST .../peppol-lookup` does — so a lookup is never a side
effect of reading or saving the profile. (Nor is every lookup a person's click
any more: the registry workers' own schedule asks too — see
[Registry workers](#registry-workers) — but it goes through the same
lookup-and-store function, never through this endpoint or the profile.)

The `ehf_without_recipient` check reads the customer's legal identity **even when
the caller lacks `customers:legal-identity-view`** — this sub-resource's own read
gate is only `customers:view`. That is a deliberate, narrow exception, not a leak:
the only thing that reaches the caller through the warning is whether an EHF
recipient *can or cannot be derived at all*, a fact the same caller can already
learn by holding `customers:billing-manage`, setting `invoiceDelivery` to `"ehf"`,
and reading the warning back — and `GET .../billing-profile` never exposes the
identity's own `country`/`id`/`name` fields to a caller who cannot see them
elsewhere. Nothing about the identity's actual content is disclosed, only a
boolean fact already inferable from the caller's own write access.

`GET` answers **200 with every field absent** (plus whatever warnings an empty
profile still raises — at least `no_invoice_address` if there is no invoice
address) for a customer that has none: a billing profile always exists
conceptually, unlike the legal identity's own GET, which answers 204. 404 only
when the customer itself does not exist.

`GET`/`PUT` both also carry an optional `peppolLookup` — the last answer
`POST .../peppol-lookup` recorded, present only when it is still the answer
for the participant this profile would look up *now*. See [Peppol
lookup](#peppol-lookup).

`PUT /customers/{id}/billing-profile` needs `customers:billing-manage` **and**
`customers:view` — a caller who could not otherwise see the customer cannot manage
its billing either. It is revision-guarded and no-op'd exactly like the
contact-info PUT: a supplied stale `revision` is a 409 checked before the no-op
comparison; a request identical in all eleven fields writes nothing — no revision
bump, no `updated_at` move, no `customer.billing_profile_updated` event.

The billing profile is **not** part of `SafeCustomerResponse` — list pages do not
need it, and keeping it off the general response keeps D1's permission story
simple (a caller with plain `customers:view` never has eleven billing columns handed
to it through the list or GET-by-id endpoints; only the dedicated sub-resource
does, and that sub-resource's own GET needs nothing more than `customers:view`
either).

### Credit limit and bookkeeping obligation

Migration `00207` adds three columns beside the profile's eleven (invoices phase 6 design
I37, I38): `credit_limit numeric(14,2)` (NOK, `CHECK >= 0`), and
`bookkeeping_obligated_override boolean` with `bookkeeping_obligated_override_reason
varchar(500) NOT NULL DEFAULT ''` (`ck_customers_bookkeeping_override_reason`: no reason
without an override). They ride on `GET`/`PUT .../billing-profile` under the same
permissions but are their own columns and their own write
(`UpdateCustomerCreditSettings`, on the PUT's transaction after the profile's own write,
which then takes the revision guard), so the CSV import and the export, which speak the
eleven, never touch them.

| Field | Rule |
| --- | --- |
| `creditLimit` | NOK, decimal text — up to twelve whole digits and two decimals, zero or more, no thousands separators (`^[0-9]{1,12}(\.[0-9]{1,2})?$`), answered with two decimals (`"50000.00"`); otherwise a 400 on `creditLimit`. **Not a full replace**, unlike the rest of the PUT: absent or null keeps the stored limit, so a client written before it never wipes it; `clearCreditLimit: true` removes it, and both at once are a 400. |
| `bookkeepingObligatedOverride` | `true` or `false` overrules the registry; absent or null keeps the stored override, and `clearBookkeepingOverride: true` removes it with its reason (both at once, a 400). Set, it needs `bookkeepingObligatedOverrideReason` (trimmed, 1–500 characters), or a 400 on that field. |
| `bookkeepingObligated`, `bookkeepingObligatedSource` | Read only. The override when set (`override`); else, with a [registry record](#registry-record) of the customer's own `legal_id`: obligated when `vat_registered`, or when `business_register_registered`; not obligated when neither — but when the record is not VAT-registered and `business_register_registered` is still NULL (not read since `00207`) the answer is absent (`unknown`), never a "no" the register did not give; else absent (`unknown`): a person or a foreign business has no record, and unknown is never obligated. The directory's batch read `Customers` answers it too (`CustomerEntry.BookkeepingObligated`), and `BillingProfile` adds `VATRegistered`, the record's VAT flag, which Invoices prints as the buyer's MVA suffix. |

**`customers.credit_limit.changed` v1** is the module's first [outbox
event](/en/contributing/platform-packages/#the-domain-events-outbox), published with `events.Publish` on the
PUT's transaction when the limit changes — set, changed or removed — and never on an
unchanged PUT or a change of the override alone: `{customerId, creditLimit, changedAt}`,
the limit `null` when removed, no name. The timeline records the change as a
`customer.billing_profile_updated` entry whose `before`/`after` are the three stored
fields and whose `changes` name `creditLimit` and `bookkeepingObligatedOverride`.

**Anonymisation** keeps the limit and the override, which say how the customer was
invoiced, and blanks the reason, which is free text. **A merge** leaves the survivor's own
values; nothing is summed or carried over, and the `customer.merged` entry's `absorbed`
snapshot names the merged-away customer's `creditLimit` the merge dropped.

**Who sets it.** `customers:billing-manage` sets, raises and removes the limit and the
override, as it does the rest of the profile; the permission's description says so. The
limit gates Orders' confirm and a raise of a confirmed order; nothing in this module.

The 2028 rule the obligation serves is Invoices' ([the issue's
checks](/en/reference/invoices/#issuing)); the limit is judged by Orders at confirm ([the
credit limit](/en/reference/orders/#the-credit-limit)) and by Invoices on a draft and at
the issue, with the one exposure definition in `internal/creditlimit`.

## Owner and tags

Phase 4's first delivery, decided in
[`docs/superpowers/specs/2026-09-23-customers-owner-tags-design.md`](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-09-23-customers-owner-tags-design.md).
Two questions a customer list has to be able to answer: *which of these are
mine?*, and *which of these are of this kind?*

### The owner

`customers.customers.owner_user_id` names **one user** of this installation — not
a team, not free text. The roadmap's "account manager" is one person accountable
for the relationship, and every system this module was benchmarked against models
it as exactly that (Salesforce's Account Owner, HubSpot's Company owner, Business
Central's Salesperson code). Because it is a column on the customer row, it shares
the row's `revision`: `PUT /customers/{id}/owner` is a revision-guarded
sub-resource write exactly like contact info's — same ordering, same guard, same
no-op rule, same 409 — so a concurrent edit cannot lose it, and a request that
names the owner the customer already has writes nothing at all. A body of `{}`,
or one with `ownerUserId: null`, is how the owner is **cleared**: an unowned
customer is a real state, so clearing it is an ordinary change that bumps the
revision and records the event like any other.

The user is named through `contracts.UserDirectory` and nowhere else — the display
name is never stored on the customer. That has three consequences worth stating,
because each is a decision rather than a side effect:

- **There is no foreign key** to `identity.users`. This module may not read
  identity's schema, and a foreign key would decide in the database what the
  design decides in prose: an owner who is later disabled, or whose account is
  removed, **keeps the customer**. Nothing is revoked behind anyone's back.
- The owner is therefore reported with an `active` flag, and an id the directory
  no longer knows reads as `Unknown user` with `active: false` — the same answer
  a timeline entry's actor gets for a vanished account.
- To *be assigned*, on the other hand, a user must exist and be active: a field
  error on `ownerUserId` otherwise (`User <id> does not exist`, `User <id> is
  disabled and cannot own a customer`). `GET /customers/assignable-users` is the
  picker's own search — the directory's active users, at most twenty (`limit`,
  when given, must be between 1 and 20) — and it sits behind `customers:view`.
  It was `customers:update` until phase 4 delivery C: a timeline writer picking a
  follow-up's assignee holds `customers:timeline-manage` and need not hold
  `customers:update`, and the display names of active users are what every
  customer *reader* (`customers:view`) already sees, as the owner on every
  customer it reads, so there was nothing here for the stricter key to protect.

The list filters on `ownerId`, which takes a user id, the literal `me`, or
`none`. `me` is resolved from the session, never from anything the request says
about who the caller is, which is why "My customers" in the UI needs nothing from
the host. `none` is the manager's "unassigned". Changing the owner records
`customer.owner_changed` on the timeline, with both names snapshotted at the time
of the change, and only when the owner actually changed — a no-op resubmit of the
owner the customer already has, a disabled account included, answers 200 with
nothing written and no directory lookup made for the candidate.

### Tags

Two tables (`customers.tags`, `customers.customer_tags`), shaped after
communications' own tags with one difference that matters: the uniqueness is on
`lower(name)`. A tag is a vocabulary word, so `VIP` and `vip` are the same word —
an installation holding both has a filter that silently splits its customers in
two. Case is still preserved as it was typed.

A colour is one of Mantine's named colours (`gray red pink grape violet indigo
blue cyan teal green lime yellow orange`) or null, validated by the server. That
looks like a layering violation and is not: the alternative is every consumer
sanitising whatever arrived, and a chip painted with a value no stylesheet knows
is an invisible chip. A name is normalised to Unicode NFC before it is stored or
compared, for the same reason the uniqueness ignores case: `Café` typed with a
precomposed `é` and `Café` typed with a combining acute are one word to every
reader. A tag name may not contain `|` either: it is what
[the customers file](#export-and-import-from-a-file)'s tags cell puts between a
customer's tag names, and a name holding it would export as a cell that reads
back as the tags on either side of it — the cell has one reading only.
`PUT /customers/tags/{tagId}` is a full replace of both fields, so a body
without `color` **clears** the colour rather than leaving the one the tag had.

The vocabulary is **unpaged**: `GET /customers/tags` answers every tag, and both
the picker and the Manage tags modal expect the whole list. That is a deliberate
bet on the scale of a vocabulary — tens, or low hundreds — not an oversight. An
installation that outgrows it gets paging as an additive contract change, the way
every other list in this module already has it.

A customer's tags are **replaced as a set** (`PUT /customers/{id}/tags`), which is
the natural write for a multi-select. There is no `revision` and none is accepted:
tags are off the customer row, so a tag change bumps nothing and two concurrent
replaces are last-wins, which is what replacing a set means. Last-wins is a
guarantee rather than a hope: the replace is a delete followed by an insert, so
its transaction takes the customer row's own `FOR NO KEY UPDATE` first and the two
replaces run one after the other — without that lock the later one would collide
with the earlier one's rows on the join table's primary key instead of simply
winning. The handler reads the
customer's current set and diffs it against the request **before** opening a
transaction or resolving a timeline actor — a multi-select whose caller changed
their mind sends the set the customer already has, and that is a read, not a
write, so a request that changes nothing answers right there, with no actor
lookup and no directory call made for it. An unknown id is a field error on
`tagIds`. Deleting a tag removes it from every customer through the join table's
own cascade, and `GET /customers/tags` answers a `customerCount` per tag
(`CustomerTagSummary`) so the delete confirmation can say how many that is.
Renaming a tag records nothing on the customers carrying it — the tag is the
vocabulary, not the customer — while a set replace records `customer.tags_changed`
with what was added and what was removed, and only when the set moved.

Search does not match owner names or tag names: search stays what it is, the
customer's own fields. Everything here is readable with `customers:view` and
writable with `customers:update` — an owner is not sensitive data and tags are
classification, so a narrower key would be one more thing to configure for no
protection gained.

## Groups

A **group** is a named bucket an installation defines — "Retail", "Key accounts",
"Public sector" — that a customer belongs to at most one of, and that carries a
**default payment term** every member inherits. Two halves, and they copy
opposite precedents on purpose: the vocabulary is the [tags'](#tags), and the
membership is [the owner's](#the-owner).

### The vocabulary

`customers.customer_groups` (migration `00027`) is the tag vocabulary's shape
down to the unique index on `lower(name)`: a group is a vocabulary word, so
`Retail` and `retail` are the same word, and a name is NFC-normalised before it
is stored or compared. It is **unpaged** for the same reason and with the same
bet — `GET /customers/groups` answers every group, name-ascending, each with a
`customerCount`, because the picker and the delete confirmation read the one
list and a vocabulary stays in the tens.

What it deliberately does not copy: no colour and no description. A group is a
policy object, not a label. Its second field is a **default payment term**,
validated 0–365 by the billing profile's own rule (`validatePaymentTermsDays`)
and `CHECK`ed on the column too, because a value outside the range would be
inherited by every member. `PUT /customers/groups/{groupId}` is a **full
replace** of both fields, so a body without `defaultPaymentTermsDays` **clears**
the group's default rather than leaving the one it had.

**A group with members is never deleted.** `DELETE /customers/groups/{groupId}`
counts first and answers **409 `group_in_use`** with that count in the detail;
the members are moved out first, and the list's own `groupId` filter is how they
are found. The column's foreign key is `ON DELETE RESTRICT` rather than
`SET NULL`, so a writer that races the count cannot get past it either. The tags'
cascade is right for a label — a tag going away says nothing about the customer —
and wrong for a default: detaching the members would change every one of their
effective payment terms with no record on any customer.

The vocabulary's own writes record **no timeline event**, the tags' rule (the
group is the vocabulary, not the customer), and that includes moving a group's
default: doing so changes what every member inherits, at once, by design.

### The membership

`customers.customers.group_id` is a nullable column on the customer row with an
in-module foreign key — unlike `owner_user_id`, which points across a module
boundary at identity's users and therefore has none. Being on the row is the
decision everything else follows from: the group **shares the row's `revision`**,
so `PUT /customers/{id}/group` is an ordinary guarded write that a concurrent
edit cannot lose, and it is the owner's PUT step for step — (1) the customer's
404; (2) a `revision` the **caller** supplied that disagrees with the row just
read, 409, ahead of the no-op check, so resubmitting the current group with a
stale revision is still a conflict; (3) the no-op, nil-safe, which writes
nothing at all and resolves no actor; (4) an unknown `groupId`, a 400 field
error on `groupId` rather than a 404, because the customer exists and the
caller may edit it; (5) the guarded write and `customer.group_changed` in one
transaction.

Unlike the owner's PUT, the customer row and its current group membership come
from two separate, unlocked reads, so a write can land between them — the
handler compares the revision each read saw. A disagreement there is a
different question from step (2)'s: if the caller **supplied** a `revision`,
it is the same stale-revision 409, since the row has by definition moved past
what they read; if the caller supplied **none** — asking for the change to
apply unconditionally, the owner's own rule for an omitted revision — refusing
it outright would break that rule, so both reads run again instead, up to
three attempts, and the handler proceeds with the first consistent pair. Even
then the write is guarded with the revision that pair agreed on, so a move
landing between the reads and the write sends the request back to the reads,
within the same three attempts: the event's `before` is always the group the row
really had, and a concurrent move to the very group asked for is found by the
no-op check rather than recorded as a change. Only a customer still changing
under every attempt gets the 409: the honest answer that it kept moving
underneath the request.

**Only this sub-resource sets a customer's group.** `POST /customers` and
`PUT /customers/{id}` do not take a `groupId` — the owner's own rule.

`SafeCustomerResponse.group` is `{id, name}`, absent when the customer belongs to
no group and never null, beside `owner`. It is resolved by `customerDecoration`
in one batched query per response, exactly as the tags are, rather than selected
by every customer query: one shape of group-on-a-response, one place it can be
wrong. `GET /customers?groupId=<uuid>|none` filters on the column — an equality,
or an `IS NULL` for `none`, in both `CountCustomers`' and `ListCustomers`' WHERE.
An id no group holds simply matches nothing. `groupId=none` is a scan, migration
`00024`'s own bet restated: the partial index serves the members, and "customers
in no group" is a tidying-up sweep rather than a daily filter.

`customer.group_changed` carries `{customerId, before: {groupId, name}|null,
after: {groupId, name}|null}` with the name **snapshotted**, so renaming a group
later never rewrites what the timeline says happened, and reads as "Moved to
group Retail", "Moved from Retail to Key accounts" or "Removed from group
Retail".

### The default, and where it is applied

A group's `defaultPaymentTermsDays` is resolved in exactly one place,
`resolveBillingProfile` (`customers/directory.go`): **the billing profile's own
`paymentTermsDays`, else the customer's group's default, else nothing** — the
first field in this module with a third tier, and the only one that inherits at
all. Currency, language and the delivery methods stay "not decided here" until
somebody asks for a default. The check is a nil check, not a zero one: `0` days
is "due on receipt", a decision a group must not override.

`GET`/`PUT /customers/{id}/billing-profile` answer
`groupDefault: {group: {id, name}, paymentTermsDays?}` whenever the customer
belongs to a group, so a client can say "inherits 30 days from Retail" when the
profile's own value is absent and "group default 30 days — overridden here" when
it is not. The profile's own `paymentTermsDays` keeps meaning **decided here**,
and `warnings` learn nothing new. `groupDefault.paymentTermsDays` is itself
absent when the group carries no default: being in a group that decides nothing
is a different thing to show than being in no group.

`contracts.CustomerEntry.Group` (`{ID, Name}`, nil when none) is answered by both
`Customer` and `Customers`, so a consumer resolving a price by group never has to read a
billing profile for it. Products' [price check](/en/reference/products/#the-price-check)
reads it to find the [price lists](/en/reference/products/#price-lists) for the customer's group.

**No new permission key.** Reading the vocabulary is `customers:view`; creating,
editing and deleting a group, and moving a customer between groups, is
`customers:update` (plus `customers:view` for the membership PUT, as the owner's).
A group's name and default are installation policy — the same reasoning that put
the tag vocabulary on `customers:update` — and a customer's own override stays
where it is, behind `customers:billing-manage`. A `customers:view` holder
therefore learns a member's *inherited* term from the vocabulary list, which is a
policy fact rather than a negotiated one.

The write side has a consequence worth saying plainly: **`customers:update`
decides a customer's *effective* payment term whenever the customer's own profile
leaves it unset.** Choosing a customer's group and editing a group's default are
both `customers:update` writes, so a holder of that key alone can create a group
with a 90-day default and move a customer into it, and one edit to a group's
default moves the effective term of every such member at once —
`contracts.CustomerDirectory.BillingProfile`, which Invoices reads, answers
the new value. `customers:billing-manage` guards only the override. That is a
deliberate trade-off, not an oversight. If it is ever unwanted, the change is to
require `customers:billing-manage` as well on a group create or update that sets
or changes `defaultPaymentTermsDays`, and on a membership PUT whose before or
after group carries a default — a per-request check, with no new key. The same holds for
which of Products' price lists for a group a customer is on: moving it to another group moves it
to that group's lists.

**Not built:** any default beyond payment terms (a group's prices are Products'
[price lists](/en/reference/products/#price-lists)), bulk moves or a
move-on-delete, a group on the create form, hierarchy, paging the vocabulary, and
a group column in the list table — the filter and the relationship card carry it.

## Default brand

A customer and a customer group can each carry a **default brand** (brands design B27 to
B29, delivery E1): the brand a new invoice or order for the customer starts in. Both are
nullable `brand_id uuid` columns (migration `00212`), on `customers.customers` and on
`customers.customer_groups`. Neither has a foreign key, for the owner's reason: a brand is
Identity's row, which this module may not reference. A value is checked at write, through
`contracts.Brands`, and tolerated at read.

### The order

A document's brand is, in order, the person's explicit choice on the document (Invoices and
Orders, later deliveries); else the customer's `brand_id`; else its group's; else the
workspace's default brand. This module resolves the middle two and the last, on every read,
and stores nothing resolved. A choice is **usable** when `contracts.Brands` says the brand is
published. An archived brand, or an id no brand holds, is skipped and the next step applies:
the fall-back is silent in the data and visible in the response (`unavailable`). No archive
of a brand notifies Customers and none is blocked by a customer pointing at it; restoring
the brand ends the fall-back, because nothing was rewritten.

### Writing

- `PUT /customers/{id}/brand` takes `{brandId?, revision?}`. It is the group PUT's shape:
  404 for the customer; a supplied `revision` that disagrees, 409 ahead of the no-op check;
  a `brandId` equal to the current one (null included) writes nothing and bumps nothing; a
  `brandId` that is not a published brand is a 400 field error on `brandId`; otherwise a
  guarded write that bumps the row's `revision`, answering the whole customer. The write
  records no timeline entry: a brand is how the customer is invoiced, not an event in the
  relationship. A merged-away or anonymised customer answers 409 as for every write.
  Permission: `customers:update` and `customers:view`.
- A group's `brandId` is a field of `POST` and `PUT /customers/groups`, with the same
  validation. `PUT` on a group is a full replace, so an omitted `brandId` clears it.
- The check applies to a **change** only. Resubmitting the brand already held passes whatever
  its state, so a form that saves a customer's or a group's other fields again is never
  refused for a brand archived since (the disabled owner's rule).
- `GET /customers/brands` lists the published brands, the workspace default first, for the
  picker. It is gated on `customers:view`, so editing a customer needs nothing from Identity's
  `identity:brands`. All three operations are open to API keys with those permissions: an
  integrator may set a customer's or a group's brand.

### Reading

`SafeCustomerResponse.brand` is present on every single-customer response (not on list pages or the CSV export): `own` and `group` are the choices
as made (`{id, name?, state}`, `state` being `published`, `archived` or `unknown`, null for none),
`effective` is `{id, name?, source}` with `source` one of `customer`, `group` and `default`, and
`unavailable` names the choices skipped (`customer`, `group`). `CustomerGroupSummary.brand` is
the group's choice. The resolution is `customerDecoration`'s, one batched query and one read of
`contracts.Brands` per page.

`contracts.CustomerEntry` gains `BrandID` and `GroupBrandID`, filled by `Customer`, `Customers` and
`CustomersByLegalID`: the raw ids, not checked against `contracts.Brands`, so a document module
applies the same order and asks `Brands.Get` whether the brand is still published.

### Erasure, anonymisation and merging

A brand is not personal data. Anonymising a customer leaves `brand_id` as it is, like the owner and
the billing terms. A customer merged away keeps its row, its brand included; the survivor keeps
its own and takes nothing from the absorbed customer. A group deleted while empty takes its brand
with it.

### `contracts.Brands`

Identity is the sole provider (`Module.Brands`, Compose and Workers wire it into every module's
`Deps`). It is read-only, performs no authorization, reads only a brand's **published** version
and never returns a draft brand, a pending draft or a campaign overlay. `List` is the published,
non-archived brands, the default first; `Get` is one brand (archived included) as
`{ID, Name, Title, Primary, State, Default, Logos}`, `(nil, nil)` for an unknown or never published
one; `LogoBytes` is a logo some published or archived brand's published version names, for a
document that copies it when it stops being editable. A consumer tests against `modtest.FakeBrands`
(`modtest.WithBrands`).

The seller's legal identity stays single: a brand changes the look and name of a document, never
the legal name, organisation number, VAT registration or bank account.

## The timeline

Every customer has a timeline: **generated** entries the module itself writes when
something happens, and **manual** entries a user writes by hand.

Generated event types: `customer.created`, `customer.updated`, `customer.type_changed`,
`customer.status_changed`, `customer.contact_attached`,
`customer.contact_relationship_updated`, `customer.contact_detached`,
`customer.contact_removed`, `customer.contact_info_updated`,
`customer.billing_profile_updated`, `customer.address_added`,
`customer.address_updated`, `customer.address_removed`, `customer.peppol_lookup`,
`customer.owner_changed`, `customer.tags_changed`, `customer.group_changed`, and
phase 6's `customer.merged` and `customer.merged_away` ([Merging
duplicates](#merging-duplicates)) and `customer.anonymisation_scheduled`,
`customer.anonymisation_cancelled` and `customer.anonymised` ([Personal data and
anonymisation](#personal-data-and-anonymisation)), and `customer.attachment_added` and
`customer.attachment_removed` ([Attachments](#attachments)).
These are immutable — there is no edit or delete endpoint for a generated entry.

- `customer.peppol_lookup` (see [Peppol lookup](#peppol-lookup)) is recorded only
  when a check's status or either capability changed from the stored answer —
  re-checking to the same answer is quiet — and its payload never carries the
  participant id.
- `customer.contact_info_updated` and `customer.billing_profile_updated` each carry
  a `before`/`after` snapshot of every field the sub-resource owns, plus a `changes`
  map of only the fields that actually moved — the same shape `customer.updated`
  already used for name/identity changes. Both are only ever recorded once the
  handler has confirmed something changed (the sub-resource's own no-op rule), so
  `changes` is never empty on either event.
- `customer.owner_changed` (`{customerId, before, after}`, each side `{userId,
  displayName}` or null) and `customer.tags_changed` (`{customerId, added,
  removed}`, each element `{tagId, name}`) are [owner and tags](#owner-and-tags)'
  own generated events. Both are recorded only when the value actually changed —
  renaming a tag records nothing, since the vocabulary changed and no customer's
  own set did — and both are already in `-customer-timeline.tsx`'s `typeKey`: a
  generated type missing from that map is unfilterable in the frontend's Event
  types filter, the one coupling between a new backend event and the UI.
- `customer.group_changed` (`{customerId, before, after}`, each side `{groupId,
  name}` or null, the name **snapshotted** at the time so a later rename never
  rewrites the entry) is [Groups](#groups)' own generated event, recorded only
  when the group actually changed. Its summary is one of three: "Moved to group
  Retail", "Moved from Retail to Key accounts" or "Removed from group Retail".
  It is in `-customer-timeline.tsx`'s `typeKey` ("Group changed" / "Gruppe
  endret"), so the card labels it and the Event types filter can pick it.
- Each address event's payload always carries `addressId`, `type`, `label` and a
  one-line `display` rendering (e.g. "Storgata 1, 0155 Oslo, NO");
  `customer.address_updated` also carries `before`/`after`/`changes`, the same shape
  the other two updated-events use. **The stored `summary` column is truncated to
  its `varchar(500)` limit** (the same UTF-16 truncation the manual timeline entry's
  own summary already needed) — a fully-populated address (two 255-character lines
  plus label/postal code/city/country) can produce a one-line display well past 500
  characters on its own, and an untruncated insert would fail at the database with
  a "value too long" error on an otherwise valid request. The payload's own
  `display` field is **never** truncated — only the summary column is.
- The four contact events (`customer.contact_attached`,
  `customer.contact_relationship_updated`, `customer.contact_detached`,
  `customer.contact_removed`) carry `title` and `roles` (`[{role, primary}]`,
  never null). Payload version **2** dropped the older `role` key, which held the
  same value as `title`; entries written before the bump keep it, which is what
  the version is for.
  `customer.contact_relationship_updated` is recorded only when the title, the
  phone, the email, the role set or a primary flag actually changed, and its
  summary names which: `Now the primary billing contact: …` when the contact
  became a role's primary, `Roles updated: …` when the set moved without a new
  primary, and the older `Contact relationship updated: …` when only the title,
  phone or email did. A **promotion** caused by somebody else's write — a contact
  that dropped a role it was primary for, a detach, a deleted contact — is
  recorded on the *promoted* contact as a `customer.contact_relationship_updated`
  with the `Now the primary … contact` summary and **the acting user who caused
  it**: a person did this, indirectly, and the timeline's job is to say who.
  Typed contact roles add no new event type, so nothing new was needed in
  `-customer-timeline.tsx`'s `typeKey`.

Manual event types: `note`, `interaction.call`, `interaction.meeting`,
`interaction.email`, `registry.change`, `other`. A manual entry carries an
`occurredOn` (an ISO date, never after today's [business day](#the-business-day)), an
optional `occurredAt` (an instant whose business day must be `occurredOn`: 23:30 UTC on
30 June is dated 1 July in Oslo and 30 June under UTC — 400 on `occurredAt`, "OccurredAt
must fall on occurredOn in the business time zone", otherwise), a note (≤ 10,000
characters) and an optional `sourceUrl`. The day rule is checked on writes only, and an
existing entry is left as written. A create judges it with every other field; a `PUT`
judges it once the entry itself has been accepted (after the 404 and the revision
check), and only when `occurredOn` or `occurredAt` **changes**: re-sending both exactly
as stored is not judged again, the same division the follow-up's assignee makes between
validating a change and re-rendering stored state ([Setting one](#setting-one)), so an
entry written consistent on the UTC day — or under a business time zone the workspace
has since left — still takes an edit to its note. It can be edited and soft-deleted, and every edit or delete appends a new
**revision** — a full point-in-time snapshot — guarded by three overlapping
concurrency checks (a manual comparison before the write, the guarded `UPDATE`'s own
`WHERE`, and a unique index on entry+revision number as backstop), all answering the
same "Timeline revision conflict" problem. `registry.change` has existed as a manual
type since the port and stays one — a person can still write one by hand — but a
registry refresh now also produces it automatically, with `provenance: generated`
and `producer: customers.brreg` rather than through this manual-entry endpoint; see
[Registry record](#registry-record). The two are told apart by `provenance`, never
by `eventType`.

A manual entry can also carry a **follow-up** — a due date, an assignee and a
done stamp — which rides on this same create/update under the same
`expectedRevision`, and on two paths of its own that do not. See
[Follow-ups](#follow-ups). A generated entry never carries one.

A generated `registry.change` payload **carries the registry's own values**, each
changed field's `from` and `to`, readable with `customers:timeline-view` alone — a
stated decision, not an oversight, and deliberately unlike `customer.peppol_lookup`,
which omits the participant id. The registry record is **open data** (NLOD 2.0)
about a public entity, published for anyone to read; the `customer.created` event
already carries the legal identity's own snapshot; and what the Peppol event leaves
out is a *derived* capability signal about a customer's invoicing setup, not a
public fact about a company.

### Authorship

Every timeline write made on behalf of a signed-in user — a manual entry's create,
update or delete, and the generated events a user's action causes — is stamped
`actorKind: "user"`, the user's id, and `actorDisplay` snapshotted from
`contracts.UserDirectory` at the moment of writing (`"Unknown user"` if the directory
no longer knows the id; renaming the person later never rewrites history, the same as
every other timeline column).

- The **entry** row keeps its *original* author, unchanged by later edits.
- Each **revision** row carries the actor of *that* revision — so if someone else
  edits or deletes an entry, the history shows their name on that step, not the
  original author's.
- A write made with no user principal (unreachable through any HTTP path today — every
  route sits behind authentication, and SCIM never reaches these operations) falls
  back to `unattributed`/`Unattributed` for a manual write or `system`/`System` for a
  generated one.
- Rows written before this branch (migration `00015_customers_timeline_actor.sql`)
  have no `actor_user_id` at all — nothing can be said about who wrote them, and they
  are left as they are, not backfilled.
- A revision also carries the **follow-up as it stood** at that revision, which is
  what answers "who ticked this follow-up, and when": the revision that set
  `doneAt` is the tick, and that revision's own actor and `changedAt` name the
  person and the moment. There is deliberately no `doneBy` on the entry — the
  history already holds it, and one place is better than two that can disagree.

## Attachments

A customer carries **documents** — a signed contract, an NDA, the email or the minutes
behind a manual timeline entry — the way a person in [Staff](/en/reference/staff/#documents)
carries an archive and an expense carries a receipt (phase 4 delivery E, decided in
[`docs/superpowers/specs/2026-10-12-customers-attachments-design.md`](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-10-12-customers-attachments-design.md)).
The metadata is one table, `customers.customer_attachments` (migration `00044`), and the
bytes live in the [object store](/en/admin/object-storage/#module-scopes-and-the-physical-key)
under this module's own scope, **`customers`**, at the relative key
**`attachments/<uuid>`** — a fresh random name that names neither the file nor the
customer. Deliberately not keyed by customer the way Staff keys by person: an
attachment is the one object in this installation that changes owner — a merge moves it
to the survivor — and the port has no rename, so a key that named the customer would lie
after a merge or force a copy outside any transaction; with the customer kept out of the
key, a merge rewrites one column and never touches the store.

**An attachment hangs off the customer, and may belong to a timeline entry.**
`timelineEntryId` is absent for a document of the relationship itself and names a
**manual, active** entry of the same customer for a document of a moment — a generated
entry is immutable, a deleted one is history, and naming either (or another customer's
entry, or an unknown id) is a field error on `timelineEntryId`, judged under the
customer's lock. The link is set on upload and never moved: delete and upload again. An
entry's soft delete leaves its attachments where they are, still naming the entry; the
list carries the entry's `state` so a card can say so. An attachment on an entry is
still the customer's in every other respect: counted against its cap, moved with it,
listed on it, erased with it.

**The bounds** are Staff's: **PDF, JPEG, PNG or HEIC**, decided by the bytes (`http.DetectContentType`,
HEIC by its ISO base-media major brand) and never contradicted by the declared type or
the extension — a PNG named `.pdf` is refused, a phone's `application/octet-stream` and a
name without an extension are not evidence either way; at most **10 MiB** a file; at most
**200** attachments a customer, on the customer and on its entries together, counted under
the customer's lock; the file name kept without any path or control characters, 255
characters, `attachment` when nothing usable was sent. Word and Excel files are not
taken — a zip-based office format cannot be sniffed as what it claims and can carry
macros — so a contract to be kept is exported to PDF first. The multipart part is `file`,
one per request. Every refusal of the file is a 400 on `file` under the title "Invalid
attachment" — one message for every way the bytes and the name disagree, another for the
size — the count's a 409 `attachment_count_exceeded`, and a store that cannot be written
or read a 503. Uploads are rate-limited at **600 an hour per client address**, this
module's first rate-limited operation.

| Endpoint | Access |
| --- | --- |
| `GET /customers/{id}/attachments` — newest first, each with `timelineEntry: {id, eventType, occurredOn, summary, state}` when it belongs to one | `customers:timeline-view` |
| `POST /customers/{id}/attachments` — multipart `file`, optional `timelineEntryId` | `customers:timeline-manage` + `customers:timeline-view` |
| `GET /customers/{id}/attachments/{attachmentId}` — the bytes | `customers:timeline-view` |
| `DELETE /customers/{id}/attachments/{attachmentId}` | `customers:timeline-manage` + `customers:timeline-view` |

No new permission key ([Permissions](#permissions) says why). The object key is never
on the wire, and the uploader is not named on the response: the event beside every
upload names the actor.

The upload's refusals come in the order that costs least: the file (400, before any
database access — a 10 MiB body is not read twice), the customer (404), the read-only
refusal read on the pool (409 `customer_merged` / `customer_anonymised`, before an object
is written for a customer that takes no writes), then under the customer's lock the same
refusal again as the race decider, the entry (400) and the count (409). **The object is written before the transaction** and
removed again by whatever refuses or fails after it, so a failure leaves an object
nothing points at, never a row pointing at nothing. The download reads the row on the
pool and the object after it, never inside a transaction, and streams the bytes with the
type they were sniffed as, the file name RFC 5987 encoded — inline for PDF, JPEG and PNG,
a file to save for HEIC — `Cache-Control: private, no-store`, `X-Content-Type-Options:
nosniff` and `Content-Security-Policy: default-src 'none'; sandbox`, on the 404 and the
503 as on the bytes. A row whose object cannot be read is 503, a fault to be seen. No
object-store call is ever made inside a transaction of this module: the store is reached
only through three accessors in `objects.go`, none of them from inside `db.WithTx`.

**The delete and the ledger.** The row is deleted and its object's key queued on
`customers.object_deletions` — Staff's ledger, column for column — in one transaction,
then one attempt removes the object on a context detached from the request and bounded by
thirty seconds. A store that refuses leaves the row for the
[anonymisation worker](#what-the-worker-does), which drains the ledger after each cycle —
passes of a hundred rows, each claimed by a conditional update with a five-minute window,
repeated while a pass finds a full batch and for at most ten minutes, so a cycle that
anonymised fifty customers with two hundred files each still removes their objects the
same day — and a row the store refused is due again after a backoff of two seconds
doubling to an hour, taken on a later cycle (once a day on the default poll), **without a
ceiling** — so an erase is never best-effort. With `CUSTOMERS_ANONYMISATION_ENABLED=0` the ledger's rows
wait as scheduled days do; a hand delete still makes its one attempt. The rows a store
outage leaves are visible in the worker's log line ("an object could not be removed from
the store; the ledger retries it") and in the table; nothing is added to a settings
endpoint, since this module has none.

**Orders on the timeline.** The handler `customers.timeline_orders` takes
`orders.quote.sent`, `orders.quote.accepted`, `orders.sales_order.confirmed` and
`orders.sales_order.cancelled` (all v1) from the events outbox and writes one generated entry
per event on the delivery's own transaction: `orders.quote_sent`, `orders.quote_accepted`,
`orders.order_confirmed` and `orders.order_cancelled`, producer `customers.orders`, actor
`system`, `occurred_at` the event's own time. The payload holds ids, the number, the amount and a
`link` (`/orders/quotes/{id}` or `/orders/orders/{id}`), never a name. A customer merged into
another is followed to the survivor; an absent or anonymised customer is skipped with a debug
log, so the delivery still completes.

**Two events.** `customer.attachment_added` and `customer.attachment_removed`, producer
`customers.api`, written in the upload's and the delete's transaction with the caller as
actor: summary "Attachment added: avtale.pdf" / "Attachment removed: avtale.pdf" (truncated
to the column's 500 units), payload `{customerId, attachmentId, fileName, contentType,
sizeBytes, timelineEntryId?}`. Attaching to an entry writes **no revision** of the entry —
its own words did not change. `fileName` is among the
[anonymisation](#what-the-worker-does)'s personal payload keys, and neither type is on its
kept-summary list, so a file called after the person loses its name from both events.

**A merge** moves every attachment to the survivor ([What moves](#what-moves-what-stays-what-is-recorded)),
one on an entry following its entry, counted as `customers.attachments`; nothing moves in
the store. **The export** names every attachment with its metadata, never the bytes
([The export](#the-export)); **the anonymisation** deletes every one and queues its object
([What the worker does](#what-the-worker-does)). A merged-away or anonymised customer's
attachments are still listed and served — they are its history, and an anonymised customer
has none left — and the upload and the delete refuse as every write does.

Not built, on purpose: a rename or a move between entries, a category or a retention class
(a customer's contract is kept as long as the customer is, and goes with the
anonymisation), `validTo` and `signedAt` (an entry's to record, with the file on it), Word
and Excel, a thumbnail, attachments on a contact or an address, a per-entry list endpoint
(a customer has at most 200, and the page loads them once), a bulk download, and a sweeper
for an object orphaned by the process dying between the Put and the compensating Delete —
Expenses' and Staff's stated gap, unchanged.

## Follow-ups

A **manual, active** timeline entry can carry a follow-up: a due date, optionally
an assignee, and a stamp once it is done. An interaction ("called about the
renewal") or a note is exactly where "call back on Friday" belongs, and a
generated event never asks anyone to do anything — so a generated entry cannot
carry one and no endpoint offers to give it one.

It lives on the entry: `customers.customers_timeline_entries.follow_up_on`,
`.follow_up_assignee_user_id`, `.follow_up_done_at` (migration `00026`), and the
same three columns on `customers_timeline_entries_revisions`, so the history
stays point-in-time — a revision taken before somebody moved the date still says
what it said. Being on the entry is also what lets it share the entry's own
`current_revision`: setting, replacing and clearing a follow-up is the timeline's
existing `PUT` with three more columns and no second concurrency story.

There is deliberately **no foreign key** from `follow_up_assignee_user_id` to
`identity.users`, for migration `00024`'s own two reasons: this module may not
read identity's schema at all (`contracts.UserDirectory` is the only sanctioned
seam), and an assignee disabled or removed afterwards **keeps** the follow-up,
shown inactive or as `Unknown user`. Nothing is silently reassigned.

What that costs is worth naming: a departed colleague's open follow-ups appear on
**nobody's** attention list (the list reports the caller's and unassigned ones,
and a disabled user cannot sign in to be that caller) and behind **nobody's**
page filter (the page offers only `me` and `none`). They are still there, and
still reachable — `GET /customers/follow-ups?assignee=<uuid>` answers them for
any user id — but somebody has to go looking. Reassignment is not built (see
below), so the way to move one today is to edit the entry and name a new
assignee.

Everywhere a follow-up is compared against **today** — the overdue/due-today
split on the attention list, `state=overdue` on the page — "today" is the
[business day](#the-business-day): today in the workspace's business time zone,
read through `contracts.BusinessCalendar` on the request that judges it, never
a day of the reader's own. A Norwegian reader and the server agree: at 00:30 on
Tuesday in Oslo it is Tuesday for both, so a follow-up due Monday is overdue
from Oslo's midnight, not two hours later at the server's UTC one.

### Setting one

`POST /customers/{id}/timeline` and `PUT .../timeline/{entryId}` take
`followUp: {dueOn, assigneeUserId?}`.

- `dueOn` is a strict `yyyy-MM-dd` and **may be in the future** — which is the
  one thing it does that `occurredOn` may not, and the whole point of a
  follow-up.
- `assigneeUserId` must name an existing, **active** user, or the request is
  refused with a field error on `followUp.assigneeUserId`, worded as the owner's
  own (`User {id} does not exist` / `User {id} is disabled and cannot be given a
  follow-up`). The check is a directory call and is made **before** the
  transaction opens, like every other directory call in this module — and, on a
  `PUT`, only when the id **changes**: re-sending the assignee the entry already
  carries is never re-validated, the same division the owner's own `PUT` makes
  between validating a change and re-rendering stored state, so an edit to the
  note cannot fail because the colleague already holding the follow-up has since
  been disabled — that vanished-or-disabled assignee simply keeps riding along,
  reported as `Unknown user` if the directory no longer knows the id at all.
  Omitting `assigneeUserId` leaves the follow-up **unassigned**, which is
  everyone's rather than nobody's (see the attention list below).
- On a `PUT`, an omitted or `null` `followUp` **clears** it — that PUT is a full
  replace, as it already is for `occurredAt` and `sourceUrl` — and **clearing a
  follow-up clears its done state**, because done-ness without a follow-up is not
  a state this module has. Keeping the follow-up while editing the note leaves
  the done stamp alone: editing a ticked follow-up must not un-tick it.

### Ticking one

`POST .../timeline/{entryId}/follow-up/done` and `DELETE .../follow-up/done` mark
it done and reopen it. Both are **idempotent** — ticking an already-done
follow-up answers 200 with the entry unchanged and writes nothing at all, the
module's own no-op rule — and both answer the whole entry, so a tick from a list
can read the fresh revision straight off the response.

Neither takes an `expectedRevision`, and that is deliberate: a tick comes from a
list, or from an entry line loaded minutes ago, and must not lose a race with
somebody editing the note. What takes its place is the guarded `UPDATE`'s own
`WHERE follow_up_done_at IS NULL` (respectively `IS NOT NULL`): two concurrent
ticks serialize on the row, the loser matches no row, re-reads, and answers with
what is now true — 200 with the entry if the follow-up still exists on an
editable entry; the timeline's own 409 or 404 if a concurrent write changed *that*
instead. Answering 409 for a simple lost tick race would be telling the caller
that a follow-up they can see is done is not done.

A tick that **changes** something is still a revision of the entry:
`current_revision` bumps and a revision row records who ticked it, which is the
reason it is a revision at all rather than a quiet column write — and it is where
"who ticked this, and when" is answered. There is no `doneBy` on the wire: the
revision that set `doneAt` **is** the tick, so the revision history's own actor
and timestamp beside it say who and when, and the entry's own response stays the
three fields `followUp` has. 404 when the entry carries no follow-up (the thing
addressed does not exist); 409 `Timeline entry is immutable` when the entry is
generated, deleted or voided — the same problem shape the entry's own PUT and
DELETE answer.

### The Follow-ups page

`GET /customers/follow-ups` (`customers:timeline-view` + `customers:view`) is
"what is on my plate": paged (`page`, `pageSize` 1–100, default 25), sorted
`dueOn` ascending then entry id, each row `{entryId, customerId, customerName,
eventType, occurredOn, note, followUp}` with the note cut to its first **200
UTF-16 code units** (the same unit the entry's own 500-character summary is cut
in).

| Parameter | Values | Default |
| --- | --- | --- |
| `assignee` | a user id, `me` (resolved from the session, never sent) or `none` | `me` |
| `state` | `open`, `overdue` (a subset of `open`: `dueOn` before today's [business day](#the-business-day)), `done`, `all` (the superset of the other three, archived customers included) | `open` |
| `customerId` | one customer's follow-ups | all |

Archived customers' follow-ups are excluded **unless `state=done` or
`state=all`**: a done follow-up is a record of work finished, and an archived
customer's finished work is still finished — and `all` has to be the superset of
the other three values or its name is a lie, since a state filter that hides
rows every other value would show is one nobody can use to find what they know
is there. The frontend's own page offers only `me` and `none` for
`assignee`, the same choice the customer list's Owner filter makes — a uuid in
the URL would narrow the rows by something the Select cannot show.

### On the calendar

When the Calendar module is on, Customers fills its `CalendarSource` slot
(`internal/customers/calendar_source.go`, with its own query) and projects two kinds onto
a person's calendar, both gated on `customers:timeline-view` and `customers:view` — a
caller without the pair gets nothing from this module, and the calendar says nothing
about it:

- **`customers.follow-up`** — the follow-ups **assigned to the caller**
  (`follow_up_assignee_user_id`) on manual, active entries with `follow_up_on` in the
  window, done or not, on a customer that is neither merged away nor anonymised: an
  all-day item on the due day, done (drawn struck) when `follow_up_done_at` is set,
  titled with the entry's summary (its event type should the summary be blank) and the
  customer's name below. Unassigned follow-ups — everyone's on the attention list — are
  not on anyone's calendar.
- **`customers.interaction`** — the caller's own (`actor_user_id`) manual, active
  entries of the three interaction kinds (`interaction.call`, `interaction.meeting`,
  `interaction.email`) with `occurred_on` in the window, on a customer that is likewise
  neither merged away nor anonymised: an all-day item on that day, or a point at
  `occurred_at` when it is set (the window is still judged on `occurred_on`); never
  done; the summary, the customer below.

Both link to the customer, `/customers/{customerId}`. A follow-up due stays on the
attention list as well ([the calendar's agenda](/en/reference/calendar/#the-dashboards-agenda)).
See [the kinds](/en/reference/calendar/#the-kinds).

### What is not built

No priorities, no recurrence, no reminders by mail or notification — the
attention list and the page **are** the reminder. No follow-up without a timeline
entry, and none on a generated event. No **reassignment** either — neither a
bucket for an inactive assignee's follow-ups nor a reassign path, single or bulk:
moving one means editing its entry and naming a new assignee.

## The list endpoint and search

`GET /api/v1/customers` supports paging (`page`, `pageSize` 1–100, default 25),
`status`, `type`, `includeArchived`, `search`, `ownerId`, `tagId`, `groupId`, and
`sortBy` (`id`, `name`, `customerNumber`, `createdAt`, `updatedAt`, always
tie-broken by `id`) with `sortDirection` (`asc`/`desc`).

- Naming a `status` shows exactly that status — `status=archived` shows archived
  customers with no need for `includeArchived`. Leaving `status` off keeps the old
  default: archived hidden unless `includeArchived=true`.
- [`ownerId`](#the-owner) (a user id, `me` or `none`), [`tagId`](#tags) (a tag
  id) and [`groupId`](#groups) (a group id or `none`) narrow the list to one
  owner, one tag or one group — anything else is a 400 worded `'ownerId' must be
  a user id, 'me' or 'none', but was '…'.`, `'tagId' must be a tag id, but was
  '…'.` or `'groupId' must be a group id or 'none', but was '…'.`. All three are
  applied to the count and the page from one `WHERE` clause kept by hand in step
  with each other, the same fragment `GetCustomers` and `CountCustomers` each
  carry (`queries/customers.sql`), so a filtered page and its total never
  disagree.
- **`search` never reaches data the caller could not otherwise see** — with one
  exception it deliberately does not gate. It always matches the name, the customer
  number, and, since the invoice-ready customer branch, the customer's own `email`
  and, its whitespace stripped, its own `phone` — all case-insensitively, as a
  substring. This is **ungated**: unlike the legal-identity and contact branches
  below, there is no permission check in front of the customer's own email/phone,
  because `SafeCustomerResponse`'s `contactInfo` is already shown to anyone who can
  list customers at all (`customers:view`) — search reaching what the response
  already reaches is not a new disclosure. It additionally matches the legal name
  and legal id **only when the caller holds `customers:legal-identity-view`**, and a
  linked contact's first/last name and email (canonical or association-specific)
  **only when the caller holds both** `customers:contacts-view` and
  `customers:associations-view`. A caller with neither gets name, number and its own
  contact info — search is deliberately not an oracle for data the response would
  otherwise withhold. The same permission that widens search also decides whether
  the response's `identity` block is populated, so one `hasPermission` call answers
  both questions for the identity branch.
- The customer number and legal id are additionally matched with all whitespace
  stripped from both the value and the search term, so `923 609 016` finds a legal id
  stored as `923609016`.

## Export, and import from a file

Customers leave as one file and arrive from any. The export (phase 6 delivery A,
[`docs/superpowers/specs/2026-09-24-customers-import-export-design.md`](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-09-24-customers-import-export-design.md))
writes the list as the caller sees it; the import (phase 6 delivery A2,
[`docs/superpowers/specs/2026-10-13-customers-import-wizard-design.md`](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-10-13-customers-import-wizard-design.md))
takes a file from Tripletex, Fiken, PowerOffice or a spreadsheet as it is — its
headers, its separator, its encoding, as many rows as its history holds — maps its
columns to customer fields on screen, and has a worker check and import it with
progress. Delivery A2 replaced delivery A's request-sized `POST /customers/import`;
the export and the template are unchanged.

### The export's file

Semicolon-separated, UTF-8 with a byte order mark, CRLF line ends, a header row,
RFC 4180 quoting, the decimal comma for money, ISO dates — `createdAt` and
`updatedAt` are UTC, RFC 3339 — and every cell beginning with `=`, `+`, `-`, `@`, a
tab or a carriage return prefixed with an apostrophe, which the import takes off
again. It is the expenses payroll file's form verbatim, the one a Norwegian Excel
opens without an import dialog. The headers are the API's JSON names, so the field
tables above describe the file, and a file in this form maps itself on upload:

| Group | Columns |
| --- | --- |
| Row | `customerNumber`, `name`, `type`, `status` |
| Legal identity | `legalCountry`, `legalType`, `legalId`, `legalName` |
| Contact info | `email`, `phone`, `website` |
| Postal address | `postalLine1`, `postalLine2`, `postalPostalCode`, `postalCity`, `postalRegion`, `postalCountry` (the primary) |
| Invoice address | `invoiceLine1` … `invoiceCountry` (the primary) |
| Billing profile | `invoiceEmail`, `reminderEmail`, `paymentTermsDays`, `currency`, `language`, `invoiceDelivery`, `reminderDelivery`, `peppolId`, `gln`, `buyerReference`, `defaultBillRate` |
| Relationship | `group` (its name), `tags` (names joined by `\|`) |
| Export only | `id`, `ownerName`, `createdAt`, `updatedAt` |

Delivery and visiting addresses, contacts, the timeline and the owner are not in
the file — an owner is a user of this installation, which no file can name safely.
A tag name can never hold `|`, the tags cell's own separator (see [Tags](#tags)),
so the cell has one reading.

### Export

`GET /customers/export` is the list as the caller sees it: the list's own filters
(`search`, `status`, `type`, `ownerId`, `tagId`, `groupId`, `includeArchived`) and
sort, resolved by the very function the list uses, one row per customer, named
`customers-YYYY-MM-DD.csv` (today's [business day](#the-business-day)) and never cached. The legal identity's four columns
are **absent** — not blank — without `customers:legal-identity-view`, so such a file
re-imports without touching an identity; the billing columns are there for every
viewer, as the billing profile's own GET is. More than **5000** customers is a 400
asking for a narrower filter: a portfolio that size is exported in slices. Owners,
tags, groups, billing profiles and addresses are read in bulk — a fixed number of
queries whatever the row count. `GET /customers/import/template` answers the header
alone: every column the caller's import can write — the legal identity's four only
with `customers:legal-identity-manage`, the billing profile's eleven only with
`customers:billing-manage` — so a template filled in, uploaded and mapped column
for column by the one who downloaded it is a mapping the import accepts.

### The import is a record

`customers.imports` is one import — its state, the file's name, size, encoding and
separator, its header as written, its row count, the mapping, the counts and the
times — and `customers.import_rows` its rows: each row's cells as the reader left
them, and, once the worker has run it, its outcome (`created`, `updated`, `failed`
or `skipped`), the customer it made or changed, and its errors (`[{column, message}]`,
`column` the file's 0-based column index, absent for a problem with the row as a
whole; a skipped row's one entry is the row-level "Same customer as row N."), and,
for a row the check found would be created or updated, its preview (below). The upload parses the file **once** and writes the rows with `CopyFrom`
in the transaction that creates the import; nothing reads the bytes again, and the
bytes are not kept — the rows are the file. The database rather than the object
store, because the worker reads by row, resumes by row and writes a result beside
each row, and because an installation with no `STORAGE_PROVIDER` must still import
customers. `created_by_user_id` is identity's user, opaque here, and
`created_by_name` the display name the upload resolved beside it — snapshotted as a
timeline entry's actor is, because the worker that writes the rows runs without a
user directory and names the uploader on every event from these.

### Reading the file

`POST /customers/imports` takes one multipart part `file` of at most **50 MiB**,
**100 000** data rows and **200** columns, and reads it as the person's file:

- **Encoding.** UTF-8, with or without a byte order mark. A file that is not valid
  UTF-8 is read as **Windows-1252** — every CSV a Norwegian Excel saved without
  "UTF-8" in the name — where æ, ø and å are the bytes UTF-8 refuses; the import
  records which (`encoding`), the preview shows the result.
- **Separator.** Detected from the header line among `;`, `,` and tab — the one that
  occurs most outside quotes, a tie going to the semicolon. A file whose columns come
  out wrong is seen in the mapping table at once; it is uploaded again with
  semicolons, never re-parsed.
- **Quoting** is RFC 4180 with lazy quotes (a stray quote in an unquoted cell is a
  cell with a quote in it), CRLF or LF; the first non-blank row is the header, blank
  rows are skipped and never numbered, the formula guard's apostrophe is taken off.
  A row is kept as wide as it is: a short row's missing cells read as blank, a row
  longer than the header is that row's error.
- **Nothing about the header is refused.** An unknown column is a column nobody maps;
  a nameless one is "Column 7".

The refusals, each a 400 on `file` in a sentence a person can act on: no part or two,
an empty file, over 50 MiB, no header row, more than 200 columns, more than 100 000
rows. The upload is rate-limited at 600 an hour per client address, the attachment
upload's figure. The answer is the import in state `draft` with its header, its first
twenty rows (`sample`) and a `suggested` mapping.

### The mapping

`PUT /customers/imports/{id}/mapping` saves `CustomerImportMapping`:

```
{ mode: "create" | "update" | "createOrUpdate",
  matchBy?: "customerNumber" | "legalId",          // required unless mode is create
  allowDuplicateIdentity: boolean,
  columns: [{ field, column }, { field, value }, …] }
```

The **fields** are the export's import columns — `customerNumber` as a match key,
never a value written — thirty-seven in all, each written through the function its
endpoint calls, behind its validator, followed by its event, the uploader as actor.
An entry reads a field from a **column** of the file (0-based) or gives it one
**value** for every row — `status: active`, `currency: NOK`, `legalCountry: NO`,
`group: Imported 2026` — read exactly as a cell would be and needing the same
permission its column would; `customerNumber` takes no fixed value.

**A mapped field is written; an unmapped field is left as it is.** On an update the
row's group is the customer's current group with the mapped fields laid over it,
then validated and written as a whole through the same function — mapping `email`
alone keeps the phone and the website; mapping `postalCity` alone onto a customer
with no postal address is that row's error, since an address needs a line and a
country — unless Brønnøysund fills the rest (below). On a create an unmapped field is blank. A mapped cell that **is blank
clears** its field, with the two rules the hand-written endpoints have: a blank
`name` on an update is the row's error, and all of an address's mapped cells blank
remove the primary address of that type only when it is the only one of that type
(removing it would make the next one primary, so the same file imported again
would remove that one too). A blank `tags` cell clears the tags.

**Defaults.** For a row whose `legalId` is mapped and not blank: an unmapped or
blank `legalCountry` is `NO`, `legalType` the row's customer type, `legalName` the
row's name — a Norwegian file has an organisation number and nothing else about the
identity. The identity is validated as a whole (the check digit included); its
source is `manual`, or kept when the row repeats the identity on file field for
field. `type` accepts, besides `business` and `person`, `bedrift`, `firma`,
`selskap` and `company` for a business and `privat`, `privatperson` and `private`
for a person, folded in the import alone. A row with no `type` is `business`, with
no `status` `active`.

**Brønnøysund fills what a row leaves out**
([`import_registry.go`](https://github.com/vantigo-io/vantigo/blob/main/apps/server/internal/customers/import_registry.go)).
A row whose file gives a Norwegian organisation number for a business — `legalId`
mapped, `legalCountry` `NO` or defaulted, a valid check digit, neither `type` nor
`legalType` a person — asks Enhetsregisteret for the entity
(`GET /enhetsregisteret/api/enheter/{orgnr}`, the registry record's own fetch) only
when it would use the answer. Before each chunk is checked or run, the worker finds,
on its own connection and outside any row's transaction, the customer each such row
will update, as the row itself will (the match key, and in `createOrUpdate` whether
it creates): a row that **creates** asks when it has no name, no postal address or an
incomplete one; a row that **updates** a business asks only when its postal address —
its mapped postal cells laid over the address on file — is incomplete. An update
that maps no postal field, or whose address is complete, never asks.

- **Name.** A row that creates and has no name — `name` unmapped or its cell blank —
  takes the registry's name. An update never takes it.
- **Legal name.** When the registry answered for the row's identity and `legalName`
  is unmapped or blank, the legal name is the registry's name, whatever friendly
  name the file gives and never the legal name on file of an identity the row
  replaces — so the record stored with it reports no rename and raises no attention
  item. An identity the row leaves as it is (the same id) keeps its own name and
  source.
- **Postal address** (the `postal` group alone; the invoice address is never filled).
  The registry's address is the entity's postal address, falling back to its business
  address, read as the address list's *Use the registry's postal address* reads it:
  the first line is `line1`, the rest joined into `line2`, the country lowercased,
  `no` when it names none. A row's postal address — the file's cells laid over the
  address on file, as above — that fails validation has its **blank** parts filled
  from it and is validated again: the file's cells win, `line2` is filled only with
  `line1`, and an address the file places in another country than the registry's is
  not filled. On a create that gives no postal address at all (the group unmapped,
  or every cell blank), the registry's address becomes the new customer's primary
  postal address when it is a valid one. A complete address on file is never
  replaced.
- **Source and record.** When the registry knows the organisation (a live or a
  deleted entity), the identity's source is `brreg` rather than `manual`, and the
  fetched record is stored in the row's own transaction as a Brreg pick's is — on a
  create, and on an update whose identity changes, mirroring the PUT's fetch for a
  changed Brreg identity. The Registry card is filled and nothing is fetched twice.
  An update that repeats the identity on file keeps that identity, source included.

Lookups run at most four at a time, once per organisation number per check or run;
a file whose rows are complete, or whose rows only update customers whose addresses
are complete, makes no request. When the registry cannot help, the row is decided
exactly as it would be without it; if it still lacks a name, or has an incomplete
postal address, for the organisation asked about, one error on `legalId` says why:
`Brønnøysund has no organisation {orgnr}` (a 404, or an entity removed from open
data); `Brønnøysund's answer about organisation {orgnr} could not be read; the name
and postal address were not looked up` (a body, content type or organisation number
the client refuses); or `Brønnøysund could not be reached; the name and postal
address were not looked up` (every attempt spent on a transport error, a timeout or
a retryable status within `BRREG_TIMEOUT`). Only that last kind ends the asking for
the rest of the check or run — an outage costs one timeout, not one per company —
and none of them fails the import or a row that did not need the lookup. The
preview's sample does not ask the registry, so a sample row may show the name or
address errors the check will fill.

**Mode and match.** `create` makes every row a new customer. `update` and
`createOrUpdate` find the customer by the mapped match column: `customerNumber`
(a cell that is not a whole number is the row's error) or `legalId` (the identity's
country and id, defaults applied — the duplicate guard's own query, every status
included). In `update`, a row that finds nobody is refused. In `createOrUpdate`, a
row with a **blank** key creates, a legal id nobody holds creates, and a customer
number nobody has is refused — a typo, never a customer with another number. **More
than one** holder of a legal id is the row's error naming them. A row that repeats
an earlier row's legal identity (country and id, the default country applied) is
**skipped** when every mapped cell — compared trimmed, a fixed value equal by
definition, an unmapped column free to differ — is equal to that earlier row's: the
same customer listed again, as a supplier's export lists a customer once per
metering point. Its outcome is `skipped` with the message "Same customer as row N."
(N the first row with that identity), it is neither written nor counted as failed,
and it is not in the failed-rows file. A repeat that differs in any mapped cell is
refused, in every mode and whether or not `allowDuplicateIdentity` is set; a matched
customer that is merged away or anonymised is refused; `type` may not change by
import.

**Suggestions.** The upload answers, and every read repeats, a `suggested` mapping
in three tiers, the first that fits a column winning and a field taken by the first
column that claims it: the mapping last saved on an import with the **same header**
(so a failed-rows file, or next month's export from the same system, maps itself);
the field's own JSON name; and an alias table of the words these files use
(`navn`, `kundenummer`, `orgnr`, `e-post`, `telefon`, `adresse`, `postnummer`,
`poststed`, `land`, `fakturaepost`, `betalingsbetingelser`, `valuta`,
`kundegruppe`, `stikkord`, …), matched after lowercasing and dropping everything but
letters and digits. The default mode is `createOrUpdate` matched by `legalId` when a
legal-id column was suggested — whether or not a customer-number column was too,
since another system's export carries that system's customer numbers, which no
customer here has; `createOrUpdate` by `customerNumber` when a customer-number column
was suggested and no legal-id column; otherwise `create`.

**Validating the mapping** (400 on `mode`, `matchBy` or `columns`): a mode or match
key outside the enum, a mode that matches without its match column mapped, an
unknown field, a field or a column twice, a column outside the header, an entry with
both or neither of column and value, a fixed value on `customerNumber`, no field
written — and the permissions below. A mapping is saved on a `draft` or a `checked`
import (409 `import_running` while the worker has it, `import_finished` once done);
saving on a checked one returns it to `draft` and clears every row's result. The
answer is the import with its **preview**: the first twenty rows, each with the
errors its cells get under this mapping — the row planned through the endpoints'
validators with no database asked. In `create` mode that is the whole row (a create
with no name column is the row's own problem); in the two update modes an unmapped
field's problem is the customer's to answer, so only the mapped fields' own errors
are shown, and the rest is judged by the check.

### The permission rule

Every import operation wants **`customers:import`** and `customers:view` — view
because every answer names customers by number and name. The key is the door, not
the content: a file may still only say what its sender could say by hand, and the
mapping is where that is checked, as a 400 naming the key — a mode that creates
needs `customers:create`, one that updates `customers:update`, `createOrUpdate`
both; a legal-identity field mapped (by column or by value) needs
`customers:legal-identity-manage`; a billing field `customers:billing-manage`. The
page hides what the person may not map and disables the modes they may not run;
the server refuses either regardless.

### The lifecycle

```
draft ──check──▶ checking ──(worker)──▶ checked ──run──▶ importing ──(worker)──▶ done
  ▲                 │                     │                  │
  └── mapping ──────┴── stop ─────────────┘                  └── stop ──▶ done (stopped)
```

- `POST …/check` on a `draft` with a mapping, or on a `checked` import (checked
  again), queues the check and then clears the rows' results — the state first, so a
  check asked for as the worker takes a run up is 409 `import_running` and the run's
  outcomes stay; the worker runs every row
  exactly as the real run would, each in its own transaction rolled back at its end
  — no customer, no number, no event kept — and writes each row's outcome and errors
  after it. A row repeating an earlier row's legal identity is skipped or refused
  (above) in both runs alike, by a pass over the file before any row runs; otherwise
  a dry run cannot see an
  earlier row's effect on a later one, and the real run refuses the later row
  cleanly, as that row's error.
- `POST …/run` on a `checked` import with `created + updated > 0` clears the rows'
  results and queues the run (409 `import_not_checked` on a draft,
  `import_nothing_to_import` when the check found nothing, `import_running`,
  `import_finished`). In the real run a row's outcome is written **inside the row's
  transaction**, beside the customer's statements, so a row is either committed with
  its outcome or neither: a process that dies mid-import loses nothing and
  double-writes nothing, and the next cycle resumes at the first row with no outcome.
- `POST …/stop`: an import the worker has not taken up goes straight back — a check
  to draft; a run, whose request already cleared the check's results and previews,
  to `checking` with its counts reset, so the file is checked again (`RecheckUnstartedRun`)
  rather than shown as checked with nothing behind its counts; one under way is
  flagged, and the worker stops between chunks — a check stopped goes back to
  `draft` with its results cleared, a run stopped finishes as `done` with every row
  committed so far kept and the rest never attempted, which `processed` short of
  `rows` says. 409 `import_finished` when nothing is running.
- `DELETE …` removes a draft, a checked or a done import with its rows; a running one
  is 409 `import_running`. The customers a done import wrote are untouched.
- A whole-run failure inside the worker — a database gone, a mapping it cannot read
  — is logged, written to `error` on the import, and retried next cycle from where
  the run stood; it is never silently dropped, and the page shows it. A row's own
  value is never one: a value the database refuses as too long or out of range
  (SQLSTATE class `22`) that the row's checks let through fails that row, with
  "A value is out of range or too long for its field." for the row as a whole, in
  the check and the run alike — otherwise the retry would meet it every cycle and
  hold up every import queued behind it.

The counts on the import are the worker's progress while it runs (`processed`,
`created`, `updated`, `failed`, `skipped`, written after every chunk) and the totals recounted
from the rows once it has finished. `requestedAt` is when the check or the run was
asked for, `startedAt` when the worker took it up, `finishedAt` when it ended.

### The worker: `customers-import`

The anonymisation worker's shape: an advisory lease (key `CUSTIMP1`, one cycle at a
time per installation), everything on the lease's connection. A cycle takes the
oldest queued import, resolves the actor (from the import's own snapshot), the group
and tag vocabularies and the in-file duplicates once, then walks the rows with no
outcome in **chunks of 500** in file order — each row a transaction (import.go's
`runImportRow`), the chunk's outcomes written, `processed` and the counts updated,
the stop flag read — then the next queued import, then the sweep. The worker takes
an import up only while it is still in the state it was read in (`StartImport`), so
one stopped or deleted in between is passed over. One import failing as a whole ends
the cycle there; the next cycle takes it up again.

| Setting | Default | Meaning |
| --- | --- | --- |
| `CUSTOMERS_IMPORT_ENABLED` | `1` | `0` → the worker is never handed to the runner; an import queues and the page says it is waiting |
| `CUSTOMERS_IMPORT_POLL` | `5s` | how often a cycle looks for a queued import — the outbox's figure, since a person is watching |
| `CUSTOMERS_IMPORT_RETENTION` | `720h` | how long a finished or abandoned import and its rows are kept before the sweep removes them |

In the default deployment (`WORKERS_IN_PROCESS=1`) the check and run handlers also
**nudge** the worker in-process, so a check starts the moment it is asked for; in a
split deployment the poll is the bound. The page says "waiting for the background
worker" once a queued import has gone a minute without being taken up. At the old
import's measured pace (about 6 ms a row at the cap) a hundred thousand rows is
about ten minutes a run, check and import each; the opt-in timing test
(`VANTIGO_IMPORT_TIMING=1`, twenty thousand rows) prints what this machine takes.
The sweep deletes every import not running whose last change is older than the
retention, rows by cascade — the rows are personal data in flight, not a record to
keep; the granular events remain the audit trail, and no `customer.imported` event
exists.

### Rows and the failed-rows file

`GET …/rows?outcome=failed|created|updated|skipped&page&pageSize` (page size 1–500, default
50) is the rows in file order, every one or those of one outcome, each with its
cells, outcome, errors and the customer's id and number — the errors table after a
check, the created customers after a run.

A row the **check** found would be created or updated also carries `preview`
(`CustomerImportRowPreview`, migration `00080`'s `import_rows.preview`): what the row
resolves to, taken from the resolved row the dry run wrote — `name` and `type`, the
`legalIdentity` the customer is left with (`country`, `id`, `name`, `source`; on an
update the identity on file when the row repeats it, its own source kept, as the run
keeps it), the primary `postalAddress` the customer is left with (`line1`, `line2`,
`postalCode`, `city`, `region`, `country`): the row's, or — on an update whose mapping
leaves the postal address alone — the one on file, read in the row's own transaction;
absent when there is none. `postalAddressCleared` is `true` on an update whose postal
cells are all blank while the customer has a primary postal address: the run removes
it. And `fromRegistry`, the import's fields whose value Brønnøysund gave
rather than the file or the customer on file: `name`, `legalName`, and of the postal
address the parts it filled (`postalLine1`, `postalLine2`, `postalPostalCode`,
`postalCity`, `postalCountry`), empty when it filled nothing. A failed or skipped row
has none, and neither has any row of a run: `POST …/run` clears the rows' results,
the preview with them, and the run writes its outcomes with none. The page keys the
rows it caches by the check or run they came from (`finishedAt`), so a run's page never
shows the check's rolled-back customer ids. `GET …/failed-rows` is the failed rows as
a file to fix and upload again: the file's **own header**, so the same mapping is
suggested when it comes back, behind an `error` column holding every problem of the
row ("`<header>: message`", the message alone for the row as a whole, a nameless
column as "Column 7"), each row's cells exactly as they were, semicolon-separated,
UTF-8 with a byte order mark, named `customers-import-<id>-failed-rows.csv`.
`GET /customers/imports?page&pageSize` lists the imports, newest change first.

### Live updates

The imports list and an import's page update by themselves through the platform's
[live updates](/en/contributing/platform-packages/#live-updates). The module registers one
topic through `Module.LiveTopics` (`internal/customers/live.go`). Events carry the import's
id only; a screen that hears one refetches through the ordinary endpoints, which check the
permission as they always do.

| Topic | Authorised by | Events | Presence |
| --- | --- | --- | --- |
| `customers.imports` | `customers:import` and `customers:view`, as `GET /customers/imports` | `import.changed`, with the import's id, or without one after the worker's sweep | not allowed |

The topic has no key: any key is `forbidden`. Where the module notifies, each time on the
transaction that writes, or, for a single write on the pool, right after it:

- the API: the upload (`POST /customers/imports`), a saved mapping, a check or a run asked for,
  a stop (an unstarted import reverted, or an under-way one flagged) and a delete;
- the worker (`import_worker.go`), on its leased connection: the import started, its progress,
  finished and failed, and the sweep of imports past retention (one event without an id).

The progress is written after every chunk of 500 rows, and notifies **at most once a second**
per import, from the worker's own memory, and an event held back inside that second is sent when it ends, so the last progress is never left unheard; a state change always notifies. A row's outcome
(`WriteImportRowOutcome`) notifies nothing: the progress write that follows each chunk does.
`TestLive_EveryWriteIsHeard` scans the module and fails for a function that writes
`customers.imports` or `customers.import_rows` and neither it nor all its callers notify.

The pages refetch on an event and poll every 2 s (`IMPORT_POLL_MS`) **only while the topic is
not live**, while an import is running.

## Revision and concurrency

`customers.customers` carries `revision integer NOT NULL DEFAULT 1`. **Every write to
the row** — a general update, a type change, a legal-identity put or delete, an
archive, and, since the invoice-ready customer branch, a contact-info or a
billing-profile `PUT` — increments it by one; both new sub-resource writes live on
`customers.customers` itself (contact info and the eleven billing columns), so both
bump `revision` the same way a name/status update does. A request that turns out to
write nothing is not a write: like `PUT /customers/{id}`, a legal-identity `PUT`
that resubmits the identity already stored (equal in all five fields), or a
contact-info/billing-profile `PUT` that resubmits exactly what is already stored,
issues no `UPDATE` at all, so neither `revision` nor `updated_at` moves and no event
is recorded.

**Addresses are the one exception.** `customers.customer_addresses` is its own
table, not a column on `customers.customers`, and an address write neither bumps
the customer's `revision` nor accepts one of its own — see [Contact info, addresses
and the billing profile](#contact-info-addresses-and-the-billing-profile). The
customer row's own lock, taken by every address write, is what serializes
concurrent address writers instead.

- `SafeCustomerResponse` carries `revision` (optional in the schema, for corpus
  compatibility — see below).
- `PUT /customers/{id}`, `PUT /customers/{id}/type`, `PUT /customers/{id}/contact-info`
  and `PUT /customers/{id}/billing-profile` all accept an optional `revision` in the
  request body. When present and it disagrees with the row's current value, the
  answer is **409 "Customer revision conflict"** and nothing is written; the same
  comparison is repeated in the guarded `UPDATE`'s `WHERE` clause, so two writers who
  both read the same revision cannot both win the race even if the two 409 checks
  themselves race.
- **`revision` is optional, not required**, because the recorded exchange corpus
  (`openapi/testdata/exchanges/customers.jsonl`) is frozen — every contract change in
  this branch had to be additive. A request that omits it writes through
  unconditionally, exactly as before this branch existed; the frontend always sends
  it.
- The legal-identity sub-resource (`PUT`/`DELETE .../legal-identity`) and archive
  (`DELETE /customers/{id}`) stay **unconditional writes**, never revision-guarded:
  each replaces or clears one self-contained thing, and archive is idempotent by
  construction rather than by concurrency control. Unconditional means they never
  ask the caller for a revision — not that they write when there is nothing to
  write: each has its own no-op rule (an identical identity, an identity already
  absent, a customer already archived) under which nothing happens at all.
- Check order on `PUT /customers/{id}`: legal-identity-manage gate (if the body
  carries an identity) → name/status validation → the 404 lookup → the revision
  check → identity re-validation → the duplicate-identity check (last, immediately
  before the write). A stale revision wins over an invalid identity; validation wins
  over a missing customer; the permission gate wins over both.
- This follows the `revision` naming Time and Projects already use for their own
  optimistic-concurrency tokens, not the timeline's own `expectedRevision`.

## The duplicate-identity guard

Wherever a legal identity is written — `POST /customers`, `PUT /customers/{id}`,
`PUT /customers/{id}/legal-identity` — if **another** customer, of any status
(archived included, since the usual next move is to restore it, not create a
duplicate; a customer [merged away](#a-merged-away-customer-is-read-only) is the one
exception) already carries the same `(country, id)`, the write is refused with:

```
409 Conflict
{
  "title": "Duplicate legal identity",
  "code": "duplicate_legal_identity",
  "detail": "Another customer already has this legal identity.",
  "duplicates": [{ "id": …, "customerNumber": …, "name": …, "status": … }]
}
```

- The request may carry `allowDuplicateIdentity: true` to go ahead anyway — two
  departments of one company kept as separate customers is a legitimate case — which
  is exactly **why there is no unique index** on `(legal_country, legal_id)`. There is
  a plain btree one (`ix_customers_legal_identity`, migration 00016) so the check
  itself is an index lookup rather than a sequential scan.
- An identity that is **unchanged** by the request is never checked: a bare
  name/source/type edit, or resubmitting the same `(country, id)`, is never a
  conflict with itself. On create there is no such exemption — every create is a
  fresh identity by definition.
- **`duplicates` is only present when the caller holds `customers:view`.** None of the
  three write paths implies it — `POST /customers` needs `customers:create` plus
  `customers:legal-identity-manage`, and the legal-identity `PUT` needs
  `customers:legal-identity-manage` plus `customers:legal-identity-view` — so a caller
  who cannot read a customer at all still gets the title, code, detail and status
  (that the identity is taken is a fact about their own request), but the conflict
  names nobody. That is why `duplicates` is optional in the contract.
- The check runs inside the write's own transaction, before the write (and, on
  create, before the customer-number counter is advanced — a refused create burns no
  number).
- `duplicate_legal_identity` is, as of this branch, the module's **only** machine-readable
  error code. Every other refusal is a bare RFC 7807 problem or field-level validation
  text — the module has no broader code vocabulary, by design (see
  `apps/server/internal/customers/errors.go`).
- **Similar names** are a frontend-only hint, not a server feature: while a name is
  typed into the create form, the form calls the ordinary list endpoint with that name
  and shows up to three existing matches with a link. There is no dedicated endpoint
  for it.

## Merging duplicates

Two customers that are the same real-world entity become one (phase 6 delivery B,
decided in
[`docs/superpowers/specs/2026-09-24-customers-merge-design.md`](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-09-24-customers-merge-design.md)).
`POST /customers/{id}/merge` with `{sourceId, revision?}`: the customer in the path
**survives** and **absorbs** `sourceId`. It needs `customers:merge` and
`customers:view` — merging rewrites other modules' data and archives a customer,
which is more than `customers:delete` does. `revision` is the survivor's and
optional; stale, it is the [revision conflict](#revision-and-concurrency). The
absorbed customer needs none: it is going away.

### The refusals, in order

| Answer | When |
| --- | --- |
| 400 | `sourceId` is missing or not a positive id |
| 404 | either customer does not exist |
| 409 `merge_self` | the same customer twice |
| 409 `merge_type_mismatch` | a person and a business — a merge never changes what a customer is |
| 409 `customer_anonymised` | the survivor was anonymised — asked before the archived survivor's refusal, whose "restore it first" the restore would refuse too |
| 409 `merge_into_archived` | the survivor is archived; restore it first |
| 409 `customer_anonymised` | the absorbed customer was anonymised — it takes no more writes ([Personal data and anonymisation](#personal-data-and-anonymisation)) |
| 409 `merge_already_merged` | the absorbed customer was merged away before; the detail names where |
| 409 without a code | the survivor's `revision` is stale |

An **archived** customer may be absorbed — the usual case: the duplicate was
archived when somebody noticed it.

### What moves, what stays, what is recorded

| | |
| --- | --- |
| The survivor's own row | Kept, every field: name, type, status, legal identity, contact info, billing profile, owner, group, customer number. Nothing is filled in from the absorbed customer. |
| Contacts | Every association moves. A contact linked to both keeps the survivor's association — its title, phone and email. Roles are unioned: the survivor's primary for a role stays, the absorbed customer's primary becomes the survivor's for a role it had nobody in, and every other primary flag is dropped, so each role still has exactly one. A role keeps its `created_at`, which is what "longest-standing" means when a primary later steps down. |
| Addresses | Every address moves, label and all; the absorbed primary of a type the survivor already has a primary for is demoted. The 50-address cap guards a write, not a merge: a survivor may end past 50, and adds another only once it is under again. |
| Timeline | Every entry and every revision moves, follow-ups with them — a revision follows its entry, so the two never part. Payloads are **not** rewritten: `payload.customerId` says which customer an event happened to at the time, and the merge event says the rest. |
| Tags | Unioned. |
| Attachments | Every attachment moves, one on a timeline entry following its entry — the entry moved a statement earlier, so the link needs no rewrite. Nothing moves in the object store: a key names no customer ([Attachments](#attachments)). The 200-attachment cap guards a write, not a merge. |
| Registry record, Peppol answer | The survivor keeps its own; the absorbed customer's are deleted — they described an identity the survivor either shares or does not have, and a refresh or a re-check fetches either again. |
| Other modules | Re-pointed in the same transaction ([below](#one-transaction-every-module)). |
| The absorbed customer | Archived, with `merged_into_customer_id` naming the survivor (migration `00029`, a foreign key to this table, `ON DELETE RESTRICT`). It keeps its name, number, identity, contact info and billing profile, so its page still reads, and its response carries `mergedInto: {id, customerNumber, name}`. A customer merged into it earlier is re-pointed at the survivor too, so a marker is always one hop: A merged into B and B later into C leaves A naming C, its revision one on. |

Both rows' `revision` advances. Two events are written, and no
`customer.status_changed` beside them — the merge is the reason:

- **`customer.merged`** on the survivor. Summary "Absorbed #1005 Acme Norge AS: 3
  contacts, 2 addresses, 14 timeline entries, 2 projects" — only the kinds there
  were. Payload `{customerId, absorbed: {id, customerNumber, name, type, status,
  identity, contactInfo, billingProfile, ownerUserId, groupId}, moved: [{kind,
  count}]}`: the absorbed customer's own values, so a person who wanted its billing
  profile or its identity can still read them. It is read with `customers:timeline-view`,
  and its `absorbed.identity` is visible to that reader, as `customer.created`'s and
  `customer.updated`'s identity payloads already are.
- **`customer.merged_away`** on the absorbed customer. Summary "Merged into #1002
  Acme AS", payload `{customerId, into: {id, customerNumber, name}}`.

The answer is `CustomerMergeResult {customer, moved}`: the survivor as `GET` would
answer it, and every kind with its count, a zero included — this module's five first,
each counting what the absorbed customer had (`customers.contacts` its associations,
a contact the survivor already had included; `customers.addresses`;
`customers.timelineEntries` its active entries; `customers.tags` its tags;
`customers.attachments` its attachments), then each
other module's in the order the installation composes them — with the modules that
provide invoiced work (projects, whose billing milestones an invoice stamps) after every
module that provides none, invoices included. An invoice's issue locks its document and
then the project rows of what it bills; a merge that took a project row before the
invoices documents could wait on an issue that waits on it, so Compose puts those
holders last and the merge takes the documents first, in the issue's order
([module boundaries rule 10](/en/contributing/module-boundaries/#the-rules)). Every holder the binary
carries runs, its module enabled in `MODULES` or not: every schema is migrated
regardless ([module boundaries](/en/contributing/module-boundaries/#turning-a-module-off)), so a module
switched off still has references to re-point, and they would otherwise wait on the
absorbed customer for the module to come back.

### One transaction, every module

All modules share one database, so a merge is one transaction and needs no event
bus. It locks both customer rows in ascending id order — the order every writer that
locks several customers takes ([Typed roles](#typed-roles-and-one-primary-per-role)) —
reads the refusals under the locks, moves this module's tables, and then hands the
same transaction to each `contracts.CustomerReferenceHolder` Compose collected
([module boundaries rule 8](/en/contributing/module-boundaries/#the-rules)). Each holder runs its
own SQL, on its own schema, from its own package:

| Holder | What it re-points (kind) |
| --- | --- |
| energy | `energy.supply_periods.customer_id` (`energy.supplyPeriods`), then the customer id each settlement copies from its supply period, `energy.settlements.customer_id` (`energy.settlements`, [Energy](/en/reference/energy/#settlements)), invoiced ones included. The overlap constraint is per metering point, so a re-point cannot violate it. Energy has no module doc of its own; this row is its paragraph. Its personal data (rule 9) is the supply periods with the metering point's address and the point's consumption inside each period — monthly kWh sums of the current intervals within the period's dates, each month a calendar month in the point's market zone (hourly for years would make a file nobody reads; energy's consumption endpoints keep the series) — handed over in the export and kept by an anonymisation: the period is the point's history and the readings are needed for settlement. The period keeps pointing at the anonymised customer, so its dates and the point's address — for a private person most likely their home — stay linked to "Anonymised person #1234": for that link this is pseudonymisation, not removal. |
| invoices | `invoices.invoices.customer_id` (`invoices.invoices`): every document of the absorbed customer, drafts and issued alike. A draft's revision advances; an issued document's does not, and it keeps its buyer snapshot — the id is not printed, the snapshot is. The immutability trigger allows exactly this column to change on an issued document ([Invoices](/en/reference/invoices/#retention-and-personal-data)); its pay links and Vipps payment attempts hang off it and follow it unwritten. Then the customer's reminder policy, `invoices.customer_reminder_policies.customer_id` (`invoices.customerReminderPolicies`), both rows locked by customer id ascending after the documents: the absorbed customer's row moves when the survivor has none; when both have one, **the stricter mode wins** — `none` over `no_charges` over `normal` — and the notes are joined, the survivor's first, ` / ` between them, cut to 500 characters, the absorbed row deleted ([Invoices](/en/reference/invoices/#a-customers-reminder-policy)). And the customer's credit, both customers' credit locks taken first of all: every movement, `invoices.customer_credits.customer_id` (`invoices.customerCredits`), and every refund, `invoices.credit_refunds.customer_id` (`invoices.creditRefunds`), so the balances add, with one `invoices.credit_merges` row per currency in which the absorbed customer held credit ([Invoices](/en/reference/invoices/#customer-credit)). The customer page's merge summary words them *customer credits* and *credit refunds*. |
| communications | `conversations.customer_id` (`communications.conversations`), `conversations.suggested_customer_id` (`communications.conversationSuggestions`), and the candidate list (`communications.conversationCandidates`), where a conversation that already lists the survivor keeps it once. |
| products | `products.price_list_customers.customer_id` (`products.priceLists`): the survivor is put on every [price list](/en/reference/products/#price-lists) the absorbed customer was on. A list that named both names the survivor once and is counted. Each of those lists' revision advances. The survivor then has both customers' agreements, and the lowest price of them applies. |
| projects | `projects.projects.customer_id` (`projects.projects`). Each moved project's revision advances; no project timeline entry is written. Time and expenses reach a customer only through a project, so they hold nothing. |

Any error, a holder's included, rolls back everything: nothing moved, no marker, no
event. The transaction runs under `db.RetrySerializable` with three attempts, for two
lock cycles: copying an association takes a key-share on the contact row while
`DELETE /customers/contacts/{id}` takes the contact first and the customers after; and
the tag union locks the absorbed customer's tag links and then key-shares each tag while
`DELETE /customers/tags/{tagId}` locks the tag and then, by its cascade, those links.
Either pair can deadlock, and the loser runs again. An attach cannot — it takes the
customer first, as a merge does, and so does every other customer-scoped write, the
timeline entry POST and the Peppol lookup included: each queues behind a merge rather
than landing inside it, and once the merge has committed it finds the customer merged
away and is refused (below).

The [directory](#contractscustomerdirectory) still answers an absorbed customer —
archived, with `CustomerEntry.MergedInto`. The merge re-points every reference that
existed when it ran; a module that accepts archived customers (projects, energy and
communications all do) can still write one for the merged-away id afterwards, or commit
one while the merge runs, and the directory's `MergedInto` tells that consumer where to
look.

### A merged-away customer is read-only

Every write to a customer merged away answers **409 `customer_merged`**, "Customer was
merged", its detail naming the survivor: `PUT /customers/{id}` (a restore included), its
type, contact info, billing profile, owner, group and legal identity (put or removed),
its addresses, tags and contact associations, its timeline entries and follow-ups, a
Peppol lookup and a registry refresh — the last two before the network is asked. Each
write learns it under the customer's own lock, the one a merge holds until it commits,
so one that queued behind the merge is refused too; an entry, address or association
that moved with the merge answers the same rather than a 404. A CSV row naming its
number is refused on `customerNumber`. `DELETE /customers/{id}` is the archived no-op it
is for every archived customer (204, nothing written), and a request that would change
nothing is answered as it always is, since it writes nothing.

It leaves its group as it is merged — the group PUT is one of the writes it refuses,
so a group it still counted in could never be emptied and deleted; `customer.merged`'s
`absorbed.groupId` records which group it was. Its tags and contact associations have
moved to the survivor already, and its owner restricts nothing.

A merged-away customer no longer holds its legal identity either: the
[duplicate-identity guard](#the-duplicate-identity-guard) passes it over, so the survivor —
or anybody — can take that organisation number on; the identity it had is history,
recorded in `customer.merged`.

Not built: un-merging (the event payload is the record), merging
more than two at once, filling the survivor's blank fields from the absorbed
customer, rewriting historical payloads, and a "find duplicates" report — the
duplicate-identity guard and the list search are how duplicates are found today.

## Personal data and anonymisation

A **private person**'s data can be handed to them in one file, and taken out of the
customer on a day somebody chose (phase 6 delivery C, decided in
[`docs/superpowers/specs/2026-09-24-customers-gdpr-design.md`](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-09-24-customers-gdpr-design.md)).
The customer row stays — its number, its place in projects and supply periods, the
shape of its history — and the person disappears from it. A business is not a data
subject: both operations refuse one with 409 `personal_data_not_a_person`, and a
business's contacts are people handled through customers of their own, if they are
customers at all. Both need `customers:personal-data` and `customers:view`. The
[legal identity rule](#legal-identity-and-its-validation) that refuses a Norwegian
national identity number is the same delivery's.

### The export

`GET /customers/{id}/personal-data` answers everything held about the person as a
JSON attachment, `customer-<number>-personal-data.json`, `Cache-Control: private,
no-store` — built in memory and streamed from the request, the [CSV export](#export)'s
shape, with `exportedAt` saying when it was made:

| Part | What it holds |
| --- | --- |
| `customer` | id, number, name, type, status, created and updated, legal identity, contact info, addresses, the billing profile's own stored values (not the resolved profile), owner, group, tags, `mergedInto`, `anonymisation`, `attachments` — every attachment's metadata, oldest first, each on an entry naming it; never the bytes, which are downloaded one by one through `GET .../attachments/{attachmentId}` for as long as the customer is not anonymised, since the file is built in memory and streamed ([Attachments](#attachments)) — and `mergedFrom` — each duplicate merged into this customer as its own row still holds it: id, number, name, status, legal identity, contact info and billing values, since that row is the same person's data (absent when nothing was merged in) |
| `contacts` | every contact linked to the customer as the contact is stored, with the association's title, phone, email and roles |
| `timeline` | every entry, oldest first, deleted ones included (their `state` says so), each with its summary, its note — internal notes included: a note staff wrote about the person is data held about them — its payload, actor and follow-up, and — on an entry that was ever changed — its earlier `revisions`, oldest first: an edited note's earlier text is still held (staff read it under the entry's history, and the anonymisation rewrites it), so it is data held about the person too |
| `modules` | each other module's section under its name — `communications` (the person's conversations: subject, status, dates, each message's direction, subject, date, text and HTML body, each when present, and its attachment names), `energy` (supply periods with the metering point's GSRN and address, and each period's `consumption` as monthly kWh sums), `products` (`priceLists`: the name, currency, VAT mode and archived state of every price list that names the person), `projects` (code, name, status, dates), `invoices` (`documents` and `drafts`, each with its lines, buyer snapshot, references and notes, and an issued document's `payments`, `deliveries` and EHF `transmissions`, and the customer's `reminderPolicy` — its mode, note and `updatedAt` — when there is one — [Invoices](/en/reference/invoices/#retention-and-personal-data)); a module holding nothing for the customer has no key |

It is shaped by nothing but `customers:personal-data`: that key means "may hand this
person their data", so the legal identity and the contacts are in the file without
`customers:legal-identity-view` or `customers:contacts-view`. This module's parts are
read in one read-only snapshot; each module's section is its own
`contracts.CustomerPersonalData.ExportCustomerData`
([module boundaries rule 9](/en/contributing/module-boundaries/#the-rules)), called outside any
transaction of this module's. **The file is all or nothing**: a module whose export
fails fails the request with a 500, never a file with that module's section quietly
missing — a person handed a partial file would take it for the whole. The body is
encoded before a header is written, so a failure is never half a file either. An
anonymised customer's file is what is left. A merged-away customer's file is a shell —
its records moved with the merge — so export its survivor, whose file names it under
`mergedFrom`.

Communications' section leaves out the addressing metadata — participants' addresses and
display names, each delivery's recipient address, a message's channel headers — though
its erase deletes them with the conversations
([communications](/en/reference/communications/#in-process-customer-integration)). Its suppressions, the
opt-out addresses, are neither exported nor erased: honouring an opt-out needs the
address.

### Scheduling

`PUT /customers/{id}/anonymisation` with `{anonymiseOn}` — a day, `yyyy-MM-dd`,
today's [business day](#the-business-day) or later (400 on `anonymiseOn` otherwise) — puts the day on the
customer and records `customer.anonymisation_scheduled` (`{customerId, anonymiseOn,
previousAnonymiseOn?}`, attributed to the caller: the worker that acts on it later is
only the system, so this entry is where the decision's author is on record). The
customer must be a person and **archived** — 409 `personal_data_customer_active`
otherwise: an ongoing relationship is not anonymised out from under itself, so it is
ended first, deliberately. The day already scheduled writes nothing; another day moves
it. `DELETE …/anonymisation` calls it off and records `customer.anonymisation_cancelled`
(`{customerId, anonymiseOn}`, the day that was scheduled, attributed to the caller); with
nothing scheduled it writes nothing. Both answer the customer, whose `anonymisation` is
`{anonymiseOn, anonymisedAt?}` from then on (absent when nothing is scheduled). Neither
takes a `revision` — the day is its own field, and nothing else in the body could be
stale — but each write advances the customer's revision like any other write to the
row, so an edit form opened before it answers the [revision
conflict](#revision-and-concurrency).

The refusals come in this order: the day's 400 before anything is read; the 404; then
**read-only first** — 409 `customer_anonymised` or `customer_merged`, decided under the
customer's lock ([below](#an-anonymised-customer-is-read-only)) — and only then
`personal_data_not_a_person` and `personal_data_customer_active`. An anonymised
customer is told it was anonymised, not that it is not active; a merged-away one is
told where its survivor is.

**There is no default day, and the field says why it exists.** Norwegian bookkeeping
rules ([bokføringsloven](https://lovdata.no/dokument/NL/lov/2004-11-19-73)) keep
accounting material for years after the end of the fiscal year, and the person
scheduling is the one who knows what was invoiced to this customer and when; this
installation invoices nothing yet, and no number is encoded here. Choose a day after
every retention period that applies to this customer has passed.

What takes a customer out of what may be anonymised calls its schedule off in the same
transaction, recorded as `customer.anonymisation_cancelled` attributed to whoever made
that write: restoring it (`PUT /customers/{id}` or a CSV row with a status other than
archived), changing its type away from person, or merging it into another customer —
there it is recorded on the duplicate, by whoever merged. Left in place, a day would
fire the night the customer was archived again, months after anybody meant it; on a
duplicate it would anonymise an empty shell and the survivor's record of what it
absorbed, everything the day was for having moved to the survivor, which is the one to
schedule. A merged-away customer cannot be scheduled (409 `customer_merged` — schedule
its survivor); `DELETE …/anonymisation` is still the one write it takes, for a schedule
that predates this rule. An anonymised customer's DELETE answers `customer_anonymised`.

### What the worker does

The `customers-anonymisation` worker takes every archived private person whose day has
come (on the [business day](#the-business-day), the zone read before the lease's
connection is held) and who is not anonymised yet, at most fifty a cycle, oldest day first, each
in **one transaction** with the customer row locked, retried on a deadlock. Under the
lock it reads the customer again — a cancel, a restore or a change of type may have
landed since the batch was selected — and one no longer due is left alone. A cycle runs
on **one connection**, the one its advisory lease holds — the batch's select and every
customer's transaction included — so it never waits on the pool for a second while
holding the first, which on a small pool is a deadlock with the other lease workers:

| | |
| --- | --- |
| The row | `name` → "Anonymised person"; the **customer number stays** — it is the bookkeeping reference. The legal identity, contact info (email, phone, website) and the billing profile's identifiers (`invoiceEmail`, `reminderEmail`, `peppolId`, `gln`, `buyerReference`) are cleared; the payment terms, currency, language, delivery methods and default bill rate stay — they say how the customer was invoiced, not who it was. Owner and tags stay: staff and vocabulary. The customer leaves its group, as a merged-away one does: it refuses every write, the group PUT included, so a group it still counted in could never be deleted. Status stays archived, and `anonymise_on` stays set beside the new `anonymised_at` — the day it was scheduled for is part of the record. |
| Addresses, Peppol answer, registry record | Deleted. |
| Contacts | Every association detached, its roles with it; a contact linked to no other customer afterwards is deleted — it existed for this person alone. One another customer still links stays, theirs too. |
| Timeline | Every entry **stays**, deleted ones included — its type, its day, its state and its follow-up's day and assignee as they were; an open follow-up is closed, done at the run's instant — the customer takes no more writes, so it could never be marked done and would stay overdue on somebody's Follow-ups page for ever; one already done keeps its own instant — with its content anonymised: a manual entry's summary and note become "[anonymised]" and its source URL goes; a generated entry's summary does too, unless its type's summary is built from nothing personal (`customer.status_changed`, `customer.type_changed`, `customer.contact_info_updated`, `customer.billing_profile_updated`, `customer.peppol_lookup`, `customer.tags_changed`, `customer.group_changed`, `customer.owner_changed` and the three anonymisation events — an allow-list, so an event type added later is anonymised until somebody decides otherwise); in every payload the top-level keys that carry the person — `name`, `customerName`, `identity`, `legalIdentity`, `contactInfo`, `billingProfile`, `before`, `after`, `changes`, `absorbed`, `into`, and a contact's or address's `displayName`, `firstName`, `middleName`, `lastName`, `title`, `phone`, `email`, `label`, `display`, and an attachment event's `fileName` — become "[anonymised]", each replaced whole — on every event alike, so a status change's `before` and `after` go too, rather than a per-event list a new event type could slip past — and the rest (`customerId`, ids, dates, counts, statuses) is kept. Revisions the same. The author of each entry (`actorDisplay`) is staff, and stays. One set-based statement per table, in SQL. |
| Attachments | Every one deleted, on the customer and on its entries alike, and each object's key queued on the deletion ledger in the same transaction; after the commit the worker's ledger pass removes the objects, retried without a ceiling until the store confirms ([Attachments](#attachments)). |
| Other modules | Each `contracts.CustomerPersonalData.EraseCustomerData`, inside the same transaction, one module after another in the order the installation composes them (energy first, the modules that provide invoiced work — projects — after invoices, last); by module: communications deletes the person's conversations, every message and the rows under it through the retention worker's own deletes (a message still waiting in the outbox goes with its job), queues every object key — attachments, raw payloads and staged uploads — on the cleanup ledger for the cleanup worker to delete after commit, and clears a suggestion or candidate row naming them on another conversation; energy keeps the supply periods and the consumption (a period is the metering point's history, the address the point's, the readings are needed for settlement — the period's link to the customer stays, pseudonymised, see the [holder table](#what-moves-what-stays-what-is-recorded)); products takes the person off every price list and keeps the lists, whose own names are free text it does not rewrite; projects keeps the projects (invoiced work stays, no customer name is stored there); invoices locks the person's documents and marks the customer erased, so no later send reaches them and a send racing the run has its delivery's address blanked; deletes the person's drafts, invoice and credit-note drafts alike — a draft is not a sales document and has nothing that keeps it — and keeps every issued document, its buyer snapshot and its internal note, which bokføringsloven § 13 keeps for five years after the end of the financial year; keeps the payments registered against them — bookkeeping material kept with the document, a bank reference that may name the person included — and blanks their notes, staff free text about the person that no retention rule needs; keeps the deliveries, the record of when the claim was handed to the mail server, with the recipient's address blanked; and keeps every EHF transmission — the UBL is the sales document, and the receiver's Peppol id an organisation's or the snapshot's own — except a queued one never attempted, which it cancels — leased by a worker or not, since a worker stamps its attempt only on a row still queued — so a send never attempted does not go out after the person is gone; one already attempted is settled by the worker; withdraws every reminder letter still in flight (queued, awaiting print or failed) and blanks every letter's address in every status, keeping the letters — a sent one is the claim's documentation — and leaving a printed letter to the posting and one being sent to go, both named in the log; blanks the notes of the charge payments, waivers, manual deliveries, holds and hand-offs and keeps the rows; blanks the notes of the resolved bank lines the person's payments came from, and of their events, keeping the lines with the payer data the bank wrote — the bank's record of money received; revokes every live pay link of their documents, so a link printed on a PDF or a letter stops paying, and keeps every Vipps payment attempt untouched in every state — money a capture in flight takes is still registered, its note blank; and deletes the customer's reminder policy — staff's decision and note about the person, which no retention rule keeps ([Invoices](/en/reference/invoices/#retention-and-personal-data)). |
| Last | `anonymised_at` is set, the revision advances, and `customer.anonymised` is recorded — after the rewrite, so the one event that keeps its words: `{customerId, erased: [{kind, count}]}`, this module's five kinds first (`customers.addresses`, `customers.contactAssociations`, `customers.contacts`, `customers.timelineEntries`, `customers.attachments`) and then each module's — `communications.conversations`, `communications.messages`, `communications.objects`, `communications.conversationSuggestions`, `communications.conversationCandidates`, `energy.supplyPeriods`, `products.priceLists`, `projects.projects`, `invoices.drafts`, `invoices.documents`, `invoices.payments`, `invoices.deliveries`, `invoices.transmissions`, `invoices.reminders` (letters withdrawn or their address blanked), `invoices.chargePayments`, `invoices.chargeWaivers`, `invoices.manualDeliveries`, `invoices.invoiceHolds`, `invoices.collectionHandoffs` (notes blanked), `invoices.bankTransactions` (resolved bank lines' notes blanked), `invoices.payLinks` (live pay links revoked), `invoices.customerCredits` and `invoices.creditRefunds` (the customer's credit's notes blanked, its amounts kept), `invoices.customerReminderPolicies` (deleted) — a module that kept everything listed at zero ([Invoices](/en/reference/invoices/#retention-and-personal-data) gives each kind's reason); the actor is the system. |

**A failing customer is logged and tried again.** A module's error — a panic
included, logged with its stack, since the runner never restarts a worker that panicked
and the customer that did is first in every later batch — or a deadlock lost three
times rolls that customer's whole run back; the worker logs it at error
level with its `customerId` ("anonymising a customer failed; it is tried again next
cycle"), moves on to the next, and takes it again next cycle, and each cycle ends with
an info line counting `anonymised` and `failed`. A customer that fails every time — a
communications object key the cleanup ledger refuses as not a safe relative key, one
stored by an older version, say — stays scheduled and not anonymised, keeps its place at
the head of the batch (its day stays the oldest), and is visible in exactly those log
lines, cycle after cycle, until somebody looks; nothing else raises it. Fifty of them
would fill every batch, and the customers behind them would wait.

**A merge chain is one person.** Customers merged into the one that is due are
anonymised in the same transaction, each with its own row, its own `customer.anonymised`
and the chain's day as its `anonymiseOn`; the `customer.merged` entries describing them
are on the due customer's timeline and go with the rest of it. A merge calls a
duplicate's schedule off, but a merged-away customer whose row still carries a day — one
scheduled before that rule — is anonymised on it as itself, and its snapshot comes off its
survivor's `customer.merged` entry (the `absorbed` block and the summary naming it);
nothing else of the survivor's changes — the history that moved to it with the merge is
the survivor's now, and is anonymised with the survivor.

Not built, on purpose: business customers' data; deleting the customer row; a
law-derived default day; anonymising staff users (identity's concern); a bulk
"anonymise everyone archived before X"; rewriting other modules' free text (a project
named after the person); encryption at rest.

### An anonymised customer is read-only

Every write to it answers **409 `customer_anonymised`**, "Customer was anonymised",
its detail naming the day — through the same lock-time check that answers
`customer_merged` ([A merged-away customer is read-only](#a-merged-away-customer-is-read-only)),
so the list of writes is that one, its schedule's two included: it cannot be scheduled
again. Anonymised is asked first, so a customer both merged away and anonymised
answers `customer_anonymised`. A CSV row naming its number is refused on
`customerNumber`; a merge will neither absorb it nor merge anything into it (as the
survivor it is refused before `merge_into_archived`, whose "restore it first" the
restore would refuse too; as the absorbed customer after it — [The refusals, in
order](#the-refusals-in-order)); `DELETE /customers/{id}` is the archived no-op. It
stays archived, and its export still answers.

The worker never comes back for a customer it anonymised. The other modules resolve
customers through the [directory](#contractscustomerdirectory), which answers archived
ones, so energy and communications can still link a new supply period or conversation
to an anonymised customer afterwards; linking data to it after its day is the linker's
responsibility — the standing the merge gives a merged-away id. The UI refuses to offer
it (the host's Projects and Energy tabs are read-only for one).

**Configuration**, read once at startup by `internal/config`:

| Variable | Default | |
| --- | --- | --- |
| `CUSTOMERS_ANONYMISATION_ENABLED` | `1` | `0` → the worker is never handed to the runner, and scheduled days wait |
| `CUSTOMERS_ANONYMISATION_POLL` | `24h` | how often a cycle runs; a schedule is a day, so once a day is on time |

The worker runs where the other [registry workers](#registry-workers) do — in worker
mode, and in api mode with `WORKERS_IN_PROCESS=1`. The batch of fifty is a constant,
not a knob. The worker takes an advisory lease of its own (`"CUSTANO1"` read as a
64-bit value), so one replica at a time runs a cycle — per database, not per tenant,
with the [registry workers' caveat](#registry-workers) about tenants sharing one.

## Brreg lookup

`GET /api/v1/customers/lookup/brreg` (`customers:lookup-view`) queries
Brønnøysundregisteret's open Enhetsregisteret API, through the platform package
`internal/brreg` that every module may use, by `legalId` (exact) or `search`
(name, ≥ 2 characters after trimming; `legalId` wins if both are given). It returns,
for each of up to 10 matches, only **`legalId` and `legalName`** — nothing else Brreg
exposes (org form, addresses, NACE code, employee count, bankruptcy flags, …) is
fetched or stored. The lookup itself is **one-shot**: there is no refresh, no stored provenance beyond
`legal_source: "brreg"`, and editing a customer's name afterwards does not re-touch
the identity. A retried, bounded HTTP call (3 retries, exponential backoff with
jitter, ~4s per attempt) answers **502 "Lookup service unavailable"** on any
exhausted or unretryable failure, a non-2xx upstream status, or a 2xx response whose
body will not decode. What happens to a picked company afterwards — the full record,
its provenance, and a refresh — is [Registry record](#registry-record), below.

## Registry record

Phase 3 delivery A ("Brreg in full",
[design](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-09-22-customers-brreg-full-design.md)): the fuller
Enhetsregisteret record for a Norwegian business customer, kept beside the customer,
re-read on a click, its differences written to the timeline and the notable ones
surfaced on the dashboard. Delivery A does not touch the address book or the billing
profile — delivery B keeps it current on a schedule, see
[Registry workers](#registry-workers).

### What is kept

`customers.customer_registry_records` (migration `00021`), one row per customer,
`customer_id` the primary key, `ON DELETE CASCADE`: `organisation_number`, `name`
(both `NOT NULL`), `organisation_form_code`/`organisation_form`,
`industry_code`/`industry` (the registry's `naeringskode1` — only the first of up to
three codes an entity can carry is kept), `employees` (`NULL` when the registry has
not registered a headcount at all — distinct from a registered headcount of zero),
`vat_registered`/`bankrupt`/`under_liquidation`/`under_forced_liquidation` (all
`NOT NULL` booleans), `deleted_on`/`founded_on` (dates), `bankrupt_on`/
`liquidation_on` (dates, migration `00022`: the registry's `konkursdato` and
`underAvviklingDato`, nullable because it sends the flags with no date often
enough — stored and read back, but never diffed and never on the API record; they
exist so an attention item is dated the day the thing happened, below),
`website`/`email`/`phone`/`mobile`, `parent_organisation_number`,
`business_address`/`postal_address` (each
`jsonb`, shaped `{lines[], postalCode, city, municipality, countryCode}`, or SQL
`NULL` — never a JSON `null` — when the registry has none), `fetched_at`, and
`business_register_registered` (migration `00207`: the registry's
`registrertIForetaksregisteret`, the Register of Business Enterprises; NULL until the
record's next refresh — there is no backfill, and **the feed worker re-reads only an
entity Brønnøysund's update feed reports changed**, so a company that has not changed
keeps NULL until someone clicks **Refresh** or the register next reports it — and answered
as `businessRegisterRegistered`, absent while NULL). A first value after NULL
is not a change and writes no `registry.change`; a later flip is diffed as
`businessRegisterRegistered`. A
`registry_updated_hint` column already exists on the table but is untouched by
anything in delivery A: it is delivery B's, filled from Brreg's update feed and read
by nothing here.

**Why a table of its own, not columns on the customer.** The customer row is what
the user owns — its name, its status, the legal identity they asserted. The registry
row is a fact about the world with a timestamp, kept verbatim and never edited by
hand. Writing it must never bump `customers.revision` and conflict somebody's open
form, the same reasoning `customer_peppol_lookups` already follows. Where the
registry disagrees with the legal identity's own name, the difference is *reported*
(a `registry.change` timeline event, below) rather than written over it — the legal
identity keeps the name it was given at the time of the pick until a person accepts
the registry's.

**Who else reads it.** The industry code is the one registry field another module
reads: `contracts.CustomerEntry.IndustryCode`, answered by the directory's
`Customer`, `Customers` and `CustomersByLegalID`, is the record's `industry_code`
as stored (such as `"24.420"`), and empty when the customer has no record, the record
no code, or the record's `organisation_number` is no longer the customer's
`legal_id` — a record counts only while it is still the company the legal identity
names, the same rule the attention list applies. Energy reads it to suggest a
metering point's electricity-tax class
([Electricity-tax suggestion](/en/reference/energy/#the-electricity-tax-suggestion)).

### When it is fetched

Three triggers, all going through the same fetch-and-store
(`(*server).fetchAndStoreRegistryRecord` / `refreshRegistryRecord`,
`apps/server/internal/customers/registry.go`):

- **On create with a Brreg pick** — `identity.source = "brreg"`, country `no`,
  customer type `business` — the record is fetched *after* the create's own
  transaction has committed, and its error is logged and dropped, never returned to
  the caller: the customer already exists, and a user who just picked a company must
  not be told the create failed because the registry blinked. The Registry card
  shows "not fetched yet" with a Refresh action for that case.
- **On `PUT .../legal-identity` with `source: "brreg"`** — pointing a customer at a
  different entity makes the record on file the wrong company's, so the new one is
  read the same way, after commit, failure logged and dropped. A resubmit of the
  identity already stored is a no-op and never reaches the fetch (the same no-op
  rule that writes no row and no event for that PUT).
- **`POST /customers/{id}/registry-refresh`** — a person's click, or the
  `customers-registry-feed` worker calling `refreshRegistryRecord` directly
  ([Registry workers](#registry-workers), which is not a second HTTP hop). Unlike
  the two hooks above, a refresh reports every failure:
  a 502 on an unreachable registry, a 409 `no_registry_identity` when the customer
  has no Norwegian organisation number to look up — **any source**, so a manually
  typed, valid organisation number can be enriched here even though it was never
  fetched automatically.

Both hooks are bounded by **one attempt's worth of patience** (4 s,
`registryHookTimeout`), not by the whole `BRREG_TIMEOUT` the refresh endpoint
spends: the record is a bonus on a request that has already committed, so a
registry that has stopped answering must cost a create a moment rather than a
perceptible pause before its 201, and the Refresh button is the retry. They also
run on a context detached from the request's (`context.WithoutCancel`), so a
client that hangs up after the write cannot cancel the fetch that follows it.

**`PUT /customers/{id}` is the third write hook**, not just the two above: its body
carries an identity too (it is the edit modal's own Brreg picker path), so a pick
made there fetches the new company's record under exactly the same conditions.

### The four registry outcomes

The registry itself does not answer "found or not" — the Brønnøysund client, the
platform package
[`internal/brreg`](https://github.com/vantigo-io/vantigo/tree/main/apps/server/internal/brreg)
([The Brønnøysund client](/en/contributing/platform-packages/#the-brønnøysund-client)),
gives `(*brreg.Client).Entity` four outcomes, and a refresh answers with each of them.
("Nothing to look up at all" is not one of them: that 409 is decided from the
customer's own identity, before any fetch is made.)

| Outcome | Registry's answer | Stored | Reported |
| --- | --- | --- | --- |
| **found** | An ordinary live entity | Upserted in full | Diffed against the record on file (or the legal name, first fetch) |
| **deleted** | HTTP **200** with a reduced body, `respons_klasse: "SlettetEnhet"` — a live one never carries that field, so it is what tells the two apart, not the status code | Upserted: only `name`, `organisation_number` and `deleted_on` come from the response, everything else (industry, headcount, addresses…) is carried over from the record already on file — a struck-off company keeps the last picture anyone had of it rather than reporting every other field as "changed to nothing" in the same breath | Diffed the same way; `status: "deleted"` |
| **removed** | HTTP **410 Gone** — struck from *open data* entirely, not just the register | The stored row is **deleted** (`DeleteCustomerRegistryRecord`) — Brreg's own terms, a copy has no business outliving the thing it copied | One event, `{field: "removedFromOpenData", to: <date>}`, but **only when a row existed to remove** — a first refresh that lands straight on 410, or a second click after the row is already gone, changes nothing and writes nothing, so a disappearance is never reported twice |
| **unknown** | Plain **404**, empty body (also what a sub-entity's own organisation number answers) | Nothing | Nothing — `status: "unknown"`; the identity is what needs a person's look, not the record |

A registry answer is never treated as a failure. What is, and becomes the refresh's
**502** (all wrapped as `brreg.ErrUnavailable`, worded as the Brreg lookup's own 502
above): every non-2xx status that is not a 404 or a 410 — a 429, a 406, a 403, a
5xx — an unexpected content type, a body past the 1 MiB cap, a body that will not
decode (including a malformed date), a body answering for a different organisation
number than the one asked for, and a transport error or timeout with every retry
exhausted. A 429 is deliberately in that list rather than retried: Brreg's rate
limit is not something one more immediate attempt fixes, which is also why the
refresh is throttled (below). Nothing is stored for any of them, and the record on
file, however old, is left standing.

Two of those are **terminal, not retried** — a body past the cap and a body that
could not be read to the end — for the same reason a 404 and a 410 are not: the
next three attempts would fetch the same unusable answer and spend the budget a
genuine outage needs.

A **deleted** entity whose body carries no `slettedato` at all is stored with
`deleted_on` set to the fetch date: the `respons_klasse` is the load-bearing fact,
and a deletion stored with no date would be reported as no change and raise no
attention item — the one outcome that must not happen. The date is the best anyone
here knows.

**Stored but never diffed:** `organisation_number`, `organisation_form_code`,
`industry` (the description beside the code, which is diffed), `founded_on`,
`bankrupt_on` and `liquidation_on`. Municipality changes are stored and displayed
(it is part of each address's `jsonb`) but deliberately left out of the one-line
address rendering, so they are never reported either. And a **404** leaves an
existing record exactly as it was: the identity is what needs a look, not the
record.

### The diff and the `registry.change` event

After a **found** or **deleted** fetch, the new record is compared with the one on
file (`diffRegistryRecords`, `registry_diff.go`). Compared, field by field: name,
organisation form, industry code, employees, VAT registration, the three status
flags (bankrupt, under liquidation, under forced liquidation), deletion date,
website, email, phone, mobile, parent organisation number, and both addresses — each
address as **one rendered line** ("Forusbeen 50, 4035 STAVANGER, NO": street lines,
then post code and city, then country), not field by field. **Municipality is
deliberately left out of that line** — it repeats the city on almost every Norwegian
address and is absent on every foreign one, so including it would read "…,
STAVANGER, STAVANGER, NO" on nearly every business address in the country.
`fetched_at` moving is never a change.

**The very first fetch for a customer** does not diff sixteen fields against zero
values — there is nothing to have changed *from*. It compares exactly two things,
in this order: the registry's name against the legal identity's own name (silent
when they agree, which they do for an ordinary Brreg pick — so a create's own
after-commit fetch normally writes no event at all), and the registry's deletion
date, if it has one (picking a company already struck from the register is exactly
what the person doing the picking needs told).

Whatever differed is written as **one** `registry.change` timeline event
(`recordRegistryChange`, `timeline_events.go`): `provenance: generated`,
`producer: customers.brreg` (the module's second producer beside `customers.api` —
a registry event describes the world changing, not this module's own API being
called), actor the user who clicked Refresh, or `system` when the
`customers-registry-feed` worker does the refreshing instead ([Registry
workers](#registry-workers)). The payload is `{changes: [{field, from, to}, …]}` — the
same shape the refresh's own HTTP response carries, so a card reading "3 changes"
and the timeline entry behind it never disagree; either side of `from`/`to` is
omitted when that side was empty. `registry.change` **stays a type a person can
also write by hand** through the ordinary manual-timeline endpoint (it has been in
`manualTimelineEventTypes` since the port); the two are told apart by `provenance`,
not by `eventType` — `?provenance=generated&eventType=registry.change` on the
timeline read finds only the automatic ones. A removal's event is a fixed-literal
summary ("Registry record removed from open data"), since there is only ever the
one change and reusing the field-name summary would read like an ordinary edit
rather than a disappearance.

### Refreshes of one customer queue

A refresh's network call happens first, outside any transaction (no out-of-process
call under a lock). Storing the answer then locks the **customer** row
(`LockCustomer`, `FOR NO KEY UPDATE` — the same lock every address write takes), not
just the registry-record row: on a first fetch there is no record row yet to lock,
so two refreshes racing each other would otherwise both see "nothing on file," both
diff against the legal name, and both write their own event. Locking the customer
instead makes a second refresh of the same customer wait for the first to finish, so
it diffs against what the first one actually stored.

### Attention items

`GET /stats/attention` — a stub since the port, always an empty array — now answers
for real (`attentionItemsFrom`, `stats.go`), computed from every non-archived
customer's stored registry record against its current row, **never from events**:
the list is idempotent by construction and needs no "dismiss" state, because it
clears itself the moment the underlying fact does.

Six types. Four come from the stored registry record, **at most one per
customer**, in this fixed precedence (a struck-off company's single most useful
sentence is that it is deleted, whatever else is also true of it):

| Type | Raised when | Clears when |
| --- | --- | --- |
| `registryDeleted` | The stored record carries a deletion date, regardless of the other three flags | The customer is archived, a later refresh answers 410 and deletes the row, or the identity is changed away from that company |
| `registryBankrupt` | `bankrupt` is set (and the record carries no deletion date) | The customer is archived, a later refresh stores the flag as false, or the identity is changed away from that company |
| `registryLiquidation` | `underLiquidation` or `underForcedLiquidation` is set (and neither of the above applies) | The customer is archived, a later refresh stores both flags as false, or the identity is changed away from that company |
| `registryRenamed` | The record's `name` differs (trimmed, case-sensitive) from the legal identity's own name (and none of the above applies; a customer with no legal name at all — no identity, or one whose name was never set — never raises this one) | The legal identity's name is updated to match the registry's (the card's "Update legal name"), the customer is archived, or the identity is changed away from that company |

Two more come from [follow-ups](#follow-ups), and they are the first items here
that depend on **who is asking** — the endpoint reads the principal from the
context, as time's and expenses' own items do:

| Type | Raised when | Clears when |
| --- | --- | --- |
| `followUpOverdue` | An open follow-up on a non-archived customer, assigned to the caller **or unassigned**, whose `dueOn` is before today (the [business day](#the-business-day)) | It is ticked done, its due date is moved to a later day (an edit — reopening never moves the date), it is cleared, its entry is deleted, or the customer is archived |
| `followUpDue` | The same, with `dueOn` equal to today | The same |

An **unassigned** follow-up is everyone's until somebody takes it, which is why
it reaches every caller's list; somebody else's assigned follow-up reaches
nobody's but theirs. For these two the item's `id` is `"<type>/<entryId>"`, but
`entityId` is still the **customer** id — the host links a `customers` attention
item to `/customers/{entityId}`, and the customer's page is where the entry is —
and `occurredAt` is `dueOn` at midnight UTC — the day the thing is due, not the
moment somebody wrote it down.

The follow-up half is **capped at twenty** (the `LIMIT` in
`FollowUpAttentionCandidates`): the twenty **most overdue** open follow-ups the
caller may see are reported, because this endpoint feeds a dashboard card and a
backlog of three hundred is read on the Follow-ups page instead. The dashboard
orders its card **newest-first across modules**, so among the twenty a follow-up
due today shows above one ten days overdue — the cap picks the worst twenty, the
card then sorts them by date like everything else on it. `overdue` here is
measured against today's business day, the same "today" the page's
`state=overdue` uses.

The dashboard's two sentences (`apps/host/frontend/src/catalogs/dashboard.ts`):
"Follow-up overdue for {{name}}" and "Follow-up due today for {{name}}", in both
English and Norwegian.

Each item's `id` is `"<type>/<customerId>"`, `title` is the **customer's own name**
(never the registry's), and `entityId` is the customer id — the host already links a
`customers` attention item to `/customers/{entityId}`, so no new wiring was needed
there. `occurredAt` is **the day the thing happened**, not the day we noticed
(projects' own rule): `deleted_on` for `registryDeleted`, `bankrupt_on` for
`registryBankrupt`, `liquidation_on` for `registryLiquidation`, each falling back to
`fetched_at` when the registry sent no date — and `fetched_at` for `registryRenamed`,
which has no date at all, since the registry says what an entity is called but never
since when. Dating everything by `fetched_at`, as this first did, re-floated a 2019
bankruptcy to the top of the list on every refresh. Items are ordered newest
`occurredAt` first, ties broken by `id`.

The query behind the list pre-filters in SQL — only rows with a deletion date, a
set flag or a name that differs from the legal name reach Go, and only rows whose
`organisation_number` still equals the customer's `legal_id` — but the precedence
between the four types stays Go's, and stays table-tested. The SQL is a pre-filter,
not the rule. The endpoint stays gated on plain
`customers:view` — an item never carries the organisation number or anything else
that `customers:legal-identity-view` would otherwise be needed to see, only the
customer's own name and the fact that it needs a look.

The dashboard's own four sentences (`apps/host/frontend/src/catalogs/dashboard.ts`):
"{{name}} is registered as bankrupt", "{{name}} is under liquidation", "{{name}} has
been deleted from the register", "{{name}} has changed its name in the register" —
in both English and Norwegian.

The record is deliberately **not** used to validate the billing profile (no
"registry says VAT-registered but billing profile doesn't reflect it" warning, say)
— that is Invoices' call, later.

### `GET /customers/{id}/registry-record`

Gated on plain `customers:view`, but **the whole record is withheld** — 204, no
body — for a caller without `customers:legal-identity-view`, exactly the way the
legal-identity endpoint's own "nothing to show" is: the record repeats the identity's
organisation number, so it is that permission's to show. 404 when the customer does
not exist; otherwise 204 for "never fetched" and 200 with the record — the **two
204s are deliberately indistinguishable**, since a caller who may not see the record
has no business learning whether one exists at all.

### `POST /customers/{id}/registry-refresh`

`customers:legal-identity-manage` + `customers:legal-identity-view` — the same pair
`PUT .../legal-identity` requires, because this operation hands back the whole
record and every `from`/`to`, which is exactly what the GET withholds without
`legal-identity-view`. Check order: 404 the customer → 409 `no_registry_identity`
when there is no Norwegian organisation number to look up → **the 60-second
throttle** → resolve the timeline actor (an out-of-process directory lookup, done
before the network call, and only once a write can happen) → the fetch, outside any
transaction → 502 on an unreachable registry → the transaction that stores the
answer and records what differed.

**One outbound call per customer per minute.** A click within
`registryRefreshMinInterval` (60 s) of the record's own `fetchedAt` answers the
stored record as it stands — `changes: []`, `status` the row's own `found` or
`deleted` — and makes no request at all: this endpoint is one GET per click on an
open API whose 429 is not retryable, and a registry record does not change twice a
minute. A removal deletes the row, so the click after a 410 always asks again; so
does a click on a record whose organisation number is no longer the customer's. 200 always
carries `status` (`found`/`deleted`/`removed`/`unknown`), `changes` (possibly empty),
and `record` when there is one to return (found and deleted only — a removal has
nothing left to show, an unknown organisation number was never anyone's record).

### The frontend

The **Registry** card (`-customer-registry-card.tsx`), on the Overview tab, shown
only when the caller has `customers:legal-identity-view` **and** the customer is a
business whose legal identity is a Norwegian business one (type `business`, country
`no`) — a customer with no such identity has nothing to look up: the record's
fields
(`-customer-registry-fields.tsx` — organisation form, industry code and
description together, employee count, VAT registration always shown (its "no" is a
fact in itself, unlike every other field, which is left out entirely rather than
shown as "not set" when the registry has nothing for it), founded-on, website/
email/phone/mobile as live links, the parent's organisation number as bare text (it
may belong to no customer here, and a dead link is worse than none), both
addresses), a "From Brønnøysundregistrene, fetched {date, time}" line, and status
badges in red — Bankrupt, Under liquidation, Under forced liquidation, Deleted (with
its date) — plus a same-session "Removed" badge after a 410 refresh. **Refresh**
(gated on `canManageIdentity`, i.e. `customers:legal-identity-manage`) shows the last
click's own result inline once — "N changes — see the timeline" (dismissible) — and,
for the other three outcomes, a note: unknown organisation number, no registry
identity to look up (the 409), or the registry unreachable (the 502); a `removed`
result adds the "Removed" badge above instead of a note. A found registry name that
disagrees with the legal identity's own opens
a yellow notice with **"Update legal name"** (`canManageIdentity` again): an ordinary
`PUT .../legal-identity` with the registry's name and everything else — country,
type, id, source — unchanged.

**The address offers.** The Contact & addresses card's address list
(`-customer-address-list.tsx`) reads the same registry record and shows
**"Use the registry's business address"** / **"Use the registry's postal address"**
as a subtle inline action — never an address written on its own. Each offer stands
only while the customer has **no address of that type** (once it has one, the
registry's is either already on file or a deliberate difference, and neither is an
invitation to add a second) and only for a caller who may edit addresses; both are
withheld while the address list is still loading or has failed, since an empty list
then says nothing about what the customer has. A click
prefills the ordinary add-address modal (`registryAddressValues`,
`lib/registry-address.ts`: the registry's free-form line array becomes the form's
two lines, first line to line 1, the rest joined into line 2) at type `visiting`
(business address) or `postal` (postal address); a second click through the
ordinary address endpoint is what actually saves it, applying delivery A's own
first-address-of-a-type-is-primary rule like any other add. **They stay offers, on
purpose**: an address on file may deliberately differ from the registry's (an
invoice address agreed with the customer over the phone, say), and a refresh must
never silently move where mail goes — only a person's own click does that, and only
for the one address they chose.

### Registry workers

Phase 3 delivery B ("Registry workers",
[design](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-09-22-customers-registry-workers-design.md)): the
same fetch-and-store above, on a schedule instead of a click. Nothing new is shown
to a user beyond one line on the Registry card; what changes is that the record, the
timeline, the attention list and the billing warnings stop going stale.

Two workers, registered through the module's `Workers` field, so they run wherever
this deployment already runs workers: in `api` mode with `WORKERS_IN_PROCESS=1`, and
in `worker` mode — **never** in `server` mode. Each takes its own session-scoped
`pg_try_advisory_lock` (`"CUSTREG1"` and `"CUSTPEP1"` read as 64-bit values), so
several replicas are safe: one runs the cycle, the others log at debug level and skip
it.

A cycle runs on **one connection**, the one its lease holds: every select, every
hint and cursor write, and every refresh's or answer's transaction. Neither worker
asks the pool for a second connection while it holds the first — one that did would
deadlock a small pool with the other lease workers, as the
[anonymisation worker](#what-the-worker-does) explains — and neither calls another
module during the cycle. The registry and the Peppol network are asked with the lease
held.

**The lease keys are per *database*, not per tenant.** Postgres advisory locks share one
key space per database, and these two keys are fixed constants — so two tenants whose
deployments point at the *same* database would serialise their feed workers against each
other silently: whichever cycle starts first runs, the other logs "the lease is held by
another replica" at debug and skips, and a tenant could go a long time without a cycle.
The deployment model this repo documents gives each tenant its own database, where the
keys never meet. What that means for load on Brreg is the mirror image: N tenants are N
independent pollers, so the backfill alone is about N × 100 entity reads an hour while
they are catching up.

**`customers-registry-feed`** (`CUSTOMERS_REGISTRY_FEED_POLL`, default 15 minutes)
reads `GET /enhetsregisteret/api/oppdateringer/enheter` — Brreg's incremental update
feed, which says *which* entities changed, never what — from a stored cursor, and
re-reads each matched entity whole through the Refresh path above.

One cycle, in order:

1. **The sweep.** Up to **50** records whose `registry_updated_hint` is newer than
   their `fetched_at` (oldest hint first), then up to **25** non-archived Norwegian
   business customers with a valid organisation number and **no record at all**
   (lowest id first). The first half is the retry mechanism; the second is the
   backfill — customers created before delivery A, and picks whose fetch failed, get
   their record without anyone clicking, about a hundred an hour at the default poll,
   so a few thousand customers are caught up within a day or two. A backfilled record goes through the
   ordinary first-fetch diff, so a hand-typed name that differs from the registry's
   raises `registryRenamed` exactly as a click would. The backfill walks round-robin:
   it keeps its own position on the cursor row (`backfill_after_id`) and takes the
   next 25 customers after it, resetting to the front (0) whenever a batch comes back
   short or empty, and it only considers organisation numbers that are nine digits. A
   cycle cancelled part-way through a batch — a shutdown, say — writes no position at
   all: the customers it never reached are the next *cycle's*, not the next pass's.
   Both are there because a customer whose number the register does not know never
   gets a record — without a position, those 25 rows would be the same 25 rows on
   every cycle and the 26th customer would never be read at all. A sweep refresh that
   fails is logged and left for the next cycle, and a sweep never advances the *feed*
   cursor (`next_update_id`) — it keeps only its own backfill position on the same
   cursor row. The stale half has **no attempt counter**, unlike the backfill's
   position: `hint > fetched_at` is the whole ledger, so a record whose refresh the
   register can never satisfy — a number the feed reported and the entity endpoint
   answers 404 for, which stores nothing and so never moves `fetched_at` — keeps its
   place in every batch, at the head of it (oldest hint first). That is rare and it is
   by design: the alternative is a cycle quietly giving up on a change nobody ever
   picked up. It costs one request per cycle, and the record's own attention item is
   where a person sees that the identity is the problem.
2. **The feed**, in pages of 1000, at most **20** pages per cycle (so a week's
   backlog — about 21 000 entries — clears in two cycles), each response capped at
   4 MiB. With no stored cursor the first request is `?dato=<started_at>`: the feed
   is joined at the moment the worker first ran, never at the beginning of time, and
   what came before is the sweep's business. Afterwards it is
   `?oppdateringsid=<next_update_id>`.
3. **Per page**: the page's organisation numbers are matched against this
   installation's non-archived Norwegian business customers **locally** — the
   `organisasjonsnummer` filter is deliberately not used, because chunked filtered
   requests have no safe cursor, while the unfiltered scan's cursor is exact. Every
   `endringstype` counts (`Ny`, `Endring`, `Sletting`, `Fjernet` and the older
   `Ukjent` alike): the entity is re-read whole whatever the reason. Per matched
   customer, once even when the page names it several times: write
   `registry_updated_hint` (the newest of its entries, never moving backwards), then
   refresh. The cursor is written only after the whole page is handled, as the
   page's highest id **plus one** — `oppdateringsid` is inclusive.

A feed request that fails ends the cycle with the cursor untouched, so the next
cycle re-reads the same page. A *refresh* that fails does not: the hint records that
the register has something newer, `hint > fetched_at` is the definition of stale, and
the next cycle's sweep retries it.

**An abandoned cycle.** Five refreshes in a row answering "the registry could not be
reached" (`errBrregUnavailable` — a transport failure, a 5xx after the retries, a 429,
a body that will not parse) end the cycle on the spot, wherever it was, with one
`WARN registry unavailable, cycle abandoned`. The arithmetic is the reason: 75 sweep
refreshes each spending the full `BRREG_TIMEOUT` against a black hole is about
nineteen minutes of one cycle, under the lease, after which the 15-minute ticker fires
and the next cycle does it again. An abandoned cycle claims no ground — the backfill
position is not written (exactly as for a cancelled cycle) and a page abandoned
part-way does not advance the cursor, so it is simply read again next poll: a hint
never moves backwards and a refresh is idempotent, so re-reading costs requests and
nothing else. It is **not** a failed cycle: `RunCycle` returns no error and the Error
line below is not logged.

If Brreg ever issues an `oppdateringsid` past int32, the stored cursor holds it
(`next_update_id` is a `bigint`) but Brreg's own API rejects it as a parameter: the
feed request built from it answers 400 every cycle (the client refuses to retry a 400 —
its own request was wrong), and the cursor never moves again. The *sweep* keeps working, so records the feed already
reported are still caught up and the backfill still runs; what stops is noticing new
changes. There is no automatic recovery: an operator resets
`customers.registry_feed_cursor` by hand — clearing `next_update_id` re-joins the feed
by `started_at` (the whole history since this installation joined, replayed a page
budget at a time), and moving `started_at` forward with it joins nearer to today
instead. Every refresh is attributed to the system actor
(`System`) with `producer: customers.brreg`, and the four outcomes keep their
meaning — `Fjernet` in the feed becomes a 410 from the entity endpoint and the row is
deleted with one event; `Sletting` becomes a `SlettetEnhet` body; `unknown` stores
nothing. The 60-second click throttle (`registryRefreshMinInterval`, above) is the
HTTP handler's own and does not apply here: the worker only asks when the feed or the
sweep says there is a reason.

A refresh's HTTP response and a refresh's row on file can differ on one column only:
`registryUpdatedHint` is the feed worker's to write and the upsert never touches it,
so a click's own refresh carries the row's stored hint onto the record it returns
rather than answering with none — a successful refresh still leaves `fetchedAt` at or
past the hint, which is what actually clears the card's line.

The cursor lives on `customers.registry_feed_cursor` (migration `00023`), one row:
`next_update_id`, `started_at`, `last_update_at` (the `dato` of the last entry
processed), `last_polled_at`, and `backfill_after_id` — the sweep's own position,
described above. Nothing reads `last_polled_at` or `last_update_at`: they are there
because the only report this delivery gives an operator is a log line, and those two
columns answer "is it running" and "how far behind is it" from `psql` alone. A cycle's
outcome is one `INFO` line per page (entries seen, matched, refreshed, how many the
register did not know, how many failed, the new cursor) plus one `INFO` line for the
sweep (`registry sweep finished`: how many stale records and how many backfill
customers it **attempted**, then refreshed / unknown / failed, and the position it
started from). `refreshed` counts records actually stored: a number the register does
not know is an answer that stores nothing, and it is counted as `unknown`, never as
refreshed. The attempted counts are not the batch sizes: an abandoned cycle reached fewer (a
sweep cut short by a shutdown logs no summary at all).

**`customers-peppol-recheck`** (`CUSTOMERS_PEPPOL_RECHECK_POLL`, default 24 hours,
effective only with `PEPPOL_LOOKUP_ENABLED=1`) asks the Peppol network again, for up
to **100** customers a cycle:

- customers whose `invoice_delivery` is `ehf` and who have **no stored lookup at
  all** — the customer whose invoices are already going to Peppol is the one whose
  registration must not be assumed. These come first, so on an installation with
  more aged answers than the batch they are never the ones that do not fit, but they
  take at most **50** of the hundred: an afternoon's worth of customers switched to
  EHF must not be able to starve the aged half either;
- then non-archived customers with a stored lookup older than
  `CUSTOMERS_PEPPOL_RECHECK_AGE` (default 720h / 30 days), oldest first, **whose
  `participant_id` still equals the participant the billing profile resolves to
  today**, for whatever is left of the hundred (so at least 50). A lookup for a
  participant that changed is already stale by identity —
  [the billing profile](#billing-profile) drops it from every response and every
  warning — so it is not this worker's to refresh: **it is deleted instead**. Keeping
  it would keep it aged forever (nothing moves its `checked_at`) and hold one of the
  batch's places for good, and the customer's next lookup is a first one anyway for
  the participant it resolves to now.

The participant-equality check is Go's, not SQL's: the query behind the second set
selects by age alone, and the worker itself is what recognises a row whose participant
has moved on. A cycle therefore asks for a batch of up to 100 but can end up asking the
network about fewer.

Each is the handler's own lookup-and-store (`lookupAndStorePeppol`, shared by the
click and the worker so there is one ruling, not two): the answer is upserted, and
`customer.peppol_lookup` is recorded **only when it changed**, with the system actor.
A network failure is logged by kind and leaves `checked_at` alone, so that customer
is first in line next cycle. The cycle's own log line reports how many were checked,
how many answers changed, how many failed and how many stale-by-identity rows were
dropped. Nothing is ever switched on the billing profile: a
lapsed registration surfaces through the existing `ehf_recipient_not_registered` and
`ehf_available` warnings, and only a person changes `invoiceDelivery`.

**The card's one line.** `CustomerRegistryRecord` gains an optional
`registryUpdatedHint`, and the Registry card shows one line while it is newer than
`fetchedAt`: "The registry reported a change on {date}; this record is from {date}.",
with the existing **Refresh** in the card's header. That is the whole user-visible
surface of this delivery.

**Out of scope, on purpose:** `includeChanges` (the entity is re-read whole);
sub-entities (`underenheter`); an operator "run now" or worker-status endpoint;
rate limiting against Brreg beyond one request at a time; notifying anyone of what a
worker found (the attention list is the notification); a Peppol attention item (the
billing warning is where a lapsed registration belongs).

**Configuration**, all read once at startup by `internal/config`:

| Variable | Default | |
| --- | --- | --- |
| `CUSTOMERS_REGISTRY_FEED_ENABLED` | `1` | `0` → the feed worker is never handed to the runner, so no scheduled Brreg request is made |
| `CUSTOMERS_REGISTRY_FEED_POLL` | `15m` | how often a feed cycle runs |
| `CUSTOMERS_PEPPOL_RECHECK_ENABLED` | `1` | the re-check worker; effective only with `PEPPOL_LOOKUP_ENABLED=1` |
| `CUSTOMERS_PEPPOL_RECHECK_POLL` | `24h` | how often a re-check cycle runs |
| `CUSTOMERS_PEPPOL_RECHECK_AGE` | `720h` | a stored lookup older than this is asked again |

**Turning the workers on for the first time on an installation that already has
customers is a one-off flood, and there is no way to dismiss it.** The backfill fetches
a record for every Norwegian business customer that has none, about a hundred an hour,
and each first fetch runs the ordinary first-fetch diff — so every legacy customer whose
registry state warrants one raises an attention item (a rename, a bankruptcy, a
liquidation, a struck-off company) and writes a `System` timeline entry saying what
differed. On an installation with a few thousand such customers that arrives over a day
or two, all of it at once from a user's point of view, and the dashboard's attention list
has no "dismiss": the items stand until somebody fixes the underlying legal name or
archives the customer. Plan the switch-on for a day when somebody can work through them,
or leave `CUSTOMERS_REGISTRY_FEED_ENABLED=0` until then.

`BRREG_BASE_URL` and `BRREG_TIMEOUT` are reused — a worker refresh is bounded by the
full `BRREG_TIMEOUT`, unlike the create hook's one attempt, because nobody is
waiting on it. Page size, page budget, the sweep batches, and the Peppol batch with
its EHF share are constants, not knobs: they bound one cycle's work against a public
register.

## Peppol lookup

`POST /api/v1/customers/{id}/peppol-lookup` (`customers:billing-manage` +
`customers:view` — the people who act on the answer) asks the Peppol network
itself whether this customer is a registered receiver of Peppol BIS Billing
3.0 (EHF), and remembers the answer. Decided in
[the design](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-09-21-customers-peppol-lookup-design.md)
as delivery **B** of the invoice-ready customer (delivery A is
[above](#contact-info-addresses-and-the-billing-profile)); the design's own
"What the network looks like" section is the verified detail this section
only summarises.

**What is asked, and of whom.** The participant looked up is the billing
profile's explicit `peppolId` when set, else `derivedPeppolID` — `0192:` plus
the legal id, when the identity's country is `no`, the customer's own `type`
is `business`, and the id passes the Norwegian organisation-number check —
else there is nothing to look up: **200** with `status: "no_identifier"` and
nothing stored, no network call made.

**How the network is asked.** Discovery is NAPTR-only: the participant
identifier's value is lower-cased, SHA-256 hashed, base32-encoded (trailing
`=` stripped) and turned into a DNS name under the configured SML zone
(`<hash>.iso6523-actorid-upis.<zone>`). There are two outcomes at the DNS
step, and neither is ever collapsed into the other: **NXDOMAIN, or NOERROR with no NAPTR records, is the
definitive negative** — the SML publishes a name only for a registered
participant, so a name with no NAPTR records has no SMP behind it either,
and the two are never distinguished from each other; **SERVFAIL, REFUSED or
a timeout** is a technical failure, retryable, never reported as "not
registered". (A resolver that answers NODATA instead of forwarding the
authoritative NXDOMAIN would turn a registered participant into a silent
false negative — see "Configuration" below.)

A NAPTR record with flags `U`, service `Meta:SMP` and a regexp carrying the
SMP's base URL names the participant's Service Metadata Publisher. When the
name exists but none of its records carry `U` + `Meta:SMP`, the participant
is registered with no SMP service — able to receive nothing, and no SMP
request is made. Otherwise, one unauthenticated `GET` of that SMP's
`ServiceGroup` lists the document types the participant has registered,
compared as the **full identifier string, exactly** — never a prefix,
substring or the PINT wildcard — against the Peppol BIS Billing 3.0 invoice
and credit-note ids (`internal/peppol`, package doc comment and `smp.go` for
the two live edge cases — a reminder-only receiver and a participant with
order/response profiles only — that make anything looser wrong).

**The outbound guard.** The SMP base URL comes out of a DNS record a third
party published, so it is validated in full before any request is made: it
must parse, be `https`, name a host, carry no userinfo, use port 443 or
none, and carry neither a query (a bare `?` counts, even though it carries
nothing) nor a fragment. It is then fetched through `internal/netguard` —
the shared table of addresses the guarded outbound clients refuse to dial
(today `internal/mail`'s SMTP guard and this SMP client) — refusing
private, loopback, link-local (the `169.254.169.254` cloud metadata address
included), carrier-grade-NAT, unique-local, multicast, `0.0.0.0/8`,
`192.0.0.0/24`, `240.0.0.0/4`, `fec0::/10` (deprecated IPv6 site-local),
Teredo (`2001::/32`) and the local-use NAT64 range (`64:ff9b:1::/48`)
outright, plus the IPv6 forms that plainly embed one of those addresses at a
fixed offset (the well-known NAT64 prefix `64:ff9b::/96`, 6to4, the
deprecated IPv4-compatible `::/96`), classified by that embedded address.
The connection dials the very address that was checked, which is what
defeats DNS rebinding — trying every resolved address in order if the first
does not connect, since the guard already passed all of them; no proxy is
used, no redirect is ever followed, and the SMP's response body is capped at
1 MiB.

**Where the answer lives.** The result is stored in its own table,
`customers.customer_peppol_lookups` — one row per customer (participant id,
status, the two capabilities, SMP host, checked-at) — deliberately **not** a
column on `customers.customers`: recording an answer must never bump
`revision` and conflict somebody's open form. `GET`/`PUT
.../billing-profile` surface it as an optional `peppolLookup` object, but it
is **stale-dropped**: whenever the stored row's participant id no longer
equals the one that would be looked up now (the org number or an explicit
`peppolId` changed since), it is treated exactly as if no lookup had ever
been made — in the response and in the two warnings below alike.

**Withholding.** `participantId` is omitted from both the `POST` response
and the resolved `peppolLookup` whenever it was *derived* from the legal
identity and the caller lacks `customers:legal-identity-view` — the
organisation number is that permission's to show. An explicit `peppolId` is
already visible in the profile, so it is never withheld.

**Warnings.** Two new codes on `GET .../billing-profile`'s computed
`warnings`, read from the stored answer and never from a fresh network call:
`ehf_recipient_not_registered` (delivery is `ehf` and the last lookup says
`not_registered`, or `registered` without `canReceiveInvoice`) and
`ehf_available` — an offer, not a problem — (the last lookup says
`registered` with `canReceiveInvoice` and delivery is anything but `ehf`).
See [Billing profile](#billing-profile) for the full, ordered table.

**The timeline event.** A lookup records `customer.peppol_lookup` only when
the *status or either capability changed* from the stored answer, so
re-checking the same answer is quiet. Its payload deliberately omits the
participant id: `customers:timeline-view` does not imply
`customers:legal-identity-view`, and a derived id is that permission's to
show.

**Who asks.** A click is no longer the only thing that asks: the
`customers-peppol-recheck` worker re-asks for an aged answer and for a customer
already set to `ehf` that has never been checked ([Registry workers](#registry-workers)).
It records the same event under the same rule — only when the answer changed — with
the system actor, and it changes nothing on the billing profile.

**502 vs 503.** An upstream failure — the DNS query or the SMP request
itself could not complete — answers **502**, the same shape Brreg's own
lookup uses; nothing is stored, and the last good answer (if any) stands.
The feature switched off (`PEPPOL_LOOKUP_ENABLED=0`) answers **503**
instead, before any network call would have been attempted.

**Configuration**, all read once at startup by `internal/config`:

| Variable | Default | |
| --- | --- | --- |
| `PEPPOL_LOOKUP_ENABLED` | `1` | `0` → the operation answers 503 and the UI hides the action after the first 503, until the page is reloaded |
| `PEPPOL_SML_ZONE` | `participant.sml.prod.tech.peppol.org` | the test network is `participant.sml.test.tech.peppol.org` |
| `PEPPOL_DNS_SERVER` | *(empty → the server's own name servers, `/etc/resolv.conf`)* | `host:port` of a resolver to use instead |
| `PEPPOL_TIMEOUT` | `10s` | one lookup end to end (DNS and the SMP request together) |
| `CUSTOMERS_PEPPOL_RECHECK_ENABLED` / `_POLL` / `_AGE` | `1` / `24h` / `720h` | the background re-check worker, which asks the network again on a schedule — see [Registry workers](#registry-workers) |

A resolver that answers NODATA instead of NXDOMAIN for a name nobody
registered would produce silent false negatives — see "How the network is
asked" above. Point `PEPPOL_DNS_SERVER` at a plain recursive resolver.

**The frontend.** The Billing card's Peppol row gets a **Check EHF** action
(gated on `canManageBilling`, i.e. `customers:billing-manage`) that asks the
network again; the last answer is shown in words with its date and time ("Can receive
EHF invoices — checked 21 Sep 2026, 14:05", plus a dimmed "Looked up 0192:…"
line naming the identifier the answer is about when the caller may see it, "Not registered in Peppol", "Registered
in Peppol, but not for invoices"). The `ehf_available` warning renders as an
offer with its own **Use EHF** button — an ordinary billing-profile `PUT`
with `invoiceDelivery: "ehf"` and the current `revision` — never a silent
switch: unlike Tripletex and Fiken, nothing here changes `invoiceDelivery`
without a click, whether from this card or from the registry workers'
schedule. No lookup from this card ever runs automatically (not on create,
not on a Brreg pick — every lookup this button makes is a person's click, so
a network failure never blocks a save); the `customers-peppol-recheck` worker
asks independently, on its own schedule, and never on the strength of this
card being open (see [Registry workers](#registry-workers)). A 502 shows "The
Peppol network could not be reached. Try again."; a 503 makes the action
disappear, with a one-line note, until the page is reloaded, so the app does
not keep asking an installation that has the feature switched off.

## Customer 360

`GET /api/v1/customers/{id}/overview` (`customers:view`) answers, in one call, what
is going on with one customer across the modules that know: its projects, the work
approved on them and not yet billed, the expenses ready to invoice, what it has been
invoiced and still owes, and when anything last happened. It is the first place this
module reads another module's data, and it reads it the way every consumer does —
through `Deps.Projects` (`contracts.ProjectDirectory`), `Deps.Actuals`
(`contracts.ProjectActuals`, from time), `Deps.Expenses` (`contracts.ProjectExpenses`)
and `Deps.Receivables` ([`contracts.CustomerReceivables`](#contractscustomerreceivables),
from invoices), composed server-side in `overview.go` rather than joined in the
browser, because no module endpoint takes a customer id for hours, expenses or
receivables and the batch contracts already take exactly the list of project ids a
customer has. It holds no transaction and writes nothing; each contract method is
asked at most once, and time and expenses each get every visible project in one batch
— the project directory is asked twice only for a caller who sees just their role
projects (the customer's projects, then theirs). Decided in
[`docs/superpowers/specs/2026-09-23-customers-360-design.md`](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-09-23-customers-360-design.md)
and, for the invoices section,
[`docs/superpowers/specs/2026-10-12-customers-receivables-design.md`](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-10-12-customers-receivables-design.md).

**Sections are shaped, never refused.** Every section but `lastActivity` is absent
when its module is off or it is not for this caller, and the response never says
which — the panel simply shows fewer tiles:

| Section | Present when | Figures |
| --- | --- | --- |
| `projects` | the projects module is on and the caller holds `projects:access` | `openCount`, `totalCount`, `truncated`, and `open`: the open (`active`) projects, newest work first then by id, **at most ten** |
| `work` | `projects` is present and the time module is on | `unbilledHoursHundredths`, `approvedHoursHundredths`, `submittedHoursHundredths`, `draftHoursHundredths`, `unpricedHoursHundredths`, `lastWorkOn`, and `unbilledAmounts` **only for** `projects:view-financials` or `projects:manage-all` |
| `expenses` | `projects` is present, the expenses module is on, **and** the caller holds `projects:view-financials` or `projects:manage-all` | `readyCount`, `readyAmounts`, `lastExpenseOn` |
| `invoices` | the invoices module is on and the caller holds `invoices:access` — its own gate, with or without `projects` | `outstandingCount`, `overdueCount`, `onHoldCount`, `atCollectionCount`, `outstandingAmounts`, `overdueAmounts`, `invoicedThisYearAmounts`, `invoicedLastYearAmounts`, `oldestOverdueDueOn`, `lastIssuedOn`, `lastPaymentOn`, `asOf` |
| `credit` | as `invoices`, and the customer has a credit limit ([credit limit](#credit-limit-and-bookkeeping-obligation)) | `limit`, `exposureNok` — the open invoices of every currency at their NOK (`OutstandingNOK`) plus, with Orders on, `contracts.OrderBacklog`'s gross, another currency at today's rate (`contracts.ExchangeRates`), `internal/creditlimit`'s one definition — `exceeded` (above, not equal), `uncounted` (an order currency with no rate within seven days, never added), `ordersCounted` |
| `lastActivity` | always | `timelineOn`, `workOn`, `expenseOn`, `invoicedOn`, `paymentOn` — each absent when unknown, or when its section is |

**Which projects.** For `projects:view-all` or `projects:manage-all`, every one of
the customer's projects; otherwise only those the caller holds a role on — the
projects list endpoint's own rule, restated as `ProjectsForUser` ∩
`ProjectsForCustomer` instead of a call per project. Every count, and every figure
below, is over that visible set. Money follows only the global half of projects' and
expenses' own rule: both also show a project's managers their own project's money
without `projects:view-financials`, and the overview does not, because
`ProjectsForUser` carries no role and each money figure is one sum over every visible
project — showing a manager theirs means reading each project's role and shaping money
per project, which is a delivery of its own rather than a rule this one bends.

**Unbilled** is `Approved − Invoiced` from the actuals contract, per project, summed:
approved work includes invoiced work, and `ActualsTotals.Invoiced` is the part of it
already billed ([the Time module](/en/reference/time/#what-time-reports-to-other-modules)). Hours
are hundredths and subtract exactly; they are *every* approved hour on the customer's
projects, because the contract's buckets are not split by billability — an approved
non-billable hour on a customer project counts as unbilled here, and carries no
amount. The amount is each project's bill amount in **its own currency** (the
request is quoted in it), so a project with no currency adds hours only, and
billable work logged without a rate, or at a rate in another currency than the
project's, counts in the hours and carries no amount. `unpricedHoursHundredths` says
how much of that there is — the actuals contract's unpriced hours summed over the
visible projects, which the contract makes the price of showing what a project will
bill. It is that contract's figure as it stands, across draft, submitted and
approved work alike, so it is not a part of the unbilled hours but overlaps them:
the unbilled ones among it are exactly what `unbilledAmounts` is short by. It is
hours, not money, so it is there whenever `work` is. The two
published amounts are each rounded on their own, so the difference can be a cent
from the unbilled work rounded once. **Ready** is the expenses contract's own "ready
to invoice": approved, billable, priced, not yet invoiced, never a per diem day.
Money is per currency, by ISO code, **never added across currencies**, and a
currency with nothing in it is left out; it is computed in exact decimals and becomes
a JSON number only at the end. Cost never appears — the panel is about the customer,
not the margin.

**Receivables.** The `invoices` section is the receivables contract's answer carried
to the wire as it stands: the counts and dates are the invoices module's, the money
is per currency with a zero currency left out, and nothing is added across
currencies. **Outstanding** is the issued invoices whose state is `open`,
`partially_paid` or `overdue`, at their open amounts — gross less credited less paid,
[the invoices module's own rule](/en/reference/invoices/#payments-and-the-state-of-an-invoice)
— and **overdue** the overdue ones among them; reminder fees, compensation and
interest are never in either, because Invoices keeps its charges apart from the
principal. **Invoiced this year** is the invoices issued in the calendar year less the
credit notes issued in it — a credit note counts in the year it was issued, whatever
year the invoice it credits was — and **last year** the same for the year before. The
provider owns "today": every state is judged on the business day of the
server's clock, as every screen of the Invoices app judges it, and `asOf` says which
day that was. `onHoldCount` and `atCollectionCount` are the outstanding invoices with
a live hold or a live hand-off to a collection agency; a lifted hold and a withdrawn
hand-off count for nothing. A draft is never counted. A customer with no issued
document answers the section with zero counts and empty lists, not absence; an
anonymised private person's issued documents stay for bookkeeping and still answer.
The gate is `invoices:access` alone — the key that already reads every invoice, its
open amount and the stats, and the key the customer page's Invoices tab sits behind —
so a figure here never names what that tab would refuse, and money follows the one
gate because the key reads amounts already.

**The caps.** `ProjectsForCustomer` answers at most `contracts.MaxActualsRequests`
(2 000) projects, the oldest by id — the batch both providers take in one call — and
`truncated` is true when the customer reached it; the counts are then over the
visible projects among those 2 000. It describes the customer's list, not the
caller's: for a caller who sees only their role projects, a role project past the cut
is missing too, and nothing says so for their set. The open rows stop at ten; the Projects tab lists every project.

**Errors.** A customer that does not exist is a bare 404; an archived one answers
normally, because its page still shows it. A contract that fails fails the whole
request (500) rather than dropping its section: absent must only ever mean "not for
you, or not installed".

## The business day

Every day this module derives from an instant is a calendar day of the workspace's
**business time zone**, `Europe/Oslo` until an Owner changes it under [Workspace
administration](/en/user/workspace-administration/#workspace-settings)
([time zones design](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-10-19-time-zones-design.md),
D2 and D7). It enters in two ways:

- **Today** — the follow-up's overdue/due-today split, on the attention list and behind
  `state=overdue` ([Follow-ups](#follow-ups)); the bound a manual entry's `occurredOn`
  may not pass; the earliest `anonymiseOn` a schedule takes and the day the
  anonymisation worker counts as come ([Scheduling](#scheduling)); and the day in the
  customers file's name ([Export](#export)). All of them turn at the business time
  zone's midnight: at 00:30 on Tuesday in Oslo it is Tuesday, although the server's UTC
  clock still says Monday.
- **The day an instant falls on** — a manual entry's `occurredAt` must fall on its
  `occurredOn` ([The timeline](#the-timeline)), checked on writes and, on a `PUT`, only
  when the pair changes.

The module keeps no zone of its own. It reads the zone through the platform's
`contracts.BusinessCalendar` (`Deps.Calendar`) once per request — before the request's
transaction opens, since the read takes a pool connection of its own — and the
anonymisation worker reads it once per cycle, **before** its advisory lease holds the
cycle's one connection. Today is `holidays.DayIn(clock, zone)`, a date at midnight
UTC, the form a date column is compared at; no query uses PostgreSQL's
`CURRENT_DATE`.

Everything else is a civil date and is never converted: `occurredOn`, a follow-up's
`dueOn`, `anonymiseOn`. A changed zone changes which day "today" is from the next
request on; it never moves a stored date, and an entry whose `occurredAt` and
`occurredOn` agreed under the old zone stays as written. Still on the UTC day: the
`/stats/timeseries` `newCustomers` and `newContacts` buckets (every module's dashboard
series uses the UTC day), the `occurredOn` a **generated** entry is stamped with (the
UTC day of the moment it was recorded), the fetch date a registry deletion without a
date of its own is given, and the day `customer_anonymised`'s refusal names.

## Permissions

Seventeen keys, category-grouped, every one delegable. Only `view`, `create` and
`update` are non-sensitive.

| Key | Category | Meaning | Sensitive |
| --- | --- | --- | --- |
| `customers:view` | Customers | View customer names, identifiers, and a sanitized activity summary. | no |
| `customers:create` | Customers | Create customers without legal identity data. | no |
| `customers:update` | Customers | Update customer names and basic non-sensitive details. | no |
| `customers:delete` | Customers | Delete (archive) customers and their customer-owned records. | yes |
| `customers:legal-identity-view` | Legal identity | View customer legal identity and registry attribution; also widens list search to legal name/id. | yes |
| `customers:legal-identity-manage` | Legal identity | Add, replace, or remove customer legal identity data; gates the conditional check on a create/update body that carries an `identity`. | yes |
| `customers:contacts-view` | Contacts | View contact names and contact details. | yes |
| `customers:contacts-manage` | Contacts | Create, update, and delete contacts. | yes |
| `customers:associations-view` | Associations | View links between customers and contacts. | yes |
| `customers:associations-manage` | Associations | Create, update, and remove customer-contact links. | yes |
| `customers:timeline-view` | Timeline | View customer timeline entries, notes, provenance, revisions, and the customer's attachments. | yes |
| `customers:timeline-manage` | Timeline | Create, update, and delete customer timeline entries; attach and remove the customer's files. | yes |
| `customers:lookup-view` | Lookup | Search the external business registry for legal identities. | yes |
| `customers:billing-manage` | Billing | Set a customer's payment terms, invoice delivery and billing addresses for documents, its credit limit — and raise it — and whether it is bookkeeping-obligated. | yes |
| `customers:merge` | Customers | Merge a duplicate customer into another, moving its contacts, addresses, timeline, tags, attachments and other modules' references, and archiving it. | yes |
| `customers:personal-data` | Customers | Hand a private person all the data held about them, and schedule the anonymisation of an archived private person. | yes |
| `customers:import` | Customers | Upload a file of customers, map its columns, check it and import it; each field written needs the permission it needs by hand. | yes |

`customers:billing-manage` is the one key with no earlier counterpart: writing a
customer's billing profile is deliberately gated separately from
`customers:update`, on the reasoning [Contact info, addresses and the billing
profile](#contact-info-addresses-and-the-billing-profile) gives above. Note that
reading a billing profile (`GET .../billing-profile`) needs only `customers:view` —
`customers:billing-manage` gates the *write* alone, the same split `customers:update`
gets from the general customer PUT.

`customers:merge` is the second ([Merging duplicates](#merging-duplicates)): a merge
rewrites other modules' references and archives a customer, which is more than
`customers:delete` does, so neither key implies the other.

`customers:personal-data` is the third ([Personal data and
anonymisation](#personal-data-and-anonymisation)): handing a person their whole file
reads what `customers:legal-identity-view` and `customers:contacts-view` each guard, and
an anonymisation removes more than any delete, so it is its own sensitive key, implied
by none of the others.

`customers:import` is the fourth ([Export, and import from a
file](#export-and-import-from-a-file)): one import writes thousands of customers
under one name, so it is its own sensitive key, and an administrator grants it to the
one person doing the onboarding without granting it to everyone who may create a
customer. It is the door, not the content: every import operation wants it with
`customers:view`, and the mapping is then checked against what its sender could do by
hand — `customers:create` for a mode that creates, `customers:update` for one that
updates, `customers:legal-identity-manage` for a legal-identity field,
`customers:billing-manage` for a billing field — refused as a 400 naming the key.

Two permissions combine to widen list search beyond name/number:
`customers:legal-identity-view` alone unlocks legal name/id; **both**
`customers:contacts-view` and `customers:associations-view` together unlock
contact name/email — see [The list endpoint and search](#the-list-endpoint-and-search).

No new permission key was added for [Registry record](#registry-record): reading
`GET .../registry-record` is withheld to 204 without `customers:legal-identity-view`
(the same rule the legal-identity GET's own "nothing to show" follows), and
`POST .../registry-refresh` needs `customers:legal-identity-manage` alongside
`customers:legal-identity-view` — the pair `PUT .../legal-identity` already
requires, since a refresh hands back the whole record and every `from`/`to`, which
is exactly what that view permission gates. The dashboard's
`GET /stats/attention` stays on plain `customers:view`: an item never carries the
organisation number, only the customer's own name. Delivery C's two follow-up
items are the one thing on that endpoint a caller can be shown none of while
still being shown the registry ones — a follow-up item names a timeline entry, so
it takes `customers:timeline-view`, withheld by shaping the response exactly as
`/stats` omits its identity-derived figures, never by a 403.

No new permission key was added for [Owner and tags](#owner-and-tags) either:
an owner is not sensitive data — it is a name, not a legal identity or a billing
term — and tags are classification, so both ride on the same `customers:view`/
`customers:update` split every other non-sensitive field of the customer row
already uses, rather than a key of their own that every installation would have
to remember to grant.

No new permission key was added for [Follow-ups](#follow-ups) either: a
follow-up is part of a timeline entry, so setting, replacing, ticking and
reopening one needs `customers:timeline-manage` (paired with
`customers:timeline-view`, the same pairing every other timeline write already
needs), and reading one — on the entry or on a revision — needs
`customers:timeline-view` alone. `GET /customers/follow-ups` needs
`customers:timeline-view` **and** `customers:view` besides, because each row
also names a customer. The two follow-up items on `GET /stats/attention` are
gated the same second way, not by plain `customers:view` alone — see above.

`GET /customers/assignable-users` moved from `customers:update` to
**`customers:view`** with this delivery (see [Owner and tags](#owner-and-tags)):
it answers the display names of active users, which every timeline reader
already sees on every entry as its author, and a timeline writer has to be able
to pick a follow-up's assignee without holding `customers:update`. There was
nothing there for the stricter key to protect.

No new permission key was added for [Groups](#groups) either, and the question
was closer here than for owner and tags: a group carries a **billing** default,
which is the one kind of data this module already treats as separately sensitive
(`customers:billing-manage`). It rides on `customers:view`/`customers:update`
anyway, because a group's name and its default are installation policy rather
than one customer's negotiated terms — the same reasoning that put the tag
vocabulary on `customers:update` — and because gating one field of a
`customers:update` endpoint behind `billing-manage` would be a per-field
permission this module has never had. A customer's own override stays behind
`customers:billing-manage`, where it was — and that is **all** it guards: a
`customers:update` holder decides a customer's *effective* payment term whenever
the customer's own profile leaves it unset, by choosing its group or by editing
a group's default. The trade-off is deliberate, and
[Groups](#the-default-and-where-it-is-applied) names the change to make if it is
ever unwanted (`customers:billing-manage` as well on default-bearing group
writes and on moves into or out of a group that carries a default).

No new permission key was added for [Attachments](#attachments) either, and the
question was asked: a signed contract is not a name or a number, so `customers:view` —
the one non-sensitive read key — was wrong for it. The timeline's pair is right: an
attachment is a record of the relationship's history, as a note of a call is, the
timeline keys already guard the customer's correspondence (a manual `interaction.email`
entry carries the email's text), and every attachment added or removed is a timeline
event, so whoever can read the event can read the file and whoever can write the entry
can attach to it. A key of its own would have been a fourth every installation remembers
to grant for a thing that, at every point of use, sits inside the timeline's door. The
two keys' descriptions name attachments.

The export needs `customers:view`, and shapes its columns by
`customers:legal-identity-view` the way a customer response does; the template
shapes its columns by the write keys instead — `customers:legal-identity-manage`,
`customers:billing-manage` — so it is always a header its caller's mapping accepts.

## `contracts.CustomerDirectory`

The one sanctioned way another module reads customer data — an in-process, read-only
port (`apps/server/internal/contracts/directory.go`), implemented by this module and
wired into every module's `Deps` by Compose before any module mounts:

```go
type CustomerDirectory interface {
    Customer(ctx, id int32) (*CustomerEntry, error)             // {ID, Name, Archived, Group, MergedInto}
    Customers(ctx, ids []int32) ([]CustomerEntry, error)         // batch; a missing id is simply absent
    CustomersByLegalID(ctx, country string, ids []string) (map[string][]CustomerEntry, error) // by organisation number
    Groups(ctx, ids []uuid.UUID) ([]CustomerGroupEntry, error)  // customer groups by id, by name
    Contact(ctx, id int32) (*ContactEntry, error)                // {ID, FirstName, LastName, Email}
    ContactsByEmail(ctx, email string) ([]ContactMatch, error)   // {ContactID, CandidateCustomerIDs}
    ContactsForCustomer(ctx, customerID int32) ([]ContactEntry, error) // the customer's contacts with an address
    BillingProfile(ctx, id int32, opts BillingProfileOptions) (*CustomerBillingProfile, error) // resolved, see below
}
```

Rules that hold across every method here:

- **A missing row is `(nil, nil)`, not an error** — for `Customer`, `Contact` and
  `BillingProfile` alike. A caller tells "does not exist" from "the lookup failed"
  only by checking `err`. `Customers` is the batch exception: a missing id is
  simply absent from the result slice, never an entry in it and never an error
  either — the same rule, restated for a slice instead of a pointer. So is
  `CustomersByLegalID`: a number nobody holds is absent from the map.
- **Archived customers still resolve**, from `Customer`, `Customers`,
  `CustomersByLegalID` and `BillingProfile` alike. A supply period, a project or a past invoice can hold a
  long-lived pointer to a customer that has since been archived, and must still be
  able to show its name or invoice it again — `Archived` tells the caller to
  decorate the reference, not that the lookup failed. A merged-away customer
  resolves the same way, with `MergedInto` naming the customer that absorbed it.
- **More than one match from `ContactsByEmail` is ambiguous, on purpose.** An email
  is not unique across customers; the directory returns every candidate and leaves
  resolving the ambiguity to the caller.

### `Customers` — the batch lookup

`Customers(ctx, ids)` is `Customer`'s batch twin, for a caller naming a whole page
of customers rather than one per row: one round trip (`DirectoryCustomers`) instead
of one call per distinct id. A nil or empty `ids` is an empty, non-nil result with
no query made; a duplicate id in `ids` is tolerated, since the row itself only
exists once. Projects' project list is the first consumer: it gathers the page's
distinct customer ids once and calls `Customers` a single time, so a page of 25
projects for one customer costs one directory call, and a page spanning five
customers still costs exactly one — not 25 or five.

### `Groups` — customer groups by id

`Groups(ctx, ids)` answers `{ID, Name}` for each [group](#groups) among `ids` that exists, in
one round trip (`DirectoryGroups`), ordered by name then id. It keeps `Customers`' rules: a
deleted group's id is absent and no error, a duplicate is tolerated, and a nil or empty `ids` is
an empty, non-nil result with no query made. [Products](/en/reference/products/#whom-a-list-is-for)
names and validates the groups on a price list with it.

### `ContactsForCustomer` — a customer's contacts

`ContactsForCustomer(ctx, customerID)` lists the contacts associated with the customer
**that have an address of their own** — not blank — ordered by last name, then first
name (`DirectoryContactsForCustomer`): the people a caller may invite on the customer's
behalf. Calendar's attendee picker is the one consumer
([a customer's contacts](/en/reference/calendar/#a-customers-contacts)). `Email` is the
contact's own address, never nil or blank here, and never the customer-specific
address an association may carry — the one `Contact` answers, so what a caller picks is
what it later resolves by the contact's id. An unknown customer, or one with no such
contact, is an empty, non-nil result, not an error. The directory does not judge the
caller: the consumer that puts an address on its wire requires Customers' own keys for
it first — Calendar requires `customers:contacts-view` and
`customers:associations-view`, the pair the customer's own contact list requires.

### `CustomersByLegalID` — the lookup by organisation number

`CustomersByLegalID(ctx, country, ids)` finds the customers holding each
organisation number in `ids`, in one round trip (`DirectoryCustomersByLegalID`), for a
caller resolving every number of a file before its first row — Energy's
metering-point import is the one it was made for. The result is keyed by the id
**exactly as given**; the comparison is the duplicate-identity guard's own: the
country case-insensitive and the id with its whitespace removed, so `"923 609 016"`
finds the customer stored as `923609016`, under the key `"923 609 016"`. The inputs
are normalised the way the legal identity is stored, so the query is a plain equality
on `ix_customers_legal_identity`.

- A number nobody holds is absent from the map; a nil or empty `ids` is an empty,
  non-nil map with no query made.
- A number held by more than one customer returns every holder, ordered by
  ascending id; as with `ContactsByEmail`, the caller decides what that means.
- Archived and merged-away customers are returned — unlike the duplicate guard,
  which ignores a merged-away holder — with `Archived` and `MergedInto` set, so the
  caller decides what a holder it cannot write to means.

### `BillingProfile` — what an invoice needs, already resolved

`BillingProfile(ctx, id, opts)` carries what an invoice needs — and the default bill rate
[Time's rate chain](/en/reference/time/#the-rate-chain) prices hours with — in one call: id, customer
number, name, type, archived, the legal identity's `country`/`id`/`name` when
present, the resolved invoice address when any, and the billing fields below —
**every resolution rule lives here, once**, so no consumer ever re-derives an
invoice email, a reminder email or a Peppol id for itself.

| Field | Resolution rule |
| --- | --- |
| `InvoiceAddress` | The billing profile's resolved invoice address (D3's rule: primary `invoice`, else primary `postal`, else `nil`) — never a list, since a consumer only ever needs the one address to print. |
| `InvoiceEmail` | The billing profile's own `invoiceEmail`, else the customer's own contact-info `email`, else `""`. |
| `ReminderEmail` | The billing profile's own `reminderEmail`, else the `InvoiceEmail` just resolved above — reminders fall back to where an invoice would go, never straight to the contact-info email. |
| `PeppolID` | The billing profile's own explicit `peppolId`, else `derivedPeppolID(identity, customerType)`: `"0192:<legal id>"` when the identity's country is `"no"`, **the customer itself (not the identity) is of type `"business"`**, and the identity's `id` itself passes the Norwegian organisation-number check (a malformed or pre-validation legacy `id` derives nothing), else `""`. The same predicate backs `billingWarnings`'s `ehf_without_recipient` check above, so the two can never disagree about whether a recipient exists. |
| `PaymentTermsDays` | The billing profile's own `paymentTermsDays`, else the customer's **group's** `defaultPaymentTermsDays` ([Groups](#groups)), else `nil`. The only field here with three levels, and the only one that inherits from a group: a nil check, not a zero one, so a profile (or a group) that decided `0` days — due on receipt — is not overridden by the next tier. |
| `DefaultBillRate` | The billing profile's own `defaultBillRate`, else `nil`, quoted in `Currency` (never `""` when a rate is set). **Own value only** — no group tier; a group default bill rate would slot in beside `defaultPaymentTermsDays` if it is ever wanted. [Time's rate chain](/en/reference/time/#the-rate-chain) reads it: the customer step, between the project default and the person card. |
| `Currency`, `Language`, `InvoiceDelivery`, `ReminderDelivery`, `GLN`, `BuyerReference` | The billing profile's own value, `nil`/`""` if never set — no further resolution. |
| `BookkeepingObligated`, `BookkeepingObligatedSource` | The derived fact of [the credit half](#credit-limit-and-bookkeeping-obligation): the override, else the registry record's VAT or Register of Business Enterprises flag, else `nil` with `"unknown"`. A consumer reads `nil` as "not known to be obligated". Invoices' 2028 buyer rule reads it. |
| `CreditLimit` | The credit limit in NOK as decimal text with two decimals, `nil` for none. Orders' confirm and Invoices' draft and issue read it. |
| `DeliveryAddresses` | Only with `opts.WithDelivery`, else `nil`: every address of the customer a delivery may go to: the `delivery` addresses first, the primary one first, then the `visiting`, `postal` and `invoice` ones, each type's primary first, then by id (`DirectoryDeliveryAddresses`), each a `CustomerAddressEntry` **with its `ID` and `Type`**, so a document's chosen delivery address is found again on a refresh and the caller can fall back to the primary one when its id has gone; empty, not nil, when the customer has none. `InvoiceAddress` carries `ID` 0: a consumer never asks for it again. |
| `Contacts` | Only with `opts.WithContacts`, else `nil`: every contact associated with the customer, by last name, then first name, then id (`DirectoryBillingContacts`), as `CustomerContactEntry{ID, Name, Email, Phone, Roles}` — `Name` the first, the middle when there is one, and the last name; `Email` and `Phone` the association's own when it has one, else the contact's, else `""`; `Roles` the contact's typed roles on this customer, sorted, empty when none. Contacts have no archived state, so none is left out. |

`BillingProfileOptions{WithDelivery, WithContacts}` exists so a caller that needs
neither — every invoice, Time's rate chain — pays nothing for them: each is a query of
its own, made only when asked (orders design O10). The profile, its invoice address, its
delivery addresses and its contacts are read in separate statements, not one snapshot,
so a concurrent edit can show in one part and not yet in another. Orders, its delivery
A, is the caller they were made for.

**Every consumer treats `""` (a string field) or `nil` (`PaymentTermsDays`,
`DefaultBillRate`, `InvoiceAddress`) as "not decided — use your own default"**, never as an error or
an empty-but-meaningful value: a caller receiving one back has learned that
nothing was decided for that field, not that the lookup failed, and is free to
apply whatever default its own module would otherwise presume.

Today's consumers: Energy (naming the customer on a metering point/supply period),
Projects (resolving a project's `customerId`, and now naming a whole list page's
customers through `Customers` in one call), Communications (matching an
inbound email to a customer's contact), and Time (`BillingProfile`'s
`DefaultBillRate` and `Currency`, for the rate chain's customer step — asked at most
once per entry save, and only when neither a billing line nor the project priced the
hours). `ContactsByEmail` still has **no production
caller** — it exists for Communications' future customer-suggestion feature. The rest
of `BillingProfile` is ready for Invoices to read once that module exists — the same
"built ahead of its caller" position `ContactsByEmail` has been in since the
foundation. `CustomerEntry.Group` is the other seam built ahead
of its caller: Products phase 4's customer-group prices are the intended reader.

## `contracts.CustomerReceivables`

The one sanctioned way this module reads what a customer was invoiced and owes — an
in-process, read-only port (`apps/server/internal/contracts/receivables.go`),
implemented by the invoices module and wired into every module's `Deps` as
`Deps.Receivables` by Compose before any module mounts; nil when invoices is off,
which the [overview](#customer-360) reads as "invoicing is off" and answers by leaving
its `invoices` section out. Decided in
[`docs/superpowers/specs/2026-10-12-customers-receivables-design.md`](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-10-12-customers-receivables-design.md).

```go
type CustomerReceivables interface {
    ReceivablesForCustomer(ctx, customerID int32) (CustomerReceivableTotals, error)
}

type CustomerReceivableTotals struct {
    Currencies                     []CurrencyReceivables // by ISO code; a currency with nothing is absent
    OutstandingCount, OverdueCount int                   // across every currency
    OnHoldCount, AtCollectionCount int                   // outstanding invoices with a live hold / hand-off
    OldestOverdueDueOn             *string               // YYYY-MM-DD, nil when nothing is overdue
    LastIssuedOn, LastPaymentOn    *string               // YYYY-MM-DD, nil when none
    AsOf                           string                // the business day the states were judged on
}

type CurrencyReceivables struct {
    Currency                                                           string
    IssuedThisYear, CreditedThisYear, IssuedLastYear, CreditedLastYear string // decimal text, two decimals
    Outstanding, Overdue                                               string // open amounts, charges never included
}
```

The rules it is written to:

- **The provider owns "today".** Every state is judged on the business day of
  the invoices module's own clock, never on a day the consumer passes, so the
  customer page can never show a state the Invoices app does not; `AsOf` says which
  day it was.
- **A customer with no issued document answers the zero value** with `AsOf` set —
  never an error, never nil. A draft is never counted. A merged-away customer's
  documents were re-pointed to the survivor and answer there; an anonymised
  person's documents stay and still answer.
- **No authorization, no callback, no transaction.** The provider serves from its own
  tables alone, never asks the customer directory anything while serving, and holds
  no transaction; shaping to the caller is this module's job.
- **A failure is a failure**, never zeros: the overview answers 500, because "could
  not be read" must never read as "owes nothing".
- **Per currency from day one**, though Invoices accepts only NOK in this phase.

## The frontend

`@vantigo/customers-ui` (`apps/customers/frontend`), composed into the host SPA.

- **List** (`/customers`) — customer number column (replacing the old id column),
  status and type filters, sortable headers (number, name, created), all reflected in
  the URL (`status`, `type`, `sortBy`, `sortDirection`) and validated by the host
  route, plus the KPI row and a spotlight-openable create form. [Owner and
  tags](#owner-and-tags) added an **Owner** column, the tag chips beside each row's
  name, and an **Owner** filter (mine/unassigned/all) and a **Tag** filter, both
  reflected in the URL (`ownerId`, `tagId`) the same way the others are — the Owner
  filter needs nothing new from the host, because `me` is resolved server-side from
  the session, never from anything the page sends. The Tag filter carries a **Manage
  tags** button, opening [the vocabulary editor](#tags), for a caller the host says
  may edit: the host passes one new prop, `canEdit`, read from `customers:update`,
  through its own `-customers-list.tsx` wrapper — this package still never fetches
  permissions itself. [Groups](#groups) added a **Group** filter — **All**, **No
  group**, then each group, reflected in the URL as `groupId` — with a **Manage
  groups** button beside it, opening the vocabulary editor for a caller the host
  says may edit.
  [Export, and import from a file](#export-and-import-from-a-file) added **Export**,
  which downloads the list's current filter and sort as the customers file (the
  reimbursements download: a plain `fetch`, the server's filename, an object URL),
  and **Import**, a link to the import pages. The host passes two more props:
  `canExport` (`customers:view`) and `canImport` (`customers:import` and
  `customers:view` — the import's own rule).
- **Import** (`/customers/import`, `/customers/import/$importId`; customers import
  wizard design D8) — two pages under the customers prefix, thin host wrappers over
  this package's `ImportStartPage` and `ImportPage`. The start page: a dropzone
  (uploaded and parsed once, then the import's own page; a file over 50 MiB refused
  before it is sent; the server's refusal shown in its words), **Download
  template**, and **Recent imports** — file, uploader, last change, state, result or
  progress, each a link, a delete with a confirmation for one not running. The
  import page: the file's facts in the header, a stepper **Map columns · Check ·
  Import** whose active step is derived from the state (a refresh lands where the
  person was), and the page polls every two seconds while the worker works. Step 1:
  what to do with the rows (a segmented control; a mode the person may not run is
  disabled with the key named), find the customer by, the duplicate-identity
  checkbox; one row per file column with its first values and an **Imported as**
  Select grouped by field group (the identity and billing groups absent without
  their keys, a field taken elsewhere disabled and saying where); **Same value for
  every row** entries; the preview — the first twenty rows under the mapped fields,
  a cell with an error marked with its message, the problems listed by row and
  column; the mapping saved as it changes (debounced; the preview is the save's
  answer); **Check file**. Step 2: the progress bar with the rows done, the counts
  so far and **Stop**; once checked, Rows · Would be created · Would be updated ·
  Have errors, the failed rows a page at a time (row, column as the file spells it,
  problem), **Download failed rows**, **Will be created** and **Will be updated** —
  the check's preview a page at a time (row, name, organisation number with the legal
  name beneath when it differs, the postal address on one line with its region, or
  **Will be removed** when the row clears it), each value from Brønnøysund marked
  **From Brønnøysund** — a focusable badge whose hint, shown on hover and focus, is
  also its accessible description — **Change mapping** (which saves the mapping
  as it is, returning the import to draft) and **Import** behind a confirmation
  that says the counts. Step 3: the bar with **Stop** behind a confirmation; once
  done, Created · Updated · Failed and, after a stop, Not attempted, the failed rows,
  the created and updated customers as links, **Start another import** and **Go to
  customers**. A whole-run error is an alert that says it is retried; an import
  nobody has taken up in a minute says the worker may not be running. The host's
  `-import-pages.tsx` computes the four capabilities (`canCreate`, `canUpdate`,
  `canMapIdentity`, `canMapBilling`) from the caller's permissions.
- **Merge…** on the customer page header, for a caller the host says may merge (a
  new `canMerge` prop, read from `customers:merge`): a modal with this package's own
  customer picker (the projects picker's shape, over this module's list with
  archived customers included, leaving out this customer and any merged away), a
  plain sentence of what will happen, a warning, and the Merge button disabled, for
  two types or an archived survivor, then the counts of what moved; the page
  refreshes. A merged-away customer's page shows a banner "Merged into #1002 Acme AS"
  linking there, and shows no edit action anywhere: the header hides Edit, Change
  type, Archive, Restore and Merge, and every card — owner, tags and group, contact
  info and addresses, the registry record, the billing profile, contacts, the
  timeline — is handed its capability as `canX && editable`, `editable` being
  `!isReadOnlyCustomer(customer)`: the shared predicate (`src/lib/customer-read-only.ts`)
  that answers merged away or anonymised (the contacts card, which had none, takes
  `readOnly`). The create and edit forms'
  duplicate-identity conflict adds a line suggesting Merge… on the duplicate it
  already links to, for a caller who may merge — the list page passes `canMerge`
  too, since it opens the same form.
- **Personal data** on a private person's page header — never a business's — for a
  caller the host says may manage it (a new `canManagePersonalData` prop, read from
  `customers:personal-data`): a menu with **Export personal data** — the JSON file,
  downloaded the customers file's way (a plain `fetch`, the server's filename, an object
  URL), and still offered once the customer is anonymised, for what is left — and
  **Schedule anonymisation…**, a date picker with no default day (the scheduled one when
  moving it) and nothing before today (UTC, standing in for the server's [business
  day](#the-business-day) until the shell hands the page the zone), the retention reminder and the
  irreversibility said before the button. The item is off, with the reason under it,
  while the customer is not archived ("archive first") or was merged away ("schedule it
  on the survivor"). Once scheduled, **Change anonymisation date…** and **Cancel
  anonymisation** (through the shared confirm modal); once anonymised, Export alone. The
  schedule and the cancel put the customer they answer straight into the page's cache,
  so the banner changes without waiting for a refetch; restoring or changing the type
  calls a schedule off on the server's side. A scheduled customer's page shows a yellow
  banner "Anonymisation scheduled for …"; an anonymised one's a grey "Anonymised on …"
  and, the merged-away banner's way, no edit action anywhere — the header hides Edit,
  Change type, Restore and Merge, every card gets `canX && editable` through the same
  `isReadOnlyCustomer`, the customer list hides its edit pencil for the row, and the
  host's Projects and Energy tabs are read-only for it (no new project or supply period
  on an anonymised shell). The timeline
  labels the three new events, shows under a `customer.anonymised` entry what was taken
  out ("Removed: kind: count · …", the kinds as the server names them, so a new module's
  show as they come), and renders "[anonymised]" content as the plain text it is; an
  absorbed snapshot that was anonymised shows no details list. A write refused
  `customer_anonymised` reads "This customer was anonymised" in the reader's language, as
  `customer_merged` has its own sentence. No screen in this package lets a person's legal
  id be typed, so the national identity refusal surfaces only where such an id can come
  in — the CSV import's problems table, on the row's `legalId` — and an import row naming
  an anonymised customer is refused there on its `customerNumber`. The admin catalog
  labels the key "Manage personal data", in both catalogs.
- **Detail** (`/customers/:id`) — a host-composed page: this package owns the header
  (name, legal-identity badges, status/type badges, edit and change-type actions) and
  an overview tab (relationship card, contact & addresses card, billing card, contacts
  card, timeline); other modules add their own tabs (Energy, Projects) the same way
  the host composes any module's tabs onto a customer.
  The host puts a **Customer 360** panel at the top of the overview tab
  (`apps/host/frontend/src/routes/customers/-customer-360-panel.tsx`), above this
  package's cards: **Open projects**, **Unbilled hours**, **Expenses ready to
  invoice**, **Outstanding**, **Invoiced this year** and **Last activity** tiles, one
  per section the [overview](#customer-360) answered, under them the open projects,
  each linking to its project, and a **See invoices** link to the Invoices tab when
  the invoices section is there. It is the host's rather than this package's because
  it links across modules; it takes no props from the host but the customer id, and
  an error hides the panel, never the page.
  **Archive and Restore** are gated on the host's permission check rather than a
  local one — the header takes `canArchive`/`canRestore` props and never fetches
  permissions itself: Archive needs `customers:delete` and goes through the shared
  confirmation dialog, Restore needs `customers:update` and is a plain `PUT` with
  `status: "active"` and the row's revision, straight through with no confirmation
  (it undoes nothing). Archive is hidden for a customer that is already archived,
  Restore for one that is not, and an archived customer shows a banner above the
  header. A `PUT` refused as a stale revision tells the user the customer changed
  and refetches it, rather than leaving a failure behind a button that would keep
  failing.
- **Relationship card** (owner and tags design D3, `-customer-relationship-card.tsx`)
  — where the owner and the tags actually live on the customer page: the owner's
  name (with an "inactive" badge when the directory says so) and an `OwnerPicker`
  (a searchable `Select` over `GET /assignable-users`, copied from projects' own
  assignee picker) below it, then the tag chips and a `MultiSelect` over the tag
  vocabulary that also offers *Create "x"* for a name no tag yet has — typing a new
  tag posts it and replaces the customer's set including it in two calls, since a
  set replace can only name ids that already exist. Both pickers sit behind the
  same `canEdit` prop the rest of the page uses. The two writes reload differently
  on purpose: the owner PUT answers the whole customer and carries a `revision`, so
  `syncCustomerRevision` runs before its invalidation and a 409 raises the same
  conflict-and-Reload alert the other row-editing modals use; the tags PUT carries
  no revision at all, so a save is a plain invalidation of `["customers"]` with
  nothing to sync and no conflict to handle. [Groups](#groups) added a **Group**
  `Select` beside the owner — the vocabulary's names with a *No group* row, saved
  through `PUT /customers/{id}/group` with the card's own revision handling, so a
  stale revision raises the same conflict-and-Reload alert the owner's save does.
- **Contact & addresses card** (design D6) — email/phone/website (rendered as
  `mailto:`/`tel:`/an external link) with an edit modal, and the typed address list
  below it, grouped by type in the fixed order invoice/postal/delivery/visiting,
  primary badged, with add/edit/delete modals and a "Make primary" action (delete
  confirms through the shared confirmation dialog). The card itself is shown to
  everyone who can see the page; editing sits behind a `canEdit` capability prop the
  host passes down from its own read of `customers:update` — this package never
  fetches permissions itself, the same convention `canArchive`/`canRestore` follow
  on the header. Contact info rides on the customer row already fetched for the
  header, so the card reads it off that cache; addresses are their own sub-resource
  with their own query.
- **Contacts card** (typed contact roles design D5, `-customer-contacts-card.tsx`) —
  and its mirror, the contact page's customers card
  (`contacts.$contactId.tsx`): both show the association's title under the
  name and its role badges (`ContactRoleBadges`) beside it, a star on the
  primary one whose `aria-label` spells out "Primary billing contact" so the
  star is not the only carrier of the fact. The attach and edit modals share
  one `ConnectionFields` (`-connection.tsx`): a title input and a checkbox per
  role, each with a Primary switch enabled only while its box is ticked, and
  **on and disabled** for a role the contact holds as primary WHILE that role's
  box stays ticked — unticking the box is what asks to drop the role
  altogether, so the switch does not keep reporting on with a reason that no
  longer applies. The reason is shown both as the switch's inline description
  and as a tooltip: "Already the only holder" where the page can tell
  (the customer's contacts card holds every association at that customer, so it
  scans them for another holder), and "The primary holder stays primary — make
  another contact primary instead" where it cannot (the contact page lists the
  customers a contact is attached to, not the other contacts at each one).
  Saving sends `title` and the complete `roles`.
- **Billing card** (design D6) — the billing profile shown read-only, with each
  computed warning explained in words rather than shown as its raw code, and an
  edit modal behind a `canManageBilling` capability prop sourced the same way
  `canEdit` is, from the host's own read of `customers:billing-manage`. A revision
  conflict on save follows the same Reload pattern the contact-info modal and
  `CustomerFormModal` already use: the modal re-seeds itself and the revision the
  next save sends, rather than leaving a write behind a button that would keep
  failing. Inside the Peppol ID row, `CustomerPeppolStatus`
  (`-customer-peppol-status.tsx`, [Peppol lookup](#peppol-lookup)) adds a
  **Check EHF** action gated the same way and the last answer in words with its
  date and time; the `ehf_available` offer is its own component,
  `CustomerEhfOffer`, rendered at the top of the card beside the warnings, with
  a **Use EHF** button that goes
  through the same revision-guarded `PUT` and Reload pattern as the edit
  modal, never a silent switch. A 503 (the feature disabled) hides the
  action until the page is reloaded, rather than asking again on every
  mount. Under the payment-terms row it says where an unset term comes from —
  *Inherits 30 days from Retail* — or that the customer's own overrides one,
  from the profile's `groupDefault`. After the currency comes the **default bill
  rate** (*1,250.00 NOK per hour*, or *Not set — the project's or the person's rate
  applies*), edited in the modal as a two-decimal number that is cleared by emptying
  it; the server's refusal of a rate without a currency lands on that field.
- **Form** (create/edit modal) — sends `revision` on every edit, so a stale write is
  caught by the backend's 409 rather than silently overwriting a concurrent change;
  a 409 revision conflict tells the user the customer changed underneath them and
  offers Reload, which re-seeds the form *and the revision the next save sends*; a
  409 duplicate identity shows who already holds it, with a link to each — or, when
  the server withholds that list from a caller without `customers:view`, just says
  the identity is taken — and offers a "Create/Save anyway" action that resubmits
  with `allowDuplicateIdentity: true`; the similar-names hint queries the list
  endpoint live while a name is typed. The **create** form gained optional `email`
  and `phone` fields (design D2/D6) — `website` is not offered on create, only
  through the contact-info card afterwards — sent as a nested `contactInfo` only
  when at least one of the two is filled; validation errors on
  `contactInfo.<field>` are mapped back onto the form's own bare `email`/`phone`
  fields. The **list** gained no new columns, and its search placeholder now
  mentions email, matching the backend's now-ungated email/phone search.
- **Timeline** — each entry, and each revision in its history, shows its author. The
  label comes from D1's `actorKind`, not the snapshotted name: the server's sentinels
  for "nobody in particular" (`System`, `Unattributed`, `Unknown user`) are English
  literals, so they are mapped to catalogue keys instead of shown as stored
  (`src/lib/actor-label.ts`). A real person's name is never translated.
  [Follow-ups](#follow-ups) added a line under the entry's own text — "Follow up
  *date*" with the assignee's name (or "Unassigned"), turning red and saying
  "overdue" once the date has passed, struck through and grey as "Followed up
  *date*" once it is done — and a **Mark done**/**Reopen** button beside it on
  *manual* entries only, since the server answers a tick on a generated one with
  "Timeline entry is immutable". Both ticks send no `expectedRevision` (a tick
  comes from a list and must not conflict with somebody editing the note), so every
  failure gets one answer: re-read the feed, then say it did not happen. The add/edit
  form grew a **Follow-up** section — a clearable date (the one date in the form
  allowed to be in the future) and a `UserPicker` over `GET /assignable-users` — and
  because the `PUT` is a full replace, an emptied date is an instruction: it clears
  the follow-up, its assignee and its done state, and clearing the date empties the
  assignee field on screen so the form stops naming somebody nothing will be sent to
  (the picker stays disabled, with the reason shown, until a date is set).
  Editing anything else re-sends the stored assignee and date unchanged. The
  revisions panel shows each revision's own follow-up, which is where "who ticked
  this, and when" is read. All of it, plus **Add**, **Edit** and **Delete**, now sits
  behind a `canManageTimeline` prop the host reads from `customers:timeline-manage` —
  **a behaviour change for existing readers**: until this delivery the server alone
  enforced it and a caller with `customers:timeline-view` alone saw buttons that
  answered 403; now they are simply not there, and the card is read-only.
- **Follow-ups page** (`/customers/follow-ups`, `pages/follow-ups.tsx`, follow-ups
  design D3) — "what is on my plate" across every customer, oldest due date first:
  due date (red and badged "overdue" when it has passed, badged "done" when ticked),
  a link to the customer, the note, the assignee ("(inactive)" after a name the
  directory no longer has), and a **Mark done** tick in an Actions column that is
  absent — header and all — without `canManageTimeline`. Both filters (**Assigned
  to**: me/unassigned; **State**: open/overdue/done/all) and the page number live in
  the URL, so a filtered list is a link somebody can send, and the host route
  validates and prefetches them through the same `followUpsListParams` the page
  itself keys on. The nav admits anybody with `customers:timeline-view` while
  [the endpoint](#the-follow-ups-page) also wants `customers:view` for the customer
  names, so the error state is an `Alert` carrying the server's own sentence and a
  **Try again**, rather than a headline that would read as a glitch worth reloading
  for.

## API

Every operation is under `/api/v1/customers`, authenticated with the shared identity
session cookie. 76 operations in total, each exercised by the module's own
contract-validated test coverage gate — every operation in `openapi/customers.yaml`
must be exercised by at least one successful exchange, with no allow-list.

| Endpoint | Access |
| --- | --- |
| `GET /`, `GET /{id}` | `customers:view` |
| `GET /export`, `GET /import/template` | `customers:view` (the export's legal-identity columns only with `customers:legal-identity-view`; the template's only with `customers:legal-identity-manage`, its billing columns only with `customers:billing-manage`) |
| `GET /imports`, `POST /imports`, `GET /imports/{importId}`, `DELETE /imports/{importId}`, `PUT /imports/{importId}/mapping`, `POST /imports/{importId}/check`, `POST /imports/{importId}/run`, `POST /imports/{importId}/stop`, `GET /imports/{importId}/rows`, `GET /imports/{importId}/failed-rows` | `customers:import` + `customers:view` (the mapping additionally checked against `customers:create` / `customers:update` by mode, `customers:legal-identity-manage` for an identity field, `customers:billing-manage` for a billing field) |
| `POST /` | `customers:create` (plus `customers:legal-identity-manage` if the body carries an `identity`) |
| `PUT /{id}`, `PUT /{id}/type` | `customers:update` + `customers:view` (plus `legal-identity-manage` if the body carries an `identity`) |
| `DELETE /{id}` (archive) | `customers:delete` |
| `POST /{id}/merge` | `customers:merge` + `customers:view` |
| `GET /{id}/personal-data` | `customers:personal-data` + `customers:view` |
| `PUT /{id}/anonymisation`, `DELETE /{id}/anonymisation` | `customers:personal-data` + `customers:view` |
| `GET /{id}/legal-identity` | `customers:legal-identity-view` |
| `PUT /{id}/legal-identity` | `customers:legal-identity-manage` + `customers:legal-identity-view` |
| `DELETE /{id}/legal-identity` | `customers:legal-identity-manage` |
| `PUT /{id}/contact-info` | `customers:update` + `customers:view` |
| `GET /{id}/addresses` | `customers:view` |
| `POST /{id}/addresses` | `customers:update` + `customers:view` |
| `PUT /{id}/addresses/{addressId}`, `DELETE /{id}/addresses/{addressId}` | `customers:update` + `customers:view` |
| `GET /{id}/billing-profile` | `customers:view` |
| `PUT /{id}/billing-profile` | `customers:billing-manage` + `customers:view` |
| `PUT /{id}/owner` | `customers:update` + `customers:view` |
| `GET /assignable-users` | `customers:view` |
| `GET /groups` | `customers:view` |
| `POST /groups`, `PUT /groups/{groupId}`, `DELETE /groups/{groupId}` | `customers:update` |
| `PUT /{id}/group` | `customers:update` + `customers:view` |
| `PUT /{id}/tags` | `customers:update` + `customers:view` |
| `GET /tags` | `customers:view` |
| `POST /tags` | `customers:update` |
| `PUT /tags/{tagId}`, `DELETE /tags/{tagId}` | `customers:update` |
| `POST /{id}/peppol-lookup` | `customers:billing-manage` + `customers:view` |
| `GET /{id}/registry-record` | `customers:view` (withheld to 204 without `customers:legal-identity-view`) |
| `GET /{id}/overview` | `customers:view` (each section further shaped by `projects:*` keys and `invoices:access` — see [Customer 360](#customer-360)) |
| `POST /{id}/registry-refresh` | `customers:legal-identity-manage` + `customers:legal-identity-view` |
| `GET /{id}/contacts`, `GET /contacts/{id}/customers` | `customers:associations-view` + `customers:contacts-view` |
| `POST /{id}/contacts` (attach) | `customers:associations-manage` + `customers:contacts-view` |
| `PUT /{id}/contacts/{contactId}` | `customers:associations-manage` + `customers:contacts-view` |
| `DELETE /{id}/contacts/{contactId}` (detach) | `customers:associations-manage` |
| `GET /contacts`, `GET /contacts/{id}` | `customers:associations-view` + `customers:contacts-view` (list) / `customers:contacts-view` (get) |
| `POST /contacts`, `PUT /contacts/{id}` | `customers:contacts-manage` + `customers:contacts-view` |
| `DELETE /contacts/{id}` | `customers:associations-manage` + `customers:contacts-manage` |
| `GET /{id}/timeline`, `GET /{id}/timeline/{entryId}`, `GET /{id}/timeline/{entryId}/revisions` | `customers:timeline-view` |
| `GET /{id}/attachments`, `GET /{id}/attachments/{attachmentId}` | `customers:timeline-view` |
| `POST /{id}/attachments`, `DELETE /{id}/attachments/{attachmentId}` | `customers:timeline-manage` + `customers:timeline-view` |
| `POST /{id}/timeline`, `PUT /{id}/timeline/{entryId}` | `customers:timeline-manage` + `customers:timeline-view` |
| `DELETE /{id}/timeline/{entryId}` | `customers:timeline-manage` |
| `POST /{id}/timeline/{entryId}/follow-up/done`, `DELETE /{id}/timeline/{entryId}/follow-up/done` | `customers:timeline-manage` + `customers:timeline-view` |
| `GET /follow-ups` | `customers:timeline-view` + `customers:view` |
| `GET /lookup/brreg` | `customers:lookup-view` |
| `GET /stats`, `/stats/attention`, `/stats/summary`, `/stats/timeseries` | `customers:view` |

`/stats/attention` is no longer a stub: it answers the four [registry attention
items](#attention-items), computed live from the stored registry record against
each customer, not stored or cached — plus, for a caller who also holds
`customers:timeline-view`, the two [follow-up](#follow-ups) items, computed live
against the timeline the same way. The follow-up pair is the one part of this
API whose answer depends on the calling user.

## What comes next

The foundation branch closed the gaps that would otherwise be built upon:
attribution, search reach, concurrency, the duplicate guard, and validation. This
branch — the invoice-ready customer, delivery A — is what it was built to carry:
a customer now has its own contact info and typed addresses, and a billing profile
behind its own permission, and `contracts.CustomerDirectory` can answer a batch of
ids and resolve a billing profile in one call. A customer still cannot be invoiced
by this module alone, though — that is Invoices' job once it exists, reading
through the directory this branch built for it.

**Delivery B** — [the Peppol lookup](#peppol-lookup) — has since landed on top
of delivery A: SML DNS → SMP → BIS Billing 3.0 support, asked on a person's
click and remembered (Phase 3 delivery B, below, later added a schedule that
asks again on its own). It deliberately does **not** set a customer's
`invoiceDelivery` to `ehf` automatically the way every Nordic competitor
surveyed but Fortnox does — Tripletex and Fiken switch the delivery method
silently, and this module chose an offer (`ehf_available`, a **Use EHF**
button) over a silent write instead, so a customer's own billing decision
never changes without someone clicking to make it. Nothing waited for it
while it was outstanding: `peppolId` and `invoiceDelivery` were, and remain,
plain fields a person can fill in by hand, and the billing profile's
`ehf_without_recipient` warning already told them when EHF had no recipient
to send to.

**Phase 3 delivery A** — [Registry record](#registry-record) — has since landed on
top of delivery B: the fuller Enhetsregisteret record beside the customer, a
Refresh a person can click, `registry.change` producing its first automatic events,
and `/stats/attention` answering for real instead of an empty stub. Every fetch in
this delivery is still a person's action (a Brreg pick, a Brreg-sourced
legal-identity PUT, or a Refresh click) — nothing here reads the registry on a
schedule yet.

**Phase 3 delivery B** — [Registry workers](#registry-workers) — has since landed on
top of it: Brreg's incremental update feed driving the same fetch-and-store on a
cursor, filling the `registry_updated_hint` column delivery A's own migration
(`00021`) carried but left untouched, with a sweep that both retries a failed refresh
and backfills every Norwegian business customer that never had a record; and
scheduled Peppol re-checks on the same `ehf_available`/`ehf_recipient_not_registered`
warnings a manual check already raises. Registry data in this module is now
maintained rather than merely fetched once.

**Phase 4 delivery A** — [Owner and tags](#owner-and-tags) — has since landed: one
owner per customer, named through `contracts.UserDirectory` and never stored as a
foreign key, filterable as `me`/`none`/a user id; a case-insensitively unique tag
vocabulary a customer's set is replaced against; and the two generated events,
`customer.owner_changed` and `customer.tags_changed`, that record either. No
permission key was added.

**Phase 4 delivery B** — [Contacts and associations](#contacts-and-associations) —
has since landed on top of it: the association's free-text `role` is a `title`
and stays one (migration `00025` renames the column; the wire answered `role`
as a deprecated alias for that one delivery, and delivery C removed it while
nothing was live, so `title` is the only name left), and three
typed roles — `billing`, `project`, `decision_maker` — live in
`customers.customer_contact_roles` with exactly one primary contact per role,
on the addresses' own invariant. The roles ride on the association's four
existing endpoints and its two existing permissions — no new paths, no new key
— and a promotion caused by somebody else's write is recorded on the promoted
contact with the user who caused it.
The role vocabulary is deliberately **three** values, the same "unpaged, on
purpose" bet the tag vocabulary makes — a wider list (technical, executive
sponsor) is a value change rather than a migration, and the free-text title
carries everything else today.

**Phase 4 delivery C** — [Follow-ups](#follow-ups) — has since landed: a manual,
active timeline entry can carry a due date, an optional assignee and a done
stamp (migration `00026`), on the entry itself so it shares the entry's
`current_revision` and its point-in-time history. `GET /customers/follow-ups` is
the "what is on my plate" page, and two attention types, `followUpOverdue` and
`followUpDue`, are the first on `/stats/attention` that depend on who is asking.
The same delivery finished B's rename: the deprecated `role` alias is gone and
`title` is the only name left. No permission key was added.

**Phase 4 delivery D** — [Groups](#groups) — has since landed on top of it: a
case-insensitively unique group vocabulary (migration `00027`) with a default
payment term, a customer in at most one group through a column that shares the
row's revision, and the one inherited value in this module —
`resolveBillingProfile` answers the profile's own payment term, else the group's
default. A group with members is never deleted, and `customer.group_changed`
records every move with the names snapshotted. No permission key was added,
which makes `customers:update` the key that steers an inherited term (see
[Permissions](#permissions)).

**Phase 4 delivery E** — [Attachments](#attachments) — has since landed, once the
object-store port had Expenses', Invoices' and Staff's use to copy: a customer and its
manual timeline entries carry PDF, JPEG, PNG and HEIC files under the `customers` scope,
keyed so a merge moves the row and never the object, on the timeline's two keys with no
new permission, recorded as two timeline events, named by the export and erased by the
anonymisation through a deletion ledger its worker finishes. Phase 4 is complete.

**Phase 5 delivery A** — [Customer 360](#customer-360) — has since landed: one
endpoint, `GET /customers/{id}/overview`, composed server-side from the project
directory and the time and expenses batch contracts, and a host-owned panel at the
top of the customer page. It needed two additive contract changes —
`ProjectDirectory.ProjectsForCustomer` and `ActualsTotals.Invoiced`, the part of
approved already billed — and no permission key: every section is shaped by the
projects module's own keys.

**Phase 5 delivery B** — the customer default bill rate — has landed on top of it,
decided in
[`docs/superpowers/specs/2026-09-24-customers-bill-rate-design.md`](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-09-24-customers-bill-rate-design.md):
the billing profile's eleventh field, `defaultBillRate` (migration `00028`, the
module's first money column), quoted in the profile's own currency and written under
`customers:billing-manage` like every other billing field; the directory's
`BillingProfile.DefaultBillRate`, the customer's own value with no group tier; and
the customer step of [Time's rate chain](/en/reference/time/#the-rate-chain), between the
project default and the person card, recorded as `rateSource: "customer"`. No
permission key was added.

**Phase 5 delivery C** — receivables on the overview — has landed, decided in
[`docs/superpowers/specs/2026-10-12-customers-receivables-design.md`](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-10-12-customers-receivables-design.md):
the overview's `invoices` section — what the customer was invoiced this year and
last, what stands outstanding and overdue, any hold or hand-off to collection — read
through the new single-provider contract
[`contracts.CustomerReceivables`](#contractscustomerreceivables) that Invoices
implements, shaped by `invoices:access` alone, and two more dates in `lastActivity`.
No permission key was added. Still ahead in phase 5: other modules writing to the
customer timeline (on the outbox deferred until Orders).

**Phase 6 delivery A** — the CSV export and the first import — landed, decided in
[`docs/superpowers/specs/2026-09-24-customers-import-export-design.md`](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-09-24-customers-import-export-design.md):
one canonical file (the payroll export's form, the API's JSON names), the list
exported as the caller sees it and capped at 5000 rows, and a request-sized import of
that file. **Delivery A2** — [Export, and import from a
file](#export-and-import-from-a-file) — replaced that import, decided in
[`docs/superpowers/specs/2026-10-13-customers-import-wizard-design.md`](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-10-13-customers-import-wizard-design.md):
an import is a record (migration `00045`), the file read once with its own encoding
and separator up to 50 MiB and a hundred thousand rows, its columns mapped to fields
on screen with a preview, a mapped field written and an unmapped one kept, matching
by customer number or organisation number, fixed values for every row, and the
`customers-import` worker checking and running it in chunks with progress, a stop and
a resume; behind the new `customers:import`, the content still checked against the
keys each field needs by hand. The export is unchanged. Delivery B followed A
(below).

**Phase 6 delivery B** — [Merging duplicates](#merging-duplicates) — has landed,
decided in
[`docs/superpowers/specs/2026-09-24-customers-merge-design.md`](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-09-24-customers-merge-design.md):
`POST /customers/{id}/merge` absorbs a duplicate into the customer in the path in one
transaction — its contacts, addresses, timeline, tags and every other module's
references, the survivor keeping every field of its own and the duplicate archived
with a marker. It added one permission key (`customers:merge`), one migration
(`00029`), two event types and the first cross-module write contract,
`contracts.CustomerReferenceHolder`, which projects, energy and communications
implement. Delivery C followed it (below).

**Phase 6 delivery C** — [Personal data and anonymisation](#personal-data-and-anonymisation)
— has landed, decided in
[`docs/superpowers/specs/2026-09-24-customers-gdpr-design.md`](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/specs/2026-09-24-customers-gdpr-design.md):
a Norwegian national identity number is refused as a person's legal id; a private person's
data is handed over in one file; and an archived private person is anonymised on a day a
person chose — the number and the shape of the history kept, the person taken out, every
module's part in the same transaction. It added one permission key
(`customers:personal-data`), one migration (`00030`), three operations, three event types,
one worker (`customers-anonymisation`), one refusal code (`customer_anonymised`) and the
second cross-module direction, `contracts.CustomerPersonalData`, which communications,
energy and projects implement. It is **the roadmap's last delivery**: phase 6, and the
Customers roadmap with it, is complete. Attachments on a customer and its timeline
entries wait on the storage module, and other modules' timeline writers on the outbox.

Past that, the remaining gaps are exactly
what [ROADMAP.md's Customers section](https://github.com/vantigo-io/vantigo/blob/main/ROADMAP.md#customers) is built around —
`ContactsByEmail` still unused in production, other modules writing to the customer
timeline (on the outbox, deferred until Orders) — itself drawn
from
[`docs/superpowers/research/2026-09-21-customers-module-next.md`](https://github.com/vantigo-io/vantigo/blob/main/docs/superpowers/research/2026-09-21-customers-module-next.md),
which also compares this module against the Nordic ERP/accounting and international
CRM/PSA fields it was benchmarked against.

## Development

The backend is `apps/server/internal/customers`, with typed queries generated by sqlc
and the server interface generated by oapi-codegen from `openapi/customers.yaml`. The
UI lives in `apps/customers/frontend` (`@vantigo/customers-ui`) and is composed by the
host SPA in `apps/host/frontend`.

The Go package's tests run every HTTP exchange through a contract-validating client
and gate on operation coverage, the same pattern every other module here uses. The
user directory (`contracts.UserDirectory`) is the real one, composed; depguard forbids
this module from importing another module even in tests, so the Customer 360 tests
hand the overview fakes of the project directory, actuals and expenses contracts
through `modtest.WithProjects`, `WithActuals` and `WithExpenses` — and leave one out
for the installation without that module.

```bash
bun run --cwd apps/customers/frontend test
cd apps/server && go test ./internal/customers/...
```

## Agents and the customer scope

An agent (a virtual employee, a user of kind `agent`) reads this module through the same API, and the
operations dispatcher ties each of its calls to the customer of its run
([module boundaries rule 18](/en/contributing/module-boundaries/)). Two operations declare it with
`x-vantigo-customer-scope`, both as `param: id`:

| Operation | Scope |
| --- | --- |
| `GET /{id}` (the customer) | the path `id` is the run's customer: left out it is filled in, another value is refused |
| `GET /{id}/contacts` (the customer's contacts) | the same |

The refusal is a `customer_scope` error from the dispatcher, before the request is made, and a run with
no customer reads neither. Nothing else in the module declares a scope, so nothing else here can be
allowed to an agent's role.

## Assistant tour targets

The Assistant can point at these controls in a guided tour ([the registry](/en/reference/assistant/#guided-tours)). The package registers them in `apps/customers/frontend/src/assist-targets.json`, exports them as `assistTargets` (`@vantigo/customers-ui/assist-targets`) and marks each control with `data-assist="<key>"`; a test of the package fails when a key has no marker or a marker has no key. A route with `{…}` is a record's screen.

| Key | Route | Control |
| --- | --- | --- |
| `customers.customers.new` | `/customers` | Create new customer |
| `customers.customers.form-type` | `/customers` | Customer type |
| `customers.customers.form-name` | `/customers` | Name |
| `customers.customers.form-save` | `/customers` | Create customer |
| `customers.customer.add-contact` | `/customers/{customerId}` | Add contact |
| `customers.customer.contact-search` | `/customers/{customerId}` | Search for a contact |
| `customers.customer.contact-save` | `/customers/{customerId}` | Add contact |
| `customers.billing.credit-limit` | `/customers/{customerId}` | Credit limit (NOK), in the billing profile dialog |
| `customers.billing.bookkeeping-obligated` | `/customers/{customerId}` | Bookkeeping-obligated, in the billing profile dialog |

## API keys

An integration owns no customer and is no follow-up's assignee: naming one as the owner
(`putCustomersByIdOwner`, `ownerUserId`) or as a follow-up's `assigneeUserId` answers `400`
with the field error an unknown user gets, so a key cannot make itself or another integration
responsible for a customer.
See [integration users](/en/admin/authentication/#integration-users), and the marks' rules in
[module boundaries](/en/contributing/module-boundaries/#the-rules).
