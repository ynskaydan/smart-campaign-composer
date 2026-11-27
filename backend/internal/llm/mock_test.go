package llm

import (
	"context"
	"reflect"
	"strings"
	"testing"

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
