-- discount_percent is 0..100 or NULL (D-05). NULL: no valid value. It blocks approval.
-- A migration on main never changes. Add a new file.

-- +goose Up
-- Earlier builds of this branch stored an out-of-range LLM value as -1.
UPDATE campaigns SET discount_percent = NULL WHERE discount_percent NOT BETWEEN 0 AND 100;
ALTER TABLE campaigns ADD CONSTRAINT campaigns_discount_range CHECK (discount_percent BETWEEN 0 AND 100);

-- +goose Down
ALTER TABLE campaigns DROP CONSTRAINT campaigns_discount_range;
