package content

import "fmt"

// Variants and languages (D-14). The tables are fixed: a name from the model or from a client
// is mapped to a known value, never used as it is.
const (
	VariantA = "a"
	VariantB = "b"
	LangTR   = "tr"
	LangEN   = "en"
)

// Set is one content set: the texts of one variant in one language (D-14).
type Set struct {
	Variant string `json:"variant"`
	Lang    string `json:"lang"`
}

func (s Set) String() string { return s.Variant + "/" + s.Lang }

// knownSets is the fixed table of all sets. The order is the display order and the schema order.
var knownSets = []Set{{VariantA, LangTR}, {VariantA, LangEN}, {VariantB, LangTR}, {VariantB, LangEN}}

// KnownSets returns a copy of the fixed table.
func KnownSets() []Set { return append([]Set(nil), knownSets...) }

// KnownSet reports whether the set is in the fixed table.
func KnownSet(s Set) bool {
	for _, k := range knownSets {
		if k == s {
			return true
		}
	}
	return false
}

// RequiredSets returns the sets that a campaign needs: every language, for variant a, and for variant b with A/B.
// The languages are always tr and en. The audience can change between generation and approval, so a fixed
// list avoids a race. A language with 0 recipients sends nothing (D-14, D-15).
func RequiredSets(abEnabled bool) []Set {
	if abEnabled {
		return KnownSets()
	}
	return []Set{{VariantA, LangTR}, {VariantA, LangEN}}
}

// KnownLang reports whether the language is in the fixed table.
func KnownLang(lang string) bool { return lang == LangTR || lang == LangEN }

// FieldName returns the schema field name of a base field in a set, for example sms_text_a_tr.
func FieldName(base string, s Set) string { return fmt.Sprintf("%s_%s_%s", base, s.Variant, s.Lang) }

// SetTexts is the stored and edited text of one set.
type SetTexts struct {
	Variant      string `json:"variant"`
	Lang         string `json:"lang"`
	SMSText      string `json:"sms_text"`
	EmailSubject string `json:"email_subject"`
	EmailBody    string `json:"email_body"`
}

// Set returns the set key of the texts.
func (t SetTexts) Set() Set { return Set{Variant: t.Variant, Lang: t.Lang} }

// Content returns the texts of the set with the shared discount and the language, for Validate and Render.
func (t SetTexts) Content(discount *int) Content {
	return Content{SMSText: t.SMSText, EmailSubject: t.EmailSubject, EmailBody: t.EmailBody, DiscountPercent: discount, Lang: t.Lang}
}

// Bundle is the content of a campaign: one shared discount_percent and the texts of each set (D-14).
// DiscountPercent follows the rules of Content: nil means no valid value.
type Bundle struct {
	DiscountPercent *int
	Sets            []SetTexts
}

// Find returns the texts of a set.
func (b Bundle) Find(s Set) (SetTexts, bool) {
	for _, t := range b.Sets {
		if t.Set() == s {
			return t, true
		}
	}
	return SetTexts{}, false
}
