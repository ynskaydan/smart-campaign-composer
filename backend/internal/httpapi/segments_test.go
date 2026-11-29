package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ynskaydan/smart-campaign-composer/backend/internal/delivery"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/llm"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/segment"
)

var fixedNow = time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)

func testDeps() Deps {
	return Deps{
		Token: "tok",
		Now:   func() time.Time { return fixedNow },
		Generate: func(context.Context, string) (segment.Result, error) {
			return segment.Result{Kind: segment.KindUnsupported, Reason: "x"}, nil
		},
		CountAudience: func(context.Context, segment.Fragment) (delivery.Counts, error) { return delivery.Counts{}, nil },
		Ping:          func(context.Context) error { return nil },
	}
}

func post(t *testing.T, d Deps, path, body string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer tok")
	NewRouter(d).ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec, out
}

func ruleResult(ps ...segment.Predicate) segment.Result {
	return segment.Result{Kind: segment.KindRule, Rule: segment.Rule{Predicates: ps}}
}

func TestGenerateStatusCodes(t *testing.T) {
	apiErr := errors.New("llm: 429 secret-detail")
	tests := []struct {
		name     string
		body     string
		gen      func(context.Context, string) (segment.Result, error)
		want     int
		wantKey  string // key=value in the JSON body
		wantVal  string
		wantCall bool
	}{
		{"rule", `{"brief":"sepet"}`,
			func(context.Context, string) (segment.Result, error) {
				return ruleResult(segment.Predicate{Type: segment.AbandonedCart, Days: 30}), nil
			}, 200, "kind", "rule", true},
		{"unsupported", `{"brief":"doğum günü"}`,
			func(context.Context, string) (segment.Result, error) {
				return segment.Result{Kind: segment.KindUnsupported, Reason: "Veri yok."}, nil
			}, 200, "reason", "Veri yok.", true},
		{"refused", `{"brief":"x"}`,
			func(context.Context, string) (segment.Result, error) {
				return segment.Result{}, &segment.ErrRefused{Reason: "policy"}
			},
			422, "error", "refused", true},
		{"needs review", `{"brief":"x"}`,
			func(context.Context, string) (segment.Result, error) {
				return segment.Result{}, &segment.ErrNeedsReview{LastOutput: "{bad", Errors: []string{"e1"}}
			}, 422, "error", "needs_review", true},
		{"max tokens", `{"brief":"x"}`,
			func(context.Context, string) (segment.Result, error) { return segment.Result{}, segment.ErrMaxTokens },
			502, "error", "llm_error", true},
		{"api error hides detail", `{"brief":"x"}`,
			func(context.Context, string) (segment.Result, error) { return segment.Result{}, apiErr },
			502, "error", "llm_error", true},
		{"empty brief", `{"brief":"  "}`, nil, 400, "error", "bad_request", false},
		{"brief too long", `{"brief":"` + strings.Repeat("a", 2001) + `"}`, nil, 400, "error", "bad_request", false},
		{"brief counts runes not bytes", `{"brief":"` + strings.Repeat("ş", 2000) + `"}`,
			func(context.Context, string) (segment.Result, error) {
				return segment.Result{Kind: segment.KindUnsupported, Reason: "x"}, nil
			}, 200, "kind", "unsupported", true},
		{"not json", `hello`, nil, 400, "error", "bad_request", false},
		{"unknown field", `{"brief":"x","extra":1}`, nil, 400, "error", "bad_request", false},
		{"body too large", `{"brief":"` + strings.Repeat("a", 20000) + `"}`, nil, 400, "error", "bad_request", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d := testDeps()
			called := false
			if tc.gen != nil {
				d.Generate = func(ctx context.Context, b string) (segment.Result, error) {
					called = true
					return tc.gen(ctx, b)
				}
			}
			rec, out := post(t, d, "/api/segments/generate", tc.body)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d; body %s", rec.Code, tc.want, rec.Body)
			}
			if out[tc.wantKey] != tc.wantVal {
				t.Fatalf("%s = %v, want %q; body %s", tc.wantKey, out[tc.wantKey], tc.wantVal, rec.Body)
			}
			if called != tc.wantCall {
				t.Fatalf("generator called = %v, want %v", called, tc.wantCall)
			}
			if strings.Contains(rec.Body.String(), "secret-detail") {
				t.Fatal("API error detail leaked to the client")
			}
		})
	}
}

