package integration

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ynskaydan/smart-campaign-composer/backend/internal/delivery"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/segment"
)

// The audience function is the one source of truth for the preview count and the fan-out (D-07, D-11).

var (
	now = time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	seq int
)

func ago(d time.Duration) time.Time { return now.Add(-d) }

func hours(h int) time.Duration { return time.Duration(h) * time.Hour }

// newUser inserts a user with a unique phone and email, opted in on both channels.
func newUser(t *testing.T, tx pgx.Tx, first, city string) int64 {
	t.Helper()
	seq++
	var id int64
	err := tx.QueryRow(context.Background(),
		`INSERT INTO users (first_name, last_name, email, phone, city)
		 VALUES ($1, 'T', $2, $3, $4) RETURNING id`,
		first, fmt.Sprintf("u%d@example.com", seq), fmt.Sprintf("0532%07d", seq), city).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	setConsent(t, tx, id, "sms", "opted_in")
	setConsent(t, tx, id, "email", "opted_in")
	return id
}

// setConsent sets the status. An empty status removes the row (no consent record).
func setConsent(t *testing.T, tx pgx.Tx, uid int64, channel, status string) {
	t.Helper()
	ctx := context.Background()
	if _, err := tx.Exec(ctx, `DELETE FROM consents WHERE user_id = $1 AND channel = $2`, uid, channel); err != nil {
		t.Fatal(err)
	}
	if status == "" {
		return
	}
	if _, err := tx.Exec(ctx, `INSERT INTO consents (user_id, channel, status) VALUES ($1, $2, $3)`, uid, channel, status); err != nil {
		t.Fatal(err)
	}
}

func setContact(t *testing.T, tx pgx.Tx, uid int64, email, phone *string) {
	t.Helper()
	if _, err := tx.Exec(context.Background(), `UPDATE users SET email = $2, phone = $3 WHERE id = $1`, uid, email, phone); err != nil {
		t.Fatal(err)
	}
}

func addEvent(t *testing.T, tx pgx.Tx, uid int64, typ string, at time.Time) {
	t.Helper()
	if _, err := tx.Exec(context.Background(),
		`INSERT INTO events (user_id, type, occurred_at) VALUES ($1, $2, $3)`, uid, typ, at); err != nil {
		t.Fatal(err)
	}
}

func strp(s string) *string { return &s }

