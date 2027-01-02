# Products: price lists, quantity prices and units — design

Revision 1, 2027-01-01. **Approved by the owner on 2027-01-02 with every recommended answer in
§14.** It covers the roadmap's
Products phase 4 (*Pricing depth*) and the unit-of-measure half of phase 5 (*Operational
readiness*). Decisions are numbered PU*n*. Code references are against `81196b0f1`. The plan is
`docs/superpowers/plans/2027-01-01-products-pricing-units-plan.md`. Abbreviations: `srv/` is
`apps/server/internal/`, `mig/` is `srv/db/migrations/`. Orders' decisions are O*n*
(`2026-11-05-orders-design.md`).

## 1. Purpose

- A product can have different prices by price list, customer, customer group, period and
  quantity. Orders picks the right one by one documented rule and says where it came from.
- A product can be bought, stocked, sold and **priced** in different units, with exact
  conversion to the unit its stock is kept in.

| Delivery | What it brings | Depends on |
| --- | --- | --- |
| **P — Pricing** | Price lists with quantity and period prices and percentages, for everyone, groups or customers; the resolver; Orders prices from it and explains it; import and export | — |
| **U — Units** | Unit codes on variants, through to EHF; alternative units beside packagings; a price per box that stays exact on the invoice; a default sales unit | U's price per box needs P; the rest does not |

**They are separate deliveries** (PU1). P changes which price is chosen and stops at Orders. U
changes how a price is expressed, and reaches the invoice's columns, PDF and EHF. P alone is
useful; U alone is mostly correctness.

**Not in this feature:** §13.

## 2. What exists today

Read from the code. Where a spec or the roadmap says otherwise, the code wins (§2.4).

### 2.1 Prices

- **`products.product_prices`**: one row per variant, currency and period; `numeric(12,2)`,
  always net of VAT, `valid_from`/`valid_to` as `timestamptz`, half-open.
- **The rule** (`srv/products/pricing.go`): a dated ("campaign") row beats the undated base
  row; then the latest `valid_from`; then the highest id. Two dated rows of one currency may
  not overlap, nor two base rows (409 *Overlapping price*), checked in code only.
- **`ProductCatalog.ListPrice(variant, currency, at)`** answers it as exact decimal text. It
  knows no customer, quantity or unit.
- **Three callers:** Orders (`orders/contractscalls.go`), Projects' billing lines
  (`projects/responses.go`) and Time's bill rate (`time/rates.go`).
- **Customer groups exist**, in Customers: one group per customer, default payment terms and a
  brand, and `contracts.CustomerEntry.Group` (id and name), whose comment names this feature as
  its intended reader. Nothing reads it for prices.

### 2.2 How Orders prices a line (`srv/orders/pricing.go`)

- A catalog line takes the list price in the document's currency today
  (`price_source = catalog`). A typed price is `manual` and stays. None leaves the line
  unpriced, refused at send and confirm (`line_unpriced`).
- A draft's kept catalog line is priced again only when the **currency** changed or the
  **business day** moved since the last save. A change of customer or quantity does not
  reprice, because today neither can change the price.
- Sending a quote or confirming an order freezes the lines. An accepted quote carries its
  prices into the order. On a confirmed order kept lines keep their price (`keptFrozen`); a new
  line takes today's.
- `unit_price` is `numeric(18,8)`, **net, per the variant's own unit**. "Including VAT" is how a
  price is typed and shown (O19); a typed one is divided and rounded to four decimals.
- Amounts are `docmath.Line(quantity, unit price, discount)`, the same function Invoices uses.

### 2.3 Units

Conversion already exists, as **packagings** (`products.variant_packagings`, `mig/00109`): up to
ten per variant, each a name, a kind (`inner`, `case`, `pallet`, `other`), an optional GTIN and a
quantity of the variant's unit, `numeric(14,3)`, given directly or built from another packaging.

| Consumer | Unit it stores | Packaging |
| --- | --- | --- |
| Inventory | always the variant's unit, three decimals | entry in packagings on every form, resolved under `LockVariants`, kept as a snapshot; inexact results refused |
| Orders | the variant's unit | a line names a packaging and a count; inexact refused; the **price stays per the variant's unit** |
| Purchasing | the variant's unit, and the entered quantity with a `packaging_factor` snapshot | the supplier item's price **is per packaging**; inexact results are **rounded** |
| Manufacturing | the component's own unit | none; `StandardCost` is per the variant's unit |
| Invoices | free text from the order line | none; quantity and price per the variant's unit |
| Projects, Time | the variant's unit, shown | none |

