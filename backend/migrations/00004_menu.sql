-- +goose Up
CREATE TABLE menu_categories (
    id UUID PRIMARY KEY,
    name TEXT NOT NULL CHECK (char_length(name) BETWEEN 1 AND 120 AND name = btrim(name) AND name !~ '[[:cntrl:]]'),
    active BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE menu_items (
    id UUID PRIMARY KEY,
    category_id UUID NOT NULL REFERENCES menu_categories(id) ON DELETE RESTRICT,
    menu_number VARCHAR(12) COLLATE "C" NOT NULL
        CHECK (menu_number ~ '^[A-Z0-9]{1,12}$'),
    name TEXT NOT NULL CHECK (char_length(name) BETWEEN 1 AND 120 AND name = btrim(name) AND name !~ '[[:cntrl:]]'),
    price_cents BIGINT NOT NULL CHECK (price_cents >= 0),
    currency TEXT NOT NULL DEFAULT 'EUR' CHECK (currency = 'EUR'),
    active BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT menu_items_menu_number_unique UNIQUE (menu_number)
);

CREATE INDEX menu_categories_active_name_idx ON menu_categories (active, name COLLATE "C", id);
CREATE INDEX menu_items_category_id_idx ON menu_items (category_id);
CREATE INDEX menu_items_active_number_idx ON menu_items (active, menu_number, id);

-- +goose StatementBegin
CREATE FUNCTION menu_keep_number() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.menu_number IS DISTINCT FROM OLD.menu_number THEN
        RAISE EXCEPTION 'menu number is immutable' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER menu_items_keep_number BEFORE UPDATE OF menu_number ON menu_items
    FOR EACH ROW EXECUTE FUNCTION menu_keep_number();

-- +goose StatementBegin
CREATE FUNCTION menu_keep_history() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'deactivate menu resources instead of deleting them' USING ERRCODE = '23514';
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER menu_items_keep_history BEFORE DELETE ON menu_items
    FOR EACH ROW EXECUTE FUNCTION menu_keep_history();
CREATE TRIGGER menu_categories_keep_history BEFORE DELETE ON menu_categories
    FOR EACH ROW EXECUTE FUNCTION menu_keep_history();

-- +goose Down
DROP TABLE menu_items;
DROP TABLE menu_categories;
DROP FUNCTION menu_keep_number();
DROP FUNCTION menu_keep_history();
