-- +goose Up
CREATE TABLE order_items (
    id UUID PRIMARY KEY,
    session_id UUID NOT NULL REFERENCES dining_sessions(id) ON DELETE RESTRICT,
    menu_item_id UUID NOT NULL REFERENCES menu_items(id) ON DELETE RESTRICT,
    menu_number_snapshot VARCHAR(12) NOT NULL CHECK (menu_number_snapshot ~ '^[A-Z0-9]{1,12}$'),
    name_snapshot TEXT NOT NULL CHECK (char_length(name_snapshot) BETWEEN 1 AND 120),
    unit_price_cents BIGINT NOT NULL CHECK (unit_price_cents>=0),
    currency TEXT NOT NULL CHECK (currency='EUR'),
    ordered_qty BIGINT NOT NULL CHECK (ordered_qty BETWEEN 1 AND 1000000),
    cancelled_qty BIGINT NOT NULL DEFAULT 0 CHECK (cancelled_qty>=0 AND cancelled_qty<=ordered_qty),
    created_by UUID NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (ordered_qty::numeric*unit_price_cents<=9223372036854775807)
);
CREATE INDEX order_items_session_idx ON order_items (session_id,created_at,id);
CREATE INDEX order_items_menu_idx ON order_items (menu_item_id);

CREATE TABLE order_item_cancellations (
    id UUID PRIMARY KEY,
    order_item_id UUID NOT NULL REFERENCES order_items(id) ON DELETE RESTRICT,
    quantity BIGINT NOT NULL CHECK (quantity BETWEEN 1 AND 1000000),
    reason TEXT NOT NULL CHECK (char_length(reason) BETWEEN 1 AND 500 AND reason=btrim(reason) AND reason !~ '[[:cntrl:]]'),
    cancelled_by UUID NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX order_item_cancellations_item_idx ON order_item_cancellations (order_item_id,created_at,id);

-- Settlement read-side foundation. No payment API is exposed in this phase.
-- All payment rows are successful manual records, committed with allocations.
CREATE TABLE payments (
    id UUID PRIMARY KEY,
    session_id UUID NOT NULL REFERENCES dining_sessions(id) ON DELETE RESTRICT,
    collected_by UUID NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    method TEXT NOT NULL CHECK (method IN ('cash','card')),
    amount_cents BIGINT NOT NULL CHECK (amount_cents>=0),
    currency TEXT NOT NULL DEFAULT 'EUR' CHECK (currency='EUR'),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX payments_session_idx ON payments (session_id,created_at,id);
CREATE INDEX payments_collector_idx ON payments (collected_by,created_at,id);
CREATE TABLE payment_allocations (
    id UUID PRIMARY KEY,
    payment_id UUID NOT NULL REFERENCES payments(id) ON DELETE RESTRICT,
    order_item_id UUID NOT NULL REFERENCES order_items(id) ON DELETE RESTRICT,
    quantity BIGINT NOT NULL CHECK (quantity>0),
    unit_price_cents BIGINT NOT NULL CHECK (unit_price_cents>=0),
    amount_cents BIGINT NOT NULL CHECK (amount_cents>=0),
    CHECK (amount_cents::numeric=quantity::numeric*unit_price_cents),
    UNIQUE (payment_id,order_item_id)
);
CREATE INDEX payment_allocations_item_idx ON payment_allocations (order_item_id);

-- +goose StatementBegin
CREATE FUNCTION order_guard_item() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE state TEXT; item menu_items%ROWTYPE; category_active BOOLEAN; paid NUMERIC;
BEGIN
    IF TG_OP='INSERT' THEN
        SELECT status INTO state FROM dining_sessions WHERE id=NEW.session_id FOR UPDATE;
        IF NOT FOUND THEN RAISE EXCEPTION 'session missing' USING ERRCODE='23503'; END IF;
        IF state<>'open' THEN RAISE EXCEPTION 'session closed' USING ERRCODE='23514'; END IF;
        IF (SELECT count(*) FROM order_items WHERE session_id=NEW.session_id)>=1000 THEN
            RAISE EXCEPTION 'order line limit' USING ERRCODE='23514';
        END IF;
        SELECT * INTO item FROM menu_items WHERE id=NEW.menu_item_id FOR SHARE;
        IF NOT FOUND THEN RAISE EXCEPTION 'menu item missing' USING ERRCODE='23503'; END IF;
        SELECT active INTO category_active FROM menu_categories WHERE id=item.category_id FOR SHARE;
        IF NOT item.active OR NOT category_active THEN
            RAISE EXCEPTION 'menu unavailable' USING ERRCODE='23514';
        END IF;
        IF ROW(NEW.menu_number_snapshot,NEW.name_snapshot,NEW.unit_price_cents,NEW.currency)
            IS DISTINCT FROM ROW(item.menu_number,item.name,item.price_cents,item.currency) OR NEW.cancelled_qty<>0 THEN
            RAISE EXCEPTION 'invalid initial snapshot' USING ERRCODE='23514';
        END IF;
    ELSE
        IF ROW(NEW.id,NEW.session_id,NEW.menu_item_id,NEW.menu_number_snapshot,NEW.name_snapshot,
            NEW.unit_price_cents,NEW.currency,NEW.ordered_qty,NEW.created_by,NEW.created_at)
            IS DISTINCT FROM ROW(OLD.id,OLD.session_id,OLD.menu_item_id,OLD.menu_number_snapshot,OLD.name_snapshot,
            OLD.unit_price_cents,OLD.currency,OLD.ordered_qty,OLD.created_by,OLD.created_at) THEN
            RAISE EXCEPTION 'order snapshot immutable' USING ERRCODE='23514';
        END IF;
        SELECT status INTO state FROM dining_sessions WHERE id=NEW.session_id;
        SELECT coalesce(sum(quantity),0) INTO paid FROM payment_allocations WHERE order_item_id=NEW.id;
        IF state<>'open' OR NEW.cancelled_qty<OLD.cancelled_qty OR NEW.cancelled_qty+paid>NEW.ordered_qty THEN
            RAISE EXCEPTION 'invalid cancellation' USING ERRCODE='23514';
        END IF;
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER order_items_guard BEFORE INSERT OR UPDATE ON order_items FOR EACH ROW EXECUTE FUNCTION order_guard_item();

-- +goose StatementBegin
CREATE FUNCTION order_guard_payment() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE state TEXT;
BEGIN
    SELECT status INTO state FROM dining_sessions WHERE id=NEW.session_id FOR UPDATE;
    IF NOT FOUND THEN RAISE EXCEPTION 'session missing' USING ERRCODE='23503'; END IF;
    IF state<>'open' THEN RAISE EXCEPTION 'session closed' USING ERRCODE='23514'; END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER payments_guard BEFORE INSERT ON payments FOR EACH ROW EXECUTE FUNCTION order_guard_payment();

-- +goose StatementBegin
CREATE FUNCTION order_guard_allocation() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE payment payments%ROWTYPE; line order_items%ROWTYPE; state TEXT; paid NUMERIC;
BEGIN
    SELECT * INTO payment FROM payments WHERE id=NEW.payment_id;
    IF NOT FOUND THEN RAISE EXCEPTION 'payment missing' USING ERRCODE='23503'; END IF;
    SELECT status INTO state FROM dining_sessions WHERE id=payment.session_id FOR UPDATE;
    SELECT * INTO line FROM order_items WHERE id=NEW.order_item_id FOR UPDATE;
    IF NOT FOUND THEN RAISE EXCEPTION 'order item missing' USING ERRCODE='23503'; END IF;
    SELECT coalesce(sum(quantity),0) INTO paid FROM payment_allocations WHERE order_item_id=line.id;
    IF state<>'open' OR line.session_id<>payment.session_id OR line.currency<>payment.currency
        OR NEW.unit_price_cents<>line.unit_price_cents OR NEW.quantity+paid+line.cancelled_qty>line.ordered_qty THEN
        RAISE EXCEPTION 'invalid payment allocation' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER payment_allocations_guard BEFORE INSERT ON payment_allocations FOR EACH ROW EXECUTE FUNCTION order_guard_allocation();

-- Validate multi-row records at commit, after both sides have been written.
-- +goose StatementBegin
CREATE FUNCTION order_check_payment_total() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE target_payment UUID; expected BIGINT; actual NUMERIC; entries BIGINT;
BEGIN
    IF TG_TABLE_NAME='payments' THEN target_payment:=NEW.id;
    ELSE target_payment:=NEW.payment_id; END IF;
    SELECT amount_cents INTO expected FROM payments WHERE id=target_payment;
    SELECT count(*),coalesce(sum(amount_cents),0) INTO entries,actual
        FROM payment_allocations a WHERE a.payment_id=target_payment;
    IF entries=0 OR expected<>actual THEN
        RAISE EXCEPTION 'payment total does not match allocations' USING ERRCODE='23514';
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd
CREATE CONSTRAINT TRIGGER payments_check_total AFTER INSERT ON payments
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION order_check_payment_total();
CREATE CONSTRAINT TRIGGER allocations_check_total AFTER INSERT ON payment_allocations
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION order_check_payment_total();

-- +goose StatementBegin
CREATE FUNCTION order_check_cancellation_total() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE item_id UUID; expected BIGINT; actual NUMERIC;
BEGIN
    IF TG_TABLE_NAME='order_items' THEN item_id:=NEW.id;
    ELSE item_id:=NEW.order_item_id; END IF;
    SELECT cancelled_qty INTO expected FROM order_items WHERE id=item_id;
    SELECT coalesce(sum(quantity),0) INTO actual FROM order_item_cancellations WHERE order_item_id=item_id;
    IF expected<>actual THEN
        RAISE EXCEPTION 'cancellation total does not match events' USING ERRCODE='23514';
    END IF;
    RETURN NULL;
END;
$$;
-- +goose StatementEnd
CREATE CONSTRAINT TRIGGER items_check_cancellations AFTER INSERT OR UPDATE ON order_items
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION order_check_cancellation_total();
CREATE CONSTRAINT TRIGGER cancellations_check_total AFTER INSERT ON order_item_cancellations
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION order_check_cancellation_total();

-- +goose StatementBegin
CREATE FUNCTION order_guard_close() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.status='open' AND NEW.status='closed' AND EXISTS (
        SELECT 1 FROM order_items o WHERE o.session_id=NEW.id
        AND o.ordered_qty-o.cancelled_qty<>(SELECT coalesce(sum(quantity),0) FROM payment_allocations WHERE order_item_id=o.id)
    ) THEN RAISE EXCEPTION 'unsettled order' USING ERRCODE='23514'; END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER dining_sessions_order_close BEFORE UPDATE OF status ON dining_sessions FOR EACH ROW EXECUTE FUNCTION order_guard_close();

-- +goose StatementBegin
CREATE FUNCTION order_keep_record() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'order/ledger history immutable' USING ERRCODE='23514';
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER order_items_keep_history BEFORE DELETE ON order_items FOR EACH ROW EXECUTE FUNCTION order_keep_record();
CREATE TRIGGER cancellations_keep_history BEFORE UPDATE OR DELETE ON order_item_cancellations FOR EACH ROW EXECUTE FUNCTION order_keep_record();
CREATE TRIGGER payments_keep_history BEFORE UPDATE OR DELETE ON payments FOR EACH ROW EXECUTE FUNCTION order_keep_record();
CREATE TRIGGER allocations_keep_history BEFORE UPDATE OR DELETE ON payment_allocations FOR EACH ROW EXECUTE FUNCTION order_keep_record();

-- +goose Down
DROP TRIGGER dining_sessions_order_close ON dining_sessions;
DROP TRIGGER order_items_guard ON order_items;
DROP TRIGGER payment_allocations_guard ON payment_allocations;
DROP TRIGGER payments_guard ON payments;
DROP FUNCTION order_guard_item();
DROP FUNCTION order_guard_allocation();
DROP FUNCTION order_guard_payment();
DROP FUNCTION order_guard_close();
DROP TABLE payment_allocations;
DROP TABLE payments;
DROP TABLE order_item_cancellations;
DROP TABLE order_items;
DROP FUNCTION order_check_payment_total();
DROP FUNCTION order_check_cancellation_total();
DROP FUNCTION order_keep_record();
