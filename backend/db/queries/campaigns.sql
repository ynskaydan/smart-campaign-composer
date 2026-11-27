-- name: CreateCampaign :one
INSERT INTO campaigns (brief, segment_rule)
VALUES ($1, $2)
RETURNING *;

-- name: GetCampaign :one
SELECT * FROM campaigns WHERE id = $1;

-- SaveContent changes campaign content. D-06: version check, editable status, version + 1.
-- 0 rows: stale version or not editable.
-- name: SaveContent :one
UPDATE campaigns
SET sms_text = sqlc.arg(sms_text),
    email_subject = sqlc.arg(email_subject),
    email_body = sqlc.arg(email_body),
    discount_percent = sqlc.arg(discount_percent),
    content_source = sqlc.arg(content_source),
    status = sqlc.arg(status),
    version = version + 1,
    updated_at = now()
WHERE id = sqlc.arg(id)
  AND version = sqlc.arg(version)
  AND status IN ('draft', 'needs_review')
RETURNING *;
