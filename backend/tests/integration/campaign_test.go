package integration

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/ynskaydan/smart-campaign-composer/backend/internal/campaign"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/content"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/segment"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/store"
)

const campaignBrief = "Konya'daki kullanıcılara %30 indirim hatırlatması gönder."

// scripted is a fake content.Streamer. It answers from a list and records the prompts.
type scripted struct {
	texts []string
	users []string
}

func (s *scripted) StreamJSON(ctx context.Context, _, _, user string, _ map[string]any, _ string, onText func(string)) (string, string, string, error) {
	if err := ctx.Err(); err != nil {
		return "", "", "", err
	}
	s.users = append(s.users, user)
	text := s.texts[min(len(s.users), len(s.texts))-1]
	onText(text)
	return text, "end_turn", "", nil
}

var (
	setATR = content.Set{Variant: content.VariantA, Lang: content.LangTR}
	setAEN = content.Set{Variant: content.VariantA, Lang: content.LangEN}
	setBTR = content.Set{Variant: content.VariantB, Lang: content.LangTR}
	setBEN = content.Set{Variant: content.VariantB, Lang: content.LangEN}
)

// goodContentEN is valid English content for the set a/en (D-15).
func goodContentEN() content.Content {
	return content.Content{
		SMSText:         "Hi {{first_name}}, get 30% off today!",
		EmailSubject:    "{{first_name}}, 30% off",
		EmailBody:       "Hi {{first_name}},\nGet 30% off today.",
		DiscountPercent: pct(30),
		Lang:            content.LangEN,
	}
}

// variantBEN is valid English content for the set b/en.
func variantBEN() content.Content {
	return content.Content{
		SMSText:         "{{first_name}}, do not miss 30% off!",
		EmailSubject:    "30% off is waiting, {{first_name}}",
		EmailBody:       "Hi {{first_name}},\nThis offer ends soon. Get 30% off now.",
		DiscountPercent: pct(30),
		Lang:            content.LangEN,
	}
}

// contentJSON is the model output for a campaign without A/B: the set a/tr with the texts of c, and a/en (D-14, D-15).
func contentJSON(t *testing.T, c content.Content) string {
	t.Helper()
	return setsJSON(t, c.DiscountPercent, map[content.Set]content.Content{setATR: c, setAEN: goodContentEN()})
}