What is missing: a unit that is not a package (grams of a kilogram), a price per packaging, a
default sales unit, and a unit **code**. `variant.unit` is free text (at most 20 characters,
default `pcs`). EHF maps it by a word table (`srv/invoices/ehf/units.go`) and sends `C62`
("one") for anything unknown, so *rull*, *eske* and *tonn* all leave as "one".

### 2.4 Where the code contradicts the documents

1. ROADMAP says to extend `ProductPrice` itself. Under the one-release schema rule
   (`contributing/schema-changes.md`) that is unsafe: the previous release's binary, still
   running during an upgrade, would read a group's or a 10+ row as everybody's price. Hence a
   new table (PU3).
2. ROADMAP phase 5 reads as if conversions were unbuilt. Packagings cover most of it.
3. The Orders spec (O19) says a price typed including VAT can differ by at most one øre per
   line. `withoutVAT` rounds the net to four decimals, so the difference grows with the quantity: 1,000 × 100.00 at
   15 % gives 99,999.98 (§6.1). This design avoids it for list prices; typed prices keep the
   rule unless the owner says otherwise (§14, question 8).
4. A variant's `unit` can be changed while stock lies in it: the `PUT` asks the stock holders
   about `tracking` only. Changing `pcs` to `box` silently relabels 45 pieces as 45 boxes.
5. `standardCost` is readable with `products:pricing-view`, which every product read requires. So
   whoever can open the product list can see costs.
6. Purchasing rounds an inexact packaging quantity where Orders and Inventory refuse it.

## 3. The model

- **PU2 — Products owns price lists; Customers keeps groups.** A group is a fact about a
  customer and stays in Customers. A price is a fact about the catalog and lives in Products.
  Products stores the group's and the customer's **ids** with no foreign key (rule 4). Resolving
  never calls Customers: the caller, which has already read the customer, passes both ids.
- **PU3 — New tables; `product_prices` is untouched.** It remains the **list price**, the floor
  every list stands on. Its API and `ListPrice` keep their meaning.
- **PU4 — A price list** has a name (unique ignoring case, 100 characters), one **currency**,
  an **audience**, *Prices include VAT*, and active or archived.
  - The audience is **everyone**, or **selected** customer groups and customers, any number of
    both. It is fixed at creation.
  - A price agreed with one customer is a list with one customer. There is no separate
    "customer price" concept to learn or to rank.
  - Currency and VAT mode cannot change once the list has rows.
- **PU5 — A row** is one of:

  | Row | Target | Value |
  | --- | --- | --- |
  | Price | a variant (and, from delivery U, one of its packagings) | an amount, 0 or more, at most four decimals |
  | Percentage | a variant, a category with its subcategories, or the whole catalog | 0–100 % off the list price, two decimals |

  Each has a **from quantity** (default 0, three decimals) and optional **valid from** and
  **valid to** days, both inclusive.
- **PU6 — Days, not instants.** Row validity is `date`, judged on the business calendar's day
  of the pricing moment (`contracts.BusinessCalendar`). `product_prices` keeps its instants.
- **PU7 — Replacing a row.** Rows of one list, target, packaging and from-quantity form a
  **step**. A step has at most one undated row, and its dated rows do not overlap (409
  `price_overlap`); a dated row beats the undated one. This is today's campaign rule, so a
  price rise is entered ahead as a dated row. Writers serialise on the list's row
  (`FOR UPDATE`), which today's `product_prices` writes do not.

## 4. Resolution — one order

- **PU8 — The input** is the customer, its group, the currency, the moment, and per line the
  variant, the quantity in the variant's unit, the packaging and its count, and the VAT rate.