func TestGenerateRuleResponse(t *testing.T) {
	d := testDeps()
	d.Generate = func(context.Context, string) (segment.Result, error) {
		return ruleResult(segment.Predicate{Type: segment.AbandonedCart, Days: 30},
			segment.Predicate{Type: segment.CityIn, Cities: []string{"istanbul"}}), nil
	}
	_, out := post(t, d, "/api/segments/generate", `{"brief":"x"}`)
	if out["rule_text"] != "Son 30 günde sepete ürün ekleyip sonra satın almayan ve şehri İstanbul olan kullanıcılar" {
		t.Fatalf("rule_text = %v", out["rule_text"])
	}
	preds := out["rule"].(map[string]any)["predicates"].([]any)
	if len(preds) != 2 || preds[0].(map[string]any)["type"] != "abandoned_cart" {
		t.Fatalf("rule = %v", out["rule"])
	}
}

func TestGeneratePassesRequestContext(t *testing.T) {
	d := testDeps()
	var got context.Context
	d.Generate = func(ctx context.Context, _ string) (segment.Result, error) {
		got = ctx
		return segment.Result{Kind: segment.KindUnsupported, Reason: "x"}, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest("POST", "/api/segments/generate", strings.NewReader(`{"brief":"x"}`)).WithContext(ctx)
	req.Header.Set("Authorization", "Bearer tok")
	NewRouter(d).ServeHTTP(httptest.NewRecorder(), req)
	cancel()
	if got == nil || got.Err() == nil {
		t.Fatal("handler must pass the request context (D-05)")
	}
}

func TestPreview(t *testing.T) {
	validRule := `{"rule":{"predicates":[{"type":"abandoned_cart","days":30},{"type":"city_in","cities":["istanbul"]}]}}`
	counter := func(matched, total delivery.Counts) func(context.Context, segment.Fragment) (delivery.Counts, error) {
		return func(_ context.Context, f segment.Fragment) (delivery.Counts, error) {
			if f.SQL == segment.All().SQL {
				return total, nil
			}
			return matched, nil
		}
	}
	codes := func(out map[string]any) map[string]bool {
		m := map[string]bool{}
		for _, w := range out["warnings"].([]any) {
			wm := w.(map[string]any)
			key := wm["code"].(string)
			if ch, ok := wm["channel"].(string); ok {
				key += ":" + ch
			}
			m[key] = true
		}
		return m
	}
	tests := []struct {
		name         string
		matched, tot delivery.Counts
		wantWarn     []string
		wantNoWarn   []string
	}{
		{"normal", delivery.Counts{SMS: 100, Email: 120}, delivery.Counts{SMS: 1000, Email: 1000}, nil,
			[]string{"channel_empty:sms", "all_empty", "over_half:sms"}},
		{"sms empty: warning, channel dropped later", delivery.Counts{SMS: 0, Email: 10}, delivery.Counts{SMS: 1000, Email: 1000},
			[]string{"channel_empty:sms"}, []string{"all_empty", "channel_empty:email"}},
		{"both empty: approval blocked", delivery.Counts{}, delivery.Counts{SMS: 1000, Email: 1000},
			[]string{"channel_empty:sms", "channel_empty:email", "all_empty"}, nil},
		{"more than 50 percent of consented", delivery.Counts{SMS: 501, Email: 10}, delivery.Counts{SMS: 1000, Email: 1000},
			[]string{"over_half:sms"}, []string{"over_half:email"}},
		{"exactly 50 percent is no warning", delivery.Counts{SMS: 500, Email: 500}, delivery.Counts{SMS: 1000, Email: 1000},
			nil, []string{"over_half:sms", "over_half:email"}},
		{"no consented users: no share warning, only empty", delivery.Counts{}, delivery.Counts{},
			[]string{"channel_empty:sms", "all_empty"}, []string{"over_half:sms"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d := testDeps()
			d.CountAudience = counter(tc.matched, tc.tot)
			rec, out := post(t, d, "/api/segments/preview", validRule)
			if rec.Code != 200 {
				t.Fatalf("status %d: %s", rec.Code, rec.Body)
			}
			if int(out["sms"].(float64)) != tc.matched.SMS || int(out["email"].(float64)) != tc.matched.Email {
				t.Fatalf("counts = %v/%v", out["sms"], out["email"])
			}
			got := codes(out)
			for _, w := range tc.wantWarn {
				if !got[w] {
					t.Errorf("missing warning %q in %v", w, got)
				}
			}
			for _, w := range tc.wantNoWarn {
				if got[w] {
					t.Errorf("unexpected warning %q", w)
				}
			}
			for _, w := range out["warnings"].([]any) {
				if _, hasText := w.(map[string]any)["message"]; hasText {
					t.Error("warnings carry codes only. The frontend owns the text")
				}
			}
			if out["rule_text"] == "" {
				t.Error("rule_text missing")
			}
			if c := out["consented"].(map[string]any); int(c["sms"].(float64)) != tc.tot.SMS {
				t.Errorf("consented = %v", c)
			}
		})
	}
}

func TestPreviewUsesFixedClockAndCompilesRule(t *testing.T) {
	d := testDeps()
	var seen segment.Fragment
	d.CountAudience = func(_ context.Context, f segment.Fragment) (delivery.Counts, error) {
		if f.SQL != segment.All().SQL {
			seen = f
		}
		return delivery.Counts{SMS: 1, Email: 1}, nil
	}
	post(t, d, "/api/segments/preview", `{"rule":{"predicates":[{"type":"purchased_within","days":1}]}}`)
	want, _ := segment.Compile(segment.Rule{Predicates: []segment.Predicate{{Type: segment.PurchasedWithin, Days: 1}}}, fixedNow, 1)
	if seen.SQL != want.SQL || len(seen.Args) != 1 || !seen.Args[0].(time.Time).Equal(want.Args[0].(time.Time)) {
		t.Fatalf("fragment = %+v, want %+v", seen, want)
	}
}

func TestPreviewRejectsInvalidInput(t *testing.T) {
	tests := []struct{ name, body, wantErr string }{
		{"empty rule", `{"rule":{"predicates":[]}}`, "invalid_rule"},
		{"contradiction", `{"rule":{"predicates":[{"type":"purchased_within","days":30},{"type":"no_purchase_within","days":30}]}}`, "invalid_rule"},
		{"unknown city", `{"rule":{"predicates":[{"type":"city_in","cities":["paris"]}]}}`, "invalid_rule"},
		{"days out of range", `{"rule":{"predicates":[{"type":"abandoned_cart","days":9999}]}}`, "invalid_rule"},
		{"unknown predicate", `{"rule":{"predicates":[{"type":"sql","days":1}]}}`, "invalid_rule"},
		{"missing rule", `{}`, "bad_request"},
		{"unknown field", `{"rule":{"predicates":[{"type":"city_in","cities":["adana"],"where":"1=1"}]}}`, "bad_request"},
		{"not json", `nope`, "bad_request"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d := testDeps()
			d.CountAudience = func(context.Context, segment.Fragment) (delivery.Counts, error) {
				t.Fatal("must not count an invalid rule")
				return delivery.Counts{}, nil
			}
			rec, out := post(t, d, "/api/segments/preview", tc.body)
			wantStatus := 422
			if tc.wantErr == "bad_request" {
				wantStatus = 400
			}
			if rec.Code != wantStatus || out["error"] != tc.wantErr {
				t.Fatalf("status %d body %s", rec.Code, rec.Body)
			}
			if tc.wantErr == "invalid_rule" {
				if errs, _ := out["errors"].([]any); len(errs) == 0 {
					t.Fatal("errors list missing")
				}
			}
		})
	}
}

