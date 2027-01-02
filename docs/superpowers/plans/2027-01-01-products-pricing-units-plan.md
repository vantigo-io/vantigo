# Products: price lists, quantity prices and units — implementation plan

2027-01-01. Implements `specs/2027-01-01-products-pricing-units-design.md` (PU1–PU35).
The owner approved the design on 2027-01-02 with the recommended answers in its §14, which the
plan is written for, so it no longer waits for approval. `srv/` is `apps/server/internal/`, `mig/` is
`srv/db/migrations/`, `host/` is `apps/host/frontend/src/`.

## Order

**Pricing (P) and units (U) are separate deliveries.** P is complete and sellable without U.

| PR | What | Needs | Migration |
| --- | --- | --- | --- |
| **P1** | Products: price lists, rows, resolver, API | — | next free, `products_price_lists` |
| **P2** | Orders prices from the lists and explains it | P1 | next free, `orders_price_origin` |
| **P3** | Screens for price lists | P1, P2 | — |
| **P4** | Import, export, copy | P3 | — |
| **U1** | Unit codes, and the guard on changing a unit | — | next free, `unit_codes` |
| **U2** | Price per packaging, exact through to EHF | P3, U1 | next free, `price_quantity` |
| **U3** | Alternative units and the default sales unit | U1, U2 | next free, `products_sales_unit` |
| **C** | `products:costs-view`, if approved (question 4) | — | next free, in `identity` |

P2 comes before P3 so that no screen offers a list that Orders ignores. U1 and C can run beside P.

The coordinator assigns migration numbers; 00220 and 00221 belong to #432. Recheck against
`main` and open PRs before queueing. Every migration is expand-only
(`contributing/schema-changes.md`).

**Every PR:** tests first; contract, then `go generate ./...` in `apps/server` and
`bun run gen:client`; documentation in the same series; a code review in a separate pass; then
`mise run server:check`, `server:test`, `frontend:check`, `docs:check`; rebase on `main` and let
CI run again right before merging. New refusals and labels in en and nb.

## P1 — Price lists in Products

- **Files:** `mig/`; `openapi/products.yaml`; `srv/products/`: `price_lists.go`,
  `price_list_rows.go`, `price_list_audience.go`, `resolve.go` (pure) with `resolve_read.go`
  (queries), `customer_holder.go`, `personal_data.go`, `queries/`, `module.go`;
  `srv/contracts/catalog.go` (`ResolvePrices`) and `directory.go` (`Groups`);
  `srv/customers/directory.go`; the catalog and directory fakes in the other modules' tests;
  `host/catalogs/admin.ts` (two permissions); the merge dialog's labels in
  `apps/customers/frontend/src/pages/-customer-merge-modal.tsx`.
- **Tests:** §15's resolver and Products rows; holders; compose with Customers off.
- **Docs:** `reference/products.md` (the resolution order with the examples),
  `reference/customers.md` (the directory, merge, personal data),
  `contributing/module-boundaries.md`; `user/customers.md` en and nb (what a merge moves);
  `admin/installation.md` en and nb (upgrade note).
- **Verify:** through the API, §4.1's seven rows answer as written with the price check.

## P2 — Orders uses them

- **Files:** `mig/`; `openapi/orders.yaml`; `srv/orders/`: `pricing.go` (rates before prices;
  per-line repricing), `contractscalls.go`, `quotes.go`, `create.go`, `edit.go`,
  `subscriptions.go`, `subscription_edit.go`, `estimate.go`, `grid.go`, `meta.go`, `lines.go`,
  `decimal.go` (question 8), new `price_check.go`, `queries/lines.sql`;
  `apps/orders/frontend/src/`: `lib/lines.ts`, `components/line-grid.tsx`,
  `variant-picker.tsx`, `grid-dialog.tsx`, the three editors, `i18n.ts`.
- **Tests:** §15's Orders and neighbours; with no lists, every existing pricing test passes
  unchanged.
- **Note from P1:** `ResolvedPrice.Skipped` does not mean the price is unreliable. It says that a
  list including VAT was left out, also when a more specific tier had already given the price.
- **Docs:** `reference/orders.md`; `user/orders.md` en and nb.
- **Verify:** in the app, one quote through §4.1's rows 3 to 6, sent, the list changed, accepted
  and invoiced: the price and its origin never move, and the amounts match to the øre.

## P3 — The screens

- **Files:** `apps/products/frontend/src/`: `api/price-lists.ts`, `pages/price-lists.tsx`,
  `price-lists.$priceListId.tsx`, the product page's card and *Check a price*, `i18n/`, exports;
  `host/`: the routes, `apps.ts`, the spotlight, the card on the customer page; the demo seed
  `apps/server/cmd/vantigo/seed_price_lists.go` and its test.
- **Notes from P1:** a list's revision does not show that its rows changed; each row has its own, so
  a page that shows rows must read them again. The customer page's card needs a filter on
  `GET /price-lists` for the lists that apply to a customer, which the API does not have: an
  addition to `openapi/products.yaml` and `srv/products/price_lists.go`.
- **Docs:** `user/products.md` and `user/customers.md` en and nb; `reference/products.md`.
- **Verify:** by keyboard, in both languages and themes, with and without each permission and
  with Customers off.

## P4 — Import, export, copy

- **Files:** `srv/products/price_list_import.go`, `price_list_export.go`, `price_list_copy.go`,
  the body limit in `module.go`; the contract; the import dialog.
- **Tests:** dry run and commit; one bad row writes nothing; an export imported back changes
  nothing; Norwegian decimals and separators; the formula guard; 5,000 rows.
- **Docs:** `user/products.md` en and nb; `reference/products.md`.

## U1 — Unit codes

