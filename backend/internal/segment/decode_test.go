package segment

import (
	"reflect"
	"strings"
	"testing"
)

func TestDecode(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		want    Result
		wantErr string
	}{
		{"rule",
			`{"result":{"kind":"rule","predicates":[{"type":"abandoned_cart","days":30},{"type":"city_in","cities":["istanbul"]}]}}`,
			Result{Kind: KindRule, Rule: Rule{[]Predicate{ab(30), city("istanbul")}}}, ""},
		{"unsupported",
			`{"result":{"kind":"unsupported","reason":"Yaş bilgisi yok."}}`,
			Result{Kind: KindUnsupported, Reason: "Yaş bilgisi yok."}, ""},
		{"leading and trailing space", " \n" + `{"result":{"kind":"unsupported","reason":"x"}}` + "\n ",
			Result{Kind: KindUnsupported, Reason: "x"}, ""},

		{"not json", `hello`, Result{}, "invalid JSON"},
		{"truncated", `{"result":{"kind":"rule"`, Result{}, "invalid JSON"},
		{"trailing data", `{"result":{"kind":"unsupported","reason":"x"}} {}`, Result{}, "trailing data"},
		{"unknown field at root", `{"result":{"kind":"unsupported","reason":"x"},"sql":"DROP"}`, Result{}, "unknown field"},
		{"unknown field in predicate", `{"result":{"kind":"rule","predicates":[{"type":"city_in","cities":["adana"],"where":"1=1"}]}}`, Result{}, "unknown field"},
		{"missing result", `{}`, Result{}, "result is missing"},
		{"unknown kind", `{"result":{"kind":"sql"}}`, Result{}, `unknown kind "sql"`},
		{"rule without predicates field", `{"result":{"kind":"rule"}}`, Result{}, "predicates is missing"},
		{"rule with reason", `{"result":{"kind":"rule","reason":"x","predicates":[{"type":"abandoned_cart","days":3}]}}`, Result{}, "reason not allowed"},
		{"unsupported with predicates", `{"result":{"kind":"unsupported","reason":"x","predicates":[]}}`, Result{}, "predicates not allowed"},
		{"unsupported empty reason", `{"result":{"kind":"unsupported","reason":"  "}}`, Result{}, "reason is empty"},
		{"days as string", `{"result":{"kind":"rule","predicates":[{"type":"abandoned_cart","days":"30"}]}}`, Result{}, "invalid JSON"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Decode(tc.in)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("want error containing %q, got %v", tc.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}