// recipients runs the audience query itself and reads the kept user per recipient.
func recipients(t *testing.T, tx pgx.Tx, ch delivery.Channel, f segment.Fragment) []delivery.Recipient {
	t.Helper()
	sql, args, err := delivery.AudienceQuery(ch, f)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := tx.Query(context.Background(), sql, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []delivery.Recipient
	for rows.Next() {
		var r delivery.Recipient
		if err := rows.Scan(&r.UserID, &r.Recipient, &r.FirstName, &r.Lang); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func rule(ps ...segment.Predicate) segment.Rule { return segment.Rule{Predicates: ps} }

func frag(t *testing.T, r segment.Rule) segment.Fragment {
	t.Helper()
	if errs := segment.Validate(r); len(errs) > 0 {
		t.Fatal(errs)
	}
	f, err := segment.Compile(r, now, 1)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func counts(t *testing.T, tx pgx.Tx, r segment.Rule) delivery.Counts {
	t.Helper()
	c, err := delivery.CountAudience(context.Background(), tx, frag(t, r))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func wantCounts(t *testing.T, got delivery.Counts, sms, email int) {
	t.Helper()
	if got.SMS != sms || got.Email != email {
		t.Fatalf("counts = sms %d, email %d; want sms %d, email %d", got.SMS, got.Email, sms, email)
	}
}

func cityRule(c ...string) segment.Predicate {
	return segment.Predicate{Type: segment.CityIn, Cities: c}
}
func cart(d int) segment.Predicate { return segment.Predicate{Type: segment.AbandonedCart, Days: d} }
func bought(d int) segment.Predicate {
	return segment.Predicate{Type: segment.PurchasedWithin, Days: d}
}
func notBought(d int) segment.Predicate {
	return segment.Predicate{Type: segment.NoPurchaseWithin, Days: d}
}

func TestAudienceCityIn(t *testing.T) {
	tx := beginTx(t)
	newUser(t, tx, "A", "istanbul")
	newUser(t, tx, "B", "istanbul")
	newUser(t, tx, "C", "ankara")
	newUser(t, tx, "D", "izmir")
	wantCounts(t, counts(t, tx, rule(cityRule("istanbul"))), 2, 2)
	wantCounts(t, counts(t, tx, rule(cityRule("istanbul", "ankara"))), 3, 3)
}

func TestAudienceAbandonedCart(t *testing.T) {
	tx := beginTx(t)
	in := func(first string) int64 { return newUser(t, tx, first, "istanbul") }

	a := in("A") // cart 5 days ago, no purchase: in
	addEvent(t, tx, a, "cart_add", ago(hours(5*24)))

	b := in("B") // purchase after the latest cart_add: out
	addEvent(t, tx, b, "cart_add", ago(hours(5*24)))
	addEvent(t, tx, b, "purchase", ago(hours(2*24)))

	c := in("C") // purchase before the latest cart_add: in
	addEvent(t, tx, c, "purchase", ago(hours(10*24)))
	addEvent(t, tx, c, "cart_add", ago(hours(5*24)))

	d := in("D") // cart older than the window: out
	addEvent(t, tx, d, "cart_add", ago(hours(40*24)))

	e := in("E") // old cart, new cart, purchase between them: in
	addEvent(t, tx, e, "cart_add", ago(hours(40*24)))
	addEvent(t, tx, e, "purchase", ago(hours(20*24)))
	addEvent(t, tx, e, "cart_add", ago(hours(2*24)))

	in("F") // no events: out

	wantCounts(t, counts(t, tx, rule(cart(30))), 3, 3)
	wantCounts(t, counts(t, tx, rule(cart(3))), 1, 1) // only E has a cart in the last 3 days
}

func TestAudiencePurchaseWindows(t *testing.T) {
	tx := beginTx(t)
	a := newUser(t, tx, "A", "istanbul")
	addEvent(t, tx, a, "purchase", ago(hours(3*24)))
	b := newUser(t, tx, "B", "istanbul")
	addEvent(t, tx, b, "purchase", ago(hours(40*24)))
	newUser(t, tx, "C", "istanbul") // never bought

	wantCounts(t, counts(t, tx, rule(bought(30))), 1, 1)
	wantCounts(t, counts(t, tx, rule(notBought(30))), 2, 2)             // B and C
	wantCounts(t, counts(t, tx, rule(bought(60), notBought(30))), 1, 1) // lapsed buyer: B
}

func TestAudienceAndOfPredicates(t *testing.T) {
	tx := beginTx(t)
	a := newUser(t, tx, "A", "istanbul")
	addEvent(t, tx, a, "cart_add", ago(hours(24)))
	b := newUser(t, tx, "B", "ankara")
	addEvent(t, tx, b, "cart_add", ago(hours(24)))
	newUser(t, tx, "C", "istanbul") // right city, no cart
	wantCounts(t, counts(t, tx, rule(cart(30), cityRule("istanbul"))), 1, 1)
}

// "Last N days" counts from the Istanbul calendar. The cutoff is inclusive (D-06).
func TestAudienceCutoffEdge(t *testing.T) {
	tx := beginTx(t)
	late := time.Date(2026, 11, 27, 21, 30, 0, 0, time.UTC) // 00:30 on 28 Nov in Istanbul
	cutoff := time.Date(2026, 11, 26, 21, 30, 0, 0, time.UTC)

	before := newUser(t, tx, "Before", "istanbul")
	addEvent(t, tx, before, "purchase", cutoff.Add(-time.Second))
	on := newUser(t, tx, "On", "istanbul")
	addEvent(t, tx, on, "purchase", cutoff)

	f, err := segment.Compile(rule(bought(1)), late, 1)
	if err != nil {
		t.Fatal(err)
	}
	got, err := delivery.CountAudience(context.Background(), tx, f)
	if err != nil {
		t.Fatal(err)
	}
	wantCounts(t, got, 1, 1)
}

func TestAudienceConsent(t *testing.T) {
	tx := beginTx(t)
	rIst := rule(cityRule("istanbul"))
	noRow := newUser(t, tx, "NoRow", "istanbul")
	setConsent(t, tx, noRow, "sms", "")
	setConsent(t, tx, noRow, "email", "")
	out := newUser(t, tx, "Out", "istanbul")
	setConsent(t, tx, out, "sms", "opted_out")
	smsOnly := newUser(t, tx, "SmsOnly", "istanbul")
	setConsent(t, tx, smsOnly, "email", "opted_out")
	newUser(t, tx, "Both", "istanbul")

	// SMS: Both, SmsOnly. Email: Out, Both. No row means no consent.
	wantCounts(t, counts(t, tx, rIst), 2, 2)
}

func TestAudienceSkipsUsersWithoutContact(t *testing.T) {
	tx := beginTx(t)
	noPhone := newUser(t, tx, "NoPhone", "istanbul")
	setContact(t, tx, noPhone, strp("a@example.com"), nil)
	landline := newUser(t, tx, "Landline", "istanbul")
	setContact(t, tx, landline, strp("b@example.com"), strp("0212 555 00 00")) // phone_e164 is NULL
	noEmail := newUser(t, tx, "NoEmail", "istanbul")
	setContact(t, tx, noEmail, strp("  "), strp("0533 000 00 01"))
	newUser(t, tx, "Both", "istanbul")
	wantCounts(t, counts(t, tx, rule(cityRule("istanbul"))), 2, 3) // sms: NoEmail, Both. email: NoPhone, Landline, Both
}

func TestAudienceRecipients(t *testing.T) {
	// The kept user per recipient. Phone formats differ, the E.164 key is the same.
	phone := func(s string) *string { return &s }
	tests := []struct {
		name     string
		build    func(t *testing.T, tx pgx.Tx) (r segment.Rule, wantUser int64, wantFirst string)
		wantNone bool
	}{
		{
			name: "lowest matching opted-in user is kept, its first_name is used",
			build: func(t *testing.T, tx pgx.Tx) (segment.Rule, int64, string) {
				u1 := newUser(t, tx, "Outside", "ankara") // lowest id, does not match
				u2 := newUser(t, tx, "Kept", "istanbul")
				u3 := newUser(t, tx, "Other", "istanbul")
				setContact(t, tx, u1, strp("1@example.com"), phone("0532 111 22 33"))
				setContact(t, tx, u2, strp("2@example.com"), phone("+90 532 111 22 33"))
				setContact(t, tx, u3, strp("3@example.com"), phone("5321112233"))
				return rule(cityRule("istanbul")), u2, "Kept"
			},
		},
		{
			name: "one opt-out in the group blocks the send, even from a user outside the segment",
			build: func(t *testing.T, tx pgx.Tx) (segment.Rule, int64, string) {
				u1 := newUser(t, tx, "Outside", "ankara")
				u2 := newUser(t, tx, "Match", "istanbul")
				setContact(t, tx, u1, strp("1@example.com"), phone("0532 111 22 33"))
				setContact(t, tx, u2, strp("2@example.com"), phone("0532 111 22 33"))
				setConsent(t, tx, u1, "sms", "opted_out")
				return rule(cityRule("istanbul")), 0, ""
			},
			wantNone: true,
		},
		{
			name: "lowest user opted out and matches: the whole recipient is blocked",
			build: func(t *testing.T, tx pgx.Tx) (segment.Rule, int64, string) {
				u1 := newUser(t, tx, "Out", "istanbul")
				u2 := newUser(t, tx, "Other", "istanbul")
				setContact(t, tx, u1, strp("1@example.com"), phone("0532 111 22 33"))
				setContact(t, tx, u2, strp("2@example.com"), phone("0532 111 22 33"))
				setConsent(t, tx, u1, "sms", "opted_out")
				return rule(cityRule("istanbul")), 0, ""
			},
			wantNone: true,
		},
		{
			name: "a user without a consent row is not a candidate and does not block",
			build: func(t *testing.T, tx pgx.Tx) (segment.Rule, int64, string) {
				u1 := newUser(t, tx, "NoRow", "istanbul")
				u2 := newUser(t, tx, "Kept", "istanbul")
				setContact(t, tx, u1, strp("1@example.com"), phone("0532 111 22 33"))
				setContact(t, tx, u2, strp("2@example.com"), phone("0532 111 22 33"))
				setConsent(t, tx, u1, "sms", "")
				return rule(cityRule("istanbul")), u2, "Kept"
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tx := beginTx(t)
			r, wantUser, wantFirst := tc.build(t, tx)
			got := recipients(t, tx, delivery.SMS, frag(t, r))
			if tc.wantNone {
				if len(got) != 0 {
					t.Fatalf("want no recipient, got %+v", got)
				}
				return
			}
			if len(got) != 1 || got[0].UserID != wantUser || got[0].FirstName != wantFirst || got[0].Recipient != "+905321112233" {
				t.Fatalf("got %+v, want user %d %q +905321112233", got, wantUser, wantFirst)
			}
		})
	}
}

func TestAudienceDedupeIsPerChannel(t *testing.T) {
	tx := beginTx(t)
	u1 := newUser(t, tx, "A", "istanbul")
	u2 := newUser(t, tx, "B", "istanbul")
	// Same phone, different email: one SMS recipient, two email recipients.
	setContact(t, tx, u1, strp("a@example.com"), strp("0532 111 22 33"))
	setContact(t, tx, u2, strp("B@Example.com "), strp("0532 111 22 33"))
	wantCounts(t, counts(t, tx, rule(cityRule("istanbul"))), 1, 2)

	// Same email after normalization, different phone: two SMS recipients, one email recipient.
	setContact(t, tx, u1, strp("same@example.com"), strp("0532 111 22 33"))
	setContact(t, tx, u2, strp(" SAME@example.com"), strp("0532 111 22 44"))
	wantCounts(t, counts(t, tx, rule(cityRule("istanbul"))), 2, 1)
}

func TestAudienceAllWithoutRule(t *testing.T) {
	// A TRUE fragment gives the consented total per channel. The preview uses it for the 50% warning (D-03).
	tx := beginTx(t)
	newUser(t, tx, "A", "istanbul")
	out := newUser(t, tx, "B", "ankara")
	setConsent(t, tx, out, "sms", "opted_out")
	got, err := delivery.CountAudience(context.Background(), tx, segment.All())
	if err != nil {
		t.Fatal(err)
	}
	wantCounts(t, got, 1, 2)
}

func TestAudienceUnknownChannel(t *testing.T) {
	if _, _, err := delivery.AudienceQuery(delivery.Channel("push"), segment.All()); err == nil {
		t.Fatal("want error")
	}
}

// D-04: the name budget at generation is the longest first_name of the kept users per channel.
// It runs the same audience function. Runes, not bytes.
func TestMaxFirstNameRunes(t *testing.T) {
	tx := beginTx(t)
	ctx := context.Background()
	newUser(t, tx, "Şule", "konya") // 4 runes, 6 bytes
	long := newUser(t, tx, "Muhammed Abdurrahman Süleyman", "konya")
	setConsent(t, tx, long, "sms", "opted_out") // email only
	noEmail := newUser(t, tx, "Çağlar Buğra", "konya")
	setContact(t, tx, noEmail, nil, strp("0532 900 00 01")) // sms only
	kept := newUser(t, tx, "Ali", "konya")
	dup := newUser(t, tx, "Uzun İsimli Kullanıcı Adı X", "konya") // same phone as kept, higher id: not kept on sms
	setContact(t, tx, kept, strp("kept@example.com"), strp("0532 900 00 02"))
	setContact(t, tx, dup, strp("dup@example.com"), strp("+90 532 900 00 02"))
	outside := newUser(t, tx, "Yalnızca Ankara Kullanıcısı Uzun Ad", "ankara")
	_ = outside

	got, err := delivery.MaxFirstNameRunes(ctx, tx, frag(t, rule(cityRule("konya"))))
	if err != nil {
		t.Fatal(err)
	}
	if got.SMS != 12 || got.Email != 29 {
		t.Fatalf("got sms=%d email=%d, want 12 and 29", got.SMS, got.Email)
	}

	empty, err := delivery.MaxFirstNameRunes(ctx, tx, frag(t, rule(cityRule("eskisehir"))))
	if err != nil {
		t.Fatal(err)
	}
	if empty.SMS != 0 || empty.Email != 0 {
		t.Fatalf("empty audience = %+v", empty)
	}
}
