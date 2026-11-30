package content

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func validB() Content {
	return Content{
		SMSText:         "{{first_name}}, fırsatı kaçırma! Sepetin için %30 indirim seni bekliyor.",
		EmailSubject:    "Sepetinde %30 indirim var, {{first_name}}",
		EmailBody:       "Merhaba {{first_name}},\nBu fırsat kısa süre geçerli. %30 indirimle alışverişi tamamla.",
		DiscountPercent: pct(30),
	}
}

func TestRequiredSets(t *testing.T) {
	// Both languages are always required (D-15). A/B adds variant b for both.
	if got := RequiredSets(false); len(got) != 2 || got[0] != (Set{VariantA, LangTR}) || got[1] != (Set{VariantA, LangEN}) {
		t.Fatalf("no A/B: %v", got)
	}
	want := []Set{{VariantA, LangTR}, {VariantA, LangEN}, {VariantB, LangTR}, {VariantB, LangEN}}
	if got := RequiredSets(true); len(got) != 4 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] || got[3] != want[3] {
		t.Fatalf("A/B: %v", got)
	}
	for _, s := range RequiredSets(true) {
		if !KnownSet(s) {
			t.Errorf("required set %v is not in the fixed table", s)
		}
	}
	if KnownSet(Set{"c", LangTR}) || KnownSet(Set{VariantA, "de"}) {
		t.Error("unknown set accepted")
	}
}

func TestFieldNames(t *testing.T) {
	var got []string
	for _, f := range StreamFields(twoSets) {
		got = append(got, f.Name)
	}
	want := "sms_text_a_tr,email_subject_a_tr,email_body_a_tr,sms_text_b_tr,email_subject_b_tr,email_body_b_tr"
	if strings.Join(got, ",") != want {
		t.Fatalf("fields = %v", got)
	}
}

func TestOutputSchemaSets(t *testing.T) {
	one := OutputSchema(oneSet)["properties"].(map[string]any)
	if len(one) != 4 {
		t.Fatalf("one set: %d properties, want 3 + discount_percent", len(one))
	}
	two := OutputSchema(twoSets)
	if props := two["properties"].(map[string]any); len(props) != 7 {
		t.Fatalf("two sets: %d properties, want 6 + discount_percent", len(props))
	}
	if req := two["required"].([]any); len(req) != 7 {
		t.Fatalf("required = %v", req)
	}
	// The schema is flat: no property is an object or an array.
	for name, p := range two["properties"].(map[string]any) {
		if typ := p.(map[string]any)["type"]; typ != "string" && typ != "integer" {
			t.Errorf("%s has type %v", name, typ)
		}
	}
}

func TestDecodeSets(t *testing.T) {
	good := jsonSets(t, pct(30), map[Set]Content{oneSet[0]: valid(), twoSets[1]: validB()})
	b, err := Decode(good, twoSets)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Sets) != 2 || b.Sets[1].SMSText != validB().SMSText || *b.DiscountPercent != 30 {
		t.Fatalf("bundle = %+v", b)
	}
	cases := []struct{ name, text string }{
		{"missing set field", strings.Replace(good, `"sms_text_b_tr"`, `"sms_text_x"`, 1)},
		{"set of an A/B run in a one-set call", good},
		{"not an object", `[]`},
		{"missing discount", strings.Replace(good, `"discount_percent"`, `"discount"`, 1)},
		{"number as text", strings.Replace(good, `"sms_text_a_tr":"`, `"sms_text_a_tr":5,"x":"`, 1)},
		{"float discount", strings.Replace(good, `"discount_percent":30`, `"discount_percent":30.5`, 1)},
	}
	for _, tc := range cases {
		sets := twoSets
		if tc.name == "set of an A/B run in a one-set call" {
			sets = oneSet
		}
		if _, err := Decode(tc.text, sets); err == nil {
			t.Errorf("%s: no error", tc.name)
		}
	}
}

