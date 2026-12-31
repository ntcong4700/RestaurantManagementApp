-- +goose Up
CREATE TABLE refunds (
    id UUID PRIMARY KEY,
    payment_id UUID NOT NULL REFERENCES payments(id) ON DELETE RESTRICT,
    processed_by UUID NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    reason TEXT NOT NULL CHECK (char_length(reason) BETWEEN 1 AND 500 AND reason=btrim(reason) AND reason !~ '[[:cntrl:]]'),
    amount_cents BIGINT NOT NULL CHECK (amount_cents>=0),
    currency TEXT NOT NULL DEFAULT 'EUR' CHECK (currency='EUR'),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX refunds_payment_idx ON refunds (payment_id,created_at,id);
CREATE INDEX refunds_created_idx ON refunds (created_at,payment_id);
CREATE TABLE refund_allocations (
    id UUID PRIMARY KEY,
    refund_id UUID NOT NULL REFERENCES refunds(id) ON DELETE RESTRICT,
    payment_allocation_id UUID NOT NULL REFERENCES payment_allocations(id) ON DELETE RESTRICT,
    quantity BIGINT NOT NULL CHECK (quantity BETWEEN 1 AND 1000000),
    amount_cents BIGINT NOT NULL CHECK (amount_cents>=0),
    UNIQUE (refund_id,payment_allocation_id)
);
CREATE INDEX refund_allocations_payment_idx ON refund_allocations (payment_allocation_id);

-- +goose StatementBegin
CREATE FUNCTION refund_guard_header() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE payment_currency TEXT;
BEGIN
    SELECT currency INTO payment_currency FROM payments WHERE id=NEW.payment_id FOR UPDATE;
    IF NOT FOUND THEN RAISE EXCEPTION 'payment missing' USING ERRCODE='23503'; END IF;
    IF NEW.currency<>payment_currency THEN
        RAISE EXCEPTION 'refund currency mismatch' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER refunds_guard BEFORE INSERT ON refunds FOR EACH ROW EXECUTE FUNCTION refund_guard_header();

-- +goose StatementBegin
CREATE FUNCTION refund_guard_allocation() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE target_payment UUID; line payment_allocations%ROWTYPE; refunded NUMERIC;
BEGIN
    SELECT payment_id INTO target_payment FROM refunds WHERE id=NEW.refund_id;
    IF NOT FOUND THEN RAISE EXCEPTION 'refund missing' USING ERRCODE='23503'; END IF;
    PERFORM id FROM payments WHERE id=target_payment FOR UPDATE;
    SELECT * INTO line FROM payment_allocations WHERE id=NEW.payment_allocation_id FOR UPDATE;
    IF NOT FOUND THEN RAISE EXCEPTION 'payment allocation missing' USING ERRCODE='23503'; END IF;
    SELECT coalesce(sum(quantity),0) INTO refunded FROM refund_allocations WHERE payment_allocation_id=line.id;
    IF line.payment_id<>target_payment OR NEW.quantity+refunded>line.quantity
        OR NEW.amount_cents::numeric<>NEW.quantity::numeric*line.unit_price_cents THEN
        RAISE EXCEPTION 'invalid refund allocation' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER refund_allocations_guard BEFORE INSERT ON refund_allocations FOR EACH ROW EXECUTE FUNCTION refund_guard_allocation();

-- +goose StatementBegin
CREATE FUNCTION refund_check_total() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE target_refund UUID; expected BIGINT; actual NUMERIC; entries BIGINT;
BEGIN
    IF TG_TABLE_NAME='refunds' THEN target_refund:=NEW.id;
    ELSE target_refund:=NEW.refund_id; END IF;
    SELECT amount_cents INTO expected FROM refunds WHERE id=target_refund;
    SELECT count(*),coalesce(sum(amount_cents),0) INTO entries,actual
        FROM refund_allocations WHERE refund_id=target_refund;
    IF entries=0 OR expected<>actual THEN
        RAISE EXCEPTION 'refund total does not match allocations' USING ERRCODE='23514';
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd
CREATE CONSTRAINT TRIGGER refunds_check_total AFTER INSERT ON refunds
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION refund_check_total();
CREATE CONSTRAINT TRIGGER refund_allocations_check_total AFTER INSERT ON refund_allocations
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION refund_check_total();
CREATE TRIGGER refunds_keep_history BEFORE UPDATE OR DELETE ON refunds FOR EACH ROW EXECUTE FUNCTION order_keep_record();
CREATE TRIGGER refund_allocations_keep_history BEFORE UPDATE OR DELETE ON refund_allocations FOR EACH ROW EXECUTE FUNCTION order_keep_record();

ALTER TABLE idempotency_keys ADD COLUMN refund_id UUID UNIQUE REFERENCES refunds(id) ON DELETE RESTRICT;
-- The original table-level receipt CHECK in migration 7 has this generated name.
ALTER TABLE idempotency_keys DROP CONSTRAINT idempotency_keys_check1;
ALTER TABLE idempotency_keys ADD CONSTRAINT idempotency_keys_receipt_check CHECK (
    (payment_id IS NULL AND refund_id IS NULL AND response_status IS NULL AND response_body IS NULL)
    OR (num_nonnulls(payment_id,refund_id)=1 AND response_status IS NOT NULL AND response_status=201
        AND response_body IS NOT NULL AND jsonb_typeof(response_body)='object')
);

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION payment_check_idempotency() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE record idempotency_keys%ROWTYPE;
BEGIN
    SELECT * INTO record FROM idempotency_keys
        WHERE actor_id=NEW.actor_id AND endpoint=NEW.endpoint AND key=NEW.key;
    IF FOUND AND record.payment_id IS NULL AND record.refund_id IS NULL THEN
        RAISE EXCEPTION 'incomplete financial idempotency record' USING ERRCODE='23514';
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd

-- +goose Down
-- Discard only refund cache entries. Payment cache/ledger must survive.
DELETE FROM idempotency_keys WHERE refund_id IS NOT NULL;
ALTER TABLE idempotency_keys DROP CONSTRAINT idempotency_keys_receipt_check;
ALTER TABLE idempotency_keys DROP COLUMN refund_id;
ALTER TABLE idempotency_keys ADD CONSTRAINT idempotency_keys_check1 CHECK (
    (payment_id IS NULL AND response_status IS NULL AND response_body IS NULL)
    OR (payment_id IS NOT NULL AND response_status IS NOT NULL AND response_status=201
        AND response_body IS NOT NULL AND jsonb_typeof(response_body)='object')
);
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION payment_check_idempotency() RETURNS trigger LANGUAGE plpgsql AS $$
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
DROP TRIGGER refunds_guard ON refunds;
DROP TRIGGER refund_allocations_guard ON refund_allocations;
DROP FUNCTION refund_guard_header();
DROP FUNCTION refund_guard_allocation();
DROP TABLE refund_allocations;
DROP TABLE refunds;
DROP FUNCTION refund_check_total();
