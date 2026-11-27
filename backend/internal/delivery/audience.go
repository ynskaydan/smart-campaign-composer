// Package delivery holds the audience function, row creation and the send path (D-02, D-07, D-11).
package delivery

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/ynskaydan/smart-campaign-composer/backend/internal/segment"
)

// Channel is a delivery channel.
type Channel string

const (
	SMS   Channel = "sms"
	Email Channel = "email"
)

// AllUsers matches every user. With the consent and dedupe rules it gives the consented total of a channel.
var AllUsers = segment.Fragment{SQL: "TRUE"}

// Counts holds the recipient count per channel.
type Counts struct{ SMS, Email int }

// Recipient is one row of the audience query: the kept user of one recipient key.
type Recipient struct {
	UserID    int64
	Recipient string // phone_e164 for SMS, email_norm for email
	FirstName string
}

// Querier is satisfied by pgx.Tx and by the pool.
type Querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// channelSpec holds the fixed SQL pieces of one channel. No value of a request reaches this table.
type channelSpec struct {
	column  string // recipient key column of users (generated, D-07)
	literal string // channel value in consents
}

var channelSpecs = map[Channel]channelSpec{
	SMS:   {column: "u.phone_e164", literal: "'sms'"},
	Email: {column: "u.email_norm", literal: "'email'"},
}

// audienceTemplate is the one audience query (D-07, D-11). The preview count and the fan-out use it.
// {where} is a segment fragment: fixed SQL with $n placeholders. {col} and {ch} come from channelSpecs.
//
//   - Candidates: users that match the segment, have the recipient key and are opted in on the channel.
//     A missing consent row is no consent.
//   - Blocked: if any user of the group (same key) is opted out on the channel, the recipient is dropped.
//     The group has all users, not only matching ones.
//   - Kept user: the lowest user id among the candidates. Its first_name is used.
const audienceTemplate = `SELECT DISTINCT ON ({col}) u.id AS user_id, {col} AS recipient, u.first_name
FROM users u
JOIN consents c ON c.user_id = u.id AND c.channel = {ch} AND c.status = 'opted_in'
WHERE {col} IS NOT NULL
  AND ({where})
  AND NOT EXISTS (
    SELECT 1 FROM users g
    JOIN consents gc ON gc.user_id = g.id AND gc.channel = {ch} AND gc.status = 'opted_out'
    WHERE {gcol} = {col})
ORDER BY {col}, u.id`

// AudienceQuery returns the audience query of a channel with the arguments of the fragment.
// The fan-out will wrap it in INSERT ... SELECT (D-11).
func AudienceQuery(ch Channel, f segment.Fragment) (string, []any, error) {
	spec, ok := channelSpecs[ch]
	if !ok {
		return "", nil, fmt.Errorf("delivery: unknown channel %q", ch)
	}
	sql := strings.NewReplacer(
		"{col}", spec.column,
		"{gcol}", strings.Replace(spec.column, "u.", "g.", 1),
		"{ch}", spec.literal,
		"{where}", f.SQL,
	).Replace(audienceTemplate)
	return sql, f.Args, nil
}

// CountAudience counts the recipients per channel. It runs the audience query as a subquery.
func CountAudience(ctx context.Context, q Querier, f segment.Fragment) (Counts, error) {
	return aggregate(ctx, q, f, aggCount)
}

// MaxFirstNameRunes returns the length in characters of the longest first_name per channel.
// Only kept users count (D-04, D-11). char_length counts characters, not bytes. An empty audience gives 0.
func MaxFirstNameRunes(ctx context.Context, q Querier, f segment.Fragment) (Counts, error) {
	return aggregate(ctx, q, f, aggMaxName)
}

// Fixed aggregate fragments over the audience subquery a. No request value reaches them.
const (
	aggCount   = "count(*)"
	aggMaxName = "coalesce(max(char_length(a.first_name)), 0)"
)

// aggregate runs one fixed aggregate over the audience query of each channel.
func aggregate(ctx context.Context, q Querier, f segment.Fragment, agg string) (Counts, error) {
	var c Counts
	for _, ch := range []Channel{SMS, Email} {
		sql, args, err := AudienceQuery(ch, f)
		if err != nil {
			return Counts{}, err
		}
		var n int
		if err := q.QueryRow(ctx, "SELECT "+agg+" FROM ("+sql+") a", args...).Scan(&n); err != nil {
			return Counts{}, fmt.Errorf("delivery: %s %s: %w", agg, ch, err)
		}
		if ch == SMS {
			c.SMS = n
		} else {
			c.Email = n
		}
	}
	return c, nil
}