func TestValidateSetsLabels(t *testing.T) {
	bad := validB()
	bad.SMSText = "Merhaba {{last_name}}, %30 indirim"
	b := Bundle{DiscountPercent: pct(30), Sets: []SetTexts{
		{Variant: VariantA, Lang: LangTR, SMSText: valid().SMSText, EmailSubject: valid().EmailSubject, EmailBody: valid().EmailBody},
		{Variant: VariantB, Lang: LangTR, SMSText: bad.SMSText, EmailSubject: bad.EmailSubject, EmailBody: bad.EmailBody},
	}}
	is := ValidateSets(b, twoSets, Limits{SMSNameRunes: 29, EmailNameRunes: 29, Brief: caseBrief}, FromLLM)
	if len(is) != 1 {
		t.Fatalf("issues = %v", is)
	}
	got := is[0]
	if got.Code != CodeUnknownVariable || got.Variant != VariantB || got.Lang != LangTR || got.Field != FieldSMS {
		t.Fatalf("issue = %+v", got)
	}
	if !strings.Contains(got.String(), "[set b/tr] sms_text:") {
		t.Fatalf("String() = %q", got.String())
	}
}

// discount_percent is one fact. A bad value gives one issue, without a set.
func TestValidateSetsDiscountOnce(t *testing.T) {
	b := Bundle{DiscountPercent: pct(250), Sets: []SetTexts{
		{Variant: VariantA, Lang: LangTR, SMSText: "a", EmailSubject: "a", EmailBody: "a"},
		{Variant: VariantB, Lang: LangTR, SMSText: "b", EmailSubject: "b", EmailBody: "b"},
	}}
	n := 0
	for _, is := range ValidateSets(b, twoSets, Limits{SMSNameRunes: 10, EmailNameRunes: 10}, FromLLM) {
		if is.Field == FieldDiscount {
			n++
			if is.Variant != "" || is.Lang != "" {
				t.Errorf("discount issue has a set: %+v", is)
			}
		}
	}
	if n != 1 {
		t.Fatalf("discount issues = %d, want 1", n)
	}
}

func TestValidateSetsMissing(t *testing.T) {
	b := Bundle{DiscountPercent: pct(30), Sets: []SetTexts{
		{Variant: VariantA, Lang: LangTR, SMSText: valid().SMSText, EmailSubject: valid().EmailSubject, EmailBody: valid().EmailBody},
	}}
	is := ValidateSets(b, twoSets, Limits{SMSNameRunes: 29, EmailNameRunes: 29, Brief: caseBrief}, FromHuman)
	if len(is) != 1 || is[0].Code != CodeMissingSet || is[0].Severity != Block || is[0].Variant != VariantB {
		t.Fatalf("issues = %+v", is)
	}
	// A required set that is not in the bundle blocks in both modes. A set that is not required is ignored.
	if len(ValidateSets(b, oneSet, Limits{SMSNameRunes: 29, EmailNameRunes: 29, Brief: caseBrief}, FromLLM)) != 0 {
		t.Fatal("one required set, one set given: no issue expected")
	}
}

func TestGenerateTwoSets(t *testing.T) {
	text := jsonSets(t, pct(30), map[Set]Content{oneSet[0]: valid(), twoSets[1]: validB()})
	f := &fakeStreamer{replies: []reply{{text: text, stop: "end_turn"}}}
	in := input()
	in.Sets = twoSets
	var evs []Event
	res, err := Generate(context.Background(), f, in, collect(&evs))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Content.Sets) != 2 {
		t.Fatalf("sets = %d", len(res.Content.Sets))
	}
	seen := map[string]string{}
	for _, e := range evs {
		if e.Type == EventField {
			seen[FieldName(e.Field, Set{Variant: e.Variant, Lang: e.Lang})] = e.Text
		}
	}
	if seen["sms_text_b_tr"] != validB().SMSText || seen["email_body_a_tr"] != valid().EmailBody {
		t.Fatalf("streamed = %v", seen)
	}
	if !strings.Contains(f.users[0], "Sets to write (variant/lang): a/tr, b/tr") {
		t.Fatalf("prompt = %s", f.users[0])
	}
}

// The repair prompt names the set of each issue (D-14). Variant a is valid, variant b is not.
func TestGenerateRepairNamesSet(t *testing.T) {
	bad := validB()
	bad.EmailSubject = "{{first_name}} %50 indirim"
	first := jsonSets(t, pct(30), map[Set]Content{oneSet[0]: valid(), twoSets[1]: bad})
	second := jsonSets(t, pct(30), map[Set]Content{oneSet[0]: valid(), twoSets[1]: validB()})
	f := &fakeStreamer{replies: []reply{{text: first, stop: "end_turn"}, {text: second, stop: "end_turn"}}}
	in := input()
	in.Sets = twoSets
	var evs []Event
	if _, err := Generate(context.Background(), f, in, collect(&evs)); err != nil {
		t.Fatal(err)
	}
	if f.calls != 2 {
		t.Fatalf("calls = %d", f.calls)
	}
	if !strings.Contains(f.users[1], "[set b/tr] email_subject:") || strings.Contains(f.users[1], "[set a/tr]") {
		t.Fatalf("repair prompt = %s", f.users[1])
	}
	for _, e := range evs {
		if e.Type == EventIssues && (len(e.Issues) != 1 || e.Issues[0].Variant != VariantB) {
			t.Fatalf("issues event = %+v", e.Issues)
		}
	}
}

