-- +goose Up
-- Old sessions have no access token and must reauthenticate after this upgrade.
UPDATE auth_sessions SET revoked_at = greatest(now(), created_at) WHERE revoked_at IS NULL;

ALTER TABLE auth_sessions
    ADD COLUMN access_token_hash BYTEA,
    ADD COLUMN access_expires_at TIMESTAMPTZ,
    ADD CONSTRAINT auth_sessions_access_pair CHECK (
        (access_token_hash IS NULL AND access_expires_at IS NULL)
        OR (access_token_hash IS NOT NULL AND octet_length(access_token_hash) = 32
            AND access_expires_at IS NOT NULL AND access_expires_at > created_at
            AND access_expires_at <= expires_at)
    );
CREATE UNIQUE INDEX auth_sessions_access_hash_unique ON auth_sessions (access_token_hash)
    WHERE access_token_hash IS NOT NULL;

-- +goose Down
-- Revocation is intentionally not undone when rolling back.
ALTER TABLE auth_sessions DROP CONSTRAINT auth_sessions_access_pair,
    DROP COLUMN access_token_hash, DROP COLUMN access_expires_at;
