-- +goose Up
-- Guests change tables: an open session may move to another active table. The unique index still
-- allows one open session per table, and closed sessions keep theirs.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION dining_guard_session() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE enabled BOOLEAN;
BEGIN
    IF TG_OP='INSERT' THEN
        -- The parent lock also serializes direct SQL inserts with table edits.
        SELECT active INTO enabled FROM restaurant_tables WHERE id=NEW.table_id FOR UPDATE;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'table not found' USING ERRCODE='23503';
        END IF;
        IF NOT enabled OR NEW.status<>'open' OR NEW.closed_at IS NOT NULL THEN
            RAISE EXCEPTION 'session must open on an active table' USING ERRCODE='23514';
        END IF;
    ELSE
        IF NEW.id IS DISTINCT FROM OLD.id OR NEW.opened_by IS DISTINCT FROM OLD.opened_by OR NEW.opened_at IS DISTINCT FROM OLD.opened_at THEN
            RAISE EXCEPTION 'session identity is immutable' USING ERRCODE='23514';
        END IF;
        IF NEW.table_id IS DISTINCT FROM OLD.table_id THEN
            SELECT active INTO enabled FROM restaurant_tables WHERE id=NEW.table_id FOR UPDATE;
            IF NOT FOUND THEN
                RAISE EXCEPTION 'table not found' USING ERRCODE='23503';
            END IF;
            IF NOT enabled OR OLD.status<>'open' OR NEW.status<>'open' THEN
                RAISE EXCEPTION 'only an open session can move, and only to an active table' USING ERRCODE='23514';
            END IF;
        END IF;
        IF OLD.status='closed' AND (NEW.status IS DISTINCT FROM OLD.status OR NEW.closed_at IS DISTINCT FROM OLD.closed_at) THEN
            RAISE EXCEPTION 'closed session cannot be reopened or retimed' USING ERRCODE='23514';
        END IF;
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION dining_guard_session() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE enabled BOOLEAN;
BEGIN
    IF TG_OP='INSERT' THEN
        -- The parent lock also serializes direct SQL inserts with table edits.
        SELECT active INTO enabled FROM restaurant_tables WHERE id=NEW.table_id FOR UPDATE;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'table not found' USING ERRCODE='23503';
        END IF;
        IF NOT enabled OR NEW.status<>'open' OR NEW.closed_at IS NOT NULL THEN
            RAISE EXCEPTION 'session must open on an active table' USING ERRCODE='23514';
        END IF;
    ELSE
        IF NEW.id IS DISTINCT FROM OLD.id OR NEW.table_id IS DISTINCT FROM OLD.table_id
            OR NEW.opened_by IS DISTINCT FROM OLD.opened_by OR NEW.opened_at IS DISTINCT FROM OLD.opened_at THEN
            RAISE EXCEPTION 'session identity is immutable' USING ERRCODE='23514';
        END IF;
        IF OLD.status='closed' AND (NEW.status IS DISTINCT FROM OLD.status OR NEW.closed_at IS DISTINCT FROM OLD.closed_at) THEN
            RAISE EXCEPTION 'closed session cannot be reopened or retimed' USING ERRCODE='23514';
        END IF;
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
