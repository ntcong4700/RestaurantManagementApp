-- +goose Up
-- What the guest asked for, for example "no coriander". Like the rest of the line it never changes later.
ALTER TABLE order_items ADD COLUMN note TEXT
    CHECK (char_length(note) BETWEEN 1 AND 200 AND note=btrim(note) AND note !~ '[[:cntrl:]]');
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION order_guard_item() RETURNS trigger LANGUAGE plpgsql AS $$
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
        -- An item with sizes is ordered as "Name (Size)" at the price of that size.
        IF ROW(NEW.menu_number_snapshot,NEW.currency) IS DISTINCT FROM ROW(item.menu_number,item.currency)
            OR NEW.cancelled_qty<>0 OR NOT (CASE WHEN item.sizes='[]'::jsonb
                THEN NEW.name_snapshot=item.name AND NEW.unit_price_cents=item.price_cents
                ELSE EXISTS (SELECT 1 FROM jsonb_array_elements(item.sizes) s
                    WHERE NEW.name_snapshot=item.name||' ('||(s->>'name')||')'
                    AND NEW.unit_price_cents=(s->>'price_cents')::bigint) END) THEN
            RAISE EXCEPTION 'invalid initial snapshot' USING ERRCODE='23514';
        END IF;
    ELSE
        IF ROW(NEW.id,NEW.session_id,NEW.menu_item_id,NEW.menu_number_snapshot,NEW.name_snapshot,
            NEW.unit_price_cents,NEW.currency,NEW.ordered_qty,NEW.note,NEW.created_by,NEW.created_at)
            IS DISTINCT FROM ROW(OLD.id,OLD.session_id,OLD.menu_item_id,OLD.menu_number_snapshot,OLD.name_snapshot,
            OLD.unit_price_cents,OLD.currency,OLD.ordered_qty,OLD.note,OLD.created_by,OLD.created_at) THEN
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

-- +goose Down
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION order_guard_item() RETURNS trigger LANGUAGE plpgsql AS $$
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
        -- An item with sizes is ordered as "Name (Size)" at the price of that size.
        IF ROW(NEW.menu_number_snapshot,NEW.currency) IS DISTINCT FROM ROW(item.menu_number,item.currency)
            OR NEW.cancelled_qty<>0 OR NOT (CASE WHEN item.sizes='[]'::jsonb
                THEN NEW.name_snapshot=item.name AND NEW.unit_price_cents=item.price_cents
                ELSE EXISTS (SELECT 1 FROM jsonb_array_elements(item.sizes) s
                    WHERE NEW.name_snapshot=item.name||' ('||(s->>'name')||')'
                    AND NEW.unit_price_cents=(s->>'price_cents')::bigint) END) THEN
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
ALTER TABLE order_items DROP COLUMN note;
