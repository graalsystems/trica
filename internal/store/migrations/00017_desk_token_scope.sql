-- +goose Up
-- The token scope of a software agent of the service desk (ADR 0074).
ALTER TABLE api_tokens DROP CONSTRAINT api_tokens_scopes_known,
    ADD CONSTRAINT api_tokens_scopes_known CHECK (scopes <@ ARRAY['read', 'write', 'admin', 'desk']);

-- +goose Down
-- A desk token cannot be kept without its scope, and a row of api_tokens is never deleted:
-- it is revoked and left with no scope at all.
UPDATE api_tokens SET revoked_at = coalesce(revoked_at, now()), scopes = array_remove(scopes, 'desk')
    WHERE 'desk' = ANY (scopes);
ALTER TABLE api_tokens DROP CONSTRAINT api_tokens_scopes_known,
    ADD CONSTRAINT api_tokens_scopes_known CHECK (scopes <@ ARRAY['read', 'write', 'admin']);
