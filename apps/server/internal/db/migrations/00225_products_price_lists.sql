-- +goose Up
-- Price lists (pricing and units design PU2-PU7, section 9,
-- docs/superpowers/specs/2027-01-01-products-pricing-units-design.md): prices
-- for everyone, for customer groups or for customers, by quantity and period.
-- They are new tables, and products.product_prices is untouched (PU3): the
-- previous release's binary, still running during an upgrade, would read a
-- group's or a quantity row there as everybody's price.

-- One list. The currency and the VAT mode are fixed once it has rows and the
-- audience at creation, by the module. revision advances with the list's own
-- fields and its audience, never with a row, which has its own.
CREATE TABLE products.price_lists (
    id                 integer      GENERATED ALWAYS AS IDENTITY (START WITH 1001) PRIMARY KEY,
    name               varchar(100) NOT NULL,
    currency           char(3)      NOT NULL,
    audience           varchar(10)  NOT NULL,
    prices_include_vat boolean      NOT NULL DEFAULT false,
    archived_at        timestamptz,
    revision           integer      NOT NULL DEFAULT 1,
    created_at         timestamptz  NOT NULL,
    created_by         uuid         NOT NULL,
    updated_at         timestamptz  NOT NULL,
    updated_by         uuid         NOT NULL,
    CONSTRAINT ck_price_lists_audience CHECK (audience IN ('everyone', 'selected')),
    CONSTRAINT ck_price_lists_currency CHECK (currency ~ '^[A-Z]{3}$')
);
-- A name is taken among the lists not archived only.
CREATE UNIQUE INDEX ux_price_lists_name ON products.price_lists (lower(name)) WHERE archived_at IS NULL;

-- Whom a selected list is for. The ids are Customers', with no foreign key: no
-- module references another's schema (internal/db/schema_test.go).
CREATE TABLE products.price_list_groups (
    price_list_id integer NOT NULL REFERENCES products.price_lists (id) ON DELETE CASCADE,
    group_id      uuid    NOT NULL,
    PRIMARY KEY (price_list_id, group_id)
);
CREATE INDEX ix_price_list_groups_group ON products.price_list_groups (group_id);

CREATE TABLE products.price_list_customers (
    price_list_id integer NOT NULL REFERENCES products.price_lists (id) ON DELETE CASCADE,
    customer_id   integer NOT NULL,
    PRIMARY KEY (price_list_id, customer_id)
);
CREATE INDEX ix_price_list_customers_customer ON products.price_list_customers (customer_id);

-- The customers merged away since this table came, each with the one it was
-- merged into. A merge writes its row here in its own transaction, and a write
-- that adds customers to a list reads it in its own: the customer directory is
-- asked before that transaction opens, so it cannot tell of a merge that
-- commits in between.
CREATE TABLE products.price_list_merged_customers (
    customer_id integer PRIMARY KEY,
    merged_into integer NOT NULL
);

-- One price or percentage. valid_from and valid_to are business calendar days,
-- both inclusive (PU6). A list is deleted only when it is empty, so the key to
-- it refuses. packaging_id is always NULL until a price per packaging exists,
-- and every query of this release reads packaging_id IS NULL: this release's
-- binary must not read the next one's box price as a piece price.
CREATE TABLE products.price_list_rows (
    id            integer       GENERATED ALWAYS AS IDENTITY (START WITH 1001) PRIMARY KEY,
    price_list_id integer       NOT NULL REFERENCES products.price_lists (id) ON DELETE RESTRICT,
    target        varchar(10)   NOT NULL,
    variant_id    integer       REFERENCES products.product_variants (id) ON DELETE CASCADE,
    category_id   integer       REFERENCES products.product_categories (id) ON DELETE RESTRICT,
    packaging_id  integer       REFERENCES products.variant_packagings (id),
    min_quantity  numeric(14,3) NOT NULL DEFAULT 0,
    amount        numeric(18,4),
    percent       numeric(5,2),
    valid_from    date,
    valid_to      date,
    revision      integer       NOT NULL DEFAULT 1,
    updated_at    timestamptz   NOT NULL,
    updated_by    uuid          NOT NULL,
    CONSTRAINT ck_price_list_rows_target CHECK (
        (target = 'variant' AND variant_id IS NOT NULL AND category_id IS NULL) OR
        (target = 'category' AND category_id IS NOT NULL AND variant_id IS NULL) OR
        (target = 'all' AND variant_id IS NULL AND category_id IS NULL)),
    CONSTRAINT ck_price_list_rows_value CHECK (num_nonnulls(amount, percent) = 1),
    CONSTRAINT ck_price_list_rows_amount CHECK (amount IS NULL OR (amount >= 0 AND target = 'variant')),
    CONSTRAINT ck_price_list_rows_percent CHECK (percent IS NULL OR percent BETWEEN 0 AND 100),
    CONSTRAINT ck_price_list_rows_packaging CHECK (packaging_id IS NULL OR amount IS NOT NULL),
    CONSTRAINT ck_price_list_rows_min_quantity CHECK (min_quantity >= 0),
    CONSTRAINT ck_price_list_rows_period CHECK (valid_from <= valid_to)
);
CREATE INDEX ix_price_list_rows_list ON products.price_list_rows (price_list_id, id);
CREATE INDEX ix_price_list_rows_variant ON products.price_list_rows (variant_id, price_list_id);
CREATE INDEX ix_price_list_rows_category ON products.price_list_rows (category_id, price_list_id);
-- The rows of the whole catalog, which every price looks for in every list that
-- applies: without it the resolver would read those lists whole.
CREATE INDEX ix_price_list_rows_all ON products.price_list_rows (price_list_id) WHERE target = 'all';
CREATE INDEX ix_price_list_rows_packaging ON products.price_list_rows (packaging_id) WHERE packaging_id IS NOT NULL;

-- +goose Down
DROP TABLE products.price_list_rows;
DROP TABLE products.price_list_merged_customers;
DROP TABLE products.price_list_customers;
DROP TABLE products.price_list_groups;
DROP TABLE products.price_lists;
