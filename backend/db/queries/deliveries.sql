-- Cancel stops rows that no worker holds. In-flight rows complete (D-06).
-- name: CancelPendingDeliveries :execrows
UPDATE deliveries
SET status = 'cancelled', updated_at = now()
WHERE campaign_id = $1 AND status IN ('pending', 'retry_scheduled');

-- Dashboard counts come from GROUP BY status (D-02, D-09).
-- name: CountDeliveriesByStatus :many
SELECT status, count(*)::int AS count
FROM deliveries
WHERE campaign_id = $1
GROUP BY status;
