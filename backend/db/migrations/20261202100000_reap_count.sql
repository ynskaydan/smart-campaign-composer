-- Per-row reap limit (D-02). The reaper counts how often it released the row.
-- At the limit the row ends as failed. A migration on main never changes. Add a new file.

-- +goose Up
ALTER TABLE deliveries ADD COLUMN reap_count int NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE deliveries DROP COLUMN reap_count;
