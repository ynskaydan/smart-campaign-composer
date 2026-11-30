-- Cancel stops rows that no worker holds. In-flight rows complete (D-06).
-- name: CancelPendingDeliveries :execrows
UPDATE deliveries
SET status = 'cancelled', updated_at = now()
WHERE campaign_id = $1 AND status IN ('pending', 'retry_scheduled');

-- Dashboard counts come from GROUP BY status, variant, lang (D-02, D-09, D-14, D-15).
-- name: CountDeliveriesByStatus :many
SELECT status, variant, lang, count(*)::int AS count
FROM deliveries
WHERE campaign_id = $1
GROUP BY status, variant, lang;

-- Rows per variant and channel. Approval reads it in the same transaction (D-14).
-- name: CountDeliveriesByVariantChannel :many
SELECT variant, channel, count(*)::int AS count
FROM deliveries
WHERE campaign_id = $1
GROUP BY variant, channel
ORDER BY variant, channel;

-- Rows per language and channel. Approval reads it in the same transaction (D-15).
-- name: CountDeliveriesByLangChannel :many
SELECT lang, channel, count(*)::int AS count
FROM deliveries
WHERE campaign_id = $1
GROUP BY lang, channel
ORDER BY lang, channel;

-- ClaimOne takes the oldest due row of a channel (D-02, D-08).
-- It runs on the connection that holds the advisory lock of the channel. holds_advisory_lock checks that
-- this backend holds the lock. A connection without the lock claims 0 rows (lock loss, option C).
-- Only rows of an approved campaign are claimed (D-06).
-- name: ClaimOne :one
UPDATE deliveries AS d
SET status = 'in_flight',
    lease_version = d.lease_version + 1,
    lease_until = now() + interval '30 seconds',
    updated_at = now()
WHERE d.id = (
    SELECT x.id
    FROM deliveries x
    JOIN campaigns c ON c.id = x.campaign_id
    WHERE x.channel = sqlc.arg(channel)::text
      AND x.status IN ('pending', 'retry_scheduled')
      AND x.next_attempt_at <= now()
      AND c.status = 'approved'
    ORDER BY x.next_attempt_at, x.id
    FOR UPDATE OF x SKIP LOCKED
    LIMIT 1)
  AND holds_advisory_lock(sqlc.arg(lock_ns)::oid, sqlc.arg(lock_key)::oid)
RETURNING d.*;

-- Fenced updates (D-02). WHERE id AND lease_version. 0 rows: the lease is lost.
-- name: MarkSent :execrows
UPDATE deliveries
SET status = 'sent',
    provider_message_id = sqlc.arg(provider_message_id)::text,
    sent_at = now(),
    attempts = attempts + 1,
    last_error = NULL,
    lease_until = NULL,
    updated_at = now()
WHERE id = sqlc.arg(id) AND lease_version = sqlc.arg(lease_version);

-- MarkRetry: a cancelled campaign ends the row as cancelled, not retry_scheduled (D-06).
-- start_budget: 5xx and timeout start the 15-minute budget, once (D-08). A 429 does not.
-- name: MarkRetry :execrows
UPDATE deliveries
SET status = CASE WHEN (SELECT c.status FROM campaigns c WHERE c.id = deliveries.campaign_id) = 'cancelled'
                  THEN 'cancelled' ELSE 'retry_scheduled' END,
    next_attempt_at = sqlc.arg(next_attempt_at)::timestamptz,
    deadline_at = CASE WHEN sqlc.arg(start_budget)::boolean
                       THEN COALESCE(deadline_at, now() + interval '15 minutes')
                       ELSE deadline_at END,
    attempts = attempts + 1,
    last_error = sqlc.arg(last_error)::text,
    lease_until = NULL,
    updated_at = now()
WHERE deliveries.id = sqlc.arg(id) AND deliveries.lease_version = sqlc.arg(lease_version);

-- name: MarkFailed :execrows
UPDATE deliveries
SET status = 'failed',
    attempts = attempts + 1,
    last_error = sqlc.arg(last_error)::text,
    lease_until = NULL,
    updated_at = now()
WHERE id = sqlc.arg(id) AND lease_version = sqlc.arg(lease_version);

