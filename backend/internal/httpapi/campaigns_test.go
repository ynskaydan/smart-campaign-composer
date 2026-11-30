package httpapi

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ynskaydan/smart-campaign-composer/backend/internal/campaign"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/content"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/delivery"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/llm"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/segment"
)

// fakeCampaigns is a fake of the Campaigns interface. Each field is one method.
type fakeCampaigns struct {
	approve  func(ctx context.Context, id int64, version int32, expected delivery.Counts, scheduledLocal string) (campaign.ApproveResult, error)
	cancel   func(ctx context.Context, id int64, version int32) (campaign.View, error)
	create   func(ctx context.Context, brief string, r segment.Rule) (campaign.View, error)
	get      func(ctx context.Context, id int64) (campaign.View, error)
	list     func(ctx context.Context) ([]campaign.ListItem, error)
	check    func(ctx context.Context, id int64, version int32) error
	generate func(ctx context.Context, id int64, version int32, feedback string, emit func(content.Event)) (campaign.View, error)
	edit     func(ctx context.Context, id int64, version int32, e campaign.Edit) (campaign.View, error)
	settings func(ctx context.Context, id int64, version int32, ab bool) (campaign.View, error)
}

func (f *fakeCampaigns) Create(ctx context.Context, brief string, r segment.Rule) (campaign.View, error) {
	return f.create(ctx, brief, r)
}
func (f *fakeCampaigns) List(ctx context.Context) ([]campaign.ListItem, error) {
	return f.list(ctx)
}
func (f *fakeCampaigns) Get(ctx context.Context, id int64) (campaign.View, error) {
	return f.get(ctx, id)
}
func (f *fakeCampaigns) CheckEditable(ctx context.Context, id int64, v int32) error {
	return f.check(ctx, id, v)
}
func (f *fakeCampaigns) GenerateContent(ctx context.Context, id int64, v int32, fb string, emit func(content.Event)) (campaign.View, error) {
	return f.generate(ctx, id, v, fb, emit)
}
func (f *fakeCampaigns) EditContent(ctx context.Context, id int64, v int32, e campaign.Edit) (campaign.View, error) {
	return f.edit(ctx, id, v, e)
}
func (f *fakeCampaigns) SaveSettings(ctx context.Context, id int64, v int32, ab bool) (campaign.View, error) {
	return f.settings(ctx, id, v, ab)
}
func (f *fakeCampaigns) Approve(ctx context.Context, id int64, v int32, exp delivery.Counts, sched string) (campaign.ApproveResult, error) {
	return f.approve(ctx, id, v, exp, sched)
}
func (f *fakeCampaigns) Cancel(ctx context.Context, id int64, v int32) (campaign.View, error) {
	return f.cancel(ctx, id, v)
}

func draftView(id int64) campaign.View {
	d := 30
	c := campaign.ContentView{DiscountPercent: &d, Sets: []campaign.SetView{{
		SetTexts: content.SetTexts{Variant: "a", Lang: "tr", SMSText: "a %30", EmailSubject: "b", EmailBody: "c %30"}}}}
	return campaign.View{ID: id, Status: campaign.StatusDraft, Version: 1, Content: &c, Source: content.SourceLLM,
		Issues: []content.Issue{}}
}

func campaignDeps(f *fakeCampaigns) Deps {
	d := testDeps()
	d.Campaigns = f
	return d
}

func do(t *testing.T, d Deps, method, path, body string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer tok")
	NewRouter(d).ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec, out
}

type sseEvent struct {
	name string
	data map[string]any
}

func readSSE(t *testing.T, body string) []sseEvent {
	t.Helper()
	var out []sseEvent
	var cur sseEvent
	sc := bufio.NewScanner(strings.NewReader(body))
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "event: "):
			cur.name = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &cur.data); err != nil {
				t.Fatalf("data is not one JSON line: %q", line)
			}
		case line == "":
			if cur.name != "" {
				out = append(out, cur)
			}
			cur = sseEvent{}
		}
	}
	return out
}

