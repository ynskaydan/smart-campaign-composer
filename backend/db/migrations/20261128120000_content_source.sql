-- Who wrote the stored content last (D-05). The validator mode on read and at approval comes from it.
-- A migration on main never changes. Add a new file.

-- +goose Up
ALTER TABLE campaigns
  ADD COLUMN content_source text CHECK (content_source IN ('llm','human')),
  ADD CONSTRAINT campaigns_content_source_set CHECK ((content_source IS NULL) = (sms_text IS NULL));

-- +goose Down
ALTER TABLE campaigns DROP CONSTRAINT campaigns_content_source_set, DROP COLUMN content_source;
