package content

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

type reply struct {
	text    string
	stop    string
	refusal string
	err     error
}

// fakeStreamer answers from a list. It sends each reply in chunks of 7 bytes.
type fakeStreamer struct {
	replies []reply
	users   []string
	calls   int
	names   []string
	efforts []string
}

func (f *fakeStreamer) StreamJSON(ctx context.Context, name, system, user string, schema map[string]any, effort string, onText func(string)) (string, string, string, error) {
	if err := ctx.Err(); err != nil {
		return "", "", "", err
	}
	f.calls++
	f.users = append(f.users, user)
	f.names = append(f.names, name)
	f.efforts = append(f.efforts, effort)
	if system == "" || schema == nil {
		return "", "", "", errors.New("fake: system and schema are required")
	}
	r := f.replies[f.calls-1]
	for i := 0; i < len(r.text); i += 7 {
		onText(r.text[i:min(i+7, len(r.text))])
	}
	return r.text, r.stop, r.refusal, r.err
}

var (
	oneSet  = []Set{{VariantA, LangTR}}
	twoSets = []Set{{VariantA, LangTR}, {VariantB, LangTR}}
)

// jsonOf returns the model output of the set a/tr with the texts of c.
func jsonOf(t *testing.T, c Content) string {
	t.Helper()
	return jsonSets(t, c.DiscountPercent, map[Set]Content{oneSet[0]: c})
}

// jsonSets returns the model output for the sets. The schema order is kept: set by set.
func jsonSets(t *testing.T, discount *int, texts map[Set]Content) string {
	t.Helper()
	var parts []string
	add := func(name string, v any) {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		k, _ := json.Marshal(name)
		parts = append(parts, string(k)+":"+string(b))
	}
	for _, set := range KnownSets() {
		c, ok := texts[set]
		if !ok {
			continue
		}
		add(FieldName(FieldSMS, set), c.SMSText)
		add(FieldName(FieldSubject, set), c.EmailSubject)
		add(FieldName(FieldBody, set), c.EmailBody)
	}
	add(FieldDiscount, discount)
	return "{" + strings.Join(parts, ",") + "}"
}

func input() Input {
	return Input{Brief: caseBrief, RuleText: "son 30 günde sepete ürün ekleyip sonra satın almayan ve İstanbul'da yaşayan",
		Sets: oneSet, Limits: Limits{SMSNameRunes: 29, EmailNameRunes: 29}}
}

func invalidContent() Content {
	c := valid()
	c.SMSText = "Merhaba {{last_name}}, %30 indirim"
	return c
}

func collect(events *[]Event) func(Event) { return func(e Event) { *events = append(*events, e) } }

func TestGenerateFirstTry(t *testing.T) {
	f := &fakeStreamer{replies: []reply{{text: jsonOf(t, valid()), stop: "end_turn"}}}
	var evs []Event
	res, err := Generate(context.Background(), f, input(), collect(&evs))
	if err != nil {
		t.Fatal(err)
	}
	if !equalBundle(res.Content, valid()) {
		t.Fatalf("content = %+v", res.Content)
	}
	if f.calls != 1 || f.names[0] != CallName || f.efforts[0] != "low" {
		t.Fatalf("calls=%d names=%v efforts=%v", f.calls, f.names, f.efforts)
	}
	if evs[0].Type != EventAttempt || evs[0].Attempt != 1 {
		t.Fatalf("first event = %+v", evs[0])
	}
	final := map[string]string{}
	for _, e := range evs[1:] {
		if e.Type != EventField {
			t.Fatalf("unexpected event %+v", e)
		}
		final[e.Field] = e.Text
	}
	if final[FieldSMS] != valid().SMSText || final[FieldBody] != valid().EmailBody {
		t.Fatalf("streamed fields = %v", final)
	}
	// The name budget and the rule text are in the prompt.
	if !strings.Contains(f.users[0], "29") || !strings.Contains(f.users[0], input().RuleText) {
		t.Fatalf("prompt = %s", f.users[0])
	}
}