- **PU9 — The order.** For each line:

  1. **Applicable lists:** active, in the document's currency. Prices are never converted
     between currencies.
  2. **Tiers, first answer wins:**
     1. lists that name the **customer**;
     2. lists that name the customer's **group**;
     3. lists for **everyone**;
     4. the variant's **list price** (today's rule, campaign included);
     5. nothing: the line is unpriced, as today.
  3. **Within one list,** the most exact kind of row that applies:
     1. prices of the line's packaging (delivery U);
     2. prices of the variant;
     3. percentages of the variant;
     4. percentages of the nearest category upwards that has one;
     5. percentages of the whole catalog.

     A row applies when it is in force that day under PU7 and its from-quantity is at most
     the line's: counted in packagings for a packaging's price, in the variant's unit
     otherwise. If several steps of that kind apply, the **lowest** net price wins.
  4. **Between lists of one tier,** the lowest net price per the variant's unit wins; on a
     tie, the lowest list id, then the highest from-quantity, then the lowest row id.

  The same input always gives the same answer.
- **PU10 — A more specific tier wins even when it is dearer.** A customer with an agreement
  pays the agreed price during a cheaper campaign. That keeps an agreement an agreement and lets
  the answer be explained in one sentence. The answer also carries the lowest price of the other
  tiers when it is **lower**, and Orders says so; the salesperson decides. (§14, question 2.)
- **PU11 — A percentage** is taken off step 4's list price on that moment, campaign included,
  and rounded half away from zero to **four** decimals. With no list price in the currency it
  gives nothing, and resolution goes on.
- **PU12 — The quantity is one line's.** Two lines of one variant, or two variants of one
  product, are not added together (§13).

### 4.1 Worked examples

Coffee, unit `stk`, list price 100.00 NOK. Lists in NOK, excluding VAT:

- **Vår** (everyone): 80.00, 1–31 March;
- **Forhandler** (group Resellers): 90.00; from 10: 85.00;
- **Nordlys** (customer Nordlys AS, a Reseller): 88.00.

| # | Customer, day, quantity | Price | Why |
| --- | --- | --- | --- |
| 1 | no group, 15 Feb, 5 | 100.00 | List price |
| 2 | no group, 10 Mar, 5 | 80.00 | *Vår*, everyone |
| 3 | Reseller, 15 Feb, 5 | 90.00 | *Forhandler*, group |
| 4 | Reseller, 15 Feb, 10 | 85.00 | *Forhandler*, from 10 |
| 5 | Reseller, 10 Mar, 5 | 90.00 | The group's tier wins; "*Vår* is lower: 80.00" |
| 6 | Nordlys, 15 Feb, 10 | 88.00 | The customer's tier wins; "*Forhandler* is lower: 85.00" |
| 7 | Reseller, order in EUR | EUR list price, or unpriced | No list in EUR |

- **8 — Percentage.** List price 101.10, the group's list gives 15 % on the category:
  101.10 × 0.85 = 85.935, kept at four decimals. Three: 257.805 → **257.81**.
- **9 — Including VAT.** An everyone list including VAT says 249.00. At 25 % the net is
  **199.20**. If the customer's document shows prices excluding VAT, 199.20 is shown.
- **10 — A discount on top.** Example 4 with the salesperson's 5 %: 10 × 85.00 = 850.00,
  less 42.50, net **807.50**.

## 5. The contract

- **PU13 — `ProductCatalog` gains `ResolvePrices(ctx, PriceRequest) ([]ResolvedPrice, error)`**,
  on the pool, before any transaction, like `ListPrice`. It answers in the request's order, in
  one round of batch queries for a 500-line document.

  ```go
  type PriceRequest struct {
      CustomerID *int32
      GroupID    *uuid.UUID
      Currency   string
      At         time.Time
      Lines      []PriceLine
  }
  type PriceLine struct {
      VariantID      int32
      Quantity       string  // the variant's unit
      PackagingID    *int32
      PackagingCount string  // "" without a packaging
      VATRatePercent *string // nil when unknown
  }
  type ResolvedPrice struct {
      Net         *string // per Per units, at most eight decimals; nil: no price
      Per         string  // of the variant's unit: "1", or a box's 15
      Tier        string  // "customer" | "group" | "everyone" | "list"
      ListID      *int32
      ListName    string
      MinQuantity string
      Percent     *string
      Lower       *LowerPrice // PU10: net, tier and list name
      Skipped     string      // "vat_rate_unknown", or ""
  }
  ```
- **PU14 — VAT.** Products does not know the rate that applies: Invoices does, by day. So the
  caller passes each line's rate. A list including VAT is turned into net at **eight**
  decimals, the column's own scale. Without a rate, lists including VAT are left out and
  `Skipped` says so; such a line is already refused at send (`vat_code_unmapped`).
