# Accounting, incoming EHF: implementation plan

Builds `docs/superpowers/specs/2027-01-01-accounting-incoming-ehf-design.md` (decisions
E*n*), which the owner approved on 2027-01-02 with every recommended answer of its §16. The
plan no longer waits for anything. `srv/` is `apps/server/internal/`, `mig/` is
`srv/db/migrations/`, `docs/…` is `docs/src/content/docs/`.

## How it lands

| PR | What | Needs | Migration |
| --- | --- | --- | --- |
| 1 | `fix(invoices)`: a received document's notice is kept, not deleted | – | next free |
| 2 | `refactor(platform)`: the access-point port moves out of Invoices | 1 (same files) | – |
| 3 | `feat(accounting)`: the EHF reader, a pure package | – | – |
| 4 | `feat(accounting)`: Received invoices, by upload | 3 | next free |
| 5 | `feat(accounting)`: from received invoice to draft | 4 | next free |
| 6 | `feat(invoices)`: receiving through Storecove | 2, 5 | two, next free |
| 7 | `feat(purchasing)`: the match proposal and the automatic match | 5 | next free |
| 8 | The landing page, in `vantigo-landing` | 5, 6, 7 | – |

Each is merged on its own and leaves `main` releasable. 1 and 3 can start at once; 6 and 7
can be built side by side after 5, whose worker 6 fills. Only 6 needs the Storecove sandbox to be *released*.
The coordinator assigns every migration number right before merge (00220 and 00221 are
taken by PR #432).

**For every PR:**

- Tests are written first. Contract changes go in `openapi/*.yaml`, then generate; no
  generated file is edited by hand.
- Gates: `mise run server:check`, `mise run server:test`, `mise run frontend:check`,
  `mise run docs:check`. Rebase on `main` right before merging.
- User and administration pages in `en/` and `nb/`, same file names. English first, then
  translated, no stubs.
- Conventional Commits. If a documented path changes with no change in behaviour, the
  commit says `Docs-Impact: none — <reason>`.

## PR 1 — Keep the notice

**Files:** `srv/invoices/accesspoint/{accesspoint,storecove}.go` (`Event.Kind`,
`Event.DocumentRef`) with their tests and `storecovetest`; `srv/invoices/ehf_events_worker.go`;
`srv/invoices/queries/received_documents.sql`; `mig/<next free>_invoices_received_documents.sql`;
`srv/invoices/meta.go` and `openapi/invoices.yaml` (a count of stored notices).

- [ ] Confirm the notice's event type and field names with Storecove or the sandbox. Until
      then every event that is not a submission event and can be a document is stored raw.
- [ ] Tests: stored before acknowledged; a failed insert is not acknowledged; a repeat is
      one row; a notice without a reference is kept raw; outgoing events behave as before.
- [ ] The worker logs a warning with the count, never the content.

**Docs:** `admin/e-invoicing.md` (en, nb): the identifier may register the company as a
receiver, how to check it, and what to do until Vantigo receives.
`en/reference/invoices.md`: the worker and the table.

**Verify:** the fake Storecove's queue with a notice between two submission events.

## PR 2 — Move the port

**Files:** `git mv` to `srv/accesspoint/` (the port), `srv/accesspoint/storecove/` (the
adapter and its tagged sandbox test) and `srv/accesspoint/storecove/storecovetest/`; the
imports in `srv/invoices/*` and `srv/integration/{harness,ehf}_test.go`;
`apps/server/.golangci.yml` (the `platform` list, and `storecovetest` in `test-fakes`, where
it is missing today).

- [ ] No behaviour change and no renamed error. A purity test as `bankfeed` has: no SQL and
      no module import.

**Docs:** new `en/contributing/access-points.md` (how to add a provider), listed in the
contributing overview; `module-boundaries.md` rule 1; `sources` and the sandbox command in
`admin/e-invoicing.md` (en, nb); `sources` in `en/reference/invoices.md`.

**Verify:** the sandbox test still compiles: `go vet -tags storecove ./internal/accesspoint/...`.

## PR 3 — The reader

**Files:** `srv/accounting/ehfin/{doc,reader,document,amounts,attachments}.go`, tests and
`testdata/` (written by hand, with invented parties, rather than copies of the official BIS
examples; what Invoices renders is read from its own goldens).

- [ ] The limits and refusals of spec §7, one test each; `FuzzRead`.
- [ ] `srv/integration`: what Invoices renders is read back field for field.

**Docs:** none a user can see: `en/reference/accounting.md` gains *Reading an EHF* with the
limits.

**Verify:** `go test -fuzz=FuzzRead -fuzztime=5m ./internal/accounting/ehfin`; a 20 MiB file
stays within a stated memory bound.

## PR 4 — Received invoices, by upload

**Files:** `mig/<next free>_accounting_received_invoices.sql`; `srv/accounting/{received.go,
received_store.go,received_files.go}` with tests; `queries/received.sql`; the change of
`ObjectKeyInUse` in `queries/purchases.sql`; `module.go` (limits); `meta.go`; the supplier's
export and anonymisation in `suppliers.go`; `openapi/accounting.yaml`;
`apps/accounting/frontend/src/pages/{received-invoices,received-invoice}.tsx`, `api/`,
`i18n.ts`, `lib/routes.ts`; `apps/host/frontend/src/{apps.ts,routes/accounting/
received-invoices.*.tsx,catalogs/navigation.ts,routes/dashboard.tsx}`.

- [ ] `ehfin.ErrTimeout` is retried, and never recorded as *unreadable*. Quantities, prices
      and rates have any number of decimals: their columns are `numeric` without a scale.
- [ ] Upload, list, page, original, files, discard, restore. Duplicates by hash. The inbox
      answers before the books are set up.
- [ ] The page shows the full invoice and prints well.

**Docs:** `user/accounting.md` (en, nb): *Received invoices*. `en/reference/accounting.md`:
model, states, reasons, endpoints, status codes. `admin/object-storage.md` (en, nb): the
new keys.

**Verify:** in the browser, both languages: upload, a broken file, a file with a PDF inside.

## PR 5 — From received invoice to draft

**Files:** `mig/<next free>_accounting_received_drafts.sql` (spec §11's columns,
`supplier_identifiers`, `supplier_confirmed_accounts`); `srv/accounting/{received_draft.go,
received_supplier.go,received_vat.go,payee.go,kid.go}` with tests; `purchases.go`
(`vat_amount`, rule version 2, with the migration's function that records a rule's version);
`supplier_invoices.go` (new fields through create, update, view, reverse and copy, delete);
`supplier_payments.go` (the notice only); `received_worker.go`, which makes drafts of what is
uploaded and carries the fetch step PR 6 fills; `openapi/accounting.yaml`;
`srv/openapi/testdata/api-marks.txt`; the frontend's make-draft form, create-supplier
prefill and account notice; the demo seed: one automatic draft, one unknown supplier, one
changed account.

- [ ] The mapping tables of spec §8 as table tests. A property test: the draft's lines make
      the total exactly, whatever the VAT rounding.
- [ ] The register is unchanged after arrival, draft and post.
- [ ] An unknown VAT category code, or a tax scheme other than VAT, always goes to a person
      (`tax_code_unclear`). The reader passes the codes on unchecked and must first be made
      to pass on the scheme.
- [ ] Automatic only when no reason is left. What `checkDraft` refuses becomes a reason.

**Docs:** `user/accounting.md` (en, nb): making a draft, unknown suppliers, credit notes, and
**checking a bank account**. `en/reference/accounting.md`: the mapping, rule version 2, the
payee states, the worker.

**Verify:** upload an EHF from Vantigo's own sender, post it, and compare the voucher with
the PDF to the øre; `mise run saft:validate` and `mise run mva:validate`.

## PR 6 — Receiving through Storecove

**Files:** `srv/accesspoint` (`Received`, its own size limit), the adapter and the fake;
`srv/contracts/received_documents.go`; `srv/module/{module,compose,workers}.go` with tests;
`srv/modtest` (`WithReceivedDocuments`); `srv/invoices/{received_documents_contract.go,
credentials.go,ehf_events_worker.go,contractscalls.go,module.go}`; two migrations, since a
migration names one module's schema: `mig/<next free>_invoices_receive.sql`
(`receive_enabled`) and `mig/<next free>_accounting_received_cursor.sql`;
`srv/accounting/received_worker.go` (notices, fetch, retries); `openapi/invoices.yaml`; the
access-point card in `apps/invoices/frontend`.

- [ ] Each row of spec E8's table; two replicas; a pool of one; worker-mode `Deps`.
- [ ] The switch, and the registration shown through `srv/peppol`.
- [ ] Notices stored since PR 1 are picked up.
- [ ] Several notices may name one document: what is fetched is deduplicated by the
      provider's reference, never by `notice_id`. A test has two notices, one document and
      one received invoice.
- [ ] The recipient (E10) is read from the raw notice, not from `legal_entity_id`.

**Docs:** `admin/e-invoicing.md` (en, nb): receiving, registering, moving from another
provider, what the worker does, what goes wrong; remove receiving from *Not supported*.
`user/accounting.md` and `user/invoices.md` (en, nb): the switch and where invoices arrive.
`en/reference/{accounting,invoices}.md`; `module-boundaries.md`: the slot (rule 5's count and
order) and a rule for the contract.

**Verify, and do not release without it:** in the sandbox, a document sent to our own test
entity arrives as a draft, and the spec's §17 points 1 to 3 are answered in writing. If
`original` is not the sender's bytes, stop and bring it to the owner.

## PR 7 — The match

**Files:** `srv/contracts/{supplier_invoices,events_accounting,webhook_events}.go` (`Source`,
the event `drafted`); `srv/accounting/{supplier_invoices_contract,received_draft}.go`;
`srv/purchasing/{match_proposal.go,match_worker.go,match.go,events.go,module.go}` with tests;
`mig/<next free>_purchasing_match_requests.sql`; `openapi/purchasing.yaml`; the panel in
`apps/purchasing/frontend`; the demo seed.

- [ ] Each identifier, ambiguity, units, over received, no order found, a credit note.
- [ ] **Match all received** refused for an EHF's lines; unchanged for the others.
- [ ] Editing matched lines releases what no longer fits.
- [ ] `srv/integration`: the whole chain of spec §15.

**Docs:** `user/purchasing.md` and `user/accounting.md` (en, nb): the proposal and the new
differences. `en/reference/purchasing.md` and `accounting.md`. `module-boundaries.md`: the
event and its handler.

**Verify:** in the browser, an exact match, a partial delivery and an unknown order number.

## PR 8 — The public site

The repository `vantigo-io/vantigo-landing` is **not checked out here**, so this step is
handed over. It follows the user guide, in English and Norwegian, and is opened with PR 7.

- **`/apps/accounting` must say:** supplier invoices sent by EHF arrive in Accounting by
  themselves; Vantigo reads supplier, amounts, VAT, due date and KID and makes a draft; a
  person checks and posts it; a new or changed bank account is flagged before anyone pays;
  the original and its PDF are kept with the voucher; an EHF file can also be uploaded. It
  needs an account with the access point Storecove.
- **`/apps/purchasing` must say:** an EHF that names your order number is matched line by
  line to what you ordered and received, and differences are shown before you post.
- **It must not say** that invoices are approved, posted or paid automatically, that any
  access point works, that PDFs are read, or that receiving is required by law before 2030.
- A scene: an invoice arrives, finds its order, one line differs in price, the person posts.
- Run `mise run apps:check` there.

## Shared files: for the coordinator

Not changed by this design. Each is changed by the PR named, and can collide:

| File | PR | Who else may touch it |
| --- | --- | --- |
| `ROADMAP.md`: Accounting phase 2 split into *incoming EHF* and *approval and payment*; Purchasing's B, C and D marked built | with 7 | open PR #440 rewrites it |
| `apps/server/.golangci.yml` | 2 | any new module or platform package |
| `srv/module/{module,compose,workers}.go`, `srv/modtest` | 6 | any new contract slot |
| `docs/…/en/contributing/module-boundaries.md` | 2, 6, 7 | the same |
| `srv/invoices/` (events worker, credentials, settings), `openapi/invoices.yaml`, `docs/…/admin/e-invoicing.md` | 1, 2, 6 | **Invoices** work; PR 2 moves files, so merge it quickly |
| `srv/contracts/webhook_events.go`, `srv/openapi/testdata/api-marks.txt` | 5, 7 | Platform |
| `apps/host/frontend/src/{apps.ts,routes/dashboard.tsx,catalogs/navigation.ts,routeTree.gen.ts}` | 4 | every module with a new screen |
| `openapi/`, generated clients, the demo seed, `mig/` | most | everybody; regenerate after rebase |
| The Assistant's registries (`links.ts`, `prompt.go`) | none | no change: `/accounting` is already a prefix; checked in PR 4 |

Products is only read: the SKU is on the order's lines, and the GTIN is `Barcode` in
`contracts.ProductCatalog` today, so no change in Products is needed.

## Risks

- **Storecove behaves otherwise than documented.** PR 6 is the only one that depends on it;
  the value of PRs 4, 5 and 7 stands on upload.
- **An øre too much or too little.** The property test of PR 5.
- **A draft nobody looks at.** The badge, the dashboard and the age on *Waiting*.
