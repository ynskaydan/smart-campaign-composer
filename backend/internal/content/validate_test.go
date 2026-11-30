package content

import (
	"fmt"
	"strings"
	"testing"
)

const caseBrief = "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun."

func valid() Content {
	return Content{
		SMSText:         "Merhaba {{first_name}}, sepetindeki ürünler seni bekliyor. Bugün %30 indirim!",
		EmailSubject:    "{{first_name}}, sepetin için %30 indirim",
		EmailBody:       "Merhaba {{first_name}},\nSepetindeki ürünler hâlâ seni bekliyor. %30 indirimle tamamla.",
		DiscountPercent: pct(30),
	}
}

func pct(n int) *int { return &n }

func lim() Limits { return Limits{SMSNameRunes: 6, EmailNameRunes: 6, Brief: caseBrief} }

// codes returns "field:code:severity" for each issue.
func codes(is []Issue) []string {
	out := make([]string, len(is))
	for i, x := range is {
		out[i] = x.Field + ":" + x.Code + ":" + string(x.Severity)
	}
	return out
}

func has(is []Issue, field, code string, sev Severity) bool {
	for _, x := range is {
		if x.Field == field && x.Code == code && x.Severity == sev {
			return true
		}
	}
	return false
}

func TestValidateValid(t *testing.T) {
	for _, m := range []Mode{FromLLM, FromHuman} {
		if is := Validate(valid(), lim(), m); len(is) != 0 {
			t.Errorf("mode %v: issues %v", m, codes(is))
		}
	}
}

// Fact formats (D-05): %30, 30%, yüzde 30. Other numbers are other percentages.
func TestValidateDiscountFormats(t *testing.T) {
	cases := []struct {
		name, sms string
		ok        bool
		code      string // expected code on sms_text when not ok
	}{
		{"prefix", "Bugün %30 indirim", true, ""},
		{"suffix", "Bugün 30% indirim", true, ""},
		{"word", "Bugün yüzde 30 indirim", true, ""},
		{"word upper", "Bugün YÜZDE 30 indirim", true, ""},
		{"word title", "Yüzde 30 indirim seni bekliyor", true, ""},
		{"suffix apostrophe", "Bugün %30'luk indirim", true, ""},
		{"three digits", "Bugün %300 indirim", false, CodeOtherPercentage},
		{"bigger suffix", "Bugün 130% indirim", false, CodeOtherPercentage},
		{"decimal", "Bugün %30,5 indirim", false, CodeOtherPercentage},
		{"space after sign", "Bugün % 30 indirim", false, CodePercentFormat},
		{"missing", "Bugün indirim var", false, CodeDiscountMissing},
		{"digit before prefix", "Kod 2 %30 indirim", true, ""},
		{"other with space before sign", "Bugün %30, ek 40 % indirim", false, CodeOtherPercentage},
		{"other word no space", "Bugün %30, ek yüzde40 indirim", false, CodeOtherPercentage},
		{"other ascii word", "Bugün %30, ek yuzde 40 indirim", false, CodeOtherPercentage},
		{"other fullwidth sign", "Bugün %30, ek ％40 indirim", false, CodeOtherPercentage},
		{"space before sign", "Bugün 30 % indirim", false, CodePercentFormat},
		{"word no space", "Bugün yüzde30 indirim", false, CodePercentFormat},
		{"ascii word", "Bugün yuzde 30 indirim", false, CodePercentFormat},
		// A space after the sign: the number right before the sign wins.
		{"suffix then space then number", "Sepette 50% 30 gün geçerli, %30 indirim", false, CodeOtherPercentage},
		{"suffix value then other number", "Bugün 30% 40 TL üzeri", true, ""},
		// NFKC copy: fullwidth and small forms become ASCII. The stored text does not change.
		{"fullwidth sign and digits accepted", "Bugün ％３０ indirim", true, ""},
		{"fullwidth sign other", "Bugün %30, ek ％４０ indirim", false, CodeOtherPercentage},
		{"fullwidth digits other", "Bugün %30, ek %４０ indirim", false, CodeOtherPercentage},
		{"small percent sign other", "Bugün %30, ek ﹪40 indirim", false, CodeOtherPercentage},
		{"decomposed yüzde other", "Bugün %30, ek yu\u0308zde 40 indirim", false, CodeOtherPercentage},
		{"decomposed yüzde accepted", "Bugün yu\u0308zde 30 indirim", true, ""},
		// Ranges: every number counts. "%30-50" invents 50 when the brief says %30 (D-05).
		{"prefix range", "Bugün %30-50 arası indirim", false, CodeOtherPercentage},
		{"prefix range en dash", "Bugün %30–50 arası indirim", false, CodeOtherPercentage},
		{"prefix range spaced", "Bugün %30 - 50 arası indirim", false, CodeOtherPercentage},
		{"suffix range", "Bugün 30-40% indirim", false, CodeOtherPercentage},
		{"word range", "Bugün yüzde 30-40 indirim", false, CodeOtherPercentage},
		{"range of same value", "Bugün %30-30 indirim", true, ""},
		{"dash without sign is not a range", "Bugün %30 indirim, 2-3 gün içinde", true, ""},
		// Zero-width characters are removed in the normalized copy.
		{"zero width space after sign", "Bugün %30, ek %\u200b40 indirim", false, CodeOtherPercentage},
		{"word joiner in number", "Bugün %30, ek %4\u206040 indirim", false, CodeOtherPercentage},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := valid()
			c.SMSText = tc.sms
			is := Validate(c, lim(), FromLLM)
			if tc.ok {
				if len(is) != 0 {
					t.Fatalf("issues %v", codes(is))
				}
				return
			}
			if !has(is, FieldSMS, tc.code, Block) {
				t.Fatalf("want sms_text:%s:block, got %v", tc.code, codes(is))
			}
		})
	}
}