- **Files:** new `srv/unitcode/` (the list and the word table, moved from
  `srv/invoices/ehf/units.go`); `mig/`; `srv/products/` (`values.go`, `variants.go`,
  `catalog.go`); `srv/contracts/` (`VariantEntry.UnitCode`, `VariantHoldUnitChange`,
  `UnitCode` on the due order line and the allocation); `srv/orders/` lines and allocations;
  `srv/invoices/` (`order_lines.go`, `drafts.go`, `credits.go`, `ehfdoc.go`, `ehf/`); the three
  contracts; the product form. `srv/inventory/holder.go` answers every purpose already.
- **Tests:** every code against the official list; without a code the EHF is byte for byte
  today's; the guard with stock, a reservation and a transfer, and `pcs` → `stk` allowed.
- **Docs:** `reference/products.md`, `orders.md`, `invoices.md`, `inventory.md`;
  `contributing/platform-packages.md`, `module-boundaries.md`; `user/products.md` and
  `admin/e-invoicing.md` en and nb; `admin/installation.md` en and nb (the guard).

## U2 — A price per packaging

One PR across Products, Orders and Invoices: split, the order and the invoice would disagree.

- **Files:** `mig/`; `srv/products/` (packaging rows in the resolver, `packagings.go` for
  `keepPrices`); `srv/contracts/billable_orders.go` (`PriceAmount`, `PriceQuantity`);
  `srv/orders/` (`pricing.go`, `billable_orders.go`, `invoicing.go`, `pdf.go`);
  `srv/invoices/` (`order_lines.go`, `from_orders.go`, `drafts.go`, `credits.go`, `responses.go`,
  `pdfstore.go`, `ehfdoc.go`, `ehf/render.go`, `ehf/precheck.go`, `queries/`); the three
  contracts and frontends. `docmath` is unchanged: the caller passes the exact quotient.
- **Tests:** 1,000 boxes at 199.00 per 3,000 are 199,000.00 on the order, the allocation, the
  invoice and the EHF; a part of a box; a full and a partial credit; the Peppol validation;
  documents without a price quantity are byte for byte today's.
- **Docs:** `reference/products.md`, `orders.md`, `invoices.md`; `user/products.md`, `orders.md`,
  `invoices.md` and `admin/e-invoicing.md` en and nb; `contributing/e-invoice-validation.md` if a
  sample is added.

## U3 — Alternative units and the sales unit

- **Files:** `mig/`; `srv/products/packagings.go`, `variants.go`; `srv/inventory/low_rule.go` and
  `apps/inventory/frontend/src/lib/breakdown.ts` (skip `unit`); `srv/purchasing/lines.go` (PU27);
  Orders' editor; the packagings editor and its texts.
- **Tests:** a product stocked in kg, bought in 25 kg sacks, sold by the gram, through a receipt,
  an order, a delivery and an invoice; PU31; the low-stock suggestion unchanged by a `unit`.
- **Docs:** `reference/products.md`, `inventory.md`, `purchasing.md`, `orders.md`;
  `user/products.md`, `inventory.md`, `purchasing.md`, `orders.md` en and nb.

## C — Cost visibility (only if approved)

- **Files:** `srv/products/module.go`, `responses.go`; an identity migration giving the key to
  every role with `products:pricing-view`; `host/catalogs/admin.ts`; the product pages.
- **Tests:** without the key no response carries `standardCost`, and a write cannot clear it
  unseen; existing roles see what they did.
- **Docs:** `reference/products.md`; `user/products.md` and `admin/installation.md` en and nb.
- **Check first** how roles are stored and whether a migration may grant a key; not verified here.

## L — The public site (`vantigo-landing`)

That repository is not checked out here. Two pull requests there, in en and nb, after the user
guide pages and linked with P3/P4 and U3. They may only say what the guide says.

- **With P:** the **Products** page: price lists for everyone, a customer group or one customer;
  prices by quantity and period; percentages by category; import from a spreadsheet. The
  **Orders** page: the right price is filled in and the order shows where it came from; prices
  do not change after a quote is sent or an order confirmed.
- **With U:** the **Products** page: buy in pallets, stock in pieces, sell in boxes, with a
  price per box. The **Invoices** page, only if it lists EHF details: the right unit and the box
  price on the e-invoice.
- **Must not claim:** bundles, currency conversion, coupons, customer prices on projects.
- Run that repository's own checks and `mise run apps:check`.

## Shared changes: listed, not made

- **`ROADMAP.md`:** Products phase 4 (deliveries P1–P4; new tables rather than an extended
  `ProductPrice`); phase 5 (U1–U3, built on packagings); Inventory's *Units other than packagings*.
- **Registries:** `srv/module` tests that count holders (Products becomes a
  `CustomerReferences` and `CustomerPersonalData` provider); `host/apps.ts`, the spotlight and
  `host/catalogs/admin.ts`; `srv/contracts/catalog.go`, `directory.go`, `references.go`,
  `billable_orders.go`; `.golangci.yml` if the new platform package needs naming;
  the Assistant's route prefixes if the new page is outside `/products`.

## Where it can collide

| With | Files | How to avoid it |
| --- | --- | --- |
| Invoices (scheduled billing) | `openapi/invoices.yaml`, `srv/invoices/{order_lines,from_orders,drafts,credits}.go`, `contracts/billable_orders.go` | P touches none. Land U1 and U2 after it, or agree the order |
| Accounting/Purchasing (incoming EHF) | `srv/purchasing/lines.go`, `srv/invoices/ehf/units.go` if it reuses the table | U1 moves the table: tell that work first |
| Platform | `host/catalogs/admin.ts`, `admin/installation.md`, migration numbers | Small additions; rebase late |
| Everyone | `contracts/*`, `module-boundaries.md`, generated clients | Regenerate after a rebase, never merge by hand |
