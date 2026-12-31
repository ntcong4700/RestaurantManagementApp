-- +goose Up
-- Deleted items still reference their category, so its row stays too, hidden everywhere.
ALTER TABLE menu_categories ADD COLUMN deleted_at TIMESTAMPTZ CHECK (deleted_at IS NULL OR NOT active);

-- +goose Down
-- Deleted categories come back as not in use.
ALTER TABLE menu_categories DROP COLUMN deleted_at;