// setsJSON is the model output for the sets in the fixed table order.
func setsJSON(t *testing.T, discount *int, texts map[content.Set]content.Content) string {
	t.Helper()
	out := map[string]any{content.FieldDiscount: discount}
	for set, c := range texts {
		out[content.FieldName(content.FieldSMS, set)] = c.SMSText
		out[content.FieldName(content.FieldSubject, set)] = c.EmailSubject
		out[content.FieldName(content.FieldBody, set)] = c.EmailBody
	}
	b, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func texts(set content.Set, c content.Content) content.SetTexts {
	return content.SetTexts{Variant: set.Variant, Lang: set.Lang, SMSText: c.SMSText, EmailSubject: c.EmailSubject, EmailBody: c.EmailBody}
}

// oneSetEdit is a human edit for a campaign without A/B: the Turkish texts of variant a and the English ones (D-15).
func oneSetEdit(sms, subject, body string, discount int) campaign.Edit {
	return campaign.Edit{DiscountPercent: discount, Sets: []content.SetTexts{
		texts(setATR, content.Content{SMSText: sms, EmailSubject: subject, EmailBody: body}),
		texts(setAEN, goodContentEN())}}
}

// abEdit is a human edit of both variants in both languages. The Turkish texts are a and b.
func abEdit(a, b content.Content, discount int) campaign.Edit {
	return campaign.Edit{DiscountPercent: discount, Sets: []content.SetTexts{
		texts(setATR, a), texts(setAEN, goodContentEN()), texts(setBTR, b), texts(setBEN, variantBEN())}}
}

func goodContent() content.Content {
	return content.Content{
		SMSText:         "Merhaba {{first_name}}, bugün %30 indirim seni bekliyor!",
		EmailSubject:    "{{first_name}}, %30 indirim",
		EmailBody:       "Merhaba {{first_name}},\nBugün %30 indirim var.",
		DiscountPercent: pct(30),
	}
}

func pct(n int) *int { return &n }

// sameContent reports whether the view has the set a/tr with the texts and the discount of b.
func sameContent(a *campaign.ContentView, b content.Content) bool {
	if a == nil {
		return false
	}
	var t *campaign.SetView
	for i := range a.Sets {
		if a.Sets[i].Variant == content.VariantA && a.Sets[i].Lang == content.LangTR {
			t = &a.Sets[i]
		}
	}
	if t == nil {
		return false
	}
	if t.SMSText != b.SMSText || t.EmailSubject != b.EmailSubject || t.EmailBody != b.EmailBody {
		return false
	}
	if a.DiscountPercent == nil || b.DiscountPercent == nil {
		return a.DiscountPercent == b.DiscountPercent
	}
	return *a.DiscountPercent == *b.DiscountPercent
}

func badContent() content.Content {
	c := goodContent()
	c.SMSText = "Merhaba {{last_name}}, %30 indirim"
	return c
}

func konyaRule() segment.Rule { return rule(cityRule("konya")) }

func service(tx pgx.Tx, llm content.Streamer) *campaign.Service {
	// pgx.Tx.Begin opens a savepoint. A failed approval rolls back to it, and the test tx stays usable.
	return &campaign.Service{DB: tx, Tx: tx, LLM: llm, Now: func() time.Time { return now }}
}

func create(t *testing.T, s *campaign.Service) campaign.View {
	t.Helper()
	v, err := s.Create(context.Background(), campaignBrief, konyaRule())
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// The client sends the rule. Create validates it again before it saves.
func TestCampaignCreateRevalidatesRule(t *testing.T) {
	tx := beginTx(t)
	s := service(tx, &scripted{})
	var count int
	countRows := func() int {
		if err := tx.QueryRow(context.Background(), `SELECT count(*) FROM campaigns`).Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count
	}
	before := countRows()
	for _, r := range []segment.Rule{
		{},
		rule(segment.Predicate{Type: segment.AbandonedCart, Days: 0}),
		rule(segment.Predicate{Type: "drop_table"}),
		rule(bought(30), notBought(60)),
	} {
		_, err := s.Create(context.Background(), campaignBrief, r)
		var inv *campaign.InvalidRuleError
		if !errors.As(err, &inv) || len(inv.Errors) == 0 {
			t.Fatalf("rule %+v: err = %v", r, err)
		}
	}
	if _, err := s.Create(context.Background(), "  ", konyaRule()); err == nil {
		t.Fatal("empty brief must fail")
	}
	if countRows() != before {
		t.Fatal("an invalid request inserted a row")
	}

	v := create(t, s)
	if v.Status != campaign.StatusDraft || v.Version != 0 || v.Content != nil || v.RuleText == "" {
		t.Fatalf("view = %+v", v)
	}
	if len(v.Rule.Predicates) != 1 || v.Rule.Predicates[0].Cities[0] != "konya" {
		t.Fatalf("stored rule = %+v", v.Rule)
	}
}

func TestCampaignGenerateSavesLLMContent(t *testing.T) {
	tx := beginTx(t)
	newUser(t, tx, "Muhammed Abdurrahman Süleyman", "konya") // 29 runes
	fake := &scripted{texts: []string{contentJSON(t, goodContent())}}
	s := service(tx, fake)
	v := create(t, s)

	var events []content.Event
	got, err := s.GenerateContent(context.Background(), v.ID, v.Version, "", func(e content.Event) { events = append(events, e) })
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != campaign.StatusDraft || got.Version != 1 || got.Source != content.SourceLLM {
		t.Fatalf("view = %+v", got)
	}
	if got.Issues == nil {
		t.Fatal("issues must be an empty list, not nil (JSON null)")
	}
	if !sameContent(got.Content, goodContent()) || content.HasBlock(got.Issues) {
		t.Fatalf("content = %+v issues = %+v", got.Content, got.Issues)
	}
	// The stored rule gives the name budget of the audience (D-04).
	if !strings.Contains(fake.users[0], "counts as 29 characters") {
		t.Fatalf("prompt = %s", fake.users[0])
	}
	if got.Limits.SMSNameRunes != 29 {
		t.Fatalf("limits = %+v", got.Limits)
	}
	if len(events) == 0 || events[0].Type != content.EventAttempt {
		t.Fatalf("events = %+v", events)
	}
}

// The email name budget is the longest first_name on email (D-04). A subject that fits only
// without the name blocks at generation. One that is exactly 80 runes with the name passes.
func TestCampaignGenerateSubjectNameBudget(t *testing.T) {
	const fact = " %30"
	subject := func(pad int) string { return "{{first_name}}" + strings.Repeat("a", pad) + fact }
	for _, tc := range []struct {
		name   string
		pad    int
		status string
	}{
		{"80 runes with the name", 47, campaign.StatusDraft},
		{"81 runes with the name", 48, campaign.StatusNeedsReview},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tx := beginTx(t)
			newUser(t, tx, "Muhammed Abdurrahman Süleyman", "konya") // 29 runes
			c := goodContent()
			c.EmailSubject = subject(tc.pad)
			j := contentJSON(t, c)
			s := service(tx, &scripted{texts: []string{j, j, j}})
			v := create(t, s)
			got, err := s.GenerateContent(context.Background(), v.ID, v.Version, "", func(content.Event) {})
			if err != nil {
				t.Fatal(err)
			}
			if got.Limits.EmailNameRunes != 29 {
				t.Fatalf("limits = %+v", got.Limits)
			}
			if got.Status != tc.status {
				t.Fatalf("status = %s, want %s: %+v", got.Status, tc.status, got.Issues)
			}
			blocked := false
			for _, i := range got.Issues {
				blocked = blocked || i.Field == content.FieldSubject && i.Code == content.CodeTooLong && i.Severity == content.Block
			}
			if blocked != (tc.status == campaign.StatusNeedsReview) {
				t.Fatalf("subject too_long block = %v: %+v", blocked, got.Issues)
			}
		})
	}
}

