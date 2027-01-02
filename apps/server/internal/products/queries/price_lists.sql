-- The price lists (pricing and units design section 9): the lists, whom they
-- are for and their rows, then the resolver's reads and the customer holder's.

-- name: LockPriceListCreation :exec
-- LockPriceListCreation takes the transaction-scoped advisory lock under which
-- the number of lists is counted and a list is created.
SELECT pg_advisory_xact_lock(hashtext('products:price-lists'));

-- name: CountAllPriceLists :one
SELECT count(*) FROM products.price_lists;

-- name: InsertPriceList :one
INSERT INTO products.price_lists (name, currency, audience, prices_include_vat, created_at, created_by, updated_at, updated_by)
VALUES (@name, @currency, @audience, @prices_include_vat, @now::timestamptz, @by::uuid, @now::timestamptz, @by::uuid)
RETURNING *;

-- name: GetPriceList :one
SELECT * FROM products.price_lists WHERE id = @id;

-- name: LockPriceList :one
-- LockPriceList takes the list's row, on which every write of a list, its
-- audience and its rows serialises (PU7).
SELECT * FROM products.price_lists WHERE id = @id FOR UPDATE;

-- name: UpdatePriceList :one
UPDATE products.price_lists
SET name = @name, currency = @currency, prices_include_vat = @prices_include_vat,
    revision = revision + 1, updated_at = @now::timestamptz, updated_by = @by::uuid
WHERE id = @id
RETURNING *;

-- name: SetPriceListArchived :one
UPDATE products.price_lists
SET archived_at = sqlc.narg(archived_at)::timestamptz,
    revision = revision + 1, updated_at = @now::timestamptz, updated_by = @by::uuid
WHERE id = @id
RETURNING *;

-- name: TouchPriceList :one
-- TouchPriceList advances the list's revision when its audience was replaced.
UPDATE products.price_lists
SET revision = revision + 1, updated_at = @now::timestamptz, updated_by = @by::uuid
WHERE id = @id
RETURNING *;

-- name: DeletePriceList :exec
DELETE FROM products.price_lists WHERE id = @id;

-- name: CountPriceListRows :one
SELECT count(*) FROM products.price_list_rows WHERE price_list_id = @price_list_id;

-- name: CountPriceLists :one
SELECT count(*)
FROM products.price_lists l
WHERE (sqlc.narg(archived)::boolean IS NULL OR (l.archived_at IS NOT NULL) = sqlc.narg(archived)::boolean)
  AND (sqlc.narg(currency)::text IS NULL OR l.currency = sqlc.narg(currency)::text)
  AND (sqlc.narg(audience)::text IS NULL OR l.audience = sqlc.narg(audience)::text)
  AND (sqlc.narg(search_pattern)::text IS NULL OR l.name ILIKE sqlc.narg(search_pattern)::text);

-- name: ListPriceLists :many
SELECT sqlc.embed(l)
FROM products.price_lists l
WHERE (sqlc.narg(archived)::boolean IS NULL OR (l.archived_at IS NOT NULL) = sqlc.narg(archived)::boolean)
  AND (sqlc.narg(currency)::text IS NULL OR l.currency = sqlc.narg(currency)::text)
  AND (sqlc.narg(audience)::text IS NULL OR l.audience = sqlc.narg(audience)::text)
  AND (sqlc.narg(search_pattern)::text IS NULL OR l.name ILIKE sqlc.narg(search_pattern)::text)
ORDER BY lower(l.name), l.id
LIMIT @page_size::int OFFSET @row_offset::bigint;

-- name: PriceListCounts :many
-- PriceListCounts is how many rows, groups and customers each list has.
SELECT l.id,
       (SELECT count(*) FROM products.price_list_rows r WHERE r.price_list_id = l.id) AS row_count,
       (SELECT count(*) FROM products.price_list_groups g WHERE g.price_list_id = l.id) AS group_count,
       (SELECT count(*) FROM products.price_list_customers c WHERE c.price_list_id = l.id) AS customer_count
FROM products.price_lists l
WHERE l.id = ANY(@ids::int[]);

-- name: PriceListGroupIDs :many
SELECT group_id FROM products.price_list_groups WHERE price_list_id = @price_list_id ORDER BY group_id;

-- name: PriceListCustomerIDs :many
SELECT customer_id FROM products.price_list_customers WHERE price_list_id = @price_list_id ORDER BY customer_id;

-- name: DeletePriceListGroups :exec
DELETE FROM products.price_list_groups WHERE price_list_id = @price_list_id;

-- name: InsertPriceListGroups :exec
INSERT INTO products.price_list_groups (price_list_id, group_id)
SELECT @price_list_id::int, unnest(@group_ids::uuid[]);

-- name: DeletePriceListCustomers :exec
DELETE FROM products.price_list_customers WHERE price_list_id = @price_list_id;

-- name: InsertPriceListCustomers :exec
INSERT INTO products.price_list_customers (price_list_id, customer_id)
SELECT @price_list_id::int, unnest(@customer_ids::int[]);