func TestCreateCampaign(t *testing.T) {
	var gotRule segment.Rule
	f := &fakeCampaigns{create: func(_ context.Context, brief string, r segment.Rule) (campaign.View, error) {
		gotRule = r
		if len(r.Predicates) == 0 {
			return campaign.View{}, &campaign.InvalidRuleError{Errors: []segment.FieldError{{Field: "predicates", Message: "required"}}}
		}
		return campaign.View{ID: 7, Brief: brief, Status: campaign.StatusDraft, Rule: r, Issues: []content.Issue{}}, nil
	}}
	d := campaignDeps(f)

	rec, out := do(t, d, "POST", "/api/campaigns", `{"brief":"%30 indirim","rule":{"predicates":[{"type":"city_in","cities":["konya"]}]}}`)
	if rec.Code != 201 || out["id"] != float64(7) || out["status"] != "draft" {
		t.Fatalf("%d %v", rec.Code, out)
	}
	if gotRule.Predicates[0].Cities[0] != "konya" {
		t.Fatalf("rule = %+v", gotRule)
	}
	// The service re-validates the rule. Its errors are a 422.
	rec, out = do(t, d, "POST", "/api/campaigns", `{"brief":"x","rule":{"predicates":[]}}`)
	if rec.Code != 422 || out["error"] != "invalid_rule" {
		t.Fatalf("%d %v", rec.Code, out)
	}
	for _, body := range []string{`{"brief":"","rule":{"predicates":[]}}`, `{"brief":"x"}`, `{"brief":"x","rule":{},"extra":1}`, `nope`} {
		if rec, _ := do(t, d, "POST", "/api/campaigns", body); rec.Code != 400 {
			t.Errorf("%s: code %d", body, rec.Code)
		}
	}
}

func TestListCampaigns(t *testing.T) {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	items := []campaign.ListItem{
		{ID: 2, BriefPreview: "b", Status: campaign.StatusApproved, CreatedAt: at, ScheduledAt: &at},
		{ID: 1, BriefPreview: "a", Status: campaign.StatusDraft, CreatedAt: at},
	}
	f := &fakeCampaigns{list: func(context.Context) ([]campaign.ListItem, error) { return items, nil }}
	rec, out := do(t, campaignDeps(f), "GET", "/api/campaigns", "")
	if rec.Code != 200 {
		t.Fatalf("code %d", rec.Code)
	}
	rows := out["campaigns"].([]any)
	first, second := rows[0].(map[string]any), rows[1].(map[string]any)
	if len(rows) != 2 || first["id"] != float64(2) || first["status"] != "approved" || first["scheduled_at"] != "2026-12-01T09:00:00Z" {
		t.Fatalf("rows = %v", rows)
	}
	if second["scheduled_at"] != nil || second["brief_preview"] != "a" {
		t.Fatalf("draft row = %v", second)
	}
}

