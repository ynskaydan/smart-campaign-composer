package delivery

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ynskaydan/smart-campaign-composer/backend/internal/segment"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/store"
)

// RowsFirstArg is the first placeholder number of the segment fragment that CreateRows takes.
// $1 is the campaign id. $2 is the start time. Compile the rule with this value.
const RowsFirstArg = 3

// insertRowsTemplate is the fan-out (D-07, D-11). {audience} is AudienceQuery. {ch} comes from channelSpecs.
// The audience function is the same one that the preview count uses. There is no second audience query.
// $2 is the time when the row becomes due. NULL means now (D-13).
const insertRowsTemplate = `INSERT INTO deliveries (campaign_id, user_id, channel, recipient, first_name, next_attempt_at)
SELECT $1, a.user_id, {ch}, a.recipient, a.first_name, COALESCE($2::timestamptz, now()) FROM ({audience}) a`

// CreateRows writes one delivery row per recipient and channel in the transaction of the caller.
// startAt is the time when the rows become due (scheduled send, D-13). The zero time means now.
// It returns the row count per channel. The fragment must start at $RowsFirstArg.
// A second call for the same campaign fails: the database rejects the duplicate recipients (D-07).
func CreateRows(ctx context.Context, tx pgx.Tx, campaignID int64, startAt time.Time, f segment.Fragment) (Counts, error) {
	var start any // nil is SQL NULL: the statement uses now()
	if !startAt.IsZero() {
		start = startAt
	}
	var c Counts
	for _, ch := range channels {
		audience, args, err := AudienceQuery(ch, f)
		if err != nil {
			return Counts{}, err
		}
		sql := insertRowsSQL(ch, audience)
		tag, err := tx.Exec(ctx, sql, append([]any{campaignID, start}, args...)...)
		if err != nil {
			return Counts{}, fmt.Errorf("delivery: create %s rows: %w", ch, err)
		}
		c.Set(ch, int(tag.RowsAffected()))
	}
	return c, nil
}

func insertRowsSQL(ch Channel, audience string) string {
	// ch is a known channel here: AudienceQuery rejected any other value.
	return strings.NewReplacer("{ch}", channelSpecs[ch].literal, "{audience}", audience).Replace(insertRowsTemplate)
}

// CancelPending moves the rows that no worker holds to cancelled. In-flight rows complete (D-06).
// It returns the number of rows changed.
func CancelPending(ctx context.Context, q store.DBTX, campaignID int64) (int64, error) {
	n, err := store.New(q).CancelPendingDeliveries(ctx, campaignID)
	if err != nil {
		return 0, fmt.Errorf("delivery: cancel pending: %w", err)
	}
	return n, nil
}

// Stats counts the delivery rows of a campaign by status (D-02, D-09). The map is never nil.
func Stats(ctx context.Context, q store.DBTX, campaignID int64) (map[string]int, error) {
	rows, err := store.New(q).CountDeliveriesByStatus(ctx, campaignID)
	if err != nil {
		return nil, fmt.Errorf("delivery: stats: %w", err)
	}
	out := make(map[string]int, len(rows))
	for _, r := range rows {
		out[r.Status] = int(r.Count)
	}
	return out, nil
}
