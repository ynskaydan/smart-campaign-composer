package integration

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ynskaydan/smart-campaign-composer/backend/internal/delivery"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/segment"
)

// Fan-out uses the audience function. The rows must match the preview count (D-07, D-11).

// newCampaignRow inserts a bare campaign row. Fan-out tests do not need content.
func newCampaignRow(t *testing.T, tx pgx.Tx) int64 {
	t.Helper()
	var id int64
	if err := tx.QueryRow(context.Background(),
		`INSERT INTO campaigns (brief, segment_rule) VALUES ('b', '{}') RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// fragRows compiles a rule for CreateRows. $1 is the campaign id, so placeholders start at $2.
func fragRows(t *testing.T, r segment.Rule) segment.Fragment {
	t.Helper()
	if errs := segment.Validate(r); len(errs) > 0 {
		t.Fatal(errs)
	}
	f, err := segment.Compile(r, now, delivery.RowsFirstArg)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

type deliveryRow struct {
	UserID    int64
	Channel   string
	Recipient string
	FirstName string
	Status    string
	Key       string
}

func deliveryRows(t *testing.T, q pgx.Tx, campaignID int64) []deliveryRow {
	t.Helper()
	rows, err := q.Query(context.Background(),
		`SELECT user_id, channel, recipient, first_name, status, idempotency_key
		 FROM deliveries WHERE campaign_id = $1 ORDER BY channel, user_id`, campaignID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []deliveryRow
	for rows.Next() {
		var r deliveryRow
		if err := rows.Scan(&r.UserID, &r.Channel, &r.Recipient, &r.FirstName, &r.Status, &r.Key); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestCreateRowsMatchesAudience(t *testing.T) {
	tx := beginTx(t)
	ctx := context.Background()
	str := func(s string) *string { return &s }

	kept := newUser(t, tx, "Kept", "konya")
	dup := newUser(t, tx, "Dup", "konya") // same phone as kept, higher id: dedupe drops it on sms
	setContact(t, tx, kept, str("kept@example.com"), str("0532 000 00 01"))
	setContact(t, tx, dup, str("dup@example.com"), str("+90 532 000 00 01"))
	optOut := newUser(t, tx, "Optout", "konya")
	setContact(t, tx, optOut, str("optout@example.com"), str("0532 000 00 03"))
	setConsent(t, tx, optOut, "sms", "opted_out")
	noEmail := newUser(t, tx, "NoEmail", "konya")
	setContact(t, tx, noEmail, nil, str("0532 000 00 02"))
	noPhone := newUser(t, tx, "NoPhone", "konya")
	setContact(t, tx, noPhone, str("nophone@example.com"), nil)
	newUser(t, tx, "Elsewhere", "ankara")

	r := rule(cityRule("konya"))
	preview := counts(t, tx, r)
	cid := newCampaignRow(t, tx)
	got, err := delivery.CreateRows(ctx, tx, cid, time.Time{}, false, fragRows(t, r))
	if err != nil {
		t.Fatal(err)
	}
	if got != preview {
		t.Fatalf("CreateRows = %+v, preview = %+v: two audience queries disagree", got, preview)
	}
	wantCounts(t, got, 2, 4)

	key := func(uid int64, ch string) string { return fmt.Sprintf("c%d:u%d:%s", cid, uid, ch) }
	want := []deliveryRow{
		{kept, "email", "kept@example.com", "Kept", "pending", key(kept, "email")},
		{dup, "email", "dup@example.com", "Dup", "pending", key(dup, "email")},
		{optOut, "email", "optout@example.com", "Optout", "pending", key(optOut, "email")},
		{noPhone, "email", "nophone@example.com", "NoPhone", "pending", key(noPhone, "email")},
		{kept, "sms", "+905320000001", "Kept", "pending", key(kept, "sms")},
		{noEmail, "sms", "+905320000002", "NoEmail", "pending", key(noEmail, "sms")},
	}
	rows := deliveryRows(t, tx, cid)
	if !reflect.DeepEqual(rows, want) {
		t.Fatalf("rows =\n%+v\nwant\n%+v", rows, want)
	}
}

// A rule with several predicates uses several placeholders. They start after $1 (the campaign id).
func TestCreateRowsPlaceholdersStartAfterCampaignID(t *testing.T) {
	tx := beginTx(t)
	newUser(t, tx, "A", "konya")
	newUser(t, tx, "B", "konya")
	newUser(t, tx, "C", "ankara")
	r := rule(cityRule("konya"), notBought(30))
	cid := newCampaignRow(t, tx)
	got, err := delivery.CreateRows(context.Background(), tx, cid, time.Time{}, false, fragRows(t, r))
	if err != nil {
		t.Fatal(err)
	}
	wantCounts(t, got, 2, 2)
	wantCounts(t, got, counts(t, tx, r).SMS, counts(t, tx, r).Email)
}

// A second fan-out for the same campaign must fail. The database rejects the duplicate recipients (D-07).
func TestCreateRowsTwiceFails(t *testing.T) {
	tx := beginTx(t)
	ctx := context.Background()
	newUser(t, tx, "A", "konya")
	cid := newCampaignRow(t, tx)
	f := fragRows(t, rule(cityRule("konya")))
	if _, err := delivery.CreateRows(ctx, tx, cid, time.Time{}, false, f); err != nil {
		t.Fatal(err)
	}
	sub, err := tx.Begin(ctx) // a failed statement aborts the transaction, so use a savepoint
	if err != nil {
		t.Fatal(err)
	}
	if _, err := delivery.CreateRows(ctx, sub, cid, time.Time{}, false, f); err == nil {
		t.Fatal("second CreateRows must fail")
	}
	_ = sub.Rollback(ctx)
	if n := len(deliveryRows(t, tx, cid)); n != 2 {
		t.Fatalf("rows = %d, want 2", n)
	}
}

func TestCreateRowsEmptyAudience(t *testing.T) {
	tx := beginTx(t)
	cid := newCampaignRow(t, tx)
	got, err := delivery.CreateRows(context.Background(), tx, cid, time.Time{}, false, fragRows(t, rule(cityRule("konya"))))
	if err != nil {
		t.Fatal(err)
	}
	wantCounts(t, got, 0, 0)
}

func setStatus(t *testing.T, tx pgx.Tx, cid, uid int64, channel, status string) {
	t.Helper()
	if _, err := tx.Exec(context.Background(),
		`UPDATE deliveries SET status = $4 WHERE campaign_id = $1 AND user_id = $2 AND channel = $3`,
		cid, uid, channel, status); err != nil {
		t.Fatal(err)
	}
}

func TestCancelPending(t *testing.T) {
	tx := beginTx(t)
	ctx := context.Background()
	a := newUser(t, tx, "A", "konya")
	b := newUser(t, tx, "B", "konya")
	c := newUser(t, tx, "C", "konya")
	cid := newCampaignRow(t, tx)
	other := newCampaignRow(t, tx)
	f := fragRows(t, rule(cityRule("konya")))
	if _, err := delivery.CreateRows(ctx, tx, cid, time.Time{}, false, f); err != nil {
		t.Fatal(err)
	}
	if _, err := delivery.CreateRows(ctx, tx, other, time.Time{}, false, f); err != nil {
		t.Fatal(err)
	}
	setStatus(t, tx, cid, a, "sms", "in_flight")
	setStatus(t, tx, cid, b, "sms", "retry_scheduled")
	setStatus(t, tx, cid, c, "sms", "sent")
	setStatus(t, tx, cid, a, "email", "failed")
	setStatus(t, tx, cid, b, "email", "skipped")

	n, err := delivery.CancelPending(ctx, tx, cid)
	if err != nil {
		t.Fatal(err)
	}
	// pending: c email. retry_scheduled: b sms. Both go to cancelled. In-flight rows complete (D-06).
	if n != 2 {
		t.Fatalf("cancelled %d rows, want 2", n)
	}
	got, err := delivery.Stats(ctx, tx, cid)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{"in_flight": 1, "sent": 1, "failed": 1, "skipped": 1, "cancelled": 2}
	if !reflect.DeepEqual(got.ByStatus, want) {
		t.Fatalf("stats = %v, want %v", got, want)
	}
	// The other campaign is untouched.
	if o, _ := delivery.Stats(ctx, tx, other); !reflect.DeepEqual(o.ByStatus, map[string]int{"pending": 6}) {
		t.Fatalf("other campaign stats = %v", o)
	}
}

func TestStats(t *testing.T) {
	tx := beginTx(t)
	ctx := context.Background()
	a := newUser(t, tx, "A", "konya")
	newUser(t, tx, "B", "konya")
	cid := newCampaignRow(t, tx)

	empty, err := delivery.Stats(ctx, tx, cid)
	if err != nil || empty.ByStatus == nil || len(empty.ByStatus) != 0 || empty.ByVariant == nil {
		t.Fatalf("empty stats = %v, %v (want an empty map, not nil)", empty, err)
	}
	if _, err := delivery.CreateRows(ctx, tx, cid, time.Time{}, false, fragRows(t, rule(cityRule("konya")))); err != nil {
		t.Fatal(err)
	}
	setStatus(t, tx, cid, a, "sms", "sent")
	setStatus(t, tx, cid, a, "email", "sent")
	got, err := delivery.Stats(ctx, tx, cid)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]int{"pending": 2, "sent": 2}; !reflect.DeepEqual(got.ByStatus, want) {
		t.Fatalf("stats = %v, want %v", got, want)
	}
}
