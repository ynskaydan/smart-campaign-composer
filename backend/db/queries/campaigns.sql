-- name: CreateCampaign :one
INSERT INTO campaigns (brief, segment_rule)
VALUES ($1, $2)
RETURNING *;

-- ListCampaigns returns the latest 50, newest first. id is an identity column, so id DESC is the creation order.
-- scheduled_at comes from the approval row. It is NULL until approval.
-- name: ListCampaigns :many
SELECT c.id, left(c.brief, 120)::text AS brief_preview, c.status, c.created_at, a.scheduled_at
FROM campaigns c
LEFT JOIN approvals a ON a.campaign_id = c.id
ORDER BY c.id DESC
LIMIT 50;

-- name: GetCampaign :one
SELECT * FROM campaigns WHERE id = $1;

-- LockCampaign reads the row and holds the lock until the transaction ends. Approval and cancel use it (D-06).
-- name: LockCampaign :one
SELECT * FROM campaigns WHERE id = $1 FOR UPDATE;

-- ApproveCampaign: D-06 guard. 0 rows: the version or the status changed.
-- name: ApproveCampaign :one
UPDATE campaigns
SET status = 'approved', version = version + 1, updated_at = now()
WHERE id = sqlc.arg(id) AND version = sqlc.arg(version) AND status = 'draft'
RETURNING *;

-- CancelCampaign: D-06 guard. An approved campaign can be cancelled. A cancelled one cannot.
-- name: CancelCampaign :one
UPDATE campaigns
SET status = 'cancelled', version = version + 1, updated_at = now()
WHERE id = sqlc.arg(id) AND version = sqlc.arg(version) AND status IN ('draft', 'needs_review', 'approved')
RETURNING *;

-- scheduled_at NULL: send now. now() is the transaction start, so it equals next_attempt_at of the rows (D-13).
-- name: InsertApproval :exec
INSERT INTO approvals (campaign_id, approved_by, expected_sms, expected_email, scheduled_at)
VALUES ($1, $2, $3, $4, COALESCE(sqlc.narg(scheduled_at)::timestamptz, now()));

-- name: GetApprovalSchedule :one
SELECT scheduled_at FROM approvals WHERE campaign_id = $1;

-- SaveContent changes the campaign row of a content change. D-06: version check, editable status, version + 1.
-- The texts are in campaign_contents. The caller replaces them in the same transaction (D-14).
-- 0 rows: stale version or not editable.
-- name: SaveContent :one
UPDATE campaigns
SET discount_percent = sqlc.arg(discount_percent),
    content_source = sqlc.arg(content_source),
    status = sqlc.arg(status),
    version = version + 1,
    updated_at = now()
WHERE id = sqlc.arg(id)
  AND version = sqlc.arg(version)
  AND status IN ('draft', 'needs_review')
RETURNING *;

-- SaveSettings changes ab_enabled (D-14). Same D-06 guard as SaveContent. The status does not change.
-- name: SaveSettings :one
UPDATE campaigns
SET ab_enabled = sqlc.arg(ab_enabled),
    version = version + 1,
    updated_at = now()
WHERE id = sqlc.arg(id)
  AND version = sqlc.arg(version)
  AND status IN ('draft', 'needs_review')
RETURNING *;

-- No D-06 guard here. Call it only in the transaction of SaveContent, after the guarded update (D-14).
-- name: DeleteCampaignContents :exec
DELETE FROM campaign_contents WHERE campaign_id = $1;

-- No D-06 guard here. Call it only in the transaction of SaveContent, after the guarded update (D-14).
-- name: InsertCampaignContent :exec
INSERT INTO campaign_contents (campaign_id, variant, lang, sms_text, email_subject, email_body)
VALUES ($1, $2, $3, $4, $5, $6);

-- name: ListCampaignContents :many
SELECT * FROM campaign_contents WHERE campaign_id = $1 ORDER BY variant, lang;
