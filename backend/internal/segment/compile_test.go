package segment

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

var istLoc = mustLoc("Europe/Istanbul")

func mustLoc(n string) *time.Location {
	l, err := time.LoadLocation(n)
	if err != nil {
		panic(err)
	}
	return l
}

func TestCompileTable(t *testing.T) {
	now := time.Date(2026, 11, 27, 21, 30, 0, 0, time.UTC) // 00:30 on 28 Nov in Istanbul
	cut := func(days int) time.Time { return now.In(istLoc).AddDate(0, 0, -days) }

	tests := []struct {
		name      string
		rule      Rule
		firstArg  int
		wantSQL   string
		wantArgs  []any
		wantParts []string // when the SQL is long: fixed parts that must appear
	}{
		{
			name: "city_in", rule: Rule{[]Predicate{city("istanbul", "ankara")}}, firstArg: 1,
			wantSQL:  `u.city = ANY($1::text[])`,
			wantArgs: []any{[]string{"istanbul", "ankara"}},
		},
		{
			name: "purchased_within", rule: Rule{[]Predicate{pw(30)}}, firstArg: 1,
			wantSQL:  `EXISTS (SELECT 1 FROM events e WHERE e.user_id = u.id AND e.type = 'purchase' AND e.occurred_at >= $1)`,
			wantArgs: []any{cut(30)},
		},
		{
			name: "no_purchase_within", rule: Rule{[]Predicate{npw(7)}}, firstArg: 1,
			wantSQL:  `NOT EXISTS (SELECT 1 FROM events e WHERE e.user_id = u.id AND e.type = 'purchase' AND e.occurred_at >= $1)`,
			wantArgs: []any{cut(7)},
		},
		{
			name: "abandoned_cart", rule: Rule{[]Predicate{ab(30)}}, firstArg: 1,
			wantArgs: []any{cut(30)},
			wantParts: []string{
				`e.type = 'cart_add' AND e.occurred_at >= $1`,
				`p.type = 'purchase'`,
				`max(c.occurred_at)`,
			},
		},
		{
			name: "AND join and placeholder order", rule: Rule{[]Predicate{ab(30), city("izmir"), npw(60)}}, firstArg: 1,
			wantArgs:  []any{cut(30), []string{"izmir"}, cut(60)},
			wantParts: []string{`$1`, `u.city = ANY($2::text[])`, `e.occurred_at >= $3)`, `) AND (`},
		},
		{
			name: "first placeholder offset", rule: Rule{[]Predicate{city("bursa"), pw(5)}}, firstArg: 3,
			wantArgs:  []any{[]string{"bursa"}, cut(5)},
			wantParts: []string{`ANY($3::text[])`, `e.occurred_at >= $4)`},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f, err := Compile(tc.rule, now, tc.firstArg)
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantSQL != "" && f.SQL != tc.wantSQL {
				t.Errorf("SQL\n got: %s\nwant: %s", f.SQL, tc.wantSQL)
			}
			for _, p := range tc.wantParts {
				if !strings.Contains(f.SQL, p) {
					t.Errorf("SQL misses %q:\n%s", p, f.SQL)
				}
			}
			if !reflect.DeepEqual(f.Args, tc.wantArgs) {
				t.Errorf("args = %#v, want %#v", f.Args, tc.wantArgs)
			}
			if got := strings.Count(f.SQL, "$"); got < len(f.Args) {
				t.Errorf("%d placeholders for %d args", got, len(f.Args))
			}
		})
	}
}

func TestCompileCutoffUsesIstanbulCalendarDay(t *testing.T) {
	// 21:30 UTC is already the next day in Istanbul (UTC+3). AddDate works on that local date.
	now := time.Date(2026, 11, 27, 21, 30, 0, 0, time.UTC)
	f, err := Compile(Rule{[]Predicate{pw(1)}}, now, 1)
	if err != nil {
		t.Fatal(err)
	}
	got := f.Args[0].(time.Time)
	want := time.Date(2026, 11, 27, 0, 30, 0, 0, istLoc)
	if !got.Equal(want) || got.Location().String() != "Europe/Istanbul" {
		t.Fatalf("cutoff = %v, want %v", got, want)
	}
}

func TestCompileNeverPutsValuesInSQL(t *testing.T) {
	// Compile does not validate, so it gets the worst input. The value must travel as an argument only.
	evil := "'; DROP TABLE users; --"
	f, err := Compile(Rule{[]Predicate{{Type: CityIn, Cities: []string{evil}}}}, time.Now(), 1)
	if err != nil {
		t.Fatalf("Compile must accept the rule and keep the value out of the SQL: %v", err)
	}
	if f.SQL != `u.city = ANY($1::text[])` {
		t.Fatalf("SQL = %s", f.SQL)
	}
	if got, ok := f.Args[0].([]string); !ok || len(got) != 1 || got[0] != evil {
		t.Fatalf("args = %#v, want the value as an argument", f.Args)
	}
}

func TestCompileErrors(t *testing.T) {
	if _, err := Compile(Rule{}, time.Now(), 1); err == nil {
		t.Error("empty rule must fail")
	}
	if _, err := Compile(Rule{[]Predicate{{Type: "bogus", Days: 1}}}, time.Now(), 1); err == nil {
		t.Error("unknown type must fail")
	}
	if _, err := Compile(Rule{[]Predicate{ab(1)}}, time.Now(), 0); err == nil {
		t.Error("firstArg < 1 must fail")
	}
}