// Broken JSON in an A/B run: the sets that the parser read are in Last. A set with no field is not.
func TestGenerateNeedsReviewBrokenJSONTwoSets(t *testing.T) {
	broken := `{"sms_text_a_tr":"Merhaba","email_subject_a_tr":"Konu","email_body_a_tr":"Gövde","sms_text_b_tr":"Mer`
	f := &fakeStreamer{replies: []reply{{text: broken, stop: "end_turn"}, {text: broken, stop: "end_turn"}, {text: broken, stop: "end_turn"}}}
	in := input()
	in.Sets = twoSets
	_, err := Generate(context.Background(), f, in, func(Event) {})
	var nr *ErrNeedsReview
	if !errors.As(err, &nr) {
		t.Fatalf("err = %v", err)
	}
	if len(nr.Last.Sets) != 2 || nr.Last.Sets[1].SMSText != "Mer" || nr.Last.Sets[1].EmailBody != "" {
		t.Fatalf("last = %+v", nr.Last)
	}
}

func TestGenerateBadSets(t *testing.T) {
	for name, sets := range map[string][]Set{
		"none": nil, "unknown": {{"c", LangTR}}, "duplicate": {oneSet[0], oneSet[0]},
	} {
		f := &fakeStreamer{}
		in := input()
		in.Sets = sets
		if _, err := Generate(context.Background(), f, in, func(Event) {}); err == nil || f.calls != 0 {
			t.Errorf("%s: err = %v, calls = %d", name, err, f.calls)
		}
	}
}

func TestPromptVariantBRule(t *testing.T) {
	for _, want := range []string{"Variant b", "same discount", "Keep every fact"} {
		if !strings.Contains(systemPrompt, want) {
			t.Errorf("system prompt misses %q", want)
		}
	}
}

func enContent(sms, subject, body string, discount int) Content {
	return Content{SMSText: sms, EmailSubject: subject, EmailBody: body, DiscountPercent: pct(discount), Lang: LangEN}
}

// English percent formats (D-15): 30% and 30 percent. Any other spelling is percent_format.
func TestValidateEnglishPercentFormats(t *testing.T) {
	lim := Limits{SMSNameRunes: 10, EmailNameRunes: 10, Brief: "30 percent off"}
	tests := []struct {
		name string
		sms  string
		code string // expected code on sms_text, "" for none
	}{
		{"suffix", "Hi {{first_name}}, get 30% off today!", ""},
		{"word", "Hi {{first_name}}, get 30 percent off today!", ""},
		{"word, any case", "Hi {{first_name}}, get 30 Percent off today!", ""},
		{"turkish prefix is not English", "Hi {{first_name}}, get %30 off today!", CodePercentFormat},
		{"turkish word is not English", "Hi {{first_name}}, get yüzde 30 off today!", CodePercentFormat},
		{"space before sign", "Hi {{first_name}}, get 30 % off today!", CodePercentFormat},
		{"two spaces before percent", "Hi {{first_name}}, get 30  percent off today!", CodePercentFormat},
		{"no space before percent", "Hi {{first_name}}, get 30percent off today!", CodePercentFormat},
		{"other value", "Hi {{first_name}}, get 50 percent off today!", CodeOtherPercentage},
		{"other value, per cent", "Hi {{first_name}}, get 50 per cent off today!", CodeOtherPercentage},
		{"right value, per cent is not an accepted format", "Hi {{first_name}}, get 30 per cent off today!", CodePercentFormat},
		{"other value with sign", "Hi {{first_name}}, get 50% off today!", CodeOtherPercentage},
		{"no discount at all", "Hi {{first_name}}, shop today!", CodeDiscountMissing},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := enContent(tc.sms, "Subject 30% off", "Body, 30% off.", 30)
			is := Validate(c, lim, FromLLM)
			got := ""
			for _, i := range is {
				if i.Field == FieldSMS && i.Severity == Block {
					got = i.Code
					break
				}
			}
			if got != tc.code {
				t.Fatalf("code = %q, want %q (issues %v)", got, tc.code, codes(is))
			}
		})
	}
}