- **PU15 — `ListPrice` stays** for Projects and Time. A project's `list` line keeps meaning the
  list price; moving it to customer prices would change hourly rates on running projects
  unasked (§14, question 5).
- **PU16 — `CustomerDirectory` gains `Groups(ctx, ids) ([]CustomerGroupEntry, error)`** so
  Products can validate and name the groups on a list. Customers is **optional** to Products,
  and resolution never uses it.

## 6. Orders

- **PU17 — When a draft line is priced again.** Today's two reasons, and now also: the
  **customer** changed, or the line's **quantity or packaging** changed. Only lines priced from
  the catalog; a manual price always stays. This is per line except for the document-wide ones.
  A move of the customer to another group is picked up on the next day's save, or by:
- **PU18 — Two explicit actions.** *Update prices* on a draft reprices every catalog line.
  *Use the catalog price* on a line drops a manual price, which today cannot be undone without
  removing the line. On the wire: `repriceCatalog` on the save and `useCatalogPrice` on a line,
  both optional.
- **PU19 — The freeze does not move.** Sending and confirming freeze price **and origin**. An
  accepted quote carries both into the order or subscription. Changing, archiving or deleting a
  list, a row or a group changes no sent, confirmed or invoiced document.
  - A confirmed order's kept line keeps its price when its quantity passes a step; the editor
    says what the catalog would give now. A new line takes today's price for its quantity.
  - A draft not opened for a week is confirmed at the price it shows, as today; the page says
    *Priced on 12 January* and offers *Update prices*.
  - A copy reprices catalog lines. A subscription's line keeps its price until someone changes
    the subscription.
- **PU20 — The origin is kept on the line:** tier, list id and **name as it was**, from-quantity,
  percentage and the day. `priceSource` stays `catalog`, so no client sees a new value; a new
  optional `priceOrigin` carries the rest. Lines from before have none and read *Catalog price*.
- **PU21 — What the salesperson sees.** Under the price: *Forhandler · from 10 · 15 Feb*. It
  opens to the list price and, when there is one, the lower price and its list. The customer's
  PDF prints none of it.
- **PU22 — Before saving,** the picker, the grid and the editor need a price for this customer
  and quantity: `searchOrdersVariants` and `getOrdersVariantGrid` take an optional
  `customerId`, and a new read-only `POST /api/v1/orders/prices` resolves up to 500 lines. The
  save prices again and wins.
- **PU23 — Discounts** stay the line's own percentage, applied after the resolved price by
  `docmath`. A list percentage changes the unit price and never fills the discount field, so the
  two cannot be confused or applied twice by the system.
- **Kits:** the kit's own variant is priced by its quantity; its components stay at 0.
- **Shipping lines** are unchanged.

### 6.1 Rounding, in one place

| Step | Rule |
| --- | --- |
| A row's amount | up to four decimals, refused beyond |
| A percentage of the list price | four decimals |
| Net from including VAT (list) | eight decimals |
| Net from including VAT (typed) | four decimals, as today |
| Gross, discount and net of a line | two decimals each, `docmath.Line` |
| VAT | two decimals per rate on the sum of nets |

All half away from zero, in `big.Rat`. Why eight: 100.00 including 15 % is 86.95652174 net; 1,000
of them are 86,956.52 + 13,043.48 = **100,000.00**. At four decimals they are 99,999.98.

## 7. Units

- **PU24 — The stock unit is the base, and should be the finest unit anything is counted in.**
  Nothing in Inventory changes: balances, reservations, movements, counts, deliveries and
  allocations stay in the variant's unit with three decimals.
- **PU25 — Extend packagings; build no second conversion system.** A new kind, **`unit`**, is an
  *alternative unit*: a gram of a product stocked in kilograms (0.001), a 25 m roll of a cable
  stocked in metres. Inventory, Orders and Purchasing accept it at once, since they already
  convert by packaging. Two places treat `unit` differently, because it is not a thing on a
  shelf: Inventory's breakdown of stock in packagings, and its "smallest packaging" rounding of
  a low-stock suggestion (`inventory/low_rule.go`), both skip it.
