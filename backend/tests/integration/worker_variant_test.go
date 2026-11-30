package integration

import (
	"context"
	"testing"
	"time"
)

// The worker sends the text of the variant of each row (D-14).
func TestWorkerSendsTheTextOfTheVariant(t *testing.T) {
	fx := newFixture(t, 6, true)
	ctx := context.Background()
	if _, err := fx.pool.Exec(ctx, `INSERT INTO campaign_contents (campaign_id, variant, lang, sms_text, email_subject, email_body)
		VALUES ($1, 'b', 'tr', 'B-SMS {{first_name}}', 'B-Konu {{first_name}}', 'B-Gövde {{first_name}}')`, fx.cid); err != nil {
		t.Fatal(err)
	}
	// Users 1..3 get variant b on both channels. The others keep variant a.
	if _, err := fx.pool.Exec(ctx, `UPDATE deliveries SET variant = 'b' WHERE campaign_id = $1 AND user_id = ANY($2)`, fx.cid, fx.users[:3]); err != nil {
		t.Fatal(err)
	}
	prov := newFakeProv(t, nil)
	startWorker(t, fx, prov, newRecorder(), workerOpts{})
	waitFor(t, 20*time.Second, "12 rows sent", func() bool { return fx.stats(t)["sent"] == 12 })

	byKey := map[string]provReq{}
	for _, r := range prov.requests() {
		byKey[r.Key] = r
	}
	for i, u := range fx.users {
		sms, email := byKey[fx.key(u, "sms")], byKey[fx.key(u, "email")]
		name := "U" + string(rune('1'+i))
		wantSMS, wantSubject, wantBody := "Merhaba "+name+" %30", "Konu "+name, "Selam "+name
		if i < 3 {
			wantSMS, wantSubject, wantBody = "B-SMS "+name, "B-Konu "+name, "B-Gövde "+name
		}
		if sms.Body["text"] != wantSMS || email.Body["subject"] != wantSubject || email.Body["text"] != wantBody {
			t.Errorf("user %d: sms %q, subject %q, body %q; want %q, %q, %q",
				u, sms.Body["text"], email.Body["subject"], email.Body["text"], wantSMS, wantSubject, wantBody)
		}
	}
}

// A row whose set has no stored content is a permanent failure with "no content set". No request goes out.
// Approval validation makes this case impossible. The worker still fails safe (D-14).
func TestWorkerMissingSetIsPermanentFailure(t *testing.T) {
	fx := newFixture(t, 3, false)
	if _, err := fx.pool.Exec(context.Background(), `UPDATE deliveries SET variant = 'b' WHERE campaign_id = $1`, fx.cid); err != nil {
		t.Fatal(err)
	}
	prov := newFakeProv(t, nil)
	rec := newRecorder()
	startWorker(t, fx, prov, rec, workerOpts{})
	waitFor(t, 20*time.Second, "3 rows failed", func() bool { return fx.stats(t)["failed"] == 3 })

	if n := len(prov.requests()); n != 0 {
		t.Fatalf("provider got %d requests, want 0", n)
	}
	var bad int
	if err := fx.pool.QueryRow(context.Background(),
		`SELECT count(*) FROM deliveries WHERE campaign_id = $1 AND last_error = 'no content set'`, fx.cid).Scan(&bad); err != nil || bad != 3 {
		t.Fatalf("rows with last_error 'no content set': %d, err %v", bad, err)
	}
	if rec.count("sms", "failed") != 3 {
		t.Fatalf("failed counter = %d, want 3", rec.count("sms", "failed"))
	}
}

// The worker sends the set of the language of the row and the fallback name of that language (D-15).
func TestWorkerSendsTheLanguageOfTheRow(t *testing.T) {
	fx := newFixture(t, 4, true)
	ctx := context.Background()
	if _, err := fx.pool.Exec(ctx, `INSERT INTO campaign_contents (campaign_id, variant, lang, sms_text, email_subject, email_body)
		VALUES ($1, 'a', 'en', 'EN-SMS {{first_name}} 30%', 'EN-Subject {{first_name}}', 'EN-Body {{first_name}}')`, fx.cid); err != nil {
		t.Fatal(err)
	}
	// Users 1 and 2 are English. User 2 and user 3 have no first name.
	if _, err := fx.pool.Exec(ctx, `UPDATE deliveries SET lang = 'en' WHERE campaign_id = $1 AND user_id = ANY($2)`, fx.cid, fx.users[:2]); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.pool.Exec(ctx, `UPDATE deliveries SET first_name = '' WHERE campaign_id = $1 AND user_id = ANY($2)`, fx.cid, fx.users[1:3]); err != nil {
		t.Fatal(err)
	}
	prov := newFakeProv(t, nil)
	startWorker(t, fx, prov, newRecorder(), workerOpts{})
	waitFor(t, 20*time.Second, "8 rows sent", func() bool { return fx.stats(t)["sent"] == 8 })

	byKey := map[string]provReq{}
	for _, r := range prov.requests() {
		byKey[r.Key] = r
	}
	want := []struct{ sms, subject, body string }{
		{"EN-SMS U1 30%", "EN-Subject U1", "EN-Body U1"},                   // English, with a name
		{"EN-SMS Customer 30%", "EN-Subject Customer", "EN-Body Customer"}, // English, English fallback
		{"Merhaba Müşterimiz %30", "Konu Müşterimiz", "Selam Müşterimiz"},  // Turkish, Turkish fallback
		{"Merhaba U4 %30", "Konu U4", "Selam U4"},                          // Turkish, with a name
	}
	for i, u := range fx.users {
		sms, email := byKey[fx.key(u, "sms")], byKey[fx.key(u, "email")]
		if sms.Body["text"] != want[i].sms || email.Body["subject"] != want[i].subject || email.Body["text"] != want[i].body {
			t.Errorf("user %d: sms %q, subject %q, body %q; want %+v", u, sms.Body["text"], email.Body["subject"], email.Body["text"], want[i])
		}
	}
}

// An English row whose English set is missing fails with "no content set". No Turkish text goes to an English user (D-15).
func TestWorkerMissingLanguageSetIsPermanentFailure(t *testing.T) {
	fx := newFixture(t, 2, false)
	if _, err := fx.pool.Exec(context.Background(), `UPDATE deliveries SET lang = 'en' WHERE campaign_id = $1 AND user_id = $2`, fx.cid, fx.users[0]); err != nil {
		t.Fatal(err)
	}
	prov := newFakeProv(t, nil)
	startWorker(t, fx, prov, newRecorder(), workerOpts{})
	waitFor(t, 20*time.Second, "1 sent and 1 failed", func() bool { s := fx.stats(t); return s["sent"] == 1 && s["failed"] == 1 })
	if n := prov.keyCount(fx.key(fx.users[0], "sms")); n != 0 {
		t.Fatalf("the English row reached the provider %d times", n)
	}
	var e string
	if err := fx.pool.QueryRow(context.Background(), `SELECT last_error FROM deliveries WHERE id = $1`, fx.rowID(t, fx.users[0], "sms")).Scan(&e); err != nil || e != "no content set" {
		t.Fatalf("last_error = %q, %v", e, err)
	}
}