// The Turkish formats do not change, and "30 percent" is not one of them (D-05, D-15).
func TestValidateTurkishRejectsEnglishWord(t *testing.T) {
	c := Content{SMSText: "Merhaba {{first_name}}, 30 percent indirim!", EmailSubject: "%30", EmailBody: "%30", DiscountPercent: pct(30)}
	if is := Validate(c, Limits{SMSNameRunes: 10, EmailNameRunes: 10, Brief: caseBrief}, FromLLM); !hasCode(is, FieldSMS, CodePercentFormat) {
		t.Fatalf("issues = %v", codes(is))
	}
	// Language tr is the default.
	c.SMSText = "Merhaba {{first_name}}, %30 indirim!"
	if is := Validate(c, Limits{SMSNameRunes: 10, EmailNameRunes: 10, Brief: caseBrief}, FromLLM); HasBlock(is) {
		t.Fatalf("issues = %v", codes(is))
	}
}

func TestBriefPercentsEnglish(t *testing.T) {
	for brief, want := range map[string]int{"send 30 percent off": 30, "get 25% off": 25, "send a reminder": -1} {
		got := BriefPercents(brief)
		switch {
		case want < 0 && len(got) != 0, want >= 0 && (len(got) != 1 || got[0] != want):
			t.Errorf("%q: %v, want %d", brief, got, want)
		}
	}
}

// lang_mismatch: an en text with ş ğ ı İ outside {{first_name}}. A warning in both modes (D-15).
func TestLangMismatchWarning(t *testing.T) {
	lim := Limits{SMSNameRunes: 10, EmailNameRunes: 10, Brief: "30% off"}
	for _, mode := range []Mode{FromLLM, FromHuman} {
		c := enContent("Hi {{first_name}}, şimdi 30% off!", "Subject 30% off", "Body 30% off", 30)
		is := Validate(c, lim, mode)
		var w *Issue
		for k := range is {
			if is[k].Code == CodeLangMismatch {
				w = &is[k]
			}
		}
		if w == nil || w.Severity != Warning || w.Field != FieldSMS {
			t.Fatalf("mode %v: issues = %v", mode, codes(is))
		}
		if HasBlock(is) {
			t.Fatalf("mode %v: lang_mismatch must not block: %v", mode, codes(is))
		}
	}
	// No warning: Turkish letters only in the name variable, a Turkish text, plain English.
	for name, c := range map[string]Content{
		"name only": enContent("Hi {{first_name}}, 30% off today!", "Subject 30% off", "Body 30% off", 30),
		"turkish":   {SMSText: "Şu an %30 indirim, {{first_name}}!", EmailSubject: "%30 indirim", EmailBody: "%30 indirim", DiscountPercent: pct(30)},
	} {
		if hasCode(Validate(c, lim, FromLLM), FieldSMS, CodeLangMismatch) {
			t.Errorf("%s: lang_mismatch", name)
		}
	}
	for _, r := range "şğıİŞĞ" {
		c := enContent("Hi "+string(r)+" {{first_name}} 30% off", "S 30%", "B 30%", 30)
		if !hasCode(Validate(c, lim, FromLLM), FieldSMS, CodeLangMismatch) {
			t.Errorf("letter %q not found", r)
		}
	}
}

func TestFallbackNames(t *testing.T) {
	if got := RenderIn("Hi {{first_name}}", "  ", LangEN); got != "Hi Customer" {
		t.Fatalf("en = %q", got)
	}
	if got := RenderIn("Merhaba {{first_name}}", "", LangTR); got != "Merhaba Müşterimiz" {
		t.Fatalf("tr = %q", got)
	}
	if got := RenderIn("Hi {{first_name}}", "Emma", LangEN); got != "Hi Emma" {
		t.Fatalf("name = %q", got)
	}
	if Render("{{first_name}}", "") != "Müşterimiz" {
		t.Fatal("Render keeps the Turkish fallback")
	}
	// The name budget is the longest fallback of both languages (D-04, D-15).
	lim := EffectiveLimits(Limits{})
	if want := len([]rune("Müşterimiz")); lim.SMSNameRunes != want || lim.EmailNameRunes != want {
		t.Fatalf("limits = %+v, want %d", lim, want)
	}
}