-- name: PriceListRowOverlaps :one
-- PriceListRowOverlaps says whether another row of the same step — list,
-- target, no packaging and from-quantity — is undated when the candidate is
-- undated, or dated with a shared day when it is dated (PU7). Both bounds are
-- inclusive, and an open one is without end.
SELECT EXISTS (
    SELECT 1
    FROM products.price_list_rows r
    WHERE r.price_list_id = @price_list_id
      AND r.target = @target
      AND r.variant_id IS NOT DISTINCT FROM sqlc.narg(variant_id)::int
      AND r.category_id IS NOT DISTINCT FROM sqlc.narg(category_id)::int
      AND r.packaging_id IS NULL
      AND r.min_quantity = @min_quantity
      AND r.id <> @except_id
      AND (r.valid_from IS NOT NULL OR r.valid_to IS NOT NULL) = (sqlc.narg(valid_from)::date IS NOT NULL OR sqlc.narg(valid_to)::date IS NOT NULL)
      AND COALESCE(r.valid_from, '-infinity'::date) <= COALESCE(sqlc.narg(valid_to)::date, 'infinity'::date)
      AND COALESCE(sqlc.narg(valid_from)::date, '-infinity'::date) <= COALESCE(r.valid_to, 'infinity'::date)
);

-- name: InsertPriceListRow :one
INSERT INTO products.price_list_rows (
    price_list_id, target, variant_id, category_id, min_quantity, amount, percent, valid_from, valid_to, updated_at, updated_by
) VALUES (
    @price_list_id, @target, @variant_id, @category_id, @min_quantity, @amount, @percent, @valid_from, @valid_to, @now::timestamptz, @by::uuid
)
RETURNING id;

-- name: GetPriceListRow :one
SELECT * FROM products.price_list_rows WHERE id = @id AND price_list_id = @price_list_id AND packaging_id IS NULL;

-- name: UpdatePriceListRow :exec
UPDATE products.price_list_rows
SET min_quantity = @min_quantity, amount = @amount, percent = @percent, valid_from = @valid_from, valid_to = @valid_to,
    revision = revision + 1, updated_at = @now::timestamptz, updated_by = @by::uuid
WHERE id = @id;

-- name: DeletePriceListRow :execrows
DELETE FROM products.price_list_rows WHERE id = @id AND price_list_id = @price_list_id AND packaging_id IS NULL;

-- name: CountPriceListRowsMatching :one
SELECT count(*)
FROM products.price_list_rows r
LEFT JOIN products.product_variants v ON v.id = r.variant_id
LEFT JOIN products.products p ON p.id = v.product_id
LEFT JOIN products.product_categories c ON c.id = r.category_id
WHERE r.price_list_id = @price_list_id
  AND r.packaging_id IS NULL
  AND (sqlc.narg(target)::text IS NULL OR r.target = sqlc.narg(target)::text)
  AND (sqlc.narg(search_pattern)::text IS NULL OR p.name ILIKE sqlc.narg(search_pattern)::text
       OR v.sku ILIKE sqlc.narg(search_pattern)::text OR c.name ILIKE sqlc.narg(search_pattern)::text
       OR v.barcode = sqlc.narg(search_exact)::text);

-- name: ListPriceListRows :many
-- ListPriceListRows is one page of a list's rows: the whole catalog first, then
-- the categories, then the variants by product name and SKU, each by
-- from-quantity and period.
SELECT sqlc.embed(r), v.sku, v.unit, p.id AS product_id, p.name AS product_name, c.name AS category_name
FROM products.price_list_rows r
LEFT JOIN products.product_variants v ON v.id = r.variant_id
LEFT JOIN products.products p ON p.id = v.product_id
LEFT JOIN products.product_categories c ON c.id = r.category_id
WHERE r.price_list_id = @price_list_id
  AND r.packaging_id IS NULL
  AND (sqlc.narg(row_id)::int IS NULL OR r.id = sqlc.narg(row_id)::int)
  AND (sqlc.narg(target)::text IS NULL OR r.target = sqlc.narg(target)::text)
  AND (sqlc.narg(search_pattern)::text IS NULL OR p.name ILIKE sqlc.narg(search_pattern)::text
       OR v.sku ILIKE sqlc.narg(search_pattern)::text OR c.name ILIKE sqlc.narg(search_pattern)::text
       OR v.barcode = sqlc.narg(search_exact)::text)
ORDER BY r.target, c.name, p.name, v.sku, r.category_id, r.variant_id, r.min_quantity, r.valid_from NULLS FIRST, r.id
LIMIT @page_size::int OFFSET @row_offset::bigint;

-- name: ListVariantPriceListRows :many
-- ListVariantPriceListRows is a variant's own rows in the lists that are not
-- archived.
SELECT sqlc.embed(r), sqlc.embed(l), v.sku, v.unit, p.id AS product_id, p.name AS product_name
FROM products.price_list_rows r
JOIN products.price_lists l ON l.id = r.price_list_id
JOIN products.product_variants v ON v.id = r.variant_id
JOIN products.products p ON p.id = v.product_id
WHERE r.variant_id = @variant_id::int
  AND r.packaging_id IS NULL
  AND l.archived_at IS NULL
