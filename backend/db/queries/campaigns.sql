-- name: CreateCampaign :one
INSERT INTO campaigns (brief, segment_rule)
VALUES ($1, $2)
RETURNING *;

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