- **PU26 — The factor is an exact decimal with three places, as today.** Arithmetic is
  `big.Rat`. Considered and not chosen:
  - **A rational** (1 piece = 1/3 pack) is exact on paper, but stock has three decimals: three
    deliveries of one piece would take 0.333 three times and leave 0.001 for ever. The answer is
    to stock in pieces, with the pack as a packaging of 3.
  - **More decimals** (1 ft = 0.3048 m) has the same problem. Stock in millimetres: 304.8.
- **PU27 — Inexact is refused, never rounded.** An entry that does not come to at most three
  decimals is refused, as in Orders and Inventory now; the detail names the nearest quantities
  that work. Purchasing adopts the same rule for **new** lines; saved ones are untouched.
- **PU28 — Unit codes.** A variant and an alternative unit get an optional `unitCode` from a
  fixed list (UN/ECE Rec. 20 and the Rec. 21 `X` packages EHF accepts): pieces, mass, length,
  area, volume, time, kWh, set, pair, and box, carton, case, pallet, roll, bag, package.
  - The list is code, in a new platform package `srv/unitcode`, holding each code's Norwegian
    and English name and the word table now in `invoices/ehf/units.go`. Codes do not vary by
    installation, so there is no table and no screen for them.
  - The free-text unit stays and is what people see. With no code set, the word table guesses
    as today. A migration sets nothing; the product page suggests the guess.
- **PU29 — A price per box stays per box.** 199.00 for a box of 3,000 is 0.06633333 each, and
  1,000 boxes would come to 198,999.99. So a line stores the price **and the quantity it
  applies to** (`price_amount` 199.00 per `price_quantity` 3000), and amounts are computed from
  the exact quotient: **199,000.00**.
  - EHF has this field: `cac:Price/cbc:BaseQuantity`. Peppol computes the line as quantity ×
    (price ÷ base quantity) (R120), and requires the base quantity's unit to be the invoiced
    quantity's (R130). We invoice in the stock unit, so both hold.
  - The invoice says *3,000,000 stk, 199.00 per 3,000 stk*, with the boxes in the description
    as Orders' PDF prints them today. Partial deliveries need no fallback: 20 of a box of 15 is
    20 × 199 ÷ 15 = 265.33. Invoicing in boxes would need 1.333 boxes.
  - `unit_price` remains per the variant's unit at eight decimals, derived, for every client and
    for the previous release's binary.
- **PU30 — A default sales unit** per variant: one of its packagings or alternative units, or
  none. Picking the variant on an order starts the line in it. Buying already has its own: the
  supplier item's packaging.
- **PU31 — Changing a factor or a unit after use.**

  | Change | Effect |
  | --- | --- |
  | A packaging's quantity | Stock never moves. Posted movements, sent purchase orders and confirmed order lines keep the factor they were written with, as today. Drafts take the new one on their next save |
  | … when a price list prices that packaging | 409 *Packaging has prices*, until the request says `keepPrices: true`: 199.00 per box stays 199.00 though the box got smaller, and a person must mean it |
  | Deleting a packaging with prices or chosen as the sales unit | 409 *Packaging in use* |
  | The variant's own `unit`, same code (`pcs` → `stk`) | Allowed: a new word for the same thing |
  | The variant's own `unit` or code, to another measure, with stock, reservations or goods in transit | 409 *Unit held*, by a new `unit_change` purpose on `VariantReferenceHolder` (rule 20). Closes §2.4's fourth point. Without a code the word table gives one; if neither word is known to it, any change of the text counts as another measure |

## 8. The other modules

- **Inventory:** only PU25's two exceptions and `unit_change`.
- **Purchasing:** supplier items already carry a price per packaging, minimum and multiple. It
  gains alternative units by their presence, and PU27. Quantity prices from suppliers: §13.
- **Manufacturing:** bills of materials stay in the component's own unit, costs per that unit.
  No change. `StandardCost` has two decimals, which is coarse for a variant stocked in grams;
  the guide says so.
- **Invoices:** P changes nothing. U adds the unit code and the price quantity to lines, the
  order allocation, the PDF, the EHF and the credit note, which copies both; "the same price as
  the original line" (`isReturn`) compares both. Lines typed by hand may leave them out.
  Issued documents are not touched: their unit code is still guessed from the word.
- **Projects, Time:** PU15.
- **Communications, Energy:** nothing.

## 9. Data model

