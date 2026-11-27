package segment

import "testing"

func TestDescribe(t *testing.T) {
	tests := []struct {
		name string
		rule Rule
		want string
	}{
		{"case brief", Rule{[]Predicate{ab(30), city("istanbul")}},
			"Son 30 günde sepete ürün ekleyip sonra satın almayan ve şehri İstanbul olan kullanıcılar"},
		{"city first", Rule{[]Predicate{city("istanbul"), ab(7)}},
			"Şehri İstanbul olan ve son 7 günde sepete ürün ekleyip sonra satın almayan kullanıcılar"},
		{"several cities use veya", Rule{[]Predicate{city("istanbul", "ankara", "eskisehir")}},
			"Şehri İstanbul, Ankara veya Eskişehir olan kullanıcılar"},
		{"two cities", Rule{[]Predicate{city("izmir", "bursa")}},
			"Şehri İzmir veya Bursa olan kullanıcılar"},
		{"purchased", Rule{[]Predicate{pw(14)}}, "Son 14 günde satın alan kullanıcılar"},
		{"lapsed", Rule{[]Predicate{pw(60), npw(30)}},
			"Son 60 günde satın alan ve son 30 günde satın almayan kullanıcılar"},
		{"all four", Rule{[]Predicate{ab(30), city("konya"), pw(90), npw(30)}},
			"Son 30 günde sepete ürün ekleyip sonra satın almayan ve şehri Konya olan ve son 90 günde satın alan ve son 30 günde satın almayan kullanıcılar"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Describe(tc.rule); got != tc.want {
				t.Fatalf("\n got: %s\nwant: %s", got, tc.want)
			}
		})
	}
}

func TestDescribeHasNoSemicolon(t *testing.T) {
	for _, r := range []Rule{{[]Predicate{ab(30), city("izmir"), pw(10)}}} {
		for _, c := range Describe(r) {
			if c == ';' {
				t.Fatal("semicolon in rule text")
			}
		}
	}
}
