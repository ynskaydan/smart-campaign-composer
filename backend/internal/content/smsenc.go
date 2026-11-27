package content

import (
	"strings"
	"unicode/utf16"
)

// Encoding of an SMS (D-04).
type Encoding string

const (
	GSM7 Encoding = "gsm7"
	UCS2 Encoding = "ucs2"
)

// Warning codes of the SMS estimate. The frontend owns the text.
const (
	CodeSMSUCS2         = "sms_ucs2"
	CodeSMSMultiSegment = "sms_multi_segment"
)

// SMSEstimate is the encoding and segment estimate of one SMS. It is a warning only (D-04).
// Units: GSM-7 septets (extension characters count 2) or UTF-16 code units.
type SMSEstimate struct {
	Encoding Encoding `json:"encoding"`
	Units    int      `json:"units"`
	Segments int      `json:"segments"`
}

// gsmBasic is the GSM 03.38 basic character set. gsmExt is the extension table (2 septets each).
const (
	gsmBasic = "@£$¥èéùìòÇ\nØø\rÅåΔ_ΦΓΛΩΠΨΣΘΞÆæßÉ !\"#¤%&'()*+,-./0123456789:;<=>?" +
		"¡ABCDEFGHIJKLMNOPQRSTUVWXYZÄÖÑÜ§¿abcdefghijklmnopqrstuvwxyzäöñüà"
	gsmExt = "\f^{}\\[~]|€"
)

// EstimateSMS returns the encoding and the segment count of a rendered SMS.
// Single part: 160 septets or 70 UCS-2 units. Multi part: 153 or 67 per segment.
func EstimateSMS(s string) SMSEstimate {
	septets := 0
	for _, r := range s {
		switch {
		case strings.ContainsRune(gsmBasic, r):
			septets++
		case strings.ContainsRune(gsmExt, r):
			septets += 2
		default:
			units := len(utf16.Encode([]rune(s)))
			return SMSEstimate{Encoding: UCS2, Units: units, Segments: segments(units, 70, 67)}
		}
	}
	return SMSEstimate{Encoding: GSM7, Units: septets, Segments: segments(septets, 160, 153)}
}

func segments(units, single, multi int) int {
	switch {
	case units == 0:
		return 0
	case units <= single:
		return 1
	}
	return (units + multi - 1) / multi
}

// SMSWarnings estimates the template with a GSM-7 name of nameRunes characters.
// A real name with Turkish letters (ş ğ ı İ) can still force UCS-2 at send time.
func SMSWarnings(tmpl string, nameRunes int) (SMSEstimate, []Issue) {
	est := EstimateSMS(strings.ReplaceAll(tmpl, Variable, strings.Repeat("x", nameRunes)))
	var ws []Issue
	if est.Encoding == UCS2 {
		ws = append(ws, Issue{Field: FieldSMS, Code: CodeSMSUCS2, Severity: Warning, Message: "the SMS uses UCS-2 (70 characters per segment)"})
	}
	if est.Segments > 1 {
		ws = append(ws, Issue{Field: FieldSMS, Code: CodeSMSMultiSegment, Severity: Warning, Message: "the SMS needs more than one segment"})
	}
	return est, ws
}
