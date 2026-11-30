-- A/B variants (D-14). Content moves to one row per (campaign, variant, lang).
-- discount_percent and content_source stay on campaigns: one fact for all sets (D-05).
-- A migration on main never changes. Add a new file.

-- +goose Up
CREATE TABLE campaign_contents (
  campaign_id    bigint NOT NULL REFERENCES campaigns(id),
  variant        text   NOT NULL CHECK (variant IN ('a','b')),
  lang           text   NOT NULL CHECK (lang IN ('tr','en')),
  sms_text       text   NOT NULL,
  email_subject  text   NOT NULL,
  email_body     text   NOT NULL,
  PRIMARY KEY (campaign_id, variant, lang)
);

-- Each campaign with content gets one row (a, tr).
INSERT INTO campaign_contents (campaign_id, variant, lang, sms_text, email_subject, email_body)
SELECT id, 'a', 'tr', sms_text, COALESCE(email_subject, ''), COALESCE(email_body, '')
FROM campaigns
WHERE sms_text IS NOT NULL;

ALTER TABLE campaigns DROP CONSTRAINT campaigns_content_source_set;
-- The table constraint on email_subject and email_body goes with the columns.
ALTER TABLE campaigns
  DROP COLUMN sms_text,
  DROP COLUMN email_subject,
  DROP COLUMN email_body,
  -- false: no A/B, every row is variant a. true: fixed 50/50 split by hash.
  ADD COLUMN ab_enabled boolean NOT NULL DEFAULT false;

ALTER TABLE deliveries ADD COLUMN variant text NOT NULL DEFAULT 'a' CHECK (variant IN ('a','b'));

-- +goose Down
ALTER TABLE deliveries DROP COLUMN variant;

ALTER TABLE campaigns
  DROP COLUMN ab_enabled,
  ADD COLUMN sms_text text,
  ADD COLUMN email_subject text,
  ADD COLUMN email_body text;

UPDATE campaigns c
SET sms_text = cc.sms_text, email_subject = cc.email_subject, email_body = cc.email_body
FROM campaign_contents cc
WHERE cc.campaign_id = c.id AND cc.variant = 'a' AND cc.lang = 'tr';

ALTER TABLE campaigns
  ADD CONSTRAINT campaigns_content_source_set CHECK ((content_source IS NULL) = (sms_text IS NULL)),
  ADD CHECK ((email_subject IS NULL) = (email_body IS NULL));

DROP TABLE campaign_contents;