// A different percentage: block from the LLM, warning from a human (D-05).
func TestValidateOtherPercentageByMode(t *testing.T) {
	c := valid()
	c.EmailBody += " %100 memnuniyet garantisi."
	if is := Validate(c, lim(), FromLLM); !has(is, FieldBody, CodeOtherPercentage, Block) {
		t.Errorf("llm: %v", codes(is))
	}
	is := Validate(c, lim(), FromHuman)
	if !has(is, FieldBody, CodeOtherPercentage, Warning) || HasBlock(is) {
		t.Errorf("human: %v", codes(is))
	}
}

// Missing value and wrong format are warnings in a human edit too (owner choice, D-05).
func TestValidateHumanFactIssuesAreWarnings(t *testing.T) {
	c := valid()
	c.SMSText = "Merhaba {{first_name}}, % 30 fırsat"
	c.EmailSubject = "Fırsat"
	c.EmailBody = "Gel."
	is := Validate(c, lim(), FromHuman)
	if HasBlock(is) {
		t.Fatalf("human edit must not block on facts: %v", codes(is))
	}
	for _, want := range []struct{ f, c string }{{FieldSMS, CodePercentFormat}, {FieldEmail, CodeDiscountMissing}} {
		if !has(is, want.f, want.c, Warning) {
			t.Errorf("want %s:%s:warning, got %v", want.f, want.c, codes(is))
		}
	}
}

func TestValidateDiscountEmail(t *testing.T) {
	c := valid()
	c.EmailSubject = "{{first_name}}, sepetin seni bekliyor"
	if is := Validate(c, lim(), FromLLM); len(is) != 0 {
		t.Fatalf("value in body only is enough: %v", codes(is))
	}
	c.EmailBody = "Merhaba {{first_name}}, gel."
	if is := Validate(c, lim(), FromLLM); !has(is, FieldEmail, CodeDiscountMissing, Block) {
		t.Fatalf("got %v", codes(is))
	}
}

func TestValidateNoDiscount(t *testing.T) {
	l := lim()
	l.Brief = "Sepetinde ürün bırakan kullanıcılara hatırlatma gönder."
	c := Content{SMSText: "Merhaba {{first_name}}, sepetin seni bekliyor.", EmailSubject: "Sepetin seni bekliyor",
		EmailBody: "Merhaba {{first_name}}, ürünlerin hâlâ sepette.", DiscountPercent: pct(0)}
	if is := Validate(c, l, FromLLM); len(is) != 0 {
		t.Fatalf("issues %v", codes(is))
	}
	c.SMSText = "Merhaba {{first_name}}, %10 indirim!"
	is := Validate(c, l, FromLLM)
	if !has(is, FieldSMS, CodeOtherPercentage, Block) {
		t.Fatalf("discount 0 allows no percentage: %v", codes(is))
	}
}

