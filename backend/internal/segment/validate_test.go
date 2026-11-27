package segment

import (
	"strings"
	"testing"
)

func ab(d int) Predicate         { return Predicate{Type: AbandonedCart, Days: d} }
func pw(d int) Predicate         { return Predicate{Type: PurchasedWithin, Days: d} }
func npw(d int) Predicate        { return Predicate{Type: NoPurchaseWithin, Days: d} }
func city(c ...string) Predicate { return Predicate{Type: CityIn, Cities: c} }

func TestValidate(t *testing.T) {
	tests := []struct {
		name    string
		rule    Rule
		wantErr string // empty: valid. Else a substring of one error.
	}{
		{"case brief", Rule{[]Predicate{ab(30), city("istanbul")}}, ""},
		{"each predicate alone: abandoned_cart", Rule{[]Predicate{ab(1)}}, ""},
		{"each predicate alone: city_in", Rule{[]Predicate{city("ankara", "izmir")}}, ""},
		{"each predicate alone: purchased_within", Rule{[]Predicate{pw(365)}}, ""},
		{"each predicate alone: no_purchase_within", Rule{[]Predicate{npw(90)}}, ""},
		{"all four", Rule{[]Predicate{ab(30), city("bursa"), pw(60), npw(7)}}, ""},

		{"empty rule blocked", Rule{}, "at least 1 predicate"},
		{"days 0", Rule{[]Predicate{ab(0)}}, "days must be 1..365"},
		{"days 366", Rule{[]Predicate{pw(366)}}, "days must be 1..365"},
		{"days negative", Rule{[]Predicate{npw(-5)}}, "days must be 1..365"},
		{"unknown city", Rule{[]Predicate{city("istanbul", "paris")}}, `unknown city "paris"`},
		{"city wrong case", Rule{[]Predicate{city("Istanbul")}}, `unknown city "Istanbul"`},
		{"empty cities", Rule{[]Predicate{city()}}, "cities must not be empty"},
		{"duplicate city", Rule{[]Predicate{city("izmir", "izmir")}}, `duplicate city "izmir"`},
		{"duplicate predicate type", Rule{[]Predicate{ab(30), ab(7)}}, `duplicate predicate "abandoned_cart"`},
		{"unknown type", Rule{[]Predicate{{Type: "age_over", Days: 3}}}, `unknown predicate "age_over"`},
		{"days on city_in", Rule{[]Predicate{{Type: CityIn, Days: 3, Cities: []string{"adana"}}}}, "days not allowed"},
		{"cities on abandoned_cart", Rule{[]Predicate{{Type: AbandonedCart, Days: 3, Cities: []string{"adana"}}}}, "cities not allowed"},

		// Contradiction: a purchase in the last a days is also in the last b days when a <= b.
		{"contradiction equal days", Rule{[]Predicate{pw(30), npw(30)}}, "always 0 users"},
		{"contradiction shorter purchase window", Rule{[]Predicate{pw(7), npw(30)}}, "always 0 users"},
		{"contradiction order does not matter", Rule{[]Predicate{npw(30), pw(7)}}, "always 0 users"},
		{"lapsed buyers: bought 31..60 days ago, not since", Rule{[]Predicate{pw(60), npw(30)}}, ""},
		{"abandoned cart with purchase window is not a contradiction", Rule{[]Predicate{ab(30), pw(30)}}, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			errs := Validate(tc.rule)
			if tc.wantErr == "" {
				if len(errs) != 0 {
					t.Fatalf("want valid, got %v", errs)
				}
				return
			}
			for _, e := range errs {
				if strings.Contains(e.Error(), tc.wantErr) {
					return
				}
			}
			t.Fatalf("want error containing %q, got %v", tc.wantErr, errs)
		})
	}
}

func TestValidateErrorHasField(t *testing.T) {
	errs := Validate(Rule{[]Predicate{ab(30), city("paris")}})
	if len(errs) != 1 || errs[0].Field != "predicates[1].cities[0]" {
		t.Fatalf("got %+v", errs)
	}
}
