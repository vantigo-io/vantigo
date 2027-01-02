---
title: Products
description: The catalog of goods and services, categories, tax categories, prices, packagings and images, and the On hand column of the product list.
sidebar:
  order: 60
sources:
  - apps/products/frontend
---

The **Products** app is the catalog of everything your organisation sells: physical
goods and performed services alike, each with its prices and its VAT rate. Its sidebar
has three areas: **Products**, **Categories** and **Tax categories**. Each area is shown
only to people who hold its permission, so your sidebar may be shorter than a
colleague's — see [Permissions](#permissions) at the end of this page. The rules behind
every screen are in the [Products reference](/en/reference/products/).

## Find a product

Open **Products** in the sidebar. The list shows every product with its name, **SKU /
variants**, **Type**, **Category**, **Status**, **Unit**, **Tax category** (with its
rate) and the **Current NOK price**; the badge next to the heading is the total count.
The list is paged, 25 products at a time.

When your organisation uses Inventory and you hold both `inventory:locations-view` and
`inventory:stock-view`, the list has one more column, **On hand**: the product's stock
across every site, all its variants together, in its unit. It is blank for a service.
See [Inventory](/en/user/inventory/).

- **Search by name or SKU...** narrows the list as you type.
- **Status** keeps only **Draft**, **Active** or **Discontinued** products.
- **Category** keeps the products in one category and in its subcategories;
  **Uncategorised** keeps the products that have no category at all.

The filters are part of the page address, so a filtered list can be bookmarked or
shared. Click a row to open the product; the pencil at the end of the row opens
**Edit product** without leaving the list. When nothing matches, the list says **No
products found.**

The search box in the top bar (**Search products...**) finds products by name or SKU
from anywhere in the app after two characters, and opens the one you pick.

## Create a product

Click **New product** on the Products list. The dialog first asks what you are adding,
because the choice shapes which details the product asks for:

- **Goods** — a physical item you stock, ship or hand over.
- **Service** — work or access you deliver, with nothing to ship.

Pick one (you can go back with **Change**) and fill in:

