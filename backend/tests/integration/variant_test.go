package integration

import (
	"context"
	"crypto/md5" //nolint:gosec // Not security. The same hash as the SQL expression of the A/B assignment (D-14).
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ynskaydan/smart-campaign-composer/backend/internal/campaign"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/content"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/delivery"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/llm"
)

// A/B variants (D-14). The assignment is a fixed SQL expression in the fan-out. These tests compute the
// same hash in Go and compare it with the stored variant.

// variantOf is the Go form of the SQL expression: md5 of "campaign_id:user_id", first 8 hex digits, even gives a.
func variantOf(campaignID, userID int64) string {
	sum := md5.Sum([]byte(fmt.Sprintf("%d:%d", campaignID, userID))) //nolint:gosec // see import.
	n, err := strconv.ParseUint(hex.EncodeToString(sum[:])[:8], 16, 64)
	if err != nil {
		panic(err)
	}
	if n%2 == 0 {
		return content.VariantA
	}
	return content.VariantB
}

type variantRow struct {
	UserID  int64
	Channel string
	Variant string
}

func variantRows(t *testing.T, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, cid int64) []variantRow {
	t.Helper()
	rows, err := q.Query(context.Background(), `SELECT user_id, channel, variant FROM deliveries WHERE campaign_id = $1 ORDER BY channel, user_id`, cid)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []variantRow
	for rows.Next() {
		var r variantRow
		if err := rows.Scan(&r.UserID, &r.Channel, &r.Variant); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// manyUsers adds n opted-in Konya users with a phone and an email.
func manyUsers(t *testing.T, tx pgx.Tx, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		newUser(t, tx, fmt.Sprintf("U%d", i), "konya")
	}
}

// The bit cast gives a non-negative number for a hash with the high bit set. Without it % 2 could be negative.
func TestVariantHashBitCast(t *testing.T) {
	tx := beginTx(t)
	var n int64
	if err := tx.QueryRow(context.Background(), `SELECT (('x' || 'ffffffff')::bit(32)::bigint)`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 4294967295 {
		t.Fatalf("'xffffffff'::bit(32)::bigint = %d, want 4294967295", n)
	}
	if err := tx.QueryRow(context.Background(), `SELECT (('x' || '80000001')::bit(32)::bigint) % 2`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("0x80000001 %% 2 = %d, err %v, want 1", n, err)
	}
}

func TestABAssignmentEqualsGoHash(t *testing.T) {
	tx := beginTx(t)
	ctx := context.Background()
	manyUsers(t, tx, 300)
	cid := newCampaignRow(t, tx)
	got, err := delivery.CreateRows(ctx, tx, cid, time.Time{}, true, fragRows(t, konyaRule()))
	if err != nil {
		t.Fatal(err)
	}
	wantCounts(t, got, 300, 300)

	rows := variantRows(t, tx, cid)
	byVariant := map[string]int{}
	byUser := map[int64]string{}
	for _, r := range rows {
		if want := variantOf(cid, r.UserID); r.Variant != want {
			t.Fatalf("user %d on %s: variant %q, Go hash says %q", r.UserID, r.Channel, r.Variant, want)
		}
		byVariant[r.Variant]++
		// The same user has the same variant on SMS and on email.
		if prev, ok := byUser[r.UserID]; ok && prev != r.Variant {
			t.Fatalf("user %d has variant %s and %s", r.UserID, prev, r.Variant)
		}
		byUser[r.UserID] = r.Variant
	}
	// About half. The split is not exact. 600 rows from 300 users: a wide band keeps the test stable.
	for _, v := range []string{content.VariantA, content.VariantB} {
		if n := byVariant[v]; n < 600*35/100 || n > 600*65/100 {
			t.Fatalf("variant %s has %d of 600 rows, want about half (%v)", v, n, byVariant)
		}
	}
	// The campaign id is in the hash: another campaign splits the same users in another way.
	other := newCampaignRow(t, tx)
	if _, err := delivery.CreateRows(ctx, tx, other, time.Time{}, true, fragRows(t, konyaRule())); err != nil {
		t.Fatal(err)
	}
	differs := false
	for _, r := range variantRows(t, tx, other) {
		if r.Variant != byUser[r.UserID] {
			differs = true
			break
		}
	}
	if !differs {
		t.Fatal("two campaigns gave the same split for 300 users")
	}
}

func TestNoABEveryRowIsVariantA(t *testing.T) {
	tx := beginTx(t)
	manyUsers(t, tx, 60)
	cid := newCampaignRow(t, tx)
	if _, err := delivery.CreateRows(context.Background(), tx, cid, time.Time{}, false, fragRows(t, konyaRule())); err != nil {
		t.Fatal(err)
	}
	rows := variantRows(t, tx, cid)
	if len(rows) != 120 {
		t.Fatalf("rows = %d, want 120", len(rows))
	}
	for _, r := range rows {
		if r.Variant != content.VariantA {
			t.Fatalf("row %+v: want variant a without A/B", r)
		}
	}
}

// The fan-out keeps the lowest user_id of a dedupe group (D-07). The variant is the one of that user.
func TestABVariantIsOfTheKeptUser(t *testing.T) {
	tx := beginTx(t)
	str := func(s string) *string { return &s }
	kept, dups := map[int64]bool{}, map[int64]bool{}
	var keptIDs, dupIDs []int64
	for i := 0; i < 40; i++ {
		k, d := newUser(t, tx, "Kept", "konya"), newUser(t, tx, "Dup", "konya") // d has the higher id and the same phone
		setContact(t, tx, k, str(fmt.Sprintf("k%d@example.com", i)), str(fmt.Sprintf("0532 100 00 %02d", i)))
		setContact(t, tx, d, str(fmt.Sprintf("d%d@example.com", i)), str(fmt.Sprintf("+90 532 100 00 %02d", i)))
		kept[k], dups[d] = true, true
		keptIDs, dupIDs = append(keptIDs, k), append(dupIDs, d)
	}
	cid := newCampaignRow(t, tx)
	if _, err := delivery.CreateRows(context.Background(), tx, cid, time.Time{}, true, fragRows(t, konyaRule())); err != nil {
		t.Fatal(err)
	}
	// The test is only useful when the two users of some pair have different variants.
	differ := 0
	for i := range keptIDs {
		if variantOf(cid, keptIDs[i]) != variantOf(cid, dupIDs[i]) {
			differ++
		}
	}
	if differ == 0 {
		t.Fatal("no pair has two variants: the test proves nothing")
	}
	smsOfKept := 0
	for _, r := range variantRows(t, tx, cid) {
		if r.Variant != variantOf(cid, r.UserID) {
			t.Fatalf("%+v: variant is not the one of the stored user", r)
		}
		if r.Channel == "sms" {
			if dups[r.UserID] {
				t.Fatalf("user %d should be dropped by the sms dedupe (D-07)", r.UserID)
			}
			if kept[r.UserID] {
				smsOfKept++
			}
		}
	}
	if smsOfKept != 40 {
		t.Fatalf("sms rows of kept users = %d, want 40", smsOfKept)
	}
}

// The copy migration keeps old content as the set (a, tr). The test runs the Down and the Up part of the
// migration file inside the test transaction. PostgreSQL DDL is transactional, so the rollback restores the schema.
func TestCopyMigrationKeepsContent(t *testing.T) {
	raw, err := os.ReadFile("../../db/migrations/20261201100000_ab_variants.sql")
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	up, down, ok := strings.Cut(text, "-- +goose Down")
	if !ok {
		t.Fatal("migration has no Down part")
	}
	_, up, ok = strings.Cut(up, "-- +goose Up")
	if !ok {
		t.Fatal("migration has no Up part")
	}
	tx := beginTx(t)
	ctx := context.Background()
	if _, err := tx.Exec(ctx, down); err != nil {
		t.Fatalf("Down: %v", err)
	}
	// The old schema: content on campaigns.
	var withContent, noSubject, noContent int64
	insert := func(sms, subject, body any, source any) int64 {
		var id int64
		if err := tx.QueryRow(ctx, `INSERT INTO campaigns (brief, segment_rule, sms_text, email_subject, email_body, discount_percent, content_source)
			VALUES ('b', '{}', $1, $2, $3, 30, $4) RETURNING id`, sms, subject, body, source).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	withContent = insert("Merhaba {{first_name}} %30", "Konu", "Gövde", "llm")
	noSubject = insert("Sadece SMS %30", nil, nil, "human")
	noContent = insert(nil, nil, nil, nil)
	if _, err := tx.Exec(ctx, up); err != nil {
		t.Fatalf("Up: %v", err)
	}

	type set struct{ variant, lang, sms, subject, body string }
	read := func(id int64) []set {
		rows, err := tx.Query(ctx, `SELECT variant, lang, sms_text, email_subject, email_body FROM campaign_contents WHERE campaign_id = $1`, id)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []set
		for rows.Next() {
			var s set
			if err := rows.Scan(&s.variant, &s.lang, &s.sms, &s.subject, &s.body); err != nil {
				t.Fatal(err)
			}
			out = append(out, s)
		}
		return out
	}
	if got := read(withContent); len(got) != 1 || got[0] != (set{"a", "tr", "Merhaba {{first_name}} %30", "Konu", "Gövde"}) {
		t.Fatalf("campaign with content: %+v", got)
	}
	if got := read(noSubject); len(got) != 1 || got[0] != (set{"a", "tr", "Sadece SMS %30", "", ""}) {
		t.Fatalf("campaign with an SMS only: %+v", got)
	}
	if got := read(noContent); len(got) != 0 {
		t.Fatalf("campaign without content got sets: %+v", got)
	}
	// content_source and discount_percent stay on the campaign. A/B is off.
	var source *string
	var discount *int
	var ab bool
	if err := tx.QueryRow(ctx, `SELECT content_source, discount_percent, ab_enabled FROM campaigns WHERE id = $1`, withContent).Scan(&source, &discount, &ab); err != nil {
		t.Fatal(err)
	}
	if source == nil || *source != "llm" || discount == nil || *discount != 30 || ab {
		t.Fatalf("campaign row: source %v discount %v ab %v", source, discount, ab)
	}
	// The columns are gone.
	if _, err := tx.Exec(ctx, `SAVEPOINT s`); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `SELECT sms_text FROM campaigns`); err == nil {
		t.Fatal("campaigns.sms_text still exists")
	}
}

// ---- service level ----

func abService(tx pgx.Tx) *campaign.Service { return service(tx, llm.Mock{}) }

func enableAB(t *testing.T, s *campaign.Service, v campaign.View) campaign.View {
	t.Helper()
	out, err := s.SaveSettings(context.Background(), v.ID, v.Version, true)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func variantB() content.Content {
	return content.Content{
		SMSText:         "{{first_name}}, fırsatı kaçırma! %30 indirim seni bekliyor.",
		EmailSubject:    "{{first_name}}, %30 indirim var",
		EmailBody:       "Merhaba {{first_name}},\nBu fırsat kısa süre geçerli. %30 indirim var.",
		DiscountPercent: pct(30),
	}
}

func TestSaveSettingsGuard(t *testing.T) {
	tx := beginTx(t)
	ctx := context.Background()
	manyUsers(t, tx, 3)
	s := abService(tx)
	v := create(t, s)
	if v.ABEnabled {
		t.Fatal("a new campaign has A/B off")
	}
	on, err := s.SaveSettings(ctx, v.ID, v.Version, true)
	if err != nil || !on.ABEnabled || on.Version != v.Version+1 {
		t.Fatalf("view = %+v, err %v", on, err)
	}
	if _, err := s.SaveSettings(ctx, v.ID, v.Version, false); !errors.Is(err, campaign.ErrConflict) {
		t.Fatalf("stale version: err = %v, want ErrConflict", err)
	}
	if _, err := s.SaveSettings(ctx, 999999, 0, true); !errors.Is(err, campaign.ErrNotFound) {
		t.Fatalf("unknown id: err = %v, want ErrNotFound", err)
	}
	// After approval the settings cannot change (D-06).
	off, err := s.SaveSettings(ctx, v.ID, on.Version, false)
	if err != nil {
		t.Fatal(err)
	}
	ed := editGood(t, s, off)
	if _, err := s.Approve(ctx, ed.ID, ed.Version, audience(t, tx), ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveSettings(ctx, ed.ID, ed.Version+1, true); !errors.Is(err, campaign.ErrNotEditable) {
		t.Fatalf("approved campaign: err = %v, want ErrNotEditable", err)
	}
}

// With A/B on, the model call asks for all four sets (2 variants times 2 languages) and the campaign stores them (mock LLM).
func TestABGenerateStoresAllSets(t *testing.T) {
	tx := beginTx(t)
	manyUsers(t, tx, 5)
	s := abService(tx)
	v := enableAB(t, s, create(t, s))
	got, err := s.GenerateContent(context.Background(), v.ID, v.Version, "", func(content.Event) {})
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != campaign.StatusDraft || got.Content == nil || len(got.Content.Sets) != 4 {
		t.Fatalf("status %s, content %+v, issues %+v", got.Status, got.Content, got.Issues)
	}
	// Table order: a/tr, a/en, b/tr, b/en.
	a, b := got.Content.Sets[0], got.Content.Sets[2]
	if a.Variant != "a" || b.Variant != "b" || a.Lang != "tr" || b.Lang != "tr" || a.SMSText == b.SMSText ||
		got.Content.Sets[1].Lang != "en" || got.Content.Sets[3].Lang != "en" {
		t.Fatalf("sets = %+v", got.Content.Sets)
	}
	for _, is := range got.Issues {
		if is.Severity == content.Block {
			t.Fatalf("blocking issue: %+v", is)
		}
	}
	// A regeneration replaces the sets as a whole. The table keeps four rows.
	again, err := s.GenerateContent(context.Background(), v.ID, got.Version, "", func(content.Event) {})
	if err != nil {
		t.Fatal(err)
	}
	if n := countOf(t, tx, `SELECT count(*) FROM campaign_contents WHERE campaign_id = $1`, again.ID); n != 4 {
		t.Fatalf("stored sets = %d, want 4", n)
	}
}

func TestABApproveSplitsRowsAndCountsVariants(t *testing.T) {
	tx := beginTx(t)
	ctx := context.Background()
	manyUsers(t, tx, 80)
	s := abService(tx)
	v := enableAB(t, s, create(t, s))
	v = edit(t, s, v, abEdit(goodContent(), variantB(), 30))
	exp := audience(t, tx)
	res, err := s.Approve(ctx, v.ID, v.Version, exp, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Campaign.Status != campaign.StatusApproved || !res.Campaign.ABEnabled {
		t.Fatalf("campaign = %+v", res.Campaign)
	}
	// The expected counts of D-06 stay per channel. The variants split them.
	var sms, email int
	seen := map[string]bool{}
	for _, vc := range res.Variants {
		sms += vc.SMS
		email += vc.Email
		seen[vc.Variant] = true
		if vc.SMS == 0 || vc.Email == 0 {
			t.Errorf("variant %s has no rows on a channel: %+v", vc.Variant, vc)
		}
	}
	if sms != exp.SMS || email != exp.Email || !seen["a"] || !seen["b"] || len(res.Variants) != 2 {
		t.Fatalf("variants = %+v, expected %+v", res.Variants, exp)
	}
	for _, r := range variantRows(t, tx, v.ID) {
		if r.Variant != variantOf(v.ID, r.UserID) {
			t.Fatalf("row %+v: variant is not the Go hash", r)
		}
	}
}

func TestApproveWithoutABHasOneVariant(t *testing.T) {
	tx := beginTx(t)
	manyUsers(t, tx, 10)
	s := abService(tx)
	v := draftWithContent(t, s)
	res, err := s.Approve(context.Background(), v.ID, v.Version, audience(t, tx), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Variants) != 1 || res.Variants[0].Variant != "a" || res.Variants[0].SMS != 10 || res.Variants[0].Email != 10 {
		t.Fatalf("variants = %+v", res.Variants)
	}
}

// A required set that is missing blocks the approval with missing_set. Nothing is written (D-14, D-06).
func TestApproveMissingSetBlocks(t *testing.T) {
	tx := beginTx(t)
	ctx := context.Background()
	manyUsers(t, tx, 6)
	s := abService(tx)
	v := draftWithContent(t, s) // content for variant a only
	v, err := s.SaveSettings(ctx, v.ID, v.Version, true)
	if err != nil {
		t.Fatal(err)
	}
	// The read model shows the block. The status stays draft: the settings change does not touch it.
	got, err := s.Get(ctx, v.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != campaign.StatusDraft || len(got.Content.Sets) != 2 {
		t.Fatalf("status %s, sets %d", got.Status, len(got.Content.Sets))
	}
	if !hasIssue(got.Issues, content.CodeMissingSet, "b") {
		t.Fatalf("issues = %+v, want missing_set for b", got.Issues)
	}
	_, err = s.Approve(ctx, v.ID, v.Version, audience(t, tx), "")
	var blocked *campaign.BlockedError
	if !errors.As(err, &blocked) || !hasIssue(blocked.Issues, content.CodeMissingSet, "b") {
		t.Fatalf("err = %v, want BlockedError with missing_set", err)
	}
	if n := countOf(t, tx, `SELECT count(*) FROM deliveries WHERE campaign_id = $1`, v.ID); n != 0 {
		t.Fatalf("a blocked approval wrote %d rows", n)
	}
	if st, ver := campaignState(t, tx, v.ID); st != campaign.StatusDraft || ver != v.Version {
		t.Fatalf("state = %s v%d", st, ver)
	}
}

func hasIssue(is []content.Issue, code, variant string) bool {
	for _, i := range is {
		if i.Code == code && i.Variant == variant {
			return true
		}
	}
	return false
}

// A human edit that leaves out a required set is saved. It goes to needs_review with a missing_set block.
func TestEditWithMissingSetIsNeedsReview(t *testing.T) {
	tx := beginTx(t)
	manyUsers(t, tx, 4)
	s := abService(tx)
	v := enableAB(t, s, create(t, s))
	g := goodContent()
	out := edit(t, s, v, oneSetEdit(g.SMSText, g.EmailSubject, g.EmailBody, 30))
	if out.Status != campaign.StatusNeedsReview || !hasIssue(out.Issues, content.CodeMissingSet, "b") {
		t.Fatalf("status %s, issues %+v", out.Status, out.Issues)
	}
	// The marketer completes the sets. The campaign is a draft again.
	out = edit(t, s, out, abEdit(g, variantB(), 30))
	if out.Status != campaign.StatusDraft || len(out.Content.Sets) != 4 {
		t.Fatalf("status %s, sets %d, issues %+v", out.Status, len(out.Content.Sets), out.Issues)
	}
}

// A set that the campaign does not require, an unknown set or a repeated set is rejected. Nothing changes.
func TestEditRejectsBadSets(t *testing.T) {
	tx := beginTx(t)
	manyUsers(t, tx, 2)
	s := abService(tx)
	v := create(t, s) // A/B off: only variant a is required
	g := goodContent()
	bad := map[string]campaign.Edit{
		"variant b without A/B": abEdit(g, variantB(), 30),
		"no set":                {DiscountPercent: 30, Sets: []content.SetTexts{}},
		"unknown variant":       {DiscountPercent: 30, Sets: []content.SetTexts{{Variant: "c", Lang: "tr", SMSText: "x", EmailSubject: "x", EmailBody: "x"}}},
		"unknown language":      {DiscountPercent: 30, Sets: []content.SetTexts{{Variant: "a", Lang: "de", SMSText: "x", EmailSubject: "x", EmailBody: "x"}}},
		"repeated set": {DiscountPercent: 30, Sets: []content.SetTexts{
			{Variant: "a", Lang: "tr", SMSText: "x", EmailSubject: "x", EmailBody: "x"},
			{Variant: "a", Lang: "tr", SMSText: "y", EmailSubject: "y", EmailBody: "y"}}},
	}
	for name, e := range bad {
		if _, err := s.EditContent(context.Background(), v.ID, v.Version, e); !errors.Is(err, campaign.ErrInvalidSets) {
			t.Errorf("%s: err = %v, want ErrInvalidSets", name, err)
		}
	}
	if st, ver := campaignState(t, tx, v.ID); st != campaign.StatusDraft || ver != v.Version {
		t.Fatalf("a rejected edit changed the campaign: %s v%d", st, ver)
	}
	if n := countOf(t, tx, `SELECT count(*) FROM campaign_contents WHERE campaign_id = $1`, v.ID); n != 0 {
		t.Fatalf("a rejected edit stored %d sets", n)
	}
}

// Switching A/B off and on keeps the stored sets. The view shows only the required ones.
func TestToggleABKeepsStoredSets(t *testing.T) {
	tx := beginTx(t)
	ctx := context.Background()
	manyUsers(t, tx, 4)
	s := abService(tx)
	v := enableAB(t, s, create(t, s))
	v = edit(t, s, v, abEdit(goodContent(), variantB(), 30))
	off, err := s.SaveSettings(ctx, v.ID, v.Version, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(off.Content.Sets) != 2 || off.Content.Sets[0].Variant != "a" || off.Content.Sets[1].Variant != "a" || content.HasBlock(off.Issues) {
		t.Fatalf("A/B off: sets %+v issues %+v", off.Content.Sets, off.Issues)
	}
	if n := countOf(t, tx, `SELECT count(*) FROM campaign_contents WHERE campaign_id = $1`, v.ID); n != 4 {
		t.Fatalf("stored sets = %d, want 4", n)
	}
	on, err := s.SaveSettings(ctx, v.ID, off.Version, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(on.Content.Sets) != 4 || content.HasBlock(on.Issues) {
		t.Fatalf("A/B on: sets %d issues %+v", len(on.Content.Sets), on.Issues)
	}
	// Approval with A/B off creates only variant a rows, although variant b is stored.
	offAgain, err := s.SaveSettings(ctx, v.ID, on.Version, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(ctx, v.ID, offAgain.Version, audience(t, tx), ""); err != nil {
		t.Fatal(err)
	}
	if n := countOf(t, tx, `SELECT count(*) FROM deliveries WHERE campaign_id = $1 AND variant = 'b'`, v.ID); n != 0 {
		t.Fatalf("%d rows of variant b without A/B", n)
	}
}

// A validator rule applies to variant b like to variant a: another percentage blocks LLM output of b (D-05).
func TestABRepairNamesTheSet(t *testing.T) {
	tx := beginTx(t)
	manyUsers(t, tx, 3)
	bad := variantB()
	bad.EmailSubject = "{{first_name}}, %50 indirim"
	first := setsJSON(t, pct(30), map[content.Set]content.Content{
		setATR: goodContent(), setAEN: goodContentEN(), setBTR: bad, setBEN: variantBEN()})
	second := setsJSON(t, pct(30), map[content.Set]content.Content{
		setATR: goodContent(), setAEN: goodContentEN(), setBTR: variantB(), setBEN: variantBEN()})
	fake := &scripted{texts: []string{first, second}}
	s := service(tx, fake)
	v := enableAB(t, s, create(t, s))
	got, err := s.GenerateContent(context.Background(), v.ID, v.Version, "", func(content.Event) {})
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != campaign.StatusDraft || len(fake.users) != 2 {
		t.Fatalf("status %s, calls %d", got.Status, len(fake.users))
	}
	if !strings.Contains(fake.users[1], "[set b/tr] email_subject:") {
		t.Fatalf("repair prompt = %s", fake.users[1])
	}
}
