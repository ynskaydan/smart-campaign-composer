package integration

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/ynskaydan/smart-campaign-composer/backend/internal/campaign"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/content"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/delivery"
)

// Approval creates every delivery row in one transaction (D-06, D-07, D-11).

// draftWithContent makes a campaign in status draft with valid human content.
// The Konya audience must exist before. The name budget comes from it.
func draftWithContent(t *testing.T, s *campaign.Service) campaign.View {
	t.Helper()
	v := create(t, s)
	return editGood(t, s, v)
}

func editGood(t *testing.T, s *campaign.Service, v campaign.View) campaign.View {
	t.Helper()
	g := goodContent()
	return edit(t, s, v, oneSetEdit(g.SMSText, g.EmailSubject, g.EmailBody, 30))
}

func edit(t *testing.T, s *campaign.Service, v campaign.View, e campaign.Edit) campaign.View {
	t.Helper()
	out, err := s.EditContent(context.Background(), v.ID, v.Version, e)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// audience is the preview count for the Konya rule. Approval compares it with the real row count.
func audience(t *testing.T, tx pgx.Tx) delivery.Counts { t.Helper(); return counts(t, tx, konyaRule()) }

func campaignState(t *testing.T, tx pgx.Tx, id int64) (status string, version int32) {
	t.Helper()
	if err := tx.QueryRow(context.Background(), `SELECT status, version FROM campaigns WHERE id = $1`, id).Scan(&status, &version); err != nil {
		t.Fatal(err)
	}
	return
}

func countOf(t *testing.T, tx pgx.Tx, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := tx.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// wantUntouched checks that a failed approval wrote nothing.
func wantUntouched(t *testing.T, tx pgx.Tx, v campaign.View) {
	t.Helper()
	status, version := campaignState(t, tx, v.ID)
	if status != v.Status || version != v.Version {
		t.Fatalf("campaign changed: %s v%d, was %s v%d", status, version, v.Status, v.Version)
	}
	if n := countOf(t, tx, `SELECT count(*) FROM deliveries WHERE campaign_id = $1`, v.ID); n != 0 {
		t.Fatalf("%d delivery rows after a failed approval", n)
	}
	if n := countOf(t, tx, `SELECT count(*) FROM approvals WHERE campaign_id = $1`, v.ID); n != 0 {
		t.Fatalf("%d approval rows after a failed approval", n)
	}
}

func TestApproveCreatesRows(t *testing.T) {
	tx := beginTx(t)
	ctx := context.Background()
	a := newUser(t, tx, "Ayşe", "konya")
	b := newUser(t, tx, "Ali", "konya")
	c := newUser(t, tx, "Can", "konya")
	setConsent(t, tx, c, "sms", "opted_out")
	newUser(t, tx, "Elsewhere", "ankara")
	s := service(tx, &scripted{})
	v := draftWithContent(t, s)
	want := audience(t, tx)
	wantCounts(t, want, 2, 3)

	res, err := s.Approve(ctx, v.ID, v.Version, want, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Campaign.Status != campaign.StatusApproved || res.Campaign.Version != v.Version+1 || len(res.Warnings) != 0 {
		t.Fatalf("result = %+v", res)
	}
	status, version := campaignState(t, tx, v.ID)
	if status != campaign.StatusApproved || version != v.Version+1 {
		t.Fatalf("stored state = %s v%d", status, version)
	}

	got := deliveryRows(t, tx, v.ID)
	var keys []string
	for _, r := range got {
		if r.Status != "pending" {
			t.Fatalf("row %+v is not pending", r)
		}
		keys = append(keys, r.Key)
	}
	wantKeys := []string{
		keyOf(v.ID, a, "email"), keyOf(v.ID, b, "email"), keyOf(v.ID, c, "email"),
		keyOf(v.ID, a, "sms"), keyOf(v.ID, b, "sms"),
	}
	if !reflect.DeepEqual(keys, wantKeys) {
		t.Fatalf("keys = %v, want %v", keys, wantKeys)
	}

	var by string
	var expSMS, expEmail int
	if err := tx.QueryRow(ctx, `SELECT approved_by, expected_sms, expected_email FROM approvals WHERE campaign_id = $1`, v.ID).Scan(&by, &expSMS, &expEmail); err != nil {
		t.Fatal(err)
	}
	if by != campaign.ApprovedBy || expSMS != 2 || expEmail != 3 {
		t.Fatalf("approval = %q sms %d email %d", by, expSMS, expEmail)
	}
}

func keyOf(cid, uid int64, ch string) string {
	return fmt.Sprintf("c%d:u%d:%s", cid, uid, ch)
}

// A new draft has no content and content_source is NULL. Approval must block it.
func TestApproveNoContent(t *testing.T) {
	tx := beginTx(t)
	newUser(t, tx, "Ali", "konya")
	s := service(tx, &scripted{})
	v := create(t, s)
	if v.Content != nil || v.Status != campaign.StatusDraft {
		t.Fatalf("a new draft = %+v", v)
	}
	var src *string
	if err := tx.QueryRow(context.Background(), `SELECT content_source FROM campaigns WHERE id = $1`, v.ID).Scan(&src); err != nil || src != nil {
		t.Fatalf("content_source = %v, %v: the fixture is not a new draft", src, err)
	}

	_, err := s.Approve(context.Background(), v.ID, v.Version, audience(t, tx), "")
	if !errors.Is(err, campaign.ErrNoContent) {
		t.Fatalf("err = %v, want ErrNoContent", err)
	}
	wantUntouched(t, tx, v)
}

func TestApproveCountMismatchRollsBack(t *testing.T) {
	tx := beginTx(t)
	newUser(t, tx, "Ali", "konya")
	newUser(t, tx, "Can", "konya")
	s := service(tx, &scripted{})
	v := draftWithContent(t, s)
	real := audience(t, tx)

	for _, exp := range []delivery.Counts{{SMS: real.SMS + 1, Email: real.Email}, {SMS: real.SMS, Email: real.Email - 1}, {}} {
		_, err := s.Approve(context.Background(), v.ID, v.Version, exp, "")
		var mm *campaign.CountMismatchError
		if !errors.As(err, &mm) || mm.Actual != real {
			t.Fatalf("expected %+v: err = %v, want a mismatch with actual %+v", exp, err, real)
		}
		wantUntouched(t, tx, v)
	}
}

func TestApproveStaleVersionAndStatus(t *testing.T) {
	tx := beginTx(t)
	newUser(t, tx, "Ali", "konya")
	s := service(tx, &scripted{})
	v := draftWithContent(t, s)
	exp := audience(t, tx)

	if _, err := s.Approve(context.Background(), v.ID, v.Version-1, exp, ""); !errors.Is(err, campaign.ErrConflict) {
		t.Fatalf("stale version: err = %v, want ErrConflict", err)
	}
	if _, err := s.Approve(context.Background(), v.ID+999, 0, exp, ""); !errors.Is(err, campaign.ErrNotFound) {
		t.Fatalf("unknown id: err = %v, want ErrNotFound", err)
	}
	wantUntouched(t, tx, v)

	// needs_review: a blocking issue (unknown variable). The version is right, the status is not.
	bad := badContent()
	nr := edit(t, s, v, oneSetEdit(bad.SMSText, bad.EmailSubject, bad.EmailBody, 30))
	if nr.Status != campaign.StatusNeedsReview {
		t.Fatalf("fixture status = %s", nr.Status)
	}
	if _, err := s.Approve(context.Background(), nr.ID, nr.Version, exp, ""); !errors.Is(err, campaign.ErrNotApprovable) {
		t.Fatalf("needs_review: err = %v, want ErrNotApprovable", err)
	}
	wantUntouched(t, tx, nr)
}

// The template fits the name budget at generation. A longer name that joined the audience later must block (D-04).
func TestApproveBlocksWhenLongerNameJoined(t *testing.T) {
	tx := beginTx(t)
	newUser(t, tx, "Ali", "konya")
	s := service(tx, &scripted{})
	v := create(t, s)
	// The budget is the fallback length (10): the SMS has exactly 160 runes at generation.
	base := "Merhaba {{first_name}} %30: "
	text := base + strings.Repeat("a", 160-content.TemplateRunes(base, len([]rune(content.FallbackName))))
	g := goodContent()
	v = edit(t, s, v, oneSetEdit(text, g.EmailSubject, g.EmailBody, 30))
	if v.Status != campaign.StatusDraft {
		t.Fatalf("fixture must be a draft, got %s: %+v", v.Status, v.Issues)
	}

	newUser(t, tx, "Muhammed Abdurrahman Süleyman", "konya") // 29 runes
	_, err := s.Approve(context.Background(), v.ID, v.Version, audience(t, tx), "")
	var blocked *campaign.BlockedError
	if !errors.As(err, &blocked) || !content.HasBlock(blocked.Issues) {
		t.Fatalf("err = %v, want BlockedError", err)
	}
	found := false
	for _, i := range blocked.Issues {
		found = found || i.Field == content.FieldSMS && i.Severity == content.Block
	}
	if !found {
		t.Fatalf("no blocking sms_text issue: %+v", blocked.Issues)
	}
	wantUntouched(t, tx, v)
}

// Same as above for the email subject. It fits at generation (80 runes with the fallback name).
// A user with a 29-rune name joins later. The approval must block on the subject (D-04).
func TestApproveBlocksSubjectWhenLongerNameJoined(t *testing.T) {
	tx := beginTx(t)
	newUser(t, tx, "Ali", "konya")
	s := service(tx, &scripted{})
	v := create(t, s)
	base := "{{first_name}} %30 "
	subject := base + strings.Repeat("a", 80-content.TemplateRunes(base, len([]rune(content.FallbackName))))
	g := goodContent()
	v = edit(t, s, v, oneSetEdit(g.SMSText, subject, g.EmailBody, 30))
	if v.Status != campaign.StatusDraft {
		t.Fatalf("fixture must be a draft, got %s: %+v", v.Status, v.Issues)
	}

	newUser(t, tx, "Muhammed Abdurrahman Süleyman", "konya") // 29 runes
	_, err := s.Approve(context.Background(), v.ID, v.Version, audience(t, tx), "")
	var blocked *campaign.BlockedError
	if !errors.As(err, &blocked) {
		t.Fatalf("err = %v, want BlockedError", err)
	}
	var subj, sms bool
	for _, i := range blocked.Issues {
		if i.Severity != content.Block {
			continue
		}
		subj = subj || i.Field == content.FieldSubject && i.Code == content.CodeTooLong
		sms = sms || i.Field == content.FieldSMS
	}
	if !subj {
		t.Fatalf("no blocking subject too_long issue: %+v", blocked.Issues)
	}
	if sms {
		t.Fatalf("the sms text fits, but it is blocked: %+v", blocked.Issues)
	}
	wantUntouched(t, tx, v)
}

func TestApproveAllChannelsEmpty(t *testing.T) {
	tx := beginTx(t)
	newUser(t, tx, "Elsewhere", "ankara") // nobody in Konya
	s := service(tx, &scripted{})
	v := draftWithContent(t, s)
	_, err := s.Approve(context.Background(), v.ID, v.Version, delivery.Counts{}, "")
	if !errors.Is(err, campaign.ErrAllEmpty) {
		t.Fatalf("err = %v, want ErrAllEmpty", err)
	}
	wantUntouched(t, tx, v)
}

func TestApproveOneChannelEmptyDropsIt(t *testing.T) {
	tx := beginTx(t)
	for _, name := range []string{"Ali", "Can"} {
		u := newUser(t, tx, name, "konya")
		setContact(t, tx, u, strPtr(name+"@example.com"), nil) // no phone: no recipient on sms
	}
	s := service(tx, &scripted{})
	v := draftWithContent(t, s)
	exp := audience(t, tx)
	wantCounts(t, exp, 0, 2)

	res, err := s.Approve(context.Background(), v.ID, v.Version, exp, "")
	if err != nil {
		t.Fatal(err)
	}
	if want := []campaign.Warning{{Code: campaign.WarnChannelEmpty, Channel: delivery.SMS}}; !reflect.DeepEqual(res.Warnings, want) {
		t.Fatalf("warnings = %+v, want %+v", res.Warnings, want)
	}
	for _, r := range deliveryRows(t, tx, v.ID) {
		if r.Channel != "email" {
			t.Fatalf("row on a dropped channel: %+v", r)
		}
	}
	if n := len(deliveryRows(t, tx, v.ID)); n != 2 {
		t.Fatalf("rows = %d, want 2", n)
	}
}

func strPtr(s string) *string { return &s }

// A double click sends two approvals with the same version. Only the first one wins (D-06).
func TestApproveTwice(t *testing.T) {
	tx := beginTx(t)
	newUser(t, tx, "Ali", "konya")
	s := service(tx, &scripted{})
	v := draftWithContent(t, s)
	exp := audience(t, tx)
	if _, err := s.Approve(context.Background(), v.ID, v.Version, exp, ""); err != nil {
		t.Fatal(err)
	}
	before := len(deliveryRows(t, tx, v.ID))
	if _, err := s.Approve(context.Background(), v.ID, v.Version, exp, ""); !errors.Is(err, campaign.ErrConflict) {
		t.Fatalf("second approval: err = %v, want ErrConflict", err)
	}
	// Even with the new version the status blocks it.
	if _, err := s.Approve(context.Background(), v.ID, v.Version+1, exp, ""); !errors.Is(err, campaign.ErrNotApprovable) {
		t.Fatalf("approval of an approved campaign: err = %v, want ErrNotApprovable", err)
	}
	if n := len(deliveryRows(t, tx, v.ID)); n != before {
		t.Fatalf("rows %d -> %d", before, n)
	}
	if n := countOf(t, tx, `SELECT count(*) FROM approvals WHERE campaign_id = $1`, v.ID); n != 1 {
		t.Fatalf("approvals = %d", n)
	}
}

// After approval the content cannot change (D-06). EditContent uses the same guard.
func TestEditAfterApprovalFails(t *testing.T) {
	tx := beginTx(t)
	newUser(t, tx, "Ali", "konya")
	s := service(tx, &scripted{})
	v := draftWithContent(t, s)
	res, err := s.Approve(context.Background(), v.ID, v.Version, audience(t, tx), "")
	if err != nil {
		t.Fatal(err)
	}
	g := goodContent()
	_, err = s.EditContent(context.Background(), v.ID, res.Campaign.Version, oneSetEdit(g.SMSText+"!", g.EmailSubject, g.EmailBody, 30))
	if !errors.Is(err, campaign.ErrNotEditable) {
		t.Fatalf("err = %v, want ErrNotEditable", err)
	}
}

func TestCancel(t *testing.T) {
	tx := beginTx(t)
	ctx := context.Background()
	a := newUser(t, tx, "A", "konya")
	b := newUser(t, tx, "B", "konya")
	newUser(t, tx, "C", "konya")
	s := service(tx, &scripted{})
	v := draftWithContent(t, s)
	res, err := s.Approve(ctx, v.ID, v.Version, audience(t, tx), "")
	if err != nil {
		t.Fatal(err)
	}
	av := res.Campaign
	setStatus(t, tx, v.ID, a, "sms", "in_flight")
	setStatus(t, tx, v.ID, b, "sms", "retry_scheduled")
	setStatus(t, tx, v.ID, a, "email", "sent")

	if _, err := s.Cancel(ctx, v.ID, av.Version-1); !errors.Is(err, campaign.ErrConflict) {
		t.Fatalf("stale version: err = %v, want ErrConflict", err)
	}
	if st, _ := delivery.Stats(ctx, tx, v.ID); st.ByStatus["cancelled"] != 0 {
		t.Fatalf("a stale cancel changed rows: %v", st)
	}

	got, err := s.Cancel(ctx, v.ID, av.Version)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != campaign.StatusCancelled || got.Version != av.Version+1 {
		t.Fatalf("view = %s v%d", got.Status, got.Version)
	}
	st, err := delivery.Stats(ctx, tx, v.ID)
	if err != nil {
		t.Fatal(err)
	}
	// 6 rows: in_flight 1 and sent 1 stay. 4 rows (pending 3 + retry_scheduled 1) are cancelled.
	if want := map[string]int{"in_flight": 1, "sent": 1, "cancelled": 4}; !reflect.DeepEqual(st.ByStatus, want) {
		t.Fatalf("stats = %v, want %v", st, want)
	}

	// Cancel again: the status is final. The version is right, so it is not a conflict.
	if _, err := s.Cancel(ctx, v.ID, got.Version); !errors.Is(err, campaign.ErrNotCancellable) {
		t.Fatalf("second cancel: err = %v, want ErrNotCancellable", err)
	}
	if _, err := s.Cancel(ctx, v.ID+999, 0); !errors.Is(err, campaign.ErrNotFound) {
		t.Fatalf("unknown id: err = %v, want ErrNotFound", err)
	}
	// A cancelled campaign cannot be approved.
	if _, err := s.Approve(ctx, v.ID, got.Version, audience(t, tx), ""); !errors.Is(err, campaign.ErrNotApprovable) {
		t.Fatalf("approve after cancel: err = %v, want ErrNotApprovable", err)
	}
}

func TestCancelDraftAndNeedsReview(t *testing.T) {
	tx := beginTx(t)
	newUser(t, tx, "A", "konya")
	s := service(tx, &scripted{})

	fresh := create(t, s) // no content yet
	got, err := s.Cancel(context.Background(), fresh.ID, fresh.Version)
	if err != nil || got.Status != campaign.StatusCancelled {
		t.Fatalf("cancel of a new draft: %+v, %v", got.Status, err)
	}

	v := create(t, s)
	bad := badContent()
	nr := edit(t, s, v, oneSetEdit(bad.SMSText, bad.EmailSubject, bad.EmailBody, 30))
	if got, err := s.Cancel(context.Background(), nr.ID, nr.Version); err != nil || got.Status != campaign.StatusCancelled {
		t.Fatalf("cancel of needs_review: %+v, %v", got.Status, err)
	}
}
