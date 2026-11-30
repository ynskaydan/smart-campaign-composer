package integration

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ynskaydan/smart-campaign-composer/backend/internal/campaign"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/content"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/delivery"
)

// Content in the language of the user (D-15). The audience query selects the language of the kept user.
// The fan-out writes it to the delivery row.

func setLanguage(t *testing.T, tx pgx.Tx, uid int64, lang string) {
	t.Helper()
	if _, err := tx.Exec(context.Background(), `UPDATE users SET language = $1 WHERE id = $2`, lang, uid); err != nil {
		t.Fatal(err)
	}
}

type langRow struct {
	UserID  int64
	Channel string
	Lang    string
}

func langRows(t *testing.T, tx pgx.Tx, cid int64) []langRow {
	t.Helper()
	rows, err := tx.Query(context.Background(), `SELECT user_id, channel, lang FROM deliveries WHERE campaign_id = $1 ORDER BY channel, user_id`, cid)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []langRow
	for rows.Next() {
		var r langRow
		if err := rows.Scan(&r.UserID, &r.Channel, &r.Lang); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestLanguageDefaultsAreTurkish(t *testing.T) {
	tx := beginTx(t)
	ctx := context.Background()
	uid := newUser(t, tx, "A", "konya")
	var lang string
	if err := tx.QueryRow(ctx, `SELECT language FROM users WHERE id = $1`, uid).Scan(&lang); err != nil || lang != "tr" {
		t.Fatalf("users.language = %q, %v, want tr", lang, err)
	}
	cid := newCampaignRow(t, tx)
	if _, err := tx.Exec(ctx, `INSERT INTO deliveries (campaign_id, user_id, channel, recipient, first_name) VALUES ($1, $2, 'sms', '+905320000000', 'A')`, cid, uid); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRow(ctx, `SELECT lang FROM deliveries WHERE campaign_id = $1`, cid).Scan(&lang); err != nil || lang != "tr" {
		t.Fatalf("deliveries.lang = %q, %v, want tr", lang, err)
	}
	// The tables accept only the fixed languages.
	if _, err := tx.Exec(ctx, `SAVEPOINT s`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `UPDATE users SET language = 'de' WHERE id = $1`, uid); err == nil {
		t.Fatal("users.language accepted de")
	}
}

// The audience query returns the language of the kept user (D-15). One audience function: the count uses it too.
func TestAudienceSelectsLanguage(t *testing.T) {
	tx := beginTx(t)
	tr := newUser(t, tx, "Tr", "konya")
	en := newUser(t, tx, "En", "konya")
	setLanguage(t, tx, en, "en")
	got := recipients(t, tx, delivery.SMS, frag(t, konyaRule()))
	if len(got) != 2 {
		t.Fatalf("recipients = %+v", got)
	}
	for _, r := range got {
		want := map[int64]string{tr: "tr", en: "en"}[r.UserID]
		if r.Lang != want {
			t.Errorf("user %d: lang %q, want %q", r.UserID, r.Lang, want)
		}
	}
}

// In a dedupe group with mixed languages the row has the language of the kept user: the lowest user_id (D-07, D-15).
func TestFanOutLanguageOfKeptUserInMixedGroup(t *testing.T) {
	tx := beginTx(t)
	str := func(s string) *string { return &s }
	// Group 1: the kept user is Turkish, the dropped one English.
	keptTR, dropEN := newUser(t, tx, "KeptTR", "konya"), newUser(t, tx, "DropEN", "konya")
	setContact(t, tx, keptTR, str("g1k@example.com"), str("0532 000 00 01"))
	setContact(t, tx, dropEN, str("g1d@example.com"), str("+90 532 000 00 01"))
	setLanguage(t, tx, dropEN, "en")
	// Group 2: the kept user is English, the dropped one Turkish.
	keptEN, dropTR := newUser(t, tx, "KeptEN", "konya"), newUser(t, tx, "DropTR", "konya")
	setContact(t, tx, keptEN, str("g2k@example.com"), str("0532 000 00 02"))
	setContact(t, tx, dropTR, str("g2d@example.com"), str("+90 532 000 00 02"))
	setLanguage(t, tx, keptEN, "en")

	cid := newCampaignRow(t, tx)
	if _, err := delivery.CreateRows(context.Background(), tx, cid, time.Time{}, false, fragRows(t, konyaRule())); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{ // channel/user -> lang
		fmt.Sprintf("sms/%d", keptTR): "tr", fmt.Sprintf("sms/%d", keptEN): "en",
		// Email has no dedupe here: each user has an own address and keeps the own language.
		fmt.Sprintf("email/%d", keptTR): "tr", fmt.Sprintf("email/%d", dropEN): "en",
		fmt.Sprintf("email/%d", keptEN): "en", fmt.Sprintf("email/%d", dropTR): "tr",
	}
	got := map[string]string{}
	for _, r := range langRows(t, tx, cid) {
		got[fmt.Sprintf("%s/%d", r.Channel, r.UserID)] = r.Lang
	}
	if len(got) != len(want) {
		t.Fatalf("rows = %v, want %v", got, want)
	}
	for k, w := range want {
		if got[k] != w {
			t.Errorf("%s: lang %q, want %q", k, got[k], w)
		}
	}
}

func TestStatsByLanguage(t *testing.T) {
	tx := beginTx(t)
	ctx := context.Background()
	manyUsers(t, tx, 5)
	var ids []int64
	rows, err := tx.Query(ctx, `SELECT id FROM users ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	rows.Close()
	setLanguage(t, tx, ids[0], "en")
	setLanguage(t, tx, ids[1], "en")
	cid := newCampaignRow(t, tx)
	if _, err := delivery.CreateRows(ctx, tx, cid, time.Time{}, false, fragRows(t, konyaRule())); err != nil {
		t.Fatal(err)
	}
	st, err := delivery.Stats(ctx, tx, cid)
	if err != nil {
		t.Fatal(err)
	}
	if st.ByLang["tr"]["pending"] != 6 || st.ByLang["en"]["pending"] != 4 || st.ByStatus["pending"] != 10 {
		t.Fatalf("stats = %+v", st)
	}
}

func TestApproveCountsLanguages(t *testing.T) {
	tx := beginTx(t)
	ctx := context.Background()
	manyUsers(t, tx, 8)
	var ids []int64
	rows, _ := tx.Query(ctx, `SELECT id FROM users ORDER BY id`)
	for rows.Next() {
		var id int64
		_ = rows.Scan(&id)
		ids = append(ids, id)
	}
	rows.Close()
	for _, id := range ids[:3] {
		setLanguage(t, tx, id, "en")
	}
	s := abService(tx)
	v := enableAB(t, s, create(t, s))
	v = edit(t, s, v, abEdit(goodContent(), variantB(), 30))
	exp := audience(t, tx)
	res, err := s.Approve(ctx, v.ID, v.Version, exp, "")
	if err != nil {
		t.Fatal(err)
	}
	var sms, email int
	got := map[string]delivery.LangCounts{}
	for _, lc := range res.Languages {
		sms += lc.SMS
		email += lc.Email
		got[lc.Lang] = lc
	}
	if sms != exp.SMS || email != exp.Email {
		t.Fatalf("languages = %+v, expected %+v", res.Languages, exp)
	}
	if got["en"].SMS != 3 || got["en"].Email != 3 || got["tr"].SMS != 5 || got["tr"].Email != 5 {
		t.Fatalf("languages = %+v", res.Languages)
	}
	// Variants and languages count the same rows. There is one transaction, no second audience query.
	var vSMS int
	for _, vc := range res.Variants {
		vSMS += vc.SMS
	}
	if vSMS != sms {
		t.Fatalf("variant sms %d, language sms %d", vSMS, sms)
	}
}

// A language with 0 recipients sends nothing. Both languages stay required (D-15).
func TestApproveWithOnlyTurkishUsers(t *testing.T) {
	tx := beginTx(t)
	manyUsers(t, tx, 4)
	s := abService(tx)
	v := draftWithContent(t, s)
	res, err := s.Approve(context.Background(), v.ID, v.Version, audience(t, tx), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Languages) != 1 || res.Languages[0].Lang != "tr" || res.Languages[0].SMS != 4 {
		t.Fatalf("languages = %+v", res.Languages)
	}
	if n := countOf(t, tx, `SELECT count(*) FROM deliveries WHERE campaign_id = $1 AND lang = 'en'`, v.ID); n != 0 {
		t.Fatalf("%d English rows without an English user", n)
	}
}

// A missing English set blocks the approval, even when every user is Turkish: the audience can change (D-15).
func TestMissingEnglishSetBlocks(t *testing.T) {
	tx := beginTx(t)
	ctx := context.Background()
	manyUsers(t, tx, 3)
	s := abService(tx)
	v := create(t, s)
	g := goodContent()
	out := edit(t, s, v, campaign.Edit{DiscountPercent: 30, Sets: []content.SetTexts{texts(setATR, g)}})
	if out.Status != campaign.StatusNeedsReview || !hasLangIssue(out.Issues, content.CodeMissingSet, "a", "en") {
		t.Fatalf("status %s, issues %+v", out.Status, out.Issues)
	}
	// The same content with the English set is a draft.
	out = edit(t, s, out, oneSetEdit(g.SMSText, g.EmailSubject, g.EmailBody, 30))
	if out.Status != campaign.StatusDraft {
		t.Fatalf("status %s, issues %+v", out.Status, out.Issues)
	}
	// Approval of a campaign that lost a set (rows deleted behind the service) is blocked and writes nothing.
	if _, err := tx.Exec(ctx, `DELETE FROM campaign_contents WHERE campaign_id = $1 AND lang = 'en'`, v.ID); err != nil {
		t.Fatal(err)
	}
	_, err := s.Approve(ctx, v.ID, out.Version, audience(t, tx), "")
	var blocked *campaign.BlockedError
	if !errors.As(err, &blocked) || !hasLangIssue(blocked.Issues, content.CodeMissingSet, "a", "en") {
		t.Fatalf("err = %v, want BlockedError with missing_set a/en", err)
	}
	if n := countOf(t, tx, `SELECT count(*) FROM deliveries WHERE campaign_id = $1`, v.ID); n != 0 {
		t.Fatalf("a blocked approval wrote %d rows", n)
	}
}

func hasLangIssue(is []content.Issue, code, variant, lang string) bool {
	for _, i := range is {
		if i.Code == code && i.Variant == variant && i.Lang == lang {
			return true
		}
	}
	return false
}

// The English format rule applies to the English set of a human edit as a warning, and to LLM output as a block (D-05, D-15).
func TestEnglishSetFormatBySource(t *testing.T) {
	tx := beginTx(t)
	manyUsers(t, tx, 3)
	s := abService(tx)
	v := create(t, s)
	g := goodContent()
	badEN := goodContentEN()
	badEN.SMSText = "Hi {{first_name}}, get %30 off today!"
	e := campaign.Edit{DiscountPercent: 30, Sets: []content.SetTexts{texts(setATR, g), texts(setAEN, badEN)}}
	out := edit(t, s, v, e)
	var sev content.Severity
	for _, is := range out.Issues {
		if is.Code == content.CodePercentFormat && is.Lang == "en" {
			sev = is.Severity
		}
	}
	if sev != content.Warning || out.Status != campaign.StatusDraft {
		t.Fatalf("human edit: severity %q, status %s, issues %+v", sev, out.Status, out.Issues)
	}
	// The same text from the model blocks and uses the repair attempts.
	badJSON := setsJSON(t, pct(30), map[content.Set]content.Content{setATR: g, setAEN: badEN})
	fake := &scripted{texts: []string{badJSON}}
	llmSvc := service(tx, fake)
	v2 := create(t, llmSvc)
	got, err := llmSvc.GenerateContent(context.Background(), v2.ID, v2.Version, "", func(content.Event) {})
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != campaign.StatusNeedsReview || len(fake.users) != 3 {
		t.Fatalf("model output: status %s, calls %d", got.Status, len(fake.users))
	}
}
