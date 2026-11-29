-- Scheduled send (D-13). The time when the delivery rows become due.
-- Approval sets next_attempt_at of every row to this value. No scheduler loop.
-- A migration on main never changes. Add a new file.

-- +goose Up
ALTER TABLE approvals ADD COLUMN scheduled_at timestamptz NOT NULL DEFAULT now();

-- +goose Down
ALTER TABLE approvals DROP COLUMN scheduled_at;
