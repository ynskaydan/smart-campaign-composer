package content

import (
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Base field names of a set. The schema field name adds the set (FieldName).
const (
	FieldSMS     = "sms_text"
	FieldSubject = "email_subject"
	FieldBody    = "email_body"
)

// StreamField is one string field of the output schema. Name is the schema name (sms_text_a_tr).
// Base is the field without the set suffix (sms_text).
type StreamField struct {
	Name string
	Base string
	Set  Set
}

// StreamFields returns the string fields of the sets, in a fixed order: set by set, SMS, subject, body.
func StreamFields(sets []Set) []StreamField {
	var out []StreamField
	for _, s := range sets {
		for _, base := range []string{FieldSMS, FieldSubject, FieldBody} {
			out = append(out, StreamField{Name: FieldName(base, s), Base: base, Set: s})
		}
	}
	return out
}

// FieldUpdate is the current decoded prefix of one string field of one set.
type FieldUpdate struct {
	Field   string // base name: sms_text, email_subject or email_body
	Variant string
	Lang    string
	Text    string
}

// Parser reads the streamed JSON text and reports per-field string prefixes (D-05).
// It is for the UX only. The final output is decoded with encoding/json and validated.
// It holds back an open escape, a split \uXXXX or surrogate pair and a split UTF-8 rune,
// so a reported prefix only grows.
type Parser struct {
	fields []StreamField
	buf    []byte
	last   map[string]string
}

// NewParser returns an empty parser for the fields of the sets. Use one parser per model call.
func NewParser(sets []Set) *Parser {
	return &Parser{fields: StreamFields(sets), last: map[string]string{}}
}

// Feed adds a text delta. It returns the fields whose value changed, in field order.
// The text is small (a few KB), so each call scans the buffer from the start.
func (p *Parser) Feed(delta string) []FieldUpdate {
	p.buf = append(p.buf, delta...)
	vals := scanObject(p.buf)
	var out []FieldUpdate
	for _, f := range p.fields {
		v, ok := vals[f.Name]
		if !ok || v == p.last[f.Name] {
			continue
		}
		p.last[f.Name] = v
		out = append(out, FieldUpdate{Field: f.Base, Variant: f.Set.Variant, Lang: f.Set.Lang, Text: v})
	}
	return out
}

// scanObject reads a flat JSON object as far as the buffer goes.
// It returns the decoded (or partly decoded) string values by key.
// It stops at the first byte that is not valid JSON or not complete.
func scanObject(b []byte) map[string]string {
	vals := map[string]string{}
	i := skipWS(b, 0)
	if i >= len(b) || b[i] != '{' {
		return vals
	}
	i++
	for {
		i = skipWS(b, i)
		if i >= len(b) || b[i] == '}' {
			return vals
		}
		if b[i] == ',' {
			i++
			continue
		}
		if b[i] != '"' {
			return vals
		}
		key, next, complete := readString(b, i+1)
		if !complete {
			return vals
		}
		i = skipWS(b, next)
		if i >= len(b) || b[i] != ':' {
			return vals
		}
		i = skipWS(b, i+1)
		if i >= len(b) {
			return vals
		}
		if b[i] == '"' {
			val, next, complete := readString(b, i+1)
			vals[key] = val
			if !complete {
				return vals
			}
			i = next
			continue
		}
		next, ok := skipValue(b, i)
		if !ok {
			return vals
		}
		i = next
	}
}

func skipWS(b []byte, i int) int {
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\n' || b[i] == '\r') {
		i++
	}
	return i
}

// skipValue skips a number, literal, object or array. ok is false when the value is not complete.
func skipValue(b []byte, i int) (int, bool) {
	depth := 0
	for i < len(b) {
		switch c := b[i]; c {
		case '"':
			_, next, complete := readString(b, i+1)
			if !complete {
				return i, false
			}
			i = next
			continue
		case '{', '[':
			depth++
		case '}', ']':
			if depth == 0 {
				return i, true
			}
			depth--
		case ',':
			if depth == 0 {
				return i, true
			}
		}
		i++
	}
	return i, false
}

// readString decodes a JSON string that starts after the opening quote at i.
// It returns the decoded text, the index after the closing quote and whether the string is complete.
// On an incomplete or invalid tail it returns the text decoded so far.
func readString(b []byte, i int) (string, int, bool) {
	var sb strings.Builder
	for i < len(b) {
		c := b[i]
		switch {
		case c == '"':
			return sb.String(), i + 1, true
		case c == '\\':
			r, n := readEscape(b, i)
			if n == 0 {
				return sb.String(), i, false
			}
			sb.WriteRune(r)
			i += n
		case c < utf8.RuneSelf:
			sb.WriteByte(c)
			i++
		default:
			if !utf8.FullRune(b[i:]) {
				return sb.String(), i, false
			}
			r, n := utf8.DecodeRune(b[i:])
			sb.WriteRune(r)
			i += n
		}
	}
	return sb.String(), i, false
}

var simpleEscapes = map[byte]rune{'"': '"', '\\': '\\', '/': '/', 'b': '\b', 'f': '\f', 'n': '\n', 'r': '\r', 't': '\t'}

// readEscape decodes the escape at b[i] (a backslash). n is 0 when the escape is incomplete or invalid.
func readEscape(b []byte, i int) (rune, int) {
	if i+1 >= len(b) {
		return 0, 0
	}
	if r, ok := simpleEscapes[b[i+1]]; ok {
		return r, 2
	}
	if b[i+1] != 'u' {
		return 0, 0
	}
	r1, ok := hex4(b, i+2)
	if !ok {
		return 0, 0
	}
	if !utf16.IsSurrogate(r1) {
		return r1, 6
	}
	// A high surrogate needs the low one. Hold back until it is here.
	if i+7 >= len(b) || b[i+6] != '\\' || b[i+7] != 'u' {
		if i+6 >= len(b) || (i+7 >= len(b) && b[i+6] == '\\') {
			return 0, 0
		}
		return utf8.RuneError, 6 // lone surrogate, same as encoding/json
	}
	r2, ok := hex4(b, i+8)
	if !ok {
		return 0, 0
	}
	if r := utf16.DecodeRune(r1, r2); r != utf8.RuneError {
		return r, 12
	}
	return utf8.RuneError, 6
}

// hex4 decodes 4 hex digits at b[i]. ok is false when they are not all there or not hex.
func hex4(b []byte, i int) (rune, bool) {
	if i+4 > len(b) {
		return 0, false
	}
	var r rune
	for _, c := range b[i : i+4] {
		var d rune
		switch {
		case c >= '0' && c <= '9':
			d = rune(c - '0')
		case c >= 'a' && c <= 'f':
			d = rune(c-'a') + 10
		case c >= 'A' && c <= 'F':
			d = rune(c-'A') + 10
		default:
			return 0, false
		}
		r = r<<4 | d
	}
	return r, true
}
