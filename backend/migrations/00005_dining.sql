-- +goose Up
CREATE TABLE restaurant_tables (
    id UUID PRIMARY KEY,
    number TEXT NOT NULL CHECK (char_length(number) BETWEEN 1 AND 64 AND number=btrim(number) AND number !~ '[[:cntrl:]]'),
    active BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX restaurant_tables_number_unique ON restaurant_tables (lower(number));
CREATE INDEX restaurant_tables_active_number_idx ON restaurant_tables (active, lower(number) COLLATE "C", id);

CREATE TABLE dining_sessions (
    id UUID PRIMARY KEY,
    table_id UUID NOT NULL REFERENCES restaurant_tables(id) ON DELETE RESTRICT,
    status TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open','closed')),
    opened_by UUID NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    opened_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    closed_at TIMESTAMPTZ,
    CONSTRAINT dining_sessions_closed_timestamp CHECK (
        (status='open' AND closed_at IS NULL)
        OR (status='closed' AND closed_at IS NOT NULL AND closed_at>=opened_at)
    )
);
CREATE UNIQUE INDEX dining_sessions_one_open_per_table ON dining_sessions (table_id) WHERE status='open';
CREATE INDEX dining_sessions_table_history_idx ON dining_sessions (table_id,opened_at,id);
CREATE INDEX dining_sessions_opened_by_idx ON dining_sessions (opened_by,opened_at,id);

-- +goose StatementBegin
CREATE FUNCTION dining_guard_table() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.id IS DISTINCT FROM OLD.id OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
        RAISE EXCEPTION 'table identity is immutable' USING ERRCODE='23514';
    END IF;
    IF (NEW.number IS DISTINCT FROM OLD.number OR NEW.active IS DISTINCT FROM OLD.active)
        AND EXISTS (SELECT 1 FROM dining_sessions WHERE table_id=OLD.id AND status='open') THEN
        RAISE EXCEPTION 'occupied table cannot be edited' USING ERRCODE='23514';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER restaurant_tables_guard BEFORE UPDATE ON restaurant_tables
    FOR EACH ROW EXECUTE FUNCTION dining_guard_table();

-- +goose StatementBegin
CREATE FUNCTION dining_guard_session() RETURNS trigger LANGUAGE plpgsql AS $$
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
CREATE TRIGGER dining_sessions_guard BEFORE INSERT OR UPDATE ON dining_sessions
    FOR EACH ROW EXECUTE FUNCTION dining_guard_session();

-- +goose StatementBegin
CREATE FUNCTION dining_keep_history() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'dining history cannot be deleted' USING ERRCODE='23514';
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER restaurant_tables_keep_history BEFORE DELETE ON restaurant_tables
    FOR EACH ROW EXECUTE FUNCTION dining_keep_history();
CREATE TRIGGER dining_sessions_keep_history BEFORE DELETE ON dining_sessions
    FOR EACH ROW EXECUTE FUNCTION dining_keep_history();

-- +goose Down
DROP TABLE dining_sessions;
DROP TABLE restaurant_tables;
DROP FUNCTION dining_guard_session();
DROP FUNCTION dining_guard_table();
DROP FUNCTION dining_keep_history();
