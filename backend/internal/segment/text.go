package segment

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

var cityNames = map[string]string{
	"istanbul": "İstanbul", "ankara": "Ankara", "izmir": "İzmir", "bursa": "Bursa",
	"antalya": "Antalya", "adana": "Adana", "konya": "Konya", "gaziantep": "Gaziantep",
	"kocaeli": "Kocaeli", "eskisehir": "Eskişehir",
}

// Describe writes the rule text from the rule tree, not from the LLM (D-03).
// Predicates are joined with "ve". Cities inside city_in are joined with "veya".
func Describe(r Rule) string {
	parts := make([]string, 0, len(r.Predicates))
	for _, p := range r.Predicates {
		switch p.Type {
		case AbandonedCart:
			parts = append(parts, fmt.Sprintf("son %d günde sepete ürün ekleyip sonra satın almayan", p.Days))
		case CityIn:
			names := make([]string, len(p.Cities))
			for i, c := range p.Cities {
				if n, ok := cityNames[c]; ok {
					names[i] = n
				} else {
					names[i] = c
				}
			}
			list := strings.Join(names, ", ")
			if len(names) > 1 {
				list = strings.Join(names[:len(names)-1], ", ") + " veya " + names[len(names)-1]
			}
			parts = append(parts, "şehri "+list+" olan")
		case PurchasedWithin:
			parts = append(parts, fmt.Sprintf("son %d günde satın alan", p.Days))
		case NoPurchaseWithin:
			parts = append(parts, fmt.Sprintf("son %d günde satın almayan", p.Days))
		}
	}
	return upperFirst(strings.Join(parts, " ve ")) + " kullanıcılar"
}

func upperFirst(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	if r == utf8.RuneError {
		return s
	}
	return string(unicode.ToUpper(r)) + s[n:]
}
