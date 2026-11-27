package content

import (
	"strings"
	"testing"
)

func TestEstimateSMS(t *testing.T) {
	r := strings.Repeat
	cases := []struct {
		name     string
		text     string
		enc      Encoding
		units    int
		segments int
	}{
		{"empty", "", GSM7, 0, 0},
		{"ascii 160", r("a", 160), GSM7, 160, 1},
		{"ascii 161", r("a", 161), GSM7, 161, 2},
		{"ascii 306", r("a", 306), GSM7, 306, 2},
		{"ascii 307", r("a", 307), GSM7, 307, 3},
		{"gsm basic accents", "äöüñÄÖÜÑéèÇ@£$¥", GSM7, 15, 1},
		{"extension chars count 2", "€[]{}\\~^|", GSM7, 18, 1},
		{"extension at the edge", r("a", 159) + "€", GSM7, 161, 2},
		{"turkish ş forces ucs2", "Şule", UCS2, 4, 1},
		{"turkish ı", "ı", UCS2, 1, 1},
		{"lower ç is not gsm", "ç", UCS2, 1, 1},
		{"ucs2 70", r("ş", 70), UCS2, 70, 1},
		{"ucs2 71", r("ş", 71), UCS2, 71, 2},
		{"ucs2 134", r("ğ", 134), UCS2, 134, 2},
		{"ucs2 135", r("ğ", 135), UCS2, 135, 3},
		{"ucs2 160 runes = 3 segments", r("ş", 160), UCS2, 160, 3},
		{"emoji is 2 utf-16 units", "😀", UCS2, 2, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := EstimateSMS(tc.text)
			if got.Encoding != tc.enc || got.Units != tc.units || got.Segments != tc.segments {
				t.Fatalf("got %+v, want %s/%d/%d", got, tc.enc, tc.units, tc.segments)
			}
		})
	}
}

func TestSMSWarnings(t *testing.T) {
	est, ws := SMSWarnings("Merhaba {{first_name}}, %30 indirim", 6)
	if est.Encoding != GSM7 || len(ws) != 0 {
		t.Fatalf("got %+v %v", est, codes(ws))
	}
	est, ws = SMSWarnings("Merhaba {{first_name}}, şimdi %30 indirim! "+strings.Repeat("a", 40), 6)
	if est.Encoding != UCS2 || !has(ws, FieldSMS, CodeSMSUCS2, Warning) || !has(ws, FieldSMS, CodeSMSMultiSegment, Warning) {
		t.Fatalf("got %+v %v", est, codes(ws))
	}
	// The variable braces are not counted as GSM-7 extension characters.
	est, _ = SMSWarnings("{{first_name}}", 3)
	if est.Units != 3 {
		t.Fatalf("units = %d", est.Units)
	}
}
