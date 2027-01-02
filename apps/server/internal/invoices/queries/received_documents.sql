-- name: KeepReceivedDocument :execrows
-- KeepReceivedDocument stores one event that is not about a submission. A
-- repeat, by the event's id or by the document it names, adds nothing.
INSERT INTO invoices.received_documents (provider, event_id, kind, provider_ref, legal_entity_id, received_at, raw_notice)
VALUES (@provider, @event_id, @kind, sqlc.narg(provider_ref), @legal_entity_id, @received_at, @raw_notice)
ON CONFLICT DO NOTHING;

-- name: CountReceivedDocuments :one
-- CountReceivedDocuments is how many such events are kept, for GET /meta.
SELECT count(*) FROM invoices.received_documents;