func TestGenerateRepairThenValid(t *testing.T) {
	bad := jsonOf(t, invalidContent())
	f := &fakeStreamer{replies: []reply{{text: bad, stop: "end_turn"}, {text: jsonOf(t, valid()), stop: "end_turn"}}}
	var evs []Event
	res, err := Generate(context.Background(), f, input(), collect(&evs))
	if err != nil {
		t.Fatal(err)
	}
	if !equalBundle(res.Content, valid()) || f.calls != 2 {
		t.Fatalf("calls=%d content=%+v", f.calls, res.Content)
	}
	// The repair prompt holds the brief, the previous answer as data and the issues.
	u := f.users[1]
	for _, want := range []string{caseBrief, "<previous_answer>", "{{last_name}}", "only allowed variable"} {
		if !strings.Contains(u, want) {
			t.Errorf("repair prompt misses %q", want)
		}
	}
	var order []string
	for _, e := range evs {
		if e.Type != EventField {
			order = append(order, e.Type)
		}
	}
	if strings.Join(order, ",") != "attempt,issues,attempt" {
		t.Fatalf("event order = %v", order)
	}
}

func TestGenerateNeedsReview(t *testing.T) {
	bad := jsonOf(t, invalidContent())
	f := &fakeStreamer{replies: []reply{{text: bad, stop: "end_turn"}, {text: bad, stop: "end_turn"}, {text: bad, stop: "end_turn"}}}
	_, err := Generate(context.Background(), f, input(), func(Event) {})
	var nr *ErrNeedsReview
	if !errors.As(err, &nr) {
		t.Fatalf("err = %v", err)
	}
	if f.calls != 3 {
		t.Fatalf("calls = %d, want 1 + 2 repairs", f.calls)
	}
	if !equalBundle(nr.Last, invalidContent()) || !HasBlock(nr.Issues) {
		t.Fatalf("last = %+v issues = %v", nr.Last, codes(nr.Issues))
	}
}

// Broken JSON at the last attempt: the last content is what the partial parser read.
func TestGenerateNeedsReviewBrokenJSON(t *testing.T) {
	broken := `{"sms_text_a_tr":"Merhaba {{first_name}}","email_subject_a_tr":"Konu","email_body_a_tr":"Gö`
	f := &fakeStreamer{replies: []reply{{text: broken, stop: "end_turn"}, {text: broken, stop: "end_turn"}, {text: broken, stop: "end_turn"}}}
	_, err := Generate(context.Background(), f, input(), func(Event) {})
	var nr *ErrNeedsReview
	if !errors.As(err, &nr) {
		t.Fatalf("err = %v", err)
	}
	got, ok := nr.Last.Find(oneSet[0])
	if !ok || got.SMSText != "Merhaba {{first_name}}" || got.EmailBody != "Gö" || nr.Last.DiscountPercent != nil {
		t.Fatalf("last = %+v", nr.Last)
	}
	if !hasCode(nr.Issues, "", CodeInvalidJSON) {
		t.Fatalf("issues = %v", codes(nr.Issues))
	}
}

// API errors, refusal and max_tokens do not use a repair attempt (D-03, D-05).
func TestGenerateNoRepairOn(t *testing.T) {
	apiErr := errors.New("529 overloaded")
	cases := []struct {
		name  string
		r     reply
		check func(error) bool
	}{
		{"api error", reply{err: apiErr}, func(err error) bool { return errors.Is(err, apiErr) }},
		{"refusal", reply{stop: "refusal", refusal: "no"}, func(err error) bool {
			var r *ErrRefused
			return errors.As(err, &r) && r.Reason == "no"
		}},
		{"max_tokens", reply{text: `{"sms_text_a_tr":"a`, stop: "max_tokens"}, func(err error) bool { return errors.Is(err, ErrMaxTokens) }},
		{"unknown stop", reply{text: "{}", stop: "pause_turn"}, func(err error) bool { return errors.Is(err, ErrUnexpectedStop) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeStreamer{replies: []reply{tc.r, {text: jsonOf(t, valid()), stop: "end_turn"}}}
			_, err := Generate(context.Background(), f, input(), func(Event) {})
			if !tc.check(err) {
				t.Fatalf("err = %v", err)
			}
			if f.calls != 1 {
				t.Fatalf("calls = %d, want 1", f.calls)
			}
		})
	}
}

func TestGenerateContextCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	f := &fakeStreamer{replies: []reply{{text: jsonOf(t, valid()), stop: "end_turn"}}}
	if _, err := Generate(ctx, f, input(), func(Event) {}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}

func TestGenerateInput(t *testing.T) {
	f := &fakeStreamer{}
	in := input()
	in.Brief = "  "
	if _, err := Generate(context.Background(), f, in, func(Event) {}); err == nil {
		t.Fatal("empty brief must fail")
	}
	in = input()
	in.Feedback = strings.Repeat("a", MaxFeedbackRunes+1)
	if _, err := Generate(context.Background(), f, in, func(Event) {}); err == nil {
		t.Fatal("long feedback must fail")
	}
	if f.calls != 0 {
		t.Fatal("no call on bad input")
	}
}

// Feedback goes into the prompt as data.
func TestGenerateFeedback(t *testing.T) {
	f := &fakeStreamer{replies: []reply{{text: jsonOf(t, valid()), stop: "end_turn"}}}
	in := input()
	in.Feedback = "Daha kısa yaz."
	if _, err := Generate(context.Background(), f, in, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.users[0], "<feedback>\nDaha kısa yaz.\n</feedback>") {
		t.Fatalf("prompt = %s", f.users[0])
	}
}

// The name budget is never below the fallback length (D-04).
func TestGenerateNameBudgetFloor(t *testing.T) {
	f := &fakeStreamer{replies: []reply{{text: jsonOf(t, valid()), stop: "end_turn"}}}
	in := input()
	in.Limits = Limits{SMSNameRunes: 3, EmailNameRunes: 0}
	res, err := Generate(context.Background(), f, in, func(Event) {})
	if err != nil {
		t.Fatal(err)
	}
	fb := len([]rune(FallbackName))
	if res.Limits.SMSNameRunes != fb || res.Limits.EmailNameRunes != fb {
		t.Fatalf("limits = %+v", res.Limits)
	}
}

func TestOutputSchemaSubset(t *testing.T) {
	b, err := json.Marshal(OutputSchema(twoSets))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, bad := range []string{"minLength", "maxLength", "minimum", "maximum", "oneOf", "anyOf", "$ref"} {
		if strings.Contains(s, bad) {
			t.Errorf("schema uses %q", bad)
		}
	}
	want := []string{FieldDiscount}
	for _, f := range StreamFields(twoSets) {
		want = append(want, f.Name)
	}
	for _, f := range want {
		if !strings.Contains(s, `"`+f+`"`) {
			t.Errorf("schema misses %q", f)
		}
	}
	if !strings.Contains(s, `"additionalProperties":false`) {
		t.Error("schema must set additionalProperties false")
	}
}

func equal(a, b Content) bool {
	return a.SMSText == b.SMSText && a.EmailSubject == b.EmailSubject && a.EmailBody == b.EmailBody &&
		(a.DiscountPercent == nil) == (b.DiscountPercent == nil) &&
		(a.DiscountPercent == nil || *a.DiscountPercent == *b.DiscountPercent)
}

// equalBundle reports whether the bundle has exactly one set, a/tr, with the texts and the discount of c.
func equalBundle(b Bundle, c Content) bool {
	if len(b.Sets) != 1 || b.Sets[0].Set() != oneSet[0] {
		return false
	}
	return equal(b.Sets[0].Content(b.DiscountPercent), c)
}

// A null discount_percent in the model output decodes to nil and blocks.
func TestGenerateNullDiscount(t *testing.T) {
	text := `{"sms_text_a_tr":"Merhaba %30","email_subject_a_tr":"%30","email_body_a_tr":"%30","discount_percent":null}`
	f := &fakeStreamer{replies: []reply{{text: text, stop: "end_turn"}, {text: text, stop: "end_turn"}, {text: text, stop: "end_turn"}}}
	_, err := Generate(context.Background(), f, input(), func(Event) {})
	var nr *ErrNeedsReview
	if !errors.As(err, &nr) || nr.Last.DiscountPercent != nil || !hasCode(nr.Issues, FieldDiscount, CodeDiscountRange) {
		t.Fatalf("err = %v", err)
	}
}