// A missing English set is named with its language. A set of each language gets its own labels.
func TestValidateSetsLanguages(t *testing.T) {
	all := RequiredSets(true)
	b := Bundle{DiscountPercent: pct(30), Sets: []SetTexts{
		{Variant: VariantA, Lang: LangTR, SMSText: valid().SMSText, EmailSubject: valid().EmailSubject, EmailBody: valid().EmailBody},
		{Variant: VariantA, Lang: LangEN, SMSText: "Hi {{first_name}}, %30 off!", EmailSubject: "30% off", EmailBody: "30% off for you"},
	}}
	is := ValidateSets(b, all, Limits{SMSNameRunes: 10, EmailNameRunes: 10, Brief: caseBrief}, FromLLM)
	var missing, format []string
	for _, i := range is {
		switch i.Code {
		case CodeMissingSet:
			missing = append(missing, i.Variant+"/"+i.Lang)
		case CodePercentFormat:
			format = append(format, i.Variant+"/"+i.Lang+":"+i.Field)
		}
	}
	if len(missing) != 2 || missing[0] != "b/tr" || missing[1] != "b/en" {
		t.Fatalf("missing = %v", missing)
	}
	if len(format) != 1 || format[0] != "a/en:sms_text" {
		t.Fatalf("percent_format = %v (the English SMS uses %%30)", format)
	}
}

func TestGenerateFourSets(t *testing.T) {
	sets := RequiredSets(true)
	en := enContent("Hi {{first_name}}, 30% off!", "30% off", "Hi, 30% off for you.", 30)
	enB := enContent("{{first_name}}, do not miss 30% off!", "30% off, finally", "Hi, take 30% off now.", 30)
	text := jsonSets(t, pct(30), map[Set]Content{
		{VariantA, LangTR}: valid(), {VariantA, LangEN}: en, {VariantB, LangTR}: validB(), {VariantB, LangEN}: enB})
	f := &fakeStreamer{replies: []reply{{text: text, stop: "end_turn"}}}
	in := input()
	in.Sets = sets
	var evs []Event
	res, err := Generate(context.Background(), f, in, collect(&evs))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Content.Sets) != 4 {
		t.Fatalf("sets = %d", len(res.Content.Sets))
	}
	langs := map[string]bool{}
	for _, e := range evs {
		if e.Type == EventField {
			langs[e.Variant+"/"+e.Lang] = true
		}
	}
	if len(langs) != 4 || !langs["b/en"] {
		t.Fatalf("streamed sets = %v", langs)
	}
	if !strings.Contains(f.users[0], "a/tr, a/en, b/tr, b/en") {
		t.Fatalf("prompt = %s", f.users[0])
	}
	// The system prompt tells the model to write each set in its language, with the format of that language.
	for _, want := range []string{"language of its field name suffix", "Language en: write in English", "en: N%"} {
		if !strings.Contains(systemPrompt, want) {
			t.Errorf("system prompt misses %q", want)
		}
	}
}

// An English set with %30 in the model output is repaired. The repair prompt names the set (D-14, D-15).
func TestGenerateRepairEnglishFormat(t *testing.T) {
	sets := []Set{{VariantA, LangTR}, {VariantA, LangEN}}
	badEN := enContent("Hi {{first_name}}, %30 off!", "30% off", "Hi, 30% off for you.", 30)
	goodEN := enContent("Hi {{first_name}}, 30% off!", "30% off", "Hi, 30% off for you.", 30)
	first := jsonSets(t, pct(30), map[Set]Content{{VariantA, LangTR}: valid(), {VariantA, LangEN}: badEN})
	second := jsonSets(t, pct(30), map[Set]Content{{VariantA, LangTR}: valid(), {VariantA, LangEN}: goodEN})
	f := &fakeStreamer{replies: []reply{{text: first, stop: "end_turn"}, {text: second, stop: "end_turn"}}}
	in := input()
	in.Sets = sets
	if _, err := Generate(context.Background(), f, in, func(Event) {}); err != nil {
		t.Fatal(err)
	}
	if f.calls != 2 || !strings.Contains(f.users[1], "[set a/en] sms_text:") || !strings.Contains(f.users[1], "30% or 30 percent") {
		t.Fatalf("calls %d, repair prompt = %s", f.calls, f.users[1])
	}
}
