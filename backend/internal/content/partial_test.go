package content

import (
	"encoding/json"
	"strings"
	"testing"
)

// final runs the full text through the parser in two parts, split at cut.
func feedSplit(full string, cut int) map[string]string {
	p := NewParser(oneSet)
	got := map[string]string{}
	for _, part := range []string{full[:cut], full[cut:]} {
		for _, u := range p.Feed(part) {
			got[u.Field] = u.Text
		}
	}
	return got
}

// want decodes the full JSON with encoding/json. That is the reference.
func want(t *testing.T, full string) map[string]string {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(full), &m); err != nil {
		t.Fatalf("test JSON is invalid: %v", err)
	}
	out := map[string]string{}
	for _, f := range StreamFields(oneSet) {
		if s, ok := m[f.Name].(string); ok {
			out[f.Base] = s
		}
	}
	return out
}

var partialCases = []struct {
	name string
	full string
}{
	{"plain", `{"sms_text_a_tr":"Merhaba {{first_name}}","email_subject_a_tr":"Fırsat","email_body_a_tr":"Gövde","discount_percent":30}`},
	{"escapes", `{"sms_text_a_tr":"a\"b\\c\/d\ne\tf\rg\bh\fi","email_subject_a_tr":"x","email_body_a_tr":"y","discount_percent":0}`},
	{"unicode escape", `{"sms_text_a_tr":"şu İstanbul ç","email_subject_a_tr":"ı","email_body_a_tr":" ","discount_percent":5}`},
	{"surrogate pair", `{"sms_text_a_tr":"a😀b","email_subject_a_tr":"🎉","email_body_a_tr":"z","discount_percent":10}`},
	{"raw turkish runes", `{"sms_text_a_tr":"Şule, ğ ı İ ş ç ö ü %30","email_subject_a_tr":"İndirim €","email_body_a_tr":"Çok güzel","discount_percent":30}`},
	{"other field order", `{"discount_percent":30,"email_body_a_tr":"B","email_subject_a_tr":"S","sms_text_a_tr":"T"}`},
	{"whitespace", "{ \"sms_text\" : \"t\" ,\n \"email_subject\":\"s\",\t\"email_body\" :\"b\", \"discount_percent\" : 7 }"},
	{"unknown key", `{"note":"ignore {\"x\"}","sms_text_a_tr":"t","email_subject_a_tr":"s","email_body_a_tr":"b","discount_percent":1}`},
}

// Every cut point gives the same final values as encoding/json.
func TestParserEveryCut(t *testing.T) {
	for _, tc := range partialCases {
		t.Run(tc.name, func(t *testing.T) {
			w := want(t, tc.full)
			for cut := 0; cut <= len(tc.full); cut++ {
				got := feedSplit(tc.full, cut)
				for f, v := range w {
					if got[f] != v {
						t.Fatalf("cut %d: %s = %q, want %q", cut, f, got[f], v)
					}
				}
			}
		})
	}
}

// Byte by byte: each update extends the previous value of the field and is valid UTF-8.
func TestParserMonotonic(t *testing.T) {
	for _, tc := range partialCases {
		t.Run(tc.name, func(t *testing.T) {
			p := NewParser(oneSet)
			last := map[string]string{}
			for i := 0; i < len(tc.full); i++ {
				for _, u := range p.Feed(tc.full[i : i+1]) {
					if !strings.HasPrefix(u.Text, last[u.Field]) {
						t.Fatalf("byte %d: %s went from %q to %q", i, u.Field, last[u.Field], u.Text)
					}
					if u.Text == last[u.Field] {
						t.Fatalf("byte %d: %s update without change", i, u.Field)
					}
					if !utf8Valid(u.Text) {
						t.Fatalf("byte %d: %s is not valid UTF-8: %q", i, u.Field, u.Text)
					}
					last[u.Field] = u.Text
				}
			}
			for f, v := range want(t, tc.full) {
				if last[f] != v {
					t.Fatalf("%s = %q, want %q", f, last[f], v)
				}
			}
		})
	}
}

func TestParserHoldsBackIncomplete(t *testing.T) {
	cases := []struct {
		name, in, want string
	}{
		{"open escape", `{"sms_text_a_tr":"ab\`, "ab"},
		{"half unicode escape", `{"sms_text_a_tr":"ab\u01`, "ab"},
		{"high surrogate without low", `{"sms_text_a_tr":"ab\ud83d`, "ab"},
		{"high surrogate half low", `{"sms_text_a_tr":"ab\ud83d\ude`, "ab"},
		{"split utf8 rune", "{\"sms_text_a_tr\":\"ab\xc5", "ab"},
		{"key not complete", `{"sms_te`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := NewParser(oneSet)
			got := ""
			for _, u := range p.Feed(tc.in) {
				if u.Field == FieldSMS {
					got = u.Text
				}
			}
			if got != tc.want {
				t.Fatalf("sms_text = %q, want %q", got, tc.want)
			}
		})
	}
}

// Broken input does not panic. It stops the updates.
func TestParserBrokenInput(t *testing.T) {
	for _, in := range []string{`[`, `{"sms_text_a_tr":"a\q"}`, `{"sms_text_a_tr" "a"}`, `{{{{`, `"x"`, `{"sms_text_a_tr":"a\uZZZZ"}`} {
		p := NewParser(oneSet)
		_ = p.Feed(in)
		_ = p.Feed(`more`)
	}
}

func utf8Valid(s string) bool { return strings.ToValidUTF8(s, "�") == s }

// Two sets: each update names its set, and every cut point gives the values of encoding/json (D-14).
func TestParserTwoSets(t *testing.T) {
	full := `{"sms_text_a_tr":"A sms","email_subject_a_tr":"A konu","email_body_a_tr":"A gövde","sms_text_b_tr":"B şu sms","email_subject_b_tr":"B konu","email_body_b_tr":"B gövde","discount_percent":30}`
	var m map[string]any
	if err := json.Unmarshal([]byte(full), &m); err != nil {
		t.Fatal(err)
	}
	for cut := 0; cut <= len(full); cut++ {
		p := NewParser(twoSets)
		got := map[string]string{}
		for _, part := range []string{full[:cut], full[cut:]} {
			for _, u := range p.Feed(part) {
				got[FieldName(u.Field, Set{Variant: u.Variant, Lang: u.Lang})] = u.Text
			}
		}
		for _, f := range StreamFields(twoSets) {
			if got[f.Name] != m[f.Name] {
				t.Fatalf("cut %d: %s = %q, want %q", cut, f.Name, got[f.Name], m[f.Name])
			}
		}
	}
}

// The parser reads only the fields of its sets. A field of another set is ignored.
func TestParserIgnoresOtherSets(t *testing.T) {
	p := NewParser(oneSet)
	for _, u := range p.Feed(`{"sms_text_b_tr":"B","sms_text_a_tr":"A"}`) {
		if u.Variant != VariantA || u.Text != "A" {
			t.Fatalf("update = %+v", u)
		}
	}
}
