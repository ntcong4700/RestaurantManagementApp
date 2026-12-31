-- +goose Up
CREATE TABLE idempotency_keys (
    actor_id UUID NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    endpoint TEXT NOT NULL CHECK (char_length(endpoint) BETWEEN 1 AND 160),
    key TEXT NOT NULL CHECK (key ~ '^[A-Za-z0-9._:-]{1,128}$'),
    request_hash BYTEA NOT NULL CHECK (octet_length(request_hash)=32),
    payment_id UUID UNIQUE REFERENCES payments(id) ON DELETE RESTRICT,
    response_status INTEGER,
    response_body JSONB,
    created_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    expires_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (actor_id,endpoint,key),
    CHECK (expires_at>=created_at+interval '24 hours'),
    CHECK ((payment_id IS NULL AND response_status IS NULL AND response_body IS NULL)
        OR (payment_id IS NOT NULL AND response_status IS NOT NULL AND response_status=201
            AND response_body IS NOT NULL AND jsonb_typeof(response_body)='object'))
);
CREATE INDEX idempotency_keys_expiry_idx ON idempotency_keys (expires_at);

-- An uncommitted reservation may be empty; a committed one must have a receipt.
-- +goose StatementBegin
CREATE FUNCTION payment_check_idempotency() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE record idempotency_keys%ROWTYPE;
BEGIN
    SELECT * INTO record FROM idempotency_keys
        WHERE actor_id=NEW.actor_id AND endpoint=NEW.endpoint AND key=NEW.key;
    IF FOUND AND record.payment_id IS NULL THEN
        RAISE EXCEPTION 'incomplete payment idempotency record' USING ERRCODE='23514';
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd
CREATE CONSTRAINT TRIGGER idempotency_keys_complete AFTER INSERT OR UPDATE ON idempotency_keys
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION payment_check_idempotency();

-- +goose Down
DROP TABLE idempotency_keys;
DROP FUNCTION payment_check_idempotency();
