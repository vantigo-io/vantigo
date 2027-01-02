-- name: KeepReceivedDocument :execrows
-- KeepReceivedDocument stores one event of the access point's queue. The same
-- entry read again adds nothing; another entry naming the same document is a
-- row of its own.
INSERT INTO invoices.received_documents (provider, event_id, kind, provider_ref, legal_entity_id, received_at, raw_notice)
VALUES (@provider, @event_id, @kind, sqlc.narg(provider_ref), @legal_entity_id, @received_at, @raw_notice)
ON CONFLICT (provider, event_id) DO NOTHING;

-- name: CountReceivedDocuments :one
-- CountReceivedDocuments is how many events are kept, not how many documents they name, for GET /meta.
SELECT count(*) FROM invoices.received_documents;