// Repair budget used: status needs_review, source llm, and the read shows the blocking issues.
func TestCampaignNeedsReviewThenHumanEdit(t *testing.T) {
	tx := beginTx(t)
	newUser(t, tx, "Ali", "konya")
	bad := contentJSON(t, badContent())
	s := service(tx, &scripted{texts: []string{bad, bad, bad}})
	v := create(t, s)

	got, err := s.GenerateContent(context.Background(), v.ID, v.Version, "", func(content.Event) {})
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != campaign.StatusNeedsReview || got.Source != content.SourceLLM || !sameContent(got.Content, badContent()) {
		t.Fatalf("view = %+v", got)
	}
	read, err := s.Get(context.Background(), v.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !content.HasBlock(read.Issues) {
		t.Fatalf("needs_review read must show blocking issues: %+v", read.Issues)
	}

	// Human edit with another percentage: warning only, status draft, source human.
	edited, err := s.EditContent(context.Background(), v.ID, got.Version, oneSetEdit("Merhaba {{first_name}}, %30 indirim ve %100 memnuniyet!", "%30 indirim", "Merhaba {{first_name}}, %30 indirim.", 30))
	if err != nil {
		t.Fatal(err)
	}
	if edited.Status != campaign.StatusDraft || edited.Source != content.SourceHuman || edited.Version != got.Version+1 {
		t.Fatalf("view = %+v", edited)
	}
	if content.HasBlock(edited.Issues) || len(edited.Issues) == 0 {
		t.Fatalf("want warnings only: %+v", edited.Issues)
	}
	if *edited.Content.DiscountPercent != 30 {
		t.Fatal("a human edit sets discount_percent")
	}

	// A human edit with a blocking issue moves the campaign to needs_review.
	blocked, err := s.EditContent(context.Background(), v.ID, edited.Version, oneSetEdit("Merhaba {{last_name}}", "Konu %30", "Gövde", 30))
	if err != nil {
		t.Fatal(err)
	}
	if blocked.Status != campaign.StatusNeedsReview || !content.HasBlock(blocked.Issues) {
		t.Fatalf("view = %+v", blocked)
	}
}

// Broken JSON at the last attempt: the saved fields can pass the validator, but the read still blocks.
func TestCampaignNeedsReviewBrokenJSONStillBlocks(t *testing.T) {
	tx := beginTx(t)
	broken := `{"sms_text":"Merhaba {{first_name}}, %30 indirim","email_subject":"%30 indirim","email_body":"Merhaba, %30 indirim.","discount_percent":30`
	s := service(tx, &scripted{texts: []string{broken}})
	v := create(t, s)
	got, err := s.GenerateContent(context.Background(), v.ID, v.Version, "", func(content.Event) {})
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != campaign.StatusNeedsReview || !content.HasBlock(got.Issues) {
		t.Fatalf("view = %+v", got)
	}
}

func TestCampaignVersionAndStatusGuards(t *testing.T) {
	tx := beginTx(t)
	ctx := context.Background()
	fake := &scripted{texts: []string{contentJSON(t, goodContent())}}
	s := service(tx, fake)
	v := create(t, s)

	// Stale version: conflict before any LLM call.
	if _, err := s.GenerateContent(ctx, v.ID, v.Version+1, "", func(content.Event) {}); !errors.Is(err, campaign.ErrConflict) {
		t.Fatalf("err = %v", err)
	}
	if len(fake.users) != 0 {
		t.Fatal("a stale request must not call the LLM")
	}
	edit := oneSetEdit("Merhaba %30", "%30", "%30", 30)
	if _, err := s.EditContent(ctx, v.ID, v.Version+1, edit); !errors.Is(err, campaign.ErrConflict) {
		t.Fatalf("err = %v", err)
	}
	if _, err := s.Get(ctx, v.ID+1000000); !errors.Is(err, campaign.ErrNotFound) {
		t.Fatalf("err = %v", err)
	}

	// The SQL guard itself: a stale version changes 0 rows.
	q := store.New(tx)
	stale := store.SaveContentParams{ID: v.ID, Version: v.Version + 5, Status: campaign.StatusDraft}
	if _, err := q.SaveContent(ctx, stale); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("stale save: err = %v", err)
	}

	// After approval the content cannot change (D-06).
	if _, err := tx.Exec(ctx, `UPDATE campaigns SET status = 'approved' WHERE id = $1`, v.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.EditContent(ctx, v.ID, v.Version, edit); !errors.Is(err, campaign.ErrNotEditable) {
		t.Fatalf("err = %v", err)
	}
	if _, err := s.GenerateContent(ctx, v.ID, v.Version, "", func(content.Event) {}); !errors.Is(err, campaign.ErrNotEditable) {
		t.Fatalf("err = %v", err)
	}
	approved := store.SaveContentParams{ID: v.ID, Version: v.Version, Status: campaign.StatusDraft}
	if _, err := q.SaveContent(ctx, approved); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("save on approved: err = %v", err)
	}
}

