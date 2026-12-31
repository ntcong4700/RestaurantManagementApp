-- +goose Up
-- Refund time-range lookup is already indexed by refunds_created_idx (v8).
CREATE INDEX payments_created_report_idx ON payments (created_at,collected_by) INCLUDE (amount_cents);

-- +goose Down
DROP INDEX payments_created_report_idx;
