-- Content in the language of the user (D-15). The user has a language. The delivery row keeps the
-- language of the kept user of the dedupe group (D-07). An old row is Turkish.
-- A migration on main never changes. Add a new file.

-- +goose Up
ALTER TABLE users ADD COLUMN language text NOT NULL DEFAULT 'tr' CHECK (language IN ('tr','en'));
ALTER TABLE deliveries ADD COLUMN lang text NOT NULL DEFAULT 'tr' CHECK (lang IN ('tr','en'));

-- +goose Down
ALTER TABLE deliveries DROP COLUMN lang;
ALTER TABLE users DROP COLUMN language;