-- MarkSkipped: no request went out, so attempts does not change.
-- name: MarkSkipped :execrows
UPDATE deliveries
SET status = 'skipped',
    last_error = sqlc.arg(last_error)::text,
    lease_until = NULL,
    updated_at = now()
WHERE id = sqlc.arg(id) AND lease_version = sqlc.arg(lease_version);

-- ReapExpired changes the owner, so it increments lease_version (D-02). It does not touch deadline_at or attempts.
-- A row of a cancelled campaign ends as cancelled. At reap_count + 1 >= reap_limit the row ends as failed
-- with last_error 'reap_limit'. Else it is retry_scheduled. It returns channel and new status for the counter (D-09).
-- name: ReapExpired :many
UPDATE deliveries AS d
SET status = CASE
        WHEN c.status = 'cancelled' THEN 'cancelled'
        WHEN d.reap_count + 1 >= sqlc.arg(reap_limit)::int THEN 'failed'
        ELSE 'retry_scheduled'
    END,
    last_error = CASE
        WHEN c.status <> 'cancelled' AND d.reap_count + 1 >= sqlc.arg(reap_limit)::int THEN 'reap_limit'
        ELSE d.last_error
    END,
    reap_count = d.reap_count + 1,
    next_attempt_at = now(),
    lease_version = d.lease_version + 1,
    lease_until = NULL,
    updated_at = now()
FROM campaigns c
WHERE c.id = d.campaign_id AND d.status = 'in_flight' AND d.lease_until < now()
RETURNING d.channel, d.status;

-- ReleaseLease is the graceful-shutdown release (D-09). It is an ownership change, so it increments lease_version.
-- Only an in_flight row is released. A finished row stays finished.
-- name: ReleaseLease :execrows
UPDATE deliveries AS d
SET status = CASE WHEN c.status = 'cancelled' THEN 'cancelled' ELSE 'retry_scheduled' END,
    next_attempt_at = now(),
    lease_version = d.lease_version + 1,
    lease_until = NULL,
    updated_at = now()
FROM campaigns c
WHERE c.id = d.campaign_id
  AND d.id = sqlc.arg(id) AND d.lease_version = sqlc.arg(lease_version) AND d.status = 'in_flight';

-- RequeueLease puts a claimed row back without a request, because the channel is paused after a 429 (D-08).
-- It is an ownership change, so it increments lease_version (D-02). No attempt, no error text.
-- name: RequeueLease :execrows
UPDATE deliveries AS d
SET status = CASE WHEN c.status = 'cancelled' THEN 'cancelled' ELSE 'retry_scheduled' END,
    next_attempt_at = sqlc.arg(next_attempt_at)::timestamptz,
    lease_version = d.lease_version + 1,
    lease_until = NULL,
    updated_at = now()
FROM campaigns c
WHERE c.id = d.campaign_id
  AND d.id = sqlc.arg(id) AND d.lease_version = sqlc.arg(lease_version) AND d.status = 'in_flight';

-- Consent at send time (D-03, D-06, D-07). The kept user must be opted in.
-- One opt-out in the group of the recipient key blocks the send.
-- name: ConsentOKSMS :one
SELECT (
    EXISTS (SELECT 1 FROM consents own WHERE own.user_id = sqlc.arg(user_id) AND own.channel = 'sms' AND own.status = 'opted_in')
    AND NOT EXISTS (
      SELECT 1 FROM users g
      JOIN consents gc ON gc.user_id = g.id AND gc.channel = 'sms' AND gc.status = 'opted_out'
      WHERE g.phone_e164 = sqlc.arg(recipient)::text)
  )::boolean AS ok;

-- name: ConsentOKEmail :one
SELECT (
    EXISTS (SELECT 1 FROM consents own WHERE own.user_id = sqlc.arg(user_id) AND own.channel = 'email' AND own.status = 'opted_in')
    AND NOT EXISTS (
      SELECT 1 FROM users g
      JOIN consents gc ON gc.user_id = g.id AND gc.channel = 'email' AND gc.status = 'opted_out'
      WHERE g.email_norm = sqlc.arg(recipient)::text)
  )::boolean AS ok;
