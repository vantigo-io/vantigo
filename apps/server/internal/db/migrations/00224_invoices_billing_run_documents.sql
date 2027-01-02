-- +goose Up
-- What a billing run of orders takes (scheduled billing design SB6,
-- docs/superpowers/specs/2027-01-01-invoices-scheduled-billing-design.md):
-- orders, subscriptions or, as every run so far, both. A run of consumption
-- has none.
--
-- The column is nullable and has no default: until the last process of the
-- previous release has stopped, it makes runs without naming the column, and
-- such a run of orders takes both. Every reader takes NULL on a run of orders
-- as 'all'. That documents is NULL exactly for consumption is therefore the
-- module's to hold, until a contract migration of a later release can.
ALTER TABLE invoices.billing_runs
    ADD COLUMN documents varchar(13),
    ADD CONSTRAINT ck_billing_runs_documents CHECK (
        documents IN ('all', 'orders', 'subscriptions'));

UPDATE invoices.billing_runs SET documents = 'all' WHERE source = 'orders';

-- +goose Down
ALTER TABLE invoices.billing_runs
    DROP CONSTRAINT ck_billing_runs_documents,
    DROP COLUMN documents;
