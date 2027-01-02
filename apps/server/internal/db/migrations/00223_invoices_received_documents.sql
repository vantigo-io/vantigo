-- +goose Up
-- Notices of received documents (incoming EHF design E1, E4): what the access
-- point's event queue carries that is not about a submission of ours. The
-- invoices-ehf-events worker writes a row and commits it before it
-- acknowledges the event, which deletes the event at the provider, so from
-- then on the row is the only copy.
--
-- kind is received for a notice of a received document and other for an event
-- the adapter does not recognise. provider_ref is the document the notice
-- names, NULL when it names none. event_id is the queue entry's own id, and
-- the same entry read again is the row already there. Two entries naming one
-- document are two rows: they may say different things, and each is the only
-- copy, so a reader looks a document up by provider_ref and may find several.
-- legal_entity_id is the legal entity the installation was set up with when
-- it read the event, not one the event names. raw_notice is the provider's
-- answer byte for byte: bytea, and no length or form asked of it, because an
-- event the table refused would hold up every event behind it.
CREATE TABLE invoices.received_documents (
    id              bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    provider        varchar(20) NOT NULL,
    event_id        text        NOT NULL,
    kind            varchar(10) NOT NULL,
    provider_ref    text,
    legal_entity_id bigint      NOT NULL,
    received_at     timestamptz NOT NULL,
    raw_notice      bytea       NOT NULL,
    CONSTRAINT ck_received_documents_kind CHECK (kind IN ('received', 'other')),
    CONSTRAINT ux_received_documents_event UNIQUE (provider, event_id)
);
CREATE INDEX ix_received_documents_ref ON invoices.received_documents (provider, provider_ref);

-- +goose Down
DROP TABLE invoices.received_documents;