Migration numbers are **next free**, assigned by the coordinator. All expand-only.

**Delivery P, `products`:**

- `price_lists`: `id`, `name varchar(100)`, `currency char(3)`, `audience varchar(10)`
  (`everyone`, `selected`), `prices_include_vat`, `archived_at`, `revision`, created and updated
  with by whom. Unique on `lower(name)` among lists not archived.
- `price_list_groups` (`price_list_id`, `group_id uuid`) and `price_list_customers`
  (`price_list_id`, `customer_id integer`), each with both columns as key and an index on the
  second.
- `price_list_rows`: `id`, `price_list_id`, `target varchar(10)` (`variant`, `category`, `all`),
  `variant_id` (cascade), `category_id` (restrict), `packaging_id` (no action, so a
  variant's delete can still cascade to both), `min_quantity
  numeric(14,3)` default 0, `amount numeric(18,4)`, `percent numeric(5,2)`, `valid_from date`,
  `valid_to date`, updated at and by. Checks: exactly one of amount and percent, the target's
  column alone set, an amount only on a variant, a packaging only with an amount, from ≤ to.
  Indexes on (`variant_id`, `price_list_id`), (`category_id`, `price_list_id`).
  - **`packaging_id` is there from P**, always NULL, and P's query reads `packaging_id IS NULL`:
    P's binary must not read U's box price as a piece price during an upgrade.

**Delivery P, `orders.lines`**, nullable: `price_tier`, `price_list_id`, `price_list_name`,
`price_min_quantity`, `price_percent`, `priced_on`.

**Delivery U**, nullable: `products.product_variants.unit_code`, `.sales_packaging_id`;
`products.variant_packagings.unit_code`; `orders.lines.unit_code`, `.price_amount
numeric(18,8)`, `.price_quantity numeric(14,3)`; the last three on `orders.invoice_allocations`
and `invoices.lines`.

During the upgrade to U, a pod of the previous release computes from `unit_price`, so an invoice it
makes of a box-priced line can be an øre off; nothing it reads or writes breaks.

**Limits:** 500 lists, 20,000 rows a list, 5,000 rows a file.

## 10. API

- **New in `openapi/products.yaml`:** price lists (list, create, get, update, archive, restore,
  delete when empty), their customers and groups (replace the set), rows (page, create, update,
  delete), copy, import, export, a variant's rows across lists, and a read-only price check.
  Updates send `expectedRevision`; refusals carry a `code`, as Products' image refusals do and
  its older ones do not.
- **New in `openapi/orders.yaml`:** PU18, PU20, PU22, and in U `priceQuantity`,
  `packagingPrice` and `unitCode`.
- **Compatibility:** every change is an added operation, optional request field or response
  field. `unitPrice` keeps its meaning, net per the variant's unit. Two behaviours change, and the
  release notes say so: a draft saved with a new quantity or customer may get a new catalog price,
  only once lists exist; and PU31's *Unit held*.
- **Webhooks:** no new event; Orders' events carry no price origin.

## 11. Permissions, privacy and a disabled module

- **PU32 — Two new keys:** `products:price-lists-view` and `products:price-lists-manage`,
  neither sensitive, both delegable. Agreed prices are more private than list prices, so
  `pricing-view` alone does not open them. Naming customers on a list also needs
  `customers:view`.
- **Orders needs no Products key,** as today: `orders:access` shows the resolved price, the
  list's name and a lower price. Who may type a price or discount does not change.
- **PU33 — Costs.** A separate key, `products:costs-view` (sensitive), so that seeing prices no
  longer means seeing costs. It changes what existing roles see, so it is the owner's choice
  (§14, question 4) and its own PR. Price lists never show cost or margin.
- **PU34 — Merge and anonymisation.** Products becomes a `CustomerReferenceHolder` (rule 8): a
  merge moves the absorbed customer's lists to the surviving one, which then has both and pays
  the lower. It becomes a `CustomerPersonalData` provider (rule 9): the export names the
  person's lists, anonymisation takes the person off them.
- **PU35 — A deleted group** leaves its id on the list, naming nobody: a group can only be
  deleted when empty, so no price changes. The list shows *Deleted group* and offers to remove
  it. No new holder.

| Off | Then |
| --- | --- |
| Products | Orders does not start, as today. Projects and Time do without |
| Customers | Lists for everyone work. Selected lists are kept and can be read, with ids for names; changing their audience is 503 `dependency_unavailable`. Orders is off too |
| Orders | Lists can be kept; nothing uses them, and the page says so |
| Invoices | Orders is off too. Price check treats lists including VAT as having no rate |
| Purchasing, Inventory, Manufacturing | No effect |

## 12. Screens

- **Products › Price lists** (new sidebar entry): name, audience, currency, rows, state.
- **A price list:** its audience; its rows, searchable, with the list price beside each and the
  difference; add a product, category or whole-catalog row; *Copy with changes* (a percentage
  and a start day, rounded to 2 decimals), *Import*, *Export*, *Archive*.
- **The product page:** the **Prices** card gains *In price lists*, the variant's rows, editable
  there, and **Check a price**: customer, quantity, day → the price and the steps that led to it.
- **The customer page:** a **Price lists** card, composed by the host: its own lists, its
  group's and everyone's, in the order they are tried.
- **Orders:** PU21 and PU18 in the editor.
- **Delivery U:** *Packagings and units*, the unit-code select, *Sold in*, and a price per
  packaging on a list and on an order line.

**Import and export.** CSV through `srv/fileimport`, dry run first, every row or none, as
Purchasing's price-list import. Columns: `sku` or `barcode`, `price` or `percent`,
`min_quantity`, `valid_from`, `valid_to`, and in U `packaging`. A row with the same step and
valid-from updates; others are added; nothing is deleted. The export has the same columns, so it
can be edited and imported back. Category and whole-catalog rows are not in files. The base list
prices have no import today and get none here.

## 13. Out of scope

Product bundles (kits from Manufacturing stay as they are) · adding quantities across lines or
variants · coupons, "buy 3 pay 2", order-total discounts · converting between currencies ·
margin-based prices and below-cost warnings · approval of discounts · a list with "no further
discount" · suppliers' quantity prices · customer prices in Projects, Time and subscriptions
already running · catch weight (stock in pieces **and** kilos at once) · entering bills of
materials in alternative units · an editable unit registry · matching units on incoming EHF ·
price-change events.

## 14. Questions for the owner

| # | Question | Recommended |
| --- | --- | --- |
| 1 | Pricing and units as two deliveries, pricing first? | Yes |
| 2 | Customer's agreement wins even when a campaign is cheaper, with a hint; or always the lowest? | The agreement, with a hint |
| 3 | Percentage rows (category, whole catalog) in the first delivery? | Yes: "10 % to resellers" is otherwise a row per product |
| 4 | Split cost from price visibility with `products:costs-view`? | Yes, as its own PR, giving the key to every role that has `pricing-view` now, so nothing changes until an administrator removes it |
| 5 | Should projects' hourly rates follow customer price lists? | Not now |
| 6 | Show a salesperson that a lower price exists? | Yes; internal only, never printed |
| 7 | Invoice boxes in the stock unit with the price "per 15 stk"; or in boxes? | The stock unit: exact for partial deliveries |
| 8 | Also keep eight decimals for prices **typed** including VAT? | Yes, in delivery P's Orders PR; new and changed lines only |
| 9 | Refuse changing a variant's unit while it has stock? | Yes |

## 15. Tests

- **The resolver,** table-driven: §4.1's examples; every tier and row kind against the next;
  ties; the first and last day of a period and both sides of midnight in the business zone; a
  dated row over an undated one; from-quantity exactly met; a missing currency; an unknown
  rate; an archived list. Shuffling the rows never changes the answer.
- **Products on PostgreSQL:** overlap and two concurrent writers; the merge and erase
  holders; each permission; 500 lines in a fixed number of queries.
- **Orders:** repricing on customer, quantity and packaging, and not otherwise; manual kept;
  frozen on send, confirm and accept after the list is changed and archived; an order from
  before the migration reads and saves unchanged; the order's amount equals the invoice's.
- **Unchanged neighbours:** Projects' and Time's prices with lists present.
- **Units:** PU29's figures from the order through the allocation and invoice to the EHF, run
  through the repository's Peppol validation; a partial delivery and its credit note; every code in
  `unitcode` in the official list; PU31's table row by row.
- **Frontend:** the origin line, *Update prices*, the price check, an import with errors; en
  and nb.