ORDER BY lower(l.name), l.id, r.min_quantity, r.valid_from NULLS FIRST, r.id;

-- name: CategoryHasPriceListRows :one
SELECT EXISTS (SELECT 1 FROM products.price_list_rows WHERE category_id = @category_id::int);

-- name: ResolverVariants :many
-- ResolverVariants is the category each variant's product is in.
SELECT v.id, p.category_id
FROM products.product_variants v
JOIN products.products p ON p.id = v.product_id
WHERE v.id = ANY(@ids::int[]);

-- name: ResolverLists :many
-- ResolverLists is the lists that apply to a customer and its group (PU9 1,
-- 2): not archived, in the currency, for everyone or naming either, each with
-- the most specific tier it applies at.
SELECT x.id, x.name, x.prices_include_vat, x.tier::text AS tier
FROM (
    SELECT l.id, l.name, l.prices_include_vat,
           CASE
               WHEN l.audience = 'everyone' THEN 'everyone'
               WHEN EXISTS (SELECT 1 FROM products.price_list_customers c
                            WHERE c.price_list_id = l.id AND c.customer_id = sqlc.narg(customer_id)::int) THEN 'customer'
               WHEN EXISTS (SELECT 1 FROM products.price_list_groups g
                            WHERE g.price_list_id = l.id AND g.group_id = sqlc.narg(group_id)::uuid) THEN 'group'
           END AS tier
    FROM products.price_lists l
    WHERE l.archived_at IS NULL AND l.currency = @currency::text
) x
WHERE x.tier IS NOT NULL
ORDER BY x.id;

-- name: ResolverRows :many
-- ResolverRows is every row of the lists that may price one of the variants on
-- a day: the variant's own, those of its category and the categories above, and
-- those of the whole catalog. packaging_id IS NULL keeps a later release's
-- price per packaging out of this one's prices.
SELECT id, price_list_id, target, variant_id, category_id, min_quantity, amount, percent, valid_from, valid_to
FROM products.price_list_rows
WHERE price_list_id = ANY(@list_ids::int[])
  AND packaging_id IS NULL
  AND (target = 'all' OR variant_id = ANY(@variant_ids::int[]) OR category_id = ANY(@category_ids::int[]))
  AND (valid_from IS NULL OR valid_from <= @day::date)
  AND (valid_to IS NULL OR valid_to >= @day::date);

-- name: LockPriceListCustomersShared :exec
-- LockPriceListCustomersShared is the lock a write adding customers to a list
-- holds, against a merge (LockPriceListCustomersForMerge) and not against
-- another such write.
SELECT pg_advisory_xact_lock_shared(hashtext('products:price-list-customers'));

-- name: LockPriceListCustomersForMerge :exec
SELECT pg_advisory_xact_lock(hashtext('products:price-list-customers'));

-- name: RecordMergedCustomer :exec
INSERT INTO products.price_list_merged_customers (customer_id, merged_into)
VALUES (@customer_id, @merged_into)
ON CONFLICT (customer_id) DO UPDATE SET merged_into = EXCLUDED.merged_into;

-- name: MergedCustomers :many
SELECT customer_id, merged_into FROM products.price_list_merged_customers
WHERE customer_id = ANY(@ids::int[])
ORDER BY customer_id;

-- name: LockCustomerPriceLists :many
-- LockCustomerPriceLists locks the lists that name the customer, in id order,
-- as every writer of a list's audience does one at a time.
SELECT l.id
FROM products.price_lists l
WHERE l.id IN (SELECT c.price_list_id FROM products.price_list_customers c WHERE c.customer_id = @customer_id)
ORDER BY l.id
FOR UPDATE;

-- name: RepointPriceListCustomers :exec
-- RepointPriceListCustomers puts the surviving customer on the lists of the
-- absorbed one (PU34); a list that names both keeps the survivor once.
INSERT INTO products.price_list_customers (price_list_id, customer_id)
SELECT c.price_list_id, @into_customer_id::int
FROM products.price_list_customers c
WHERE c.customer_id = @from_customer_id::int
ON CONFLICT DO NOTHING;

-- name: RemoveCustomerFromPriceLists :execrows
DELETE FROM products.price_list_customers WHERE customer_id = @customer_id;

-- name: BumpPriceLists :exec
-- BumpPriceLists advances the revision of lists whose audience another
-- module's transaction changed, so a page opened before it is stale. Nobody
-- edited the list: updated_by stays.
UPDATE products.price_lists
SET revision = revision + 1, updated_at = @now::timestamptz
WHERE id = ANY(@ids::int[]);

-- name: CustomerPriceListsForExport :many
SELECT l.name, l.currency, l.prices_include_vat, l.archived_at
FROM products.price_lists l
JOIN products.price_list_customers c ON c.price_list_id = l.id
WHERE c.customer_id = @customer_id
ORDER BY lower(l.name), l.id;
