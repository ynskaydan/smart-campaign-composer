package llm

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/ynskaydan/smart-campaign-composer/backend/internal/content"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/segment"
)

func mockSegment(t *testing.T, user string) segment.Result {
	t.Helper()
	text, stop, refusal, err := Mock{}.CompleteJSON(context.Background(), "segment_rule", "sys", user, segment.OutputSchema(), "medium")
	if err != nil || stop != "end_turn" || refusal != "" {
		t.Fatalf("err=%v stop=%q refusal=%q", err, stop, refusal)
	}
	res, err := segment.Decode(text)
	if err != nil {
		t.Fatalf("mock output does not decode: %v\n%s", err, text)
	}
	if res.Kind == segment.KindRule {
		if errs := segment.Validate(res.Rule); len(errs) > 0 {
			t.Fatalf("mock output is invalid: %v", errs)
		}
	}
	return res
}

func TestMockSegment(t *testing.T) {
	p := func(ps ...segment.Predicate) segment.Result {
		return segment.Result{Kind: segment.KindRule, Rule: segment.Rule{Predicates: ps}}
	}
	ab := func(d int) segment.Predicate { return segment.Predicate{Type: segment.AbandonedCart, Days: d} }
	city := func(c ...string) segment.Predicate { return segment.Predicate{Type: segment.CityIn, Cities: c} }
	pw := func(d int) segment.Predicate { return segment.Predicate{Type: segment.PurchasedWithin, Days: d} }
	npw := func(d int) segment.Predicate { return segment.Predicate{Type: segment.NoPurchaseWithin, Days: d} }

	tests := []struct {
		name  string
		brief string
		want  segment.Result
	}{
		{"case brief",
			"Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder.",
			p(ab(30), city("istanbul"))},
		{"days from text", "Son 14 günde sepetini terk edenlere hatırlat", p(ab(14))},
		{"default days", "Sepetini unutanlara mesaj", p(ab(30))},
		{"weeks", "Son 2 haftada sepete ürün ekleyenler", p(ab(14))},
		{"two cities in enum order", "Izmir ve Ankara'daki sepet terk edenler", p(ab(30), city("ankara", "izmir"))},
		{"turkish dotless i and ş", "Eskişehir ve Gaziantep'te yaşayanlar", p(city("gaziantep", "eskisehir"))},
		{"buyers", "Son 10 günde satın alan müşteriler", p(pw(10))},
		{"lapsed", "Son 45 günde satın almayan müşteriler", p(npw(45))},
		{"only city", "Antalya'daki herkes", p(city("antalya"))},
		{"brief inside tags only",
			"Brief:\n<brief>\nBursa'daki sepet terk edenler\n</brief>\n\nErrors:\n- Konya Ankara hatası",
			p(ab(30), city("bursa"))},
		{"unsupported", "Doğum günü bu ay olan kullanıcılara kupon gönder",
			segment.Result{Kind: segment.KindUnsupported}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := mockSegment(t, tc.brief)
			if got.Kind != tc.want.Kind {
				t.Fatalf("kind = %q, want %q", got.Kind, tc.want.Kind)
			}
			if got.Kind == segment.KindUnsupported {
				if strings.TrimSpace(got.Reason) == "" {
					t.Fatal("empty reason")
				}
				return
			}
			if len(got.Rule.Predicates) != len(tc.want.Rule.Predicates) {
				t.Fatalf("got %+v, want %+v", got.Rule, tc.want.Rule)
			}
			for i, w := range tc.want.Rule.Predicates {
				g := got.Rule.Predicates[i]
				if g.Type != w.Type || g.Days != w.Days || strings.Join(g.Cities, ",") != strings.Join(w.Cities, ",") {
					t.Fatalf("predicate %d: got %+v, want %+v", i, g, w)
				}
			}
		})
	}
}

func TestMockUnknownName(t *testing.T) {
	if _, _, _, err := (Mock{}).CompleteJSON(context.Background(), "nope", "", "x", nil, "low"); err == nil {
		t.Fatal("want error")
	}
}

func TestMockHonoursCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, _, err := (Mock{}).CompleteJSON(ctx, "segment_rule", "", "x", nil, "low"); err == nil {
		t.Fatal("want ctx error")
	}
}

// llm keeps its own copy of the city list so that the mock stays independent. The copy must not drift.
func TestMockCitiesEqualSegmentCities(t *testing.T) {
	if !reflect.DeepEqual(mockCities, segment.Cities) {
		t.Fatalf("mockCities = %v, segment.Cities = %v", mockCities, segment.Cities)
	}
}

var (
	mockOneSet  = []content.Set{{Variant: content.VariantA, Lang: content.LangTR}}
	mockTwoSets = []content.Set{{Variant: content.VariantA, Lang: content.LangTR}, {Variant: content.VariantB, Lang: content.LangTR}}
	mockAllSets = content.RequiredSets(true)
)