// Brief cross-check: block from the LLM, warning from a human (owner rule, D-05).
func TestValidateBriefCrossCheck(t *testing.T) {
	withDiscount := func(n int, text string) Content {
		return Content{
			SMSText:         "Merhaba {{first_name}}, bugün " + text + " indirim!",
			EmailSubject:    text + " indirim seni bekliyor",
			EmailBody:       "Merhaba {{first_name}}, " + text + " indirimle tamamla.",
			DiscountPercent: pct(n),
		}
	}
	cases := []struct {
		name  string
		brief string
		c     Content
		code  string // "" = valid
	}{
		{"brief 30, field 30", "%30 indirim gönder", withDiscount(30, "%30"), ""},
		{"brief 30, field 25, text agrees", "%30 indirim gönder", withDiscount(25, "%25"), CodeDiscountNotInBrief},
		{"brief 20 and 30, field 20", "%20 ve %30 indirim", withDiscount(20, "%20"), ""},
		{"brief 20 and 30, field 30", "%20 ve %30 indirim", withDiscount(30, "%30"), ""},
		{"brief yüzde format", "yüzde 30 indirim duyur", withDiscount(30, "%30"), ""},
		{"brief suffix format", "30% indirim duyur", withDiscount(30, "%30"), ""},
		{"no percentage, field 0", "Sepet hatırlatması gönder", Content{
			SMSText: "Merhaba {{first_name}}, sepetin seni bekliyor.", EmailSubject: "Sepetin",
			EmailBody: "Merhaba {{first_name}}.", DiscountPercent: pct(0)}, ""},
		{"no percentage, invented 15", "Sepet hatırlatması gönder", withDiscount(15, "%15"), CodeInventedDiscount},
		{"field out of range", "%30 indirim", withDiscount(130, "%130"), CodeDiscountRange},
		{"field negative", "%30 indirim", withDiscount(-5, "%30"), CodeDiscountRange},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			l := lim()
			l.Brief = tc.brief
			is := Validate(tc.c, l, FromLLM)
			if tc.code == "" {
				if len(is) != 0 {
					t.Fatalf("issues %v", codes(is))
				}
				return
			}
			if !has(is, FieldDiscount, tc.code, Block) {
				t.Fatalf("want discount_percent:%s:block, got %v", tc.code, codes(is))
			}
			// A human edit: the brief cross-check is a warning. A range error blocks in both modes.
			humanSev := Warning
			if tc.code == CodeDiscountRange {
				humanSev = Block
			}
			if hi := Validate(tc.c, l, FromHuman); !has(hi, FieldDiscount, tc.code, humanSev) {
				t.Fatalf("human: want discount_percent:%s:%s, got %v", tc.code, humanSev, codes(hi))
			}
		})
	}
}

// The mode comes from content_source. Same text, different severity.
func TestValidateSourceMode(t *testing.T) {
	c := valid()
	c.SMSText += " %50 kargo"
	llm, err := ModeFor(SourceLLM)
	if err != nil {
		t.Fatal(err)
	}
	human, err := ModeFor(SourceHuman)
	if err != nil {
		t.Fatal(err)
	}
	if !HasBlock(Validate(c, lim(), llm)) {
		t.Error("source llm must block")
	}
	if HasBlock(Validate(c, lim(), human)) {
		t.Error("source human must warn only")
	}
	if _, err := ModeFor("robot"); err == nil {
		t.Error("unknown source must fail")
	}
}

// URL: block from the LLM (hallucination risk), warning from a human (a real link on purpose).
func TestValidateURL(t *testing.T) {
	urls := []string{"https://ornek.com/x", "http://a.b", "www.ornek.com", "ornek.com.tr", "kampanya.shop ile",
		"HTTPS://X.IO", "kampanya.de", "ornek.ai", "shop.dev", "site.eu", "info@ornek.com", "10.0.0.1/kupon", "192.168.1.20",
		"mağaza.com", "çiçeksepeti.com", "indirimşöleni.com.tr", "ornek．com",
		// A dot or a dash before the domain or the IP is allowed (only a letter or a digit blocks the match).
		"Detaylar…ornek.com", "Detaylar...ornek.com", "…192.168.1.20", "﹣ornek.com", "-ornek.com", "orn\u200bek.com"}
	for _, s := range urls {
		c := valid()
		c.EmailBody += " " + s
		if is := Validate(c, lim(), FromLLM); !has(is, FieldBody, CodeURL, Block) {
			t.Errorf("%q llm: %v", s, codes(is))
		}
		is := Validate(c, lim(), FromHuman)
		if !has(is, FieldBody, CodeURL, Warning) || HasBlock(is) {
			t.Errorf("%q human: %v", s, codes(is))
		}
	}
	// Guards: numbers and normal text are not URLs.
	for _, s := range []string{"10.000 TL", "1.250.000 TL", "10.000.000.000 TL", "3.5 kat", "vs. diğerleri",
		"Teşekkürler.Görüşürüz", "Merhaba.Bugün", "saat 10.30'da"} {
		c := valid()
		c.EmailBody += " " + s
		if is := Validate(c, lim(), FromLLM); hasCode(is, FieldBody, CodeURL) {
			t.Errorf("%q is not a URL", s)
		}
	}
}