// cancelling cancels the request while the model streams, like a closed tab.
type cancelling struct{ cancel context.CancelFunc }

func (c cancelling) StreamJSON(ctx context.Context, _, _, _ string, _ map[string]any, _ string, onText func(string)) (string, string, string, error) {
	onText(`{"sms_text":"Mer`)
	c.cancel()
	return "", "", "", ctx.Err()
}

// A cancelled request saves nothing (D-05 F7).
func TestCampaignGenerateCancelledSavesNothing(t *testing.T) {
	tx := beginTx(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := service(tx, cancelling{cancel})
	v := create(t, s)
	if _, err := s.GenerateContent(ctx, v.ID, v.Version, "", func(content.Event) {}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	got, err := s.Get(context.Background(), v.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != v.Version || got.Content != nil {
		t.Fatalf("view = %+v", got)
	}
}

// The marketer can fix an invented discount: PUT sets discount_percent (owner decision, D-05).
// A value not in the brief is a warning in a human edit.
func TestCampaignHumanEditFixesDiscount(t *testing.T) {
	tx := beginTx(t)
	invented := goodContent()
	invented.DiscountPercent = pct(50)
	invented.SMSText = "Merhaba {{first_name}}, %50 indirim!"
	invented.EmailSubject = "%50 indirim"
	invented.EmailBody = "Merhaba, %50 indirim."
	bad := contentJSON(t, invented)
	s := service(tx, &scripted{texts: []string{bad, bad, bad}})
	v := create(t, s) // brief says %30
	got, err := s.GenerateContent(context.Background(), v.ID, v.Version, "", func(content.Event) {})
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != campaign.StatusNeedsReview {
		t.Fatalf("an invented discount from the LLM must block: %+v", got)
	}

	// Human keeps %50: warning only.
	keep, err := s.EditContent(context.Background(), v.ID, got.Version, oneSetEdit(invented.SMSText, invented.EmailSubject, invented.EmailBody, 50))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, is := range keep.Issues {
		found = found || (is.Field == content.FieldDiscount && is.Code == content.CodeDiscountNotInBrief && is.Severity == content.Warning)
	}
	if !found || keep.Status != campaign.StatusDraft {
		t.Fatalf("view = %+v", keep)
	}

	// Human fixes text and field to %30: no issue.
	fixed, err := s.EditContent(context.Background(), v.ID, keep.Version, oneSetEdit("Merhaba {{first_name}}, %30 indirim!", "%30 indirim", "Merhaba, %30 indirim.", 30))
	if err != nil {
		t.Fatal(err)
	}
	if fixed.Status != campaign.StatusDraft || len(fixed.Issues) != 0 || *fixed.Content.DiscountPercent != 30 {
		t.Fatalf("view = %+v", fixed)
	}

	// Out of range: rejected, nothing saved.
	if _, err := s.EditContent(context.Background(), v.ID, fixed.Version, oneSetEdit("a %30", "b", "c", 101)); !errors.Is(err, campaign.ErrInvalidDiscount) {
		t.Fatalf("err = %v", err)
	}
}

// An out-of-range LLM discount is stored as NULL in needs_review. NULL blocks in both modes.
func TestCampaignOutOfRangeDiscountStoredAsNull(t *testing.T) {
	tx := beginTx(t)
	c := goodContent()
	c.DiscountPercent = pct(500)
	bad := contentJSON(t, c)
	s := service(tx, &scripted{texts: []string{bad, bad, bad}})
	v := create(t, s)
	got, err := s.GenerateContent(context.Background(), v.ID, v.Version, "", func(content.Event) {})
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != campaign.StatusNeedsReview || got.Content.DiscountPercent != nil {
		t.Fatalf("view = %+v", got)
	}
	var stored *int32
	if err := tx.QueryRow(context.Background(), `SELECT discount_percent FROM campaigns WHERE id = $1`, v.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != nil {
		t.Fatalf("stored = %d, want NULL", *stored)
	}
	blocked := false
	for _, is := range got.Issues {
		blocked = blocked || (is.Field == content.FieldDiscount && is.Code == content.CodeDiscountRange && is.Severity == content.Block)
	}
	if !blocked {
		t.Fatalf("issues = %+v", got.Issues)
	}
}

// The database rejects an out-of-range discount (D-05, data integrity).
func TestCampaignDiscountCheckConstraint(t *testing.T) {
	tx := beginTx(t)
	s := service(tx, &scripted{})
	v := create(t, s)
	_, err := tx.Exec(context.Background(), `UPDATE campaigns SET discount_percent = -1 WHERE id = $1`, v.ID)
	if err == nil || !strings.Contains(err.Error(), "campaigns_discount_range") {
		t.Fatalf("err = %v", err)
	}
}

// The list shows the latest 50, newest first, with a 120 character brief preview and the approval time.
func TestCampaignListLatest50NewestFirst(t *testing.T) {
	tx := beginTx(t)
	ctx := context.Background()
	s := service(tx, &scripted{})
	var ids []int64
	for i := 0; i < 55; i++ {
		ids = append(ids, create(t, s).ID)
	}
	got, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 50 {
		t.Fatalf("len = %d, want 50", len(got))
	}
	for i, it := range got {
		if want := ids[len(ids)-1-i]; it.ID != want {
			t.Fatalf("row %d: id %d, want %d", i, it.ID, want)
		}
		if it.Status != campaign.StatusDraft || it.ScheduledAt != nil {
			t.Fatalf("row %d: %+v", i, it)
		}
	}
}

func TestCampaignListBriefPreviewCutsRunes(t *testing.T) {
	tx := beginTx(t)
	s := service(tx, &scripted{})
	long := strings.Repeat("ş", 200)
	if _, err := s.Create(context.Background(), long, konyaRule()); err != nil {
		t.Fatal(err)
	}
	got, err := s.List(context.Background())
	if err != nil || len(got) == 0 {
		t.Fatalf("%v %v", got, err)
	}
	if n := utf8.RuneCountInString(got[0].BriefPreview); n != 120 {
		t.Fatalf("preview runes = %d, want 120", n)
	}
}

func TestCampaignListScheduledAtOnlyAfterApproval(t *testing.T) {
	tx := beginTx(t)
	ctx := context.Background()
	newUser(t, tx, "Ayşe", "konya") // approval needs one recipient
	s := service(tx, &scripted{})
	draft := create(t, s)
	other := draftWithContent(t, s)
	res, err := s.Approve(ctx, other.ID, other.Version, audience(t, tx), "")
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	by := map[int64]campaign.ListItem{}
	for _, it := range got {
		by[it.ID] = it
	}
	if by[draft.ID].ScheduledAt != nil || by[draft.ID].Status != campaign.StatusDraft {
		t.Fatalf("draft row = %+v", by[draft.ID])
	}
	a := by[res.Campaign.ID]
	if a.Status != campaign.StatusApproved || a.ScheduledAt == nil {
		t.Fatalf("approved row = %+v", a)
	}
}