// mockBundle runs the mock for the sets and checks that the output decodes and is valid for the LLM mode.
func mockBundle(t *testing.T, m Mock, brief string, sets []content.Set) (content.Bundle, int) {
	t.Helper()
	chunks := 0
	text, stop, refusal, err := m.StreamJSON(context.Background(), content.CallName, "sys",
		"Brief:\n<brief>\n"+brief+"\n</brief>\n", content.OutputSchema(sets), "low", func(string) { chunks++ })
	if err != nil || stop != "end_turn" || refusal != "" {
		t.Fatalf("err=%v stop=%q refusal=%q", err, stop, refusal)
	}
	b, err := content.Decode(text, sets)
	if err != nil {
		t.Fatalf("mock output does not decode: %v\n%s", err, text)
	}
	lim := content.EffectiveLimits(content.Limits{SMSNameRunes: 29, EmailNameRunes: 29})
	lim.Brief = brief
	if is := content.ValidateSets(b, sets, lim, content.FromLLM); len(is) > 0 {
		t.Fatalf("mock content is invalid: %v", is)
	}
	return b, chunks
}

func mockContent(t *testing.T, m Mock, brief string) (content.Content, int) {
	t.Helper()
	b, chunks := mockBundle(t, m, brief, mockOneSet)
	return b.Sets[0].Content(b.DiscountPercent), chunks
}

// The mock writes every set that the schema asks for. Variant b has other texts and the same discount (D-14).
func TestMockContentTwoSets(t *testing.T) {
	for _, brief := range []string{
		"Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder.",
		"Sepet hatırlatması gönder",
	} {
		b, chunks := mockBundle(t, Mock{}, brief, mockTwoSets)
		if len(b.Sets) != 2 || chunks < 5 {
			t.Fatalf("sets = %d, chunks = %d", len(b.Sets), chunks)
		}
		a, bb := b.Sets[0], b.Sets[1]
		if a.Variant != content.VariantA || bb.Variant != content.VariantB {
			t.Fatalf("variants = %q %q", a.Variant, bb.Variant)
		}
		if a.SMSText == bb.SMSText || a.EmailSubject == bb.EmailSubject || a.EmailBody == bb.EmailBody {
			t.Fatalf("variant b must differ from variant a: %+v", b.Sets)
		}
	}
	// No schema: variant a only.
	if b, _ := mockBundle(t, Mock{}, "x", mockOneSet); len(b.Sets) != 1 {
		t.Fatalf("one-set schema gave %d sets", len(b.Sets))
	}
}

func TestMockContent(t *testing.T) {
	brief := "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun."
	c, chunks := mockContent(t, Mock{}, brief)
	if c.DiscountPercent == nil || *c.DiscountPercent != 30 || !strings.Contains(c.SMSText, content.Variable) {
		t.Fatalf("content = %+v", c)
	}
	if chunks < 5 {
		t.Fatalf("chunks = %d, the mock must stream in parts", chunks)
	}
	again, _ := mockContent(t, Mock{}, brief)
	if again.SMSText != c.SMSText || again.EmailBody != c.EmailBody || *again.DiscountPercent != *c.DiscountPercent {
		t.Fatal("mock is not deterministic")
	}
	// The mock reads the brief with the validator function, so every format the validator finds works.
	want := map[string]int{"yüzde 15 indirim duyur": 15, "20% indirim": 20, "Sepet hatırlatması gönder": 0,
		"yuzde 30 indirim": 30, "% 30 indirim": 30, "30 % indirim": 30, "％30 indirim": 30, "%20 ve %30 indirim": 20}
	for b := range want {
		c, _ := mockContent(t, Mock{}, b)
		want := want[b]
		if c.DiscountPercent == nil || *c.DiscountPercent != want {
			t.Errorf("%q: discount = %v, want %d", b, c.DiscountPercent, want)
		}
	}
}

func TestMockContentCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, _, err := (Mock{}).StreamJSON(ctx, content.CallName, "s", "u", nil, "low", func(string) {}); err == nil {
		t.Fatal("want ctx error")
	}
	if _, _, _, err := (Mock{}).StreamJSON(context.Background(), "other", "s", "u", nil, "low", func(string) {}); err == nil {
		t.Fatal("want unknown call error")
	}
}

// Every required set is written in its language: English texts have no Turkish letters and use N% (D-15).
// mockBundle checks the output with ValidateSets, so a lang_mismatch warning or a wrong percent format fails here.
func TestMockContentAllSets(t *testing.T) {
	for _, brief := range []string{"%30 indirim hatırlatması gönder.", "30 percent off reminder", "Sepet hatırlatması gönder"} {
		b, _ := mockBundle(t, Mock{}, brief, mockAllSets)
		if len(b.Sets) != 4 {
			t.Fatalf("%q: sets = %d, want 4", brief, len(b.Sets))
		}
		for _, set := range b.Sets {
			if set.Lang == content.LangEN && strings.ContainsAny(set.SMSText+set.EmailSubject+set.EmailBody, "şğıİŞĞçÇöÖüÜ") {
				t.Errorf("%q: English set %s/%s has Turkish letters: %+v", brief, set.Variant, set.Lang, set)
			}
		}
		tr, _ := b.Find(content.Set{Variant: content.VariantA, Lang: content.LangTR})
		en, _ := b.Find(content.Set{Variant: content.VariantA, Lang: content.LangEN})
		if tr.SMSText == en.SMSText {
			t.Errorf("%q: the English set is the Turkish text", brief)
		}
	}
}