// A missing discount field (NULL in the database) blocks in both modes.
func TestValidateDiscountNil(t *testing.T) {
	c := valid()
	c.DiscountPercent = nil
	for _, m := range []Mode{FromLLM, FromHuman} {
		if is := Validate(c, lim(), m); !has(is, FieldDiscount, CodeDiscountRange, Block) {
			t.Errorf("mode %v: %v", m, codes(is))
		}
	}
}

func TestValidateVariables(t *testing.T) {
	cases := []struct {
		text string
		code string
	}{
		{"Merhaba {{first_name}} %30", ""},
		{"{{first_name}} {{first_name}} %30", ""},
		{"Merhaba {{last_name}} %30", CodeUnknownVariable},
		{"Merhaba {{ first_name }} %30", CodeUnknownVariable},
		{"Merhaba {{First_Name}} %30", CodeUnknownVariable},
		{"Merhaba {{first_name} %30", CodeVariableSyntax},
		{"Merhaba first_name}} %30", CodeVariableSyntax},
		{"Merhaba {{}} %30", CodeUnknownVariable},
	}
	for _, tc := range cases {
		for _, m := range []Mode{FromLLM, FromHuman} {
			c := valid()
			c.SMSText = tc.text
			is := Validate(c, lim(), m)
			if tc.code == "" {
				if HasBlock(is) {
					t.Errorf("%q: %v", tc.text, codes(is))
				}
				continue
			}
			if !has(is, FieldSMS, tc.code, Block) {
				t.Errorf("%q mode %v: want %s, got %v", tc.text, m, tc.code, codes(is))
			}
		}
	}
}

func TestValidateEmpty(t *testing.T) {
	c := valid()
	c.EmailSubject = "  \n"
	if is := Validate(c, lim(), FromHuman); !has(is, FieldSubject, CodeEmpty, Block) {
		t.Fatalf("got %v", codes(is))
	}
}

// Length in runes with {{first_name}} counted as the name budget (D-04).
func TestValidateLength(t *testing.T) {
	pad := func(n int, unit string) string { return strings.Repeat(unit, n) }
	const fact = " %30" // 4 runes
	cases := []struct {
		name      string
		sms       string
		nameRunes int
		ok        bool
	}{
		{"160 ascii", pad(156, "a") + fact, 0, true},
		{"161 ascii", pad(157, "a") + fact, 0, false},
		{"160 turkish runes (more bytes)", pad(156, "ş") + fact, 0, true},
		{"161 turkish runes", pad(39, "ğıİş") + "a" + fact, 0, false},
		{"name budget 29 fits", "{{first_name}}" + pad(127, "a") + fact, 29, true},
		{"name budget 29 over", "{{first_name}}" + pad(128, "a") + fact, 29, false},
		{"two names", "{{first_name}}{{first_name}}" + pad(136, "a") + fact, 10, true},
		{"two names over", "{{first_name}}{{first_name}}" + pad(137, "a") + fact, 10, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := valid()
			c.SMSText = tc.sms
			l := lim()
			l.SMSNameRunes = tc.nameRunes
			is := Validate(c, l, FromLLM)
			got := !has(is, FieldSMS, CodeTooLong, Block)
			if got != tc.ok {
				t.Fatalf("ok = %v, want %v (runes %d): %v", got, tc.ok, TemplateRunes(tc.sms, tc.nameRunes), codes(is))
			}
		})
	}

	c := valid()
	c.EmailSubject = pad(76, "ü") + fact // 80
	if is := Validate(c, lim(), FromLLM); has(is, FieldSubject, CodeTooLong, Block) {
		t.Fatal("subject 80 must pass")
	}
	c.EmailSubject = pad(77, "ü") + fact // 81
	is := Validate(c, lim(), FromLLM)
	if !has(is, FieldSubject, CodeTooLong, Block) {
		t.Fatal("subject 81 must block")
	}
	for _, x := range is {
		if x.Code == CodeTooLong && (x.Length != 81 || x.Limit != SubjectLimit) {
			t.Fatalf("length/limit = %d/%d", x.Length, x.Limit)
		}
	}
	c = valid()
	c.EmailBody = pad(BodyLimit, "a") + " %30" // over the limit, discount present
	if is := Validate(c, lim(), FromHuman); !has(is, FieldBody, CodeTooLong, Block) {
		t.Fatal("body over the limit must block")
	}
}