func TestPreviewDatabaseError(t *testing.T) {
	d := testDeps()
	d.CountAudience = func(context.Context, segment.Fragment) (delivery.Counts, error) {
		return delivery.Counts{}, errors.New("pgx: password=secret-detail")
	}
	rec, out := post(t, d, "/api/segments/preview", `{"rule":{"predicates":[{"type":"city_in","cities":["adana"]}]}}`)
	if rec.Code != 500 || out["error"] != "internal" || strings.Contains(rec.Body.String(), "secret-detail") {
		t.Fatalf("status %d body %s", rec.Code, rec.Body)
	}
}

func TestReadyz(t *testing.T) {
	for _, tc := range []struct {
		name     string
		ping     error
		mock     bool
		want     int
		wantMock bool
	}{
		{"ok, real llm", nil, false, 200, false},
		{"ok, mock llm is visible (D-09)", nil, true, 200, true},
		{"database down", errors.New("down"), true, 503, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := testDeps()
			d.MockLLM = tc.mock
			d.Ping = func(context.Context) error { return tc.ping }
			rec := httptest.NewRecorder()
			NewRouter(d).ServeHTTP(rec, httptest.NewRequest("GET", "/readyz", nil))
			var out map[string]any
			_ = json.Unmarshal(rec.Body.Bytes(), &out)
			if rec.Code != tc.want || out["mock_llm"] != tc.wantMock {
				t.Fatalf("status %d body %s", rec.Code, rec.Body)
			}
		})
	}
}

