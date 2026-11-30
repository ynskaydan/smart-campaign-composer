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
// $1 is the campaign id. $2 is the start time. $3 is ab_enabled. Compile the rule with this value.
const RowsFirstArg = 4

// variantExpr is the A/B assignment (D-14). It is fixed SQL. Only $1 and $3 are values.
// Without A/B every row is variant a. With A/B the hash decides: md5 of "campaign_id:user_id",
// the first 8 hex digits as a number, even gives a, odd gives b. One user has one variant on every channel.
const variantExpr = `CASE WHEN NOT $3::boolean THEN 'a'
  WHEN (('x' || substr(md5($1::bigint::text || ':' || a.user_id::text), 1, 8))::bit(32)::bigint % 2) = 0 THEN 'a'
  ELSE 'b' END`

// insertRowsTemplate is the fan-out (D-07, D-11). {audience} is AudienceQuery. {ch} comes from channelSpecs.
// The audience function is the same one that the preview count uses. There is no second audience query.
// $2 is the time when the row becomes due. NULL means now (D-13).
// $3 is ab_enabled (D-14).
// lang is the language of the kept user (D-15).
const insertRowsTemplate = `INSERT INTO deliveries (campaign_id, user_id, channel, recipient, first_name, next_attempt_at, variant, lang)
SELECT $1::bigint, a.user_id, {ch}, a.recipient, a.first_name, COALESCE($2::timestamptz, now()), ` + variantExpr + `, a.lang FROM ({audience}) a`

// CreateRows writes one delivery row per recipient and channel in the transaction of the caller.
// startAt is the time when the rows become due (scheduled send, D-13). The zero time means now.
// abEnabled false: every row is variant a. true: a fixed 50/50 split by hash (D-14).
// It returns the row count per channel. The fragment must start at $RowsFirstArg.
// A second call for the same campaign fails: the database rejects the duplicate recipients (D-07).
func CreateRows(ctx context.Context, tx pgx.Tx, campaignID int64, startAt time.Time, abEnabled bool, f segment.Fragment) (Counts, error) {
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
		tag, err := tx.Exec(ctx, sql, append([]any{campaignID, start, abEnabled}, args...)...)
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

// StatsResult holds the delivery rows of a campaign by status. ByVariant and ByLang have the same counts
// per variant and per language. A variant or language with no rows is not in the map (D-14, D-15).
// The maps are never nil.
type StatsResult struct {
	ByStatus  map[string]int
	ByVariant map[string]map[string]int
	ByLang    map[string]map[string]int
}

// Stats counts the delivery rows of a campaign by status and variant (D-02, D-09, D-14).
func Stats(ctx context.Context, q store.DBTX, campaignID int64) (StatsResult, error) {
	rows, err := store.New(q).CountDeliveriesByStatus(ctx, campaignID)
	if err != nil {
		return StatsResult{}, fmt.Errorf("delivery: stats: %w", err)
	}
	out := StatsResult{ByStatus: make(map[string]int, len(rows)), ByVariant: map[string]map[string]int{}, ByLang: map[string]map[string]int{}}
	add := func(m map[string]map[string]int, key, status string, n int) {
		if m[key] == nil {
			m[key] = map[string]int{}
		}
		m[key][status] += n
	}
	for _, r := range rows {
		out.ByStatus[r.Status] += int(r.Count)
		add(out.ByVariant, r.Variant, r.Status, int(r.Count))
		add(out.ByLang, r.Lang, r.Status, int(r.Count))
	}
	return out, nil
}

// VariantCounts is the row count of one variant per channel (D-14).
type VariantCounts struct {
	Variant string `json:"variant"`
	SMS     int    `json:"sms"`
	Email   int    `json:"email"`
}

// CountByVariant counts the rows of a campaign per variant and channel. Approval calls it in the
// transaction that created the rows, so there is no second audience query (D-14).
func CountByVariant(ctx context.Context, q store.DBTX, campaignID int64) ([]VariantCounts, error) {
	rows, err := store.New(q).CountDeliveriesByVariantChannel(ctx, campaignID)
	if err != nil {
		return nil, fmt.Errorf("delivery: count by variant: %w", err)
	}
	out := []VariantCounts{}
	for _, r := range rows {
		if len(out) == 0 || out[len(out)-1].Variant != r.Variant {
			out = append(out, VariantCounts{Variant: r.Variant})
		}
		last := &out[len(out)-1]
		switch Channel(r.Channel) {
		case SMS:
			last.SMS = int(r.Count)
		case Email:
			last.Email = int(r.Count)
		}
	}
	return out, nil
}

// LangCounts is the row count of one language per channel (D-15).
type LangCounts struct {
	Lang  string `json:"lang"`
	SMS   int    `json:"sms"`
	Email int    `json:"email"`
}

// CountByLang counts the rows of a campaign per language and channel. Approval calls it in the
// transaction that created the rows (D-15).
func CountByLang(ctx context.Context, q store.DBTX, campaignID int64) ([]LangCounts, error) {
	rows, err := store.New(q).CountDeliveriesByLangChannel(ctx, campaignID)
	if err != nil {
		return nil, fmt.Errorf("delivery: count by language: %w", err)
	}
	out := []LangCounts{}
	for _, r := range rows {
		if len(out) == 0 || out[len(out)-1].Lang != r.Lang {
			out = append(out, LangCounts{Lang: r.Lang})
		}
		last := &out[len(out)-1]
		switch Channel(r.Channel) {
		case SMS:
			last.SMS = int(r.Count)
		case Email:
			last.Email = int(r.Count)
		}
	}
	return out, nil
}
