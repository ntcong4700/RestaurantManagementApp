-- +goose Up
-- Bills reference items, so a deleted item keeps its row: hidden everywhere, and its number is free again.
ALTER TABLE menu_items ADD COLUMN deleted_at TIMESTAMPTZ CHECK (deleted_at IS NULL OR NOT active);
ALTER TABLE menu_items DROP CONSTRAINT menu_items_menu_number_unique;
CREATE UNIQUE INDEX menu_items_menu_number_unique ON menu_items (menu_number) WHERE deleted_at IS NULL;

-- +goose Down
-- Fails without changes if a deleted item's number was used again. Deleted items come back as not on sale.
DROP INDEX menu_items_menu_number_unique;
ALTER TABLE menu_items ADD CONSTRAINT menu_items_menu_number_unique UNIQUE (menu_number);
ALTER TABLE menu_items DROP COLUMN deleted_at;