// End to end without a database: HTTP → segment.Generate → llm.Mock. The brief of the case.
func TestGenerateWithMockLLM(t *testing.T) {
	d := testDeps()
	d.Generate = func(ctx context.Context, brief string) (segment.Result, error) {
		return segment.Generate(ctx, llm.Mock{}, brief)
	}
	brief := "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun."
	body, _ := json.Marshal(map[string]string{"brief": brief})
	rec, out := post(t, d, "/api/segments/generate", string(body))
	if rec.Code != 200 || out["kind"] != "rule" {
		t.Fatalf("status %d body %s", rec.Code, rec.Body)
	}
	preds := out["rule"].(map[string]any)["predicates"].([]any)
	if len(preds) != 2 {
		t.Fatalf("predicates = %v", preds)
	}
	first, second := preds[0].(map[string]any), preds[1].(map[string]any)
	if first["type"] != "abandoned_cart" || first["days"].(float64) != 30 || second["type"] != "city_in" {
		t.Fatalf("predicates = %v", preds)
	}
}

func TestGenerateHasA60SecondDefaultTimeout(t *testing.T) {
	d := testDeps()
	var deadline time.Time
	var ok bool
	d.Generate = func(ctx context.Context, _ string) (segment.Result, error) {
		deadline, ok = ctx.Deadline()
		return segment.Result{Kind: segment.KindUnsupported, Reason: "x"}, nil
	}
	start := time.Now()
	post(t, d, "/api/segments/generate", `{"brief":"x"}`)
	if !ok {
		t.Fatal("no deadline on the generate context")
	}
	if left := deadline.Sub(start); left < 59*time.Second || left > 61*time.Second {
		t.Fatalf("deadline in %v, want about 60s", left)
	}
}

func TestGenerateTimeoutGives504(t *testing.T) {
	d := testDeps()
	d.GenerateTimeout = 20 * time.Millisecond
	d.Generate = func(ctx context.Context, _ string) (segment.Result, error) {
		<-ctx.Done()
		return segment.Result{}, fmt.Errorf("segment: llm call: %w", ctx.Err())
	}
	rec, out := post(t, d, "/api/segments/generate", `{"brief":"x"}`)
	if rec.Code != 504 || out["error"] != "llm_timeout" {
		t.Fatalf("status %d body %s", rec.Code, rec.Body)
	}
}

// The mock failure triggers reach the error states over HTTP without an API key (D-09).
func TestGenerateWithMockTriggers(t *testing.T) {
	d := testDeps()
	d.Generate = func(ctx context.Context, brief string) (segment.Result, error) {
		return segment.Generate(ctx, llm.Mock{}, brief)
	}
	tests := []struct {
		marker  string
		want    int
		wantKey string
		wantVal string
	}{
		{"[[mock:segment-refused]]", 422, "error", "refused"},
		{"[[mock:segment-needs-review]]", 422, "error", "needs_review"},
		{"[[mock:segment-timeout]]", 504, "error", "llm_timeout"},
	}
	for _, tc := range tests {
		t.Run(tc.marker, func(t *testing.T) {
			body, _ := json.Marshal(map[string]string{"brief": "Konya'daki sepet terk edenler " + tc.marker})
			rec, out := post(t, d, "/api/segments/generate", string(body))
			if rec.Code != tc.want || out[tc.wantKey] != tc.wantVal {
				t.Fatalf("status %d body %s", rec.Code, rec.Body)
			}
		})
	}
}