- **Name** — required.
- **Description** — free text, optional.
- **Category** — optional; the list shows the whole hierarchy, indented.
- **Tax category** — required; each entry shows its rate. See
  [Tax categories](#tax-categories).
- **Status** — **Draft** until you change it. Only you decide when a product becomes
  **Active**.

Click **Create product**. Vantigo creates the product with one default variant whose SKU
is the product name in upper case with `-001` appended (`OFFICE-CHAIR-001`), and confirms
with **Product created**. The SKU, unit, cost and logistics details live on that variant
and are edited on the product page — see [Variants and units](#variants-and-units).

A product cannot be created when the generated SKU already exists, since SKUs are unique
company-wide; rename the product or edit the SKU of the existing one. Every rule is in
the [reference](/en/reference/products/#domain-model).

## Edit a product

Open the product and click **Edit product**, or use the pencil on the Products list. The
dialog is the same as when creating, with two additions: **Type** can be switched between
**Goods** and **Service**, and **Status** between **Draft**, **Active** and
**Discontinued**. Click **Save changes**; the confirmation is **Product updated**.

Editing a product changes only its shared details; SKU, unit, cost, logistics and prices
belong to the variant and are changed on the product page instead.

While Inventory is in use, a **Goods** product whose variants still lie in stock cannot
become a **Service**: saving says **The product has stock** — *A variant of this product
still has stock. Move the stock or adjust it to zero before you make the product a
service.* Move the stock or adjust it to zero in [Inventory](/en/user/inventory/) first.
The same refusal holds while a variant is **in transit between sites** in a
[transfer](/en/user/inventory/#transfer-stock-between-sites), even with nothing left on
any shelf: the goods have left one site and not yet reached the other, and the transfer
still has to put them somewhere. [Receive the
transfer](/en/user/inventory/#receive-a-transfer) or [cancel
it](/en/user/inventory/#cancel-a-transfer) first. Changing a service into goods is always
allowed.

## The product page

Clicking a product opens its page, with the status badge next to the name. The
**Product details** card shows **SKU**, **Type**, **Category** (as its full path, for
example *Furniture / Chairs*), **Barcode**, **Unit**, **Standard cost**, **Tax
category** with its rate, **Current price** in every currency that has one, and the
description. For goods, a **Logistics** section shows **Weight** and **Dimensions
(L×W×H)**, or says that none are recorded. Below are the [**Images**](#images) card, the **Prices**
card and, when the product has more than one variant, the **Variants** card.

When your organisation uses Inventory and you hold `inventory:locations-view` and
`inventory:stock-view`, a **Stock** card sits above **Prices**: the total on hand, and
the stock per site, each opening to the locations where the item lies — per variant
when the product has several. For an item kept in lots, each location lists its lots with
their expiry date and status, each linked to the lot's page, and a site with stock on hold
or expired says *of which … on hold or expired*. A service has no Stock card. See
[Inventory](/en/user/inventory/).

When your organisation uses Purchasing and you hold `purchasing:access`, a **Suppliers**
card lists the supplier items of the product's variants: which supplier sells each, at
what price and which supplier is preferred. The items are kept in Purchasing, on the
supplier's page. See [Purchasing](/en/user/purchasing/#supplier-items).

## Variants and units

A variant is what is actually sold: it carries the **SKU**, the **Unit**, the **Unit
cost** and its own prices. A product always has at least one, and one per combination
when it is sold in several colours or sizes.

When a product has more than one variant, the **Variants** card on the product page
lists them with their **Option values**, **Unit**, **Cost** and **Prices**, and offers
**Add variant**. The pencil opens **Edit variant** and the bin removes a variant. Both
dialogs ask for:

- **SKU** — required and unique across the catalog.
- **Option values** — what makes this variant different, written as
  `Color=Blue, Size=M`.
- **Unit** — how the product is counted, for instance `pcs` or `hour`; this is the
  unit shown on the product and used by other modules.
- **Unit cost** — what the item costs you, optional.
- **Tracking** — for **goods** only: **None**, **Lot numbers** or **Serial numbers**.
  See [Track lots and serial numbers](#track-lots-and-serial-numbers).
- **Expiry (days)** and **Best before (days)** — optional, 1–3650: how many days after
  it is produced or received a new lot expires, and is best before.

Click **Save variant**. Vantigo refuses to change a SKU once the product is no longer a
draft, refuses a SKU or barcode that another variant already uses, and refuses to remove
the last variant (**A product must keep at least one variant.**).

The bin asks first: **Delete variant** — *Delete the variant {SKU}? Its prices are
deleted with it.* — and **Delete** removes the variant with its prices. A variant that
still lies in stock cannot be deleted: the app says **This variant still has stock** —
*Move the stock or adjust it to zero before you delete the variant.* When you can see
stock, the message links **See where it lies** to the variant's stock in Inventory. A
variant with stock movements in its history but nothing in stock may be deleted.

The same refusal holds while the variant is **in transit between sites** in a
[transfer](/en/user/inventory/#transfer-stock-between-sites) — sent from one site, not yet
received at the other — even when it lies on no shelf: deleting it would leave the
transfer with goods it could put nowhere. Its stock page in Inventory shows it as
*+… incoming* under the site it is going to. [Receive the
transfer](/en/user/inventory/#receive-a-transfer) or [cancel
it](/en/user/inventory/#cancel-a-transfer) first. A variant only on a **draft** transfer
is not held: a draft holds nothing, and the draft is refused when it is sent.

The barcode, weight and dimensions on the product page are variant fields too, but the
app does not edit them; they are set through the API.

### Track lots and serial numbers

Choose **Tracking** on a goods variant to follow its stock by number, from the receipt or
the production that made it to the delivery that took it:

- **Lot numbers** — the stock lies in numbered lots (a batch, a heat, a production
  day). Every receipt, move, count, delivery and production names the lot it takes or
  makes; [Inventory](/en/user/inventory/) proposes the lot that expires first.
- **Serial numbers** — every unit has its own number: a serial is a lot of at most one.
- **None** — the default: the stock is one quantity per location.

The two offsets give a new lot its dates: a lot received or [produced in
Manufacturing](/en/user/manufacturing/) on 1 March with **Expiry (days)** 30 expires on 31
March unless someone types another date. Changing an offset is always allowed and applies to
lots made afterwards.

The mode itself changes only while the variant holds nothing: no stock, no reservations
and nothing in transit. Otherwise saving says **Tracking cannot change** — *The variant
still has stock, reservations or stock in transit. Deliver, move or adjust it to zero
before you change its tracking.* — with **See where it lies**. To start tracking an item
you already hold, bring its stock to zero, change the mode and receive or import the stock
again with its lots. A service's variant has no **Tracking**.

## Packagings

A **packaging** is a box, a case or a pallet the item is bought, stored and counted in —
a box of 15, a Euro pallet of 40 boxes. Inventory uses them: stock can be received,
moved and counted in boxes and pallets, a packaging's barcode can be scanned, and stock
is shown broken down in them. See
[Enter quantities in packagings](/en/user/inventory/#enter-quantities-in-packagings).

Packagings are for **goods** only. On a product with one variant, the **Packagings**
table sits in the **Product details** card, under **Logistics**; on a product with
several, there is one table per variant, **Packagings of {SKU}**. The table shows each
packaging's **Name**, **Kind**, what it **Contains**, its **Barcode (GTIN)** and its
**Dimensions (L×W×H)**.

Press **Add packaging** and fill in:

- **Name** — up to 40 characters, such as *Box* or *Euro pallet*.
- **Kind** — **Inner pack**, **Case**, **Pallet** or **Other**.
- What it holds — one of two:
  - **A quantity in {unit}** — for a box of 15 pcs, **Quantity** 15;
  - **Other packagings** — a **Packaging** of the same item and a **Count** of at least
    2: a Euro pallet of 40 boxes. Its quantity is worked out for you, and **Contains**
    shows it: *40 × Box (600 pcs)*.
- **Barcode (GTIN)** — optional; no other item or packaging may have the same one.
- **Length (cm)**, **Width (cm)**, **Height (cm)** and **Weight (kg)** — optional.

Press **Save**. The pencil opens **Edit packaging**; the bin asks **Delete packaging** —
*Delete the packaging {name}? Stock is not affected.* An item has at most **ten**
packagings: **Add packaging** is greyed out at ten.

**Changing a box changes every pallet built from it**: make the box hold 12 instead of
15 and the pallet of 40 boxes holds 480. A packaging's change **never changes stock**,
which is always kept in the item's own unit; movements already posted keep the
packagings as they were when they were posted.

Saving is refused, in the app's words:

- *Another variant or packaging already has this barcode.*
- *A packaging cannot hold a packaging that is built from it.* — a pallet of boxes
  cannot become part of a box.
- *Another packaging is built from this one. Change or delete that packaging first.* —
  when you delete a box a pallet is built from.

Adding and changing packagings needs `products:variants-manage`.

## Images

The **Images** card on the product page holds the pictures of the product: the ones that
can be shown to a customer. It is the same card for goods and services, and sits below
**Product details**.

To add images, drop JPEG or PNG files on the card, or press the file picker
(**Add images**) and choose them; several at once are fine. A file must be a **JPEG or
PNG** of at most **10 MiB** and at least 200 × 200 pixels. Vantigo does not keep the file
as it was sent: it turns the picture upright by the orientation the camera recorded,
shrinks it to at most 2048 pixels on the longer side, and saves it again **without any
camera data** — no location, device or time reaches a customer. The colour profile (ICC)
is dropped with the rest, so a wide-gamut photo may look slightly less saturated. A small version is made
for the card's thumbnails.

Each image is shown as a thumbnail, in the order a customer will see them, with:

- **Move left** and **Move right**, which change the order (the first cannot move left,
  the last cannot move right);
- a star: the filled one marks the **Primary image**; press the star on another image
  (**Make this the primary image**) to move it. The first image you add is primary, and
  when you delete the primary image the next one takes over;
- **Alt text** — what the picture shows, for a customer who cannot see it, up to 250
  characters; it is saved when you leave the field;
- **Show in Communications** — on by default: the image may be shown to a customer in a
  message;
- **Show in marketing** — for marketing use, such as ads — nothing reads it yet;
- the bin, **Delete image**, which asks first and removes the image from the product for
  good.

A file is turned away in the app's words: *{name} is not a JPEG or PNG image.*, *{name} is
larger than 10 MiB.*, and from Vantigo itself *The picture must be at least 200 by 200
pixels.*, *The picture is larger than 10 MiB, or has more than 40 megapixels.*, *Only
JPEG and PNG images can be uploaded.* (WebP and HEIC are not accepted), *The file could
not be read as a picture.* and *The image store could not be reached. Nothing was
changed; try again.* Adding, changing and deleting images needs
`products:products-manage`; seeing them needs `products:products-view`.

## Prices

The **Prices** card lists the price rows of the product's first variant: **Currency**,
**Amount**, **Valid from** and **Valid to**. Prices are excluding VAT; the VAT follows
the product's tax category. A row with no dates is **Open-ended** — the base price — and
a row with a validity window is a campaign price, which wins over the base price while
it runs. The row in force right now carries the **Current** badge. A product without
rows says **No prices configured.** and shows no price in the list.

Click **Add price** and fill in **Currency** (an ISO 4217 code such as `NOK`),
**Amount (ex VAT)** and, for a campaign, **Valid from** and **Valid to** in your local
time (**Valid to** is exclusive). Leave both dates empty for the base price. Click
**Add price**.

The pencil opens **Edit price**, which warns that **Editing rewrites this price row**:
recorded transactions keep the price they snapshotted, but anything re-reading the row
sees the new values, so for a planned change prefer a new row with a validity window.
The bin asks to confirm **Delete price**, which also removes the row from the history.

Vantigo refuses a row that overlaps another of the same kind in the same currency: two
NOK base prices, or two NOK campaigns whose windows overlap. A base price and a campaign
can coexist.

## Archive a product

A product is never deleted, because other modules may reference it. Instead, open the
product and click **Archive**; the confirmation **Archive product** explains that the
product is marked as discontinued and can no longer be sold, but is kept for historical
references. The status becomes **Discontinued** and the **Archive** button disappears.

Discontinued products stay in the list, where the **Status** filter finds them; to bring
one back, set its **Status** to **Active** in **Edit product**.

## Categories

Open **Categories** in the sidebar. Categories form a hierarchy; each product belongs to
at most one category, and filtering the product list by a category also matches the
products in its subcategories. The cards at the top count **Total categories**, **Root
categories**, the **Max depth** of nesting, **Empty categories** (no products in the
subtree) and **Uncategorised products**. The table lists the tree, indented, with the
number of products in each category and, when subcategories add more, the count **in
subtree**. A category with nothing in its subtree is marked **Empty**.

To create one, click **New category** and fill in **Name** and, optionally, **Parent
category** — leave it at **None (root category)** for a top-level category. Click
**Create category**. The pencil opens **Edit category**, where a category can be renamed
or moved under another parent; the bin asks to confirm **Delete category**.

Vantigo refuses two categories with the same name under the same parent, refuses to
move a category under one of its own descendants, and refuses to delete a category that
still has subcategories or products, or that a price list has a percentage for. Move or
reassign them, or have the price list's row removed, first; the list may be an archived one.

## Tax categories

A tax category is a centrally configured VAT rate. Every product points to one instead
of carrying its own rate, so the rate shown next to a product is always the tax
category's current rate, and changing it changes it for every product at once. Prices
are entered without VAT; a sale adds the rate of the product's tax category at the time.

Open **Tax categories** in the sidebar. The table shows each category's **Name**,
**Kind** and **Rate**. Click **New tax category** and fill in:

- **Name** — required and unique.
- **Kind** — **Standard**, **Reduced**, **Zero** or **Exempt**.
- **Rate (%)** — enter `25` for a 25 % rate; 0 to 100.

Click **Save**; the confirmation **Tax category saved** means the change is live. The
pencil edits a category, the bin deletes one. A tax category that products still use
cannot be deleted (**This tax category is in use and cannot be deleted.**): move those
products to another tax category first.

## Where products are used

- **Projects** — a project's billing lines are pinned to a product variant. The
  **Product variant** picker in a billing line searches **Service** products only, by
  name or SKU, and needs you to have access to products; the line then shows the
  product's name, SKU and unit to everyone on the project, even without a products
  permission. See
  [billing lines](/en/reference/projects/#billing-lines-and-the-optional-products-dependency).
- **Inventory** — keeps the stock of the **Goods** variants on the locations of each
  site, in their unit or in their [packagings](#packagings), adds the **Stock** card to
  the product page and the **On hand** column to the list. See
  [Inventory](/en/user/inventory/).
- **Purchasing** — keeps what each supplier sells of a variant and orders the variants
  from suppliers, adds the **Suppliers** card to the product page, and holds a variant a
  supplier item or a purchase order line names from being deleted. See
  [Purchasing](/en/user/purchasing/).
- **Invoices** — invoice lines are written on the invoice itself (description,
  quantity, unit, unit price and VAT code) and do not read the catalog. See the
  [Invoices reference](/en/reference/invoices/).

## Permissions

| What | Permission |
| --- | --- |
| See the Products area, the list and a product page | `products:products-view`, `products:variants-view`, `products:pricing-view`, `products:categories-view` and `products:tax-categories-view` together |
| Create, edit and archive products | `products:products-manage` (creating also needs `products:variants-manage`) |
| Add, edit and remove variants | `products:variants-manage` (editing and removing also need `products:pricing-manage`) |
| Add, edit and delete packagings | `products:variants-manage` |
| See a product's images | `products:products-view` |
| Add, change and delete images | `products:products-manage` |
| The **On hand** column | `inventory:locations-view` and `inventory:stock-view` |
| Add, edit and delete prices | `products:pricing-manage` |
| See the Categories area | `products:categories-view` |
| Create, edit and delete categories | `products:categories-manage` |
| See the Tax categories area | `products:tax-categories-view` |
| Create, edit and delete tax categories | `products:tax-categories-manage` |

A screen you lack the permission for is not shown in the sidebar; an action you lack the
permission for is refused when you try it. See the
[reference](/en/reference/products/#permissions).