func TestListCampaignsEmptyIsArray(t *testing.T) {
	f := &fakeCampaigns{list: func(context.Context) ([]campaign.ListItem, error) { return []campaign.ListItem{}, nil }}
	rec, _ := do(t, campaignDeps(f), "GET", "/api/campaigns", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"campaigns":[]`) {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
}

func TestListCampaignsError(t *testing.T) {
	f := &fakeCampaigns{list: func(context.Context) ([]campaign.ListItem, error) { return nil, errors.New("db down secret") }}
	rec, _ := do(t, campaignDeps(f), "GET", "/api/campaigns", "")
	if rec.Code != 500 || strings.Contains(rec.Body.String(), "secret") {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
}

func TestGetCampaign(t *testing.T) {
	f := &fakeCampaigns{get: func(_ context.Context, id int64) (campaign.View, error) {
		if id != 3 {
			return campaign.View{}, campaign.ErrNotFound
		}
		v := draftView(3)
		v.Status = campaign.StatusNeedsReview
		v.Issues = []content.Issue{{Field: "sms_text", Code: "unknown_variable", Severity: content.Block, Message: "secret detail"}}
		return v, nil
	}}
	rec, out := do(t, campaignDeps(f), "GET", "/api/campaigns/3", "")
	if rec.Code != 200 || out["status"] != "needs_review" || out["content_source"] != "llm" {
		t.Fatalf("%d %v", rec.Code, out)
	}
	issues := out["issues"].([]any)
	is := issues[0].(map[string]any)
	if is["code"] != "unknown_variable" || is["severity"] != "block" || is["message"] != nil {
		t.Fatalf("issue = %v (codes only, no message)", is)
	}
	if rec, _ := do(t, campaignDeps(f), "GET", "/api/campaigns/4", ""); rec.Code != 404 {
		t.Fatalf("code %d", rec.Code)
	}
	for _, p := range []string{"/api/campaigns/abc", "/api/campaigns/0", "/api/campaigns/-1"} {
		if rec, _ := do(t, campaignDeps(f), "GET", p, ""); rec.Code != 404 {
			t.Errorf("%s: code %d", p, rec.Code)
		}
	}
}

func TestGenerateContentStream(t *testing.T) {
	f := &fakeCampaigns{
		check: func(context.Context, int64, int32) error { return nil },
		generate: func(_ context.Context, id int64, v int32, fb string, emit func(content.Event)) (campaign.View, error) {
			if fb != "kısa" {
				t.Errorf("feedback = %q", fb)
			}
			emit(content.Event{Type: content.EventAttempt, Attempt: 1})
			emit(content.Event{Type: content.EventField, Attempt: 1, Field: "sms_text", Variant: "b", Lang: "tr", Text: "Mer\nhaba"})
			emit(content.Event{Type: content.EventIssues, Attempt: 1, Issues: []content.Issue{{Field: "sms_text", Code: "url", Severity: content.Block}}})
			emit(content.Event{Type: content.EventAttempt, Attempt: 2})
			return draftView(id), nil
		},
	}
	rec, _ := do(t, campaignDeps(f), "POST", "/api/campaigns/5/content/generate", `{"version":0,"feedback":"kısa"}`)
	if rec.Code != 200 {
		t.Fatalf("code %d %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content-type %q", ct)
	}
	if rec.Header().Get("Cache-Control") != "no-cache" || rec.Header().Get("X-Accel-Buffering") != "no" {
		t.Fatalf("headers %v", rec.Header())
	}
	evs := readSSE(t, rec.Body.String())
	var names []string
	for _, e := range evs {
		names = append(names, e.name)
	}
	if strings.Join(names, ",") != "attempt,field,issues,attempt,done" {
		t.Fatalf("events = %v", names)
	}
	if evs[1].data["text"] != "Mer\nhaba" || evs[1].data["field"] != "sms_text" || evs[1].data["variant"] != "b" || evs[1].data["lang"] != "tr" {
		t.Fatalf("field event = %v", evs[1].data)
	}
	if evs[4].data["campaign"].(map[string]any)["status"] != "draft" {
		t.Fatalf("done = %v", evs[4].data)
	}
}

func TestGenerateContentOutcomes(t *testing.T) {
	cases := []struct {
		name  string
		view  campaign.View
		err   error
		event string
		key   string
		val   string
	}{
		{"needs_review", func() campaign.View { v := draftView(1); v.Status = campaign.StatusNeedsReview; return v }(), nil, "needs_review", "", ""},
		{"refused", campaign.View{}, &content.ErrRefused{Reason: "hayır"}, "refused", "reason", "hayır"},
		{"conflict on save", campaign.View{}, campaign.ErrConflict, "conflict", "", ""},
		{"timeout", campaign.View{}, context.DeadlineExceeded, "error", "code", "llm_timeout"},
		{"api error hides detail", campaign.View{}, errors.New("529 secret-detail"), "error", "code", "llm_error"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeCampaigns{
				check: func(context.Context, int64, int32) error { return nil },
				generate: func(context.Context, int64, int32, string, func(content.Event)) (campaign.View, error) {
					return tc.view, tc.err
				},
			}
			rec, _ := do(t, campaignDeps(f), "POST", "/api/campaigns/1/content/generate", `{"version":0}`)
			if strings.Contains(rec.Body.String(), "secret-detail") {
				t.Fatal("internal detail leaked")
			}
			evs := readSSE(t, rec.Body.String())
			last := evs[len(evs)-1]
			if last.name != tc.event {
				t.Fatalf("last event = %s", last.name)
			}
			if tc.key != "" && last.data[tc.key] != tc.val {
				t.Fatalf("data = %v", last.data)
			}
		})
	}
}

// Checks before the stream: plain JSON errors, no LLM call.
func TestGenerateContentBeforeStream(t *testing.T) {
	cases := []struct {
		name  string
		body  string
		check error
		code  int
		err   string
	}{
		{"stale version", `{"version":3}`, campaign.ErrConflict, 409, "version_conflict"},
		{"approved", `{"version":3}`, campaign.ErrNotEditable, 409, "not_editable"},
		{"missing", `{"version":3}`, campaign.ErrNotFound, 404, "not_found"},
		{"no version", `{}`, nil, 400, "bad_request"},
		{"long feedback", `{"version":1,"feedback":"` + strings.Repeat("a", content.MaxFeedbackRunes+1) + `"}`, nil, 400, "bad_request"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			f := &fakeCampaigns{
				check: func(context.Context, int64, int32) error { return tc.check },
				generate: func(context.Context, int64, int32, string, func(content.Event)) (campaign.View, error) {
					called = true
					return campaign.View{}, nil
				},
			}
			rec, out := do(t, campaignDeps(f), "POST", "/api/campaigns/1/content/generate", tc.body)
			if rec.Code != tc.code || out["error"] != tc.err || called {
				t.Fatalf("code=%d out=%v called=%v", rec.Code, out, called)
			}
		})
	}
}

// The handler limits the generation time. The service sees a context with a deadline.
func TestGenerateContentTimeout(t *testing.T) {
	var deadline time.Time
	f := &fakeCampaigns{
		check: func(context.Context, int64, int32) error { return nil },
		generate: func(ctx context.Context, _ int64, _ int32, _ string, _ func(content.Event)) (campaign.View, error) {
			deadline, _ = ctx.Deadline()
			return draftView(1), nil
		},
	}
	d := campaignDeps(f)
	start := time.Now()
	do(t, d, "POST", "/api/campaigns/1/content/generate", `{"version":0}`)
	if got := deadline.Sub(start); got < 89*time.Second || got > 91*time.Second {
		t.Fatalf("deadline in %s, want 90 s (D-12)", got)
	}
}

func TestEditContent(t *testing.T) {
	var got campaign.Edit
	f := &fakeCampaigns{edit: func(_ context.Context, id int64, v int32, e campaign.Edit) (campaign.View, error) {
		got = e
		switch {
		case v == 9:
			return campaign.View{}, campaign.ErrConflict
		case v == 8:
			return campaign.View{}, campaign.ErrNotEditable
		case e.DiscountPercent > 100:
			return campaign.View{}, campaign.ErrInvalidDiscount
		}
		view := draftView(id)
		view.Source = content.SourceHuman
		view.Issues = []content.Issue{{Field: "sms_text", Code: "other_percentage", Severity: content.Warning}}
		return view, nil
	}}
	d := campaignDeps(f)
	body := func(version, discount string) string {
		return `{"version":` + version + `,"sets":[{"variant":"a","lang":"tr","sms_text":"a","email_subject":"b","email_body":"c"}]` + discount + `}`
	}
	rec, out := do(t, d, "PUT", "/api/campaigns/2/content", body("1", `,"discount_percent":40`))
	if rec.Code != 200 || out["content_source"] != "human" || len(got.Sets) != 1 || got.Sets[0].SMSText != "a" ||
		got.Sets[0].EmailBody != "c" || got.Sets[0].Variant != "a" || got.DiscountPercent != 40 {
		t.Fatalf("%d %v %+v", rec.Code, out, got)
	}
	if rec, out := do(t, d, "PUT", "/api/campaigns/2/content", body("9", `,"discount_percent":30`)); rec.Code != 409 || out["error"] != "version_conflict" {
		t.Fatalf("%d %v", rec.Code, out)
	}
	if rec, out := do(t, d, "PUT", "/api/campaigns/2/content", body("8", `,"discount_percent":30`)); rec.Code != 409 || out["error"] != "not_editable" {
		t.Fatalf("%d %v", rec.Code, out)
	}
	// discount_percent is required. Out of range is a 422.
	if rec, _ := do(t, d, "PUT", "/api/campaigns/2/content", body("1", "")); rec.Code != 400 {
		t.Fatalf("missing discount: code %d", rec.Code)
	}
	if rec, out := do(t, d, "PUT", "/api/campaigns/2/content", body("1", `,"discount_percent":150`)); rec.Code != 422 || out["error"] != "invalid_discount" {
		t.Fatalf("%d %v", rec.Code, out)
	}
}

// Sets are required. A set that the service rejects is a 422. Unknown fields are a 400 (D-14).
func TestEditContentSets(t *testing.T) {
	f := &fakeCampaigns{edit: func(_ context.Context, id int64, _ int32, e campaign.Edit) (campaign.View, error) {
		if len(e.Sets) == 2 {
			return campaign.View{}, campaign.ErrInvalidSets
		}
		return draftView(id), nil
	}}
	d := campaignDeps(f)
	set := func(variant string) string {
		return `{"variant":"` + variant + `","lang":"tr","sms_text":"a","email_subject":"b","email_body":"c"}`
	}
	put := func(body string) (*httptest.ResponseRecorder, map[string]any) {
		return do(t, d, "PUT", "/api/campaigns/2/content", body)
	}
	if rec, _ := put(`{"version":1,"discount_percent":30}`); rec.Code != 400 {
		t.Fatalf("no sets: code %d", rec.Code)
	}
	if rec, out := put(`{"version":1,"discount_percent":30,"sets":[` + set("a") + `,` + set("b") + `]}`); rec.Code != 422 || out["error"] != "invalid_sets" {
		t.Fatalf("invalid sets: %d %v", rec.Code, out)
	}
	if rec, _ := put(`{"version":1,"discount_percent":30,"sets":[{"variant":"a","lang":"tr","sms_text":"a","email_subject":"b","email_body":"c","x":1}]}`); rec.Code != 400 {
		t.Fatalf("unknown field: code %d", rec.Code)
	}
	// The old flat body is gone.
	if rec, _ := put(`{"version":1,"sms_text":"a","email_subject":"b","email_body":"c","discount_percent":30}`); rec.Code != 400 {
		t.Fatalf("old body: code %d", rec.Code)
	}
}

func TestSaveSettings(t *testing.T) {
	var gotAB bool
	var gotVersion int32
	f := &fakeCampaigns{settings: func(_ context.Context, id int64, v int32, ab bool) (campaign.View, error) {
		gotVersion, gotAB = v, ab
		switch v {
		case 9:
			return campaign.View{}, campaign.ErrConflict
		case 8:
			return campaign.View{}, campaign.ErrNotEditable
		case 7:
			return campaign.View{}, campaign.ErrNotFound
		}
		view := draftView(id)
		view.ABEnabled = ab
		return view, nil
	}}
	d := campaignDeps(f)
	put := func(body string) (*httptest.ResponseRecorder, map[string]any) {
		return do(t, d, "PUT", "/api/campaigns/2/settings", body)
	}
	rec, out := put(`{"version":3,"ab_enabled":true}`)
	if rec.Code != 200 || out["ab_enabled"] != true || gotVersion != 3 || !gotAB {
		t.Fatalf("%d %v version=%d ab=%v", rec.Code, out, gotVersion, gotAB)
	}
	if rec, out := put(`{"version":9,"ab_enabled":true}`); rec.Code != 409 || out["error"] != "version_conflict" {
		t.Fatalf("%d %v", rec.Code, out)
	}
	if rec, out := put(`{"version":8,"ab_enabled":true}`); rec.Code != 409 || out["error"] != "not_editable" {
		t.Fatalf("%d %v", rec.Code, out)
	}
	if rec, _ := put(`{"version":7,"ab_enabled":true}`); rec.Code != 404 {
		t.Fatalf("not found: code %d", rec.Code)
	}
	// Both fields are required. A percent field does not exist (fixed 50/50).
	for _, body := range []string{`{"ab_enabled":true}`, `{"version":1}`, `{"version":1,"ab_enabled":true,"ab_percent":30}`, `{}`} {
		if rec, _ := put(body); rec.Code != 400 {
			t.Errorf("%s: code %d, want 400", body, rec.Code)
		}
	}
}

func TestCampaignRoutesNeedToken(t *testing.T) {
	d := campaignDeps(&fakeCampaigns{})
	for _, r := range [][2]string{{"POST", "/api/campaigns"}, {"GET", "/api/campaigns/1"},
		{"POST", "/api/campaigns/1/content/generate"}, {"PUT", "/api/campaigns/1/content"}, {"PUT", "/api/campaigns/1/settings"},
		{"POST", "/api/campaigns/1/approve"}, {"POST", "/api/campaigns/1/cancel"}} {
		rec := httptest.NewRecorder()
		NewRouter(d).ServeHTTP(rec, httptest.NewRequest(r[0], r[1], strings.NewReader("{}")))
		if rec.Code != 401 {
			t.Errorf("%s %s: code %d", r[0], r[1], rec.Code)
		}
	}
}

// The mock content triggers reach the SSE error events without an API key (D-09).
// content needs_review saves a campaign, so the database tests cover it. Here: refused and timeout.
func TestGenerateContentWithMockTriggers(t *testing.T) {
	tests := []struct {
		marker string
		event  string
		key    string
		val    string
	}{
		{"[[mock:content-refused]]", "refused", "reason", "Mock LLM: istek reddedildi (tetikleyici: refused)."},
		{"[[mock:content-timeout]]", "error", "code", "llm_timeout"},
	}
	for _, tc := range tests {
		t.Run(tc.marker, func(t *testing.T) {
			f := &fakeCampaigns{
				check: func(context.Context, int64, int32) error { return nil },
				generate: func(ctx context.Context, _ int64, _ int32, _ string, emit func(content.Event)) (campaign.View, error) {
					in := content.Input{Brief: "Konya " + tc.marker, RuleText: "Konya", Sets: content.RequiredSets(false), Limits: content.Limits{SMSNameRunes: 29, EmailNameRunes: 29}}
					_, err := content.Generate(ctx, llm.Mock{}, in, emit)
					return campaign.View{}, err
				},
			}
			rec, _ := do(t, campaignDeps(f), "POST", "/api/campaigns/1/content/generate", `{"version":0}`)
			evs := readSSE(t, rec.Body.String())
			last := evs[len(evs)-1]
			if last.name != tc.event || last.data[tc.key] != tc.val {
				t.Fatalf("last event = %s %v", last.name, last.data)
			}
		})
	}
}