// The subject counts {{first_name}} as the email name budget, not the SMS budget (D-04).
func TestValidateSubjectNameBudget(t *testing.T) {
	pad := func(n int) string { return strings.Repeat("a", n) }
	const fact = " %30" // 4 runes
	cases := []struct {
		name      string
		subject   string
		emailName int
		smsName   int
		ok        bool
	}{
		{"budget 29 fits (80 runes)", "{{first_name}}" + pad(47) + fact, 29, 0, true},
		{"budget 29 over (81 runes)", "{{first_name}}" + pad(48) + fact, 29, 0, false},
		{"two names over", "{{first_name}}{{first_name}}" + pad(19) + fact, 29, 0, false},
		{"two names fit", "{{first_name}}{{first_name}}" + pad(18) + fact, 29, 0, true},
		{"same text, small budget fits", "{{first_name}}" + pad(48) + fact, 28, 0, true},
		{"sms budget does not count", "{{first_name}}" + pad(48) + fact, 0, 29, true},
		{"email budget does not leak to a short subject", "{{first_name}} %30", 29, 0, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, m := range []Mode{FromLLM, FromHuman} {
				c := valid()
				c.EmailSubject = tc.subject
				l := lim()
				l.EmailNameRunes, l.SMSNameRunes = tc.emailName, tc.smsName
				is := Validate(c, l, m)
				got := !has(is, FieldSubject, CodeTooLong, Block)
				if got != tc.ok {
					t.Fatalf("mode %v: ok = %v, want %v (runes %d): %v", m, got, tc.ok, TemplateRunes(tc.subject, tc.emailName), codes(is))
				}
				for _, x := range is {
					if x.Field == FieldSubject && x.Code == CodeTooLong && (x.Limit != SubjectLimit || x.Length != TemplateRunes(tc.subject, tc.emailName)) {
						t.Fatalf("length/limit = %d/%d", x.Length, x.Limit)
					}
				}
			}
		})
	}
}

func TestTemplateRunes(t *testing.T) {
	if got := TemplateRunes("Hi {{first_name}}!", 29); got != 33 {
		t.Fatalf("got %d", got)
	}
	if got := TemplateRunes("İş", 0); got != 2 {
		t.Fatalf("got %d (len in bytes is %d)", got, len("İş"))
	}
}

func TestRender(t *testing.T) {
	if got := Render("Merhaba {{first_name}}!", "Şule"); got != "Merhaba Şule!" {
		t.Fatal(got)
	}
	if got := Render("Merhaba {{first_name}}!", "  "); got != "Merhaba "+FallbackName+"!" {
		t.Fatal(got)
	}
}

// BriefPercents returns the percentages in text order, with the same detection as the validator.
func TestBriefPercents(t *testing.T) {
	cases := []struct {
		brief string
		want  []int
	}{
		{"%30 indirim", []int{30}},
		{"yuzde 30 indirim", []int{30}},
		{"% 30 ve 20 % indirim", []int{30, 20}},
		{"％30", []int{30}},
		{"önce yüzde 15, sonra %20", []int{15, 20}},
		{"indirim yok", nil},
		{"%30,5 indirim", nil},
		{"%20-30 arası indirim", []int{20, 30}},
	}
	for _, tc := range cases {
		got := BriefPercents(tc.brief)
		if fmt.Sprint(got) != fmt.Sprint(tc.want) {
			t.Errorf("%q: got %v, want %v", tc.brief, got, tc.want)
		}
	}
}

// The checks run on an NFKC copy. Validate does not change the content.
func TestValidateDoesNotChangeText(t *testing.T) {
	c := valid()
	c.SMSText = "Merhaba {{first_name}}, ％３０ indirim"
	_ = Validate(c, lim(), FromLLM)
	if c.SMSText != "Merhaba {{first_name}}, ％３０ indirim" {
		t.Fatal("text changed")
	}
}
