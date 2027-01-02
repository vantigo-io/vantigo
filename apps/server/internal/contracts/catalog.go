package contracts

import (
	"context"
	"io"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// VariantEntry is a product variant as another module may reference it:
// enough to name it, know its unit and what kind of product it belongs to,
// never enough to manage the catalog itself — that stays behind products'
// own contract and permissions.
type VariantEntry struct {
	ID, ProductID int32
	ProductName   string
	SKU           string
	Unit          string
	ProductType   string // "Goods" | "Service"
	ProductStatus string
	// TaxCategoryID is the product's tax category in Products (orders design
	// O6). The category's kind and rate are not here: VAT comes from
	// Invoices' dated codes, through contracts.SalesTax.ForTaxCategories.
	TaxCategoryID int32
	// Description is the product's description, "" when it has none.
	Description string
	// CategoryID is the product's category in Products, nil when it has
	// none; CategoryName is that category's own name ("" when none), not
	// its path (orders design O35's intake by category).
	CategoryID   *int32
	CategoryName string
	// OptionValues are the variant's option values, the option's name as it
	// was typed to the value, nil when it has none (orders design O34's
	// variant grid).
	OptionValues map[string]string
	// Barcode is the variant's own GTIN, nil when it has none.
	Barcode *string
	// Packagings are the variant's packagings (inventory design I24), by sort
	// order then id; empty when it has none. Every read of the catalog fills
	// them, LockVariants included, so a posting converts what was entered in
	// packagings at the quantities that hold while it is locked.
	Packagings []PackagingEntry
	// WeightGrams is the variant's weight in grams, nil when it has none
	// (orders design O50: a shipment's parcel is proposed at the sum of its
	// variants' weights).
	WeightGrams *int64
	// StandardCost is the variant's standard cost per unit as Products keeps
	// it (no currency of its own), exact decimal text with two places
	// ("12.50"), "" when it has none (manufacturing design M4: the one cost
	// Manufacturing reads). Every read of the catalog fills it.
	StandardCost string
	// Tracking is "none", "lot" or "serial" (manufacturing phase 2 M49).
	Tracking string
	// ExpiryDays and BestBeforeDays are the days a new lot's expiry and best-before
	// date lie after its production or receipt date, nil when unset.
	ExpiryDays, BestBeforeDays *int32
}

// The tracking modes of VariantEntry.Tracking (manufacturing phase 2 M49).
const (
	TrackingNone   = "none"
	TrackingLot    = "lot"
	TrackingSerial = "serial"
)

// ProductImage is an image of a product as another module may read it
// (messenger design N15): what names and describes the picture, never where
// its bytes are kept — OpenProductImage streams those. The image is the
// normalised file, upright and without metadata (N13).
type ProductImage struct {
	ID, ProductID int32
	// AltText is what the picture shows, "" when none was written.
	AltText     string
	ContentType string // "image/jpeg" | "image/png"
	Width       int32
	Height      int32
	// Uses is where the image may be shown: "communications" and
	// "marketing".
	Uses []string
	// SortOrder is the image's place among the product's images, from 0.
	SortOrder int32
}

// PackagingEntry is a packaging of a variant — a box of 15, a Euro pallet of
// 40 boxes — in which stock may be entered and shown, never kept: stock is
// always in the variant's own unit (inventory design I24). Quantity is the
// packaging's content in the variant's unit, derived when the packaging is
// built from another one.
type PackagingEntry struct {
	ID        int32
	Name      string
	Kind      string // "inner" | "case" | "pallet" | "other"
	Quantity  string // a decimal in the variant's unit, three places
	Barcode   *string
	SortOrder int32
}

// CodeMatch is one answer of LookupCode: a variant, and the packaging whose
// barcode matched when it was one.
type CodeMatch struct {
	Variant   VariantEntry
	Packaging *PackagingEntry
}

// Money is an amount in a currency, the shape ListPrice answers a variant's
// effective price in. Amount is exact decimal text ("1234.50"), the house
// form WorkSource.Amount uses (orders design O6): no float carries money
// across a new contract.
type Money struct {
	Amount   string
	Currency string
}

// PriceRequest asks ResolvePrices for the prices of one document's lines: who
// buys, in what currency, when, and what (pricing and units design PU8).
// Products reads neither the customer nor its group: the caller, which has
// already read the customer, passes both ids, nil when there is none.
type PriceRequest struct {
	CustomerID *int32
	GroupID    *uuid.UUID
	Currency   string
	// At is the pricing moment. A list's row is judged on the business
	// calendar day it falls on, the list price at the instant itself.
	At    time.Time
	Lines []PriceLine
}

// PriceLine is one line to price. Quantity is exact decimal text in the
// variant's unit, 0 or more. PackagingID and PackagingCount are the line's
// packaging and how many of it, nil and "" without one; no list prices a
// packaging yet, so they change nothing today. VATRatePercent is the line's
// rate as exact decimal text ("25.00"), nil when unknown: a list including
// VAT is turned into net with it and left out without it (PU14).
type PriceLine struct {
	VariantID      int32
	Quantity       string
	PackagingID    *int32
	PackagingCount string
	VATRatePercent *string
}

// The tiers of a resolved price, in the order they are tried (PU9): the lists
// that name the customer, those that name its group, those for everyone, and
// the variant's own list price.
const (
	PriceTierCustomer = "customer"
	PriceTierGroup    = "group"
	PriceTierEveryone = "everyone"
	PriceTierList     = "list"
)

// PriceSkippedVATRateUnknown is ResolvedPrice.Skipped when a list including
// VAT has a row for the line but was left out, the line's rate being unknown. It
// does not say that Net is wrong: a more specific tier may have given it.
const PriceSkippedVATRateUnknown = "vat_rate_unknown"

// ResolvedPrice is one line's price and where it came from. Every amount is
// exact decimal text.
type ResolvedPrice struct {
	// Net is the price excluding VAT per Per of the variant's unit, with two
	// to eight decimals; nil when the line has no price.
	Net *string
	// Per is the quantity of the variant's unit Net is for, "1" for every
	// price there is today.
	Per string
	// Tier is where the price came from (PriceTierCustomer and its siblings),
	// "" without a price. ListID and ListName name the price list, nil and ""
	// for the list price.
	Tier     string
	ListID   *int32
	ListName string
	// MinQuantity is the winning row's from-quantity with three decimals, ""
	// for the list price.
	MinQuantity string
	// Percent is the percentage taken off the list price, with two decimals,
	// nil when the row is a price.
	Percent *string
	// Lower is the lowest price of the other tiers when it is lower than Net
	// (PU10), nil otherwise.
	Lower *LowerPrice
	// Skipped is PriceSkippedVATRateUnknown, or "".
	Skipped string
}

// LowerPrice is a price of a less specific tier that is lower than the one
// that applies.
type LowerPrice struct {
	Net      string
	Tier     string
	ListID   *int32
	ListName string
}

// VariantSearch is SearchVariants' filter (orders design O6). Types are the
// product types answered ("Goods", "Service"), every type when empty; Limit
// is the most variants answered; IncludeInactive also answers variants of
// products that are not active.
type VariantSearch struct {
	Types           []string
	Limit           int
	IncludeInactive bool
}

// ProductCatalog is the one sanctioned way a module reads products' catalog
// data: an in-process port over variants and their pricing, so a
// module can name a variant on a billing line and price it, without either
// importing the products package (barred by depguard) or reading its
// PostgreSQL schema (barred by internal/db/schema_test.go). Whichever
// enabled module owns catalog data implements it; Compose wires that
// implementation into every module's Deps before any Mount runs (see
// Module.Products). It is nil when no enabled module provides one (products
// disabled).
//
// A missing row is (nil, nil) from Variant, or simply absent from Variants'
// result — never an error. A caller tells "does not exist" from "the lookup
// failed" by checking err, never by treating a nil result or a shorter
// slice as failure. The same holds for ListPrice: a variant with no price in
// currency at the given moment is (nil, nil), not an error.
//
// Every method but LockVariants runs on the pool and is called before the
// caller opens a transaction (module-boundaries rule 8's discipline).
// LockVariants is the one locking read run inside the caller's transaction
// (inventory design I22): it takes FOR SHARE on the variants and their
// products, so a posting's view of a variant — that it exists, is goods and
// is not discontinued — holds until the posting commits, and a variant's
// delete or a product's change to Service waits for it. The lock order is
// Products' rows first, then the caller's, everywhere; the provider never
// calls back into the caller.
type ProductCatalog interface {
	// Variant looks up a variant by ID. It returns (nil, nil) if id does
	// not exist.
	Variant(ctx context.Context, id int32) (*VariantEntry, error)
	// Variants looks up variants by ID. An id that does not exist is simply
	// absent from the result, not an error.
	Variants(ctx context.Context, ids []int32) ([]VariantEntry, error)
	// ListPrice is the variant's effective price in currency at the given
	// moment, nil when it has none.
	ListPrice(ctx context.Context, variantID int32, currency string, at time.Time) (*Money, error)
	// ResolvePrices prices a document's lines from the price lists and the list
	// price, by the one order of the pricing and units design (PU9): the
	// customer's lists, its group's, everyone's, the list price; within a tier
	// the lowest. It answers one ResolvedPrice per line, in the request's order,
	// in a fixed number of queries whatever the number of lines. A variant that
	// does not exist, or has no price in the currency, is a ResolvedPrice
	// without Net, never an error; a quantity or a rate that is no decimal, or
	// is below zero, is an error. Like the rest of the catalog it checks no
	// permission: who may see what a customer pays is the caller's to decide.
	ResolvePrices(ctx context.Context, req PriceRequest) ([]ResolvedPrice, error)
	// VariantsOfProduct is every variant of the product in the catalog's
	// order, empty when the product does not exist.
	VariantsOfProduct(ctx context.Context, productID int32) ([]VariantEntry, error)
	// LookupCode answers every variant whose SKU equals code, ignoring case,
	// or whose barcode equals it exactly — and, from Inventory's delivery B,
	// every packaging whose barcode does. None is an empty slice, not an
	// error.
	LookupCode(ctx context.Context, code string) ([]CodeMatch, error)
	// LookupSKUs is LookupCode's SKU half for many codes at once: for each
	// sku, keyed exactly as the caller wrote it, every variant whose SKU
	// equals it ignoring case, by id. An sku no variant has — or a blank
	// one — is absent from the map, not an error. Barcodes are not matched.
	LookupSKUs(ctx context.Context, skus []string) (map[string][]VariantEntry, error)
	// SearchVariants answers at most s.Limit variants of products of s.Types
	// (every type when empty) whose SKU, product name or barcode contains q,
	// ignoring case, by SKU — only of active products unless
	// s.IncludeInactive.
	SearchVariants(ctx context.Context, q string, s VariantSearch) ([]VariantEntry, error)
	// LockVariants takes FOR SHARE on the variants' rows and their products'
	// rows, in variant id order, inside tx, and answers the entries. An id
	// that does not exist is absent from the answer. It never begins, commits
	// or rolls back tx.
	LockVariants(ctx context.Context, tx pgx.Tx, ids []int32) ([]VariantEntry, error)
	// ProductImages is the product's images marked for use ("communications"
	// or "marketing"), in their order; empty when it has none, or the
	// product does not exist (messenger design N15). Like the rest of the
	// catalog it checks no user permission: the caller's own picker does.
	ProductImages(ctx context.Context, productID int32, use string) ([]ProductImage, error)
	// OpenProductImage streams an image's bytes with its description. It
	// answers (nil, ProductImage{}, nil) when the image is gone, the way a
	// missing variant is (nil, nil); the caller closes the stream.
	OpenProductImage(ctx context.Context, imageID int32) (io.ReadCloser, ProductImage, error)
}
