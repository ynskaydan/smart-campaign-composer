// Package content holds the campaign content: output schema, partial JSON parser,
// validator, SMS encoding estimate and the generation loop with repair (D-04, D-05, D-11).
// It is pure. It does not import the database, HTTP or the SDK.
package content

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Content is the model output and the stored campaign content (D-05).
// DiscountPercent 0 means no discount. Then no percentage is allowed in the text.
// nil means no valid value (NULL in the database). It blocks in both modes.
type Content struct {
	SMSText         string `json:"sms_text"`
	EmailSubject    string `json:"email_subject"`
	EmailBody       string `json:"email_body"`
	DiscountPercent *int   `json:"discount_percent"`
	// Lang is the language of the texts. Empty means tr. It sets the accepted percent formats and the fallback name (D-15).
	Lang string `json:"-"`
}

// Field names used in issues that are not stream fields.
const (
	FieldEmail    = "email" // subject or body
	FieldDiscount = "discount_percent"
	FieldSet      = "set" // a whole set (missing_set)
)

// Limits in runes (D-04). The body limit is a sanity bound.
const (
	SMSLimit     = 160
	SubjectLimit = 80
	BodyLimit    = 2000
)

// Variable is the only allowed personalization variable.
const Variable = "{{first_name}}"

// FallbackName replaces an empty first_name in a Turkish text (D-04). The name budget is never below the
// longest fallback of all languages.
const FallbackName = "Müşterimiz"

// FallbackFor returns the fallback name of a language. An unknown language gets the Turkish one (D-15).
func FallbackFor(lang string) string {
	if lang == LangEN {
		return "Customer"
	}
	return FallbackName
}

// Mode is the source of the text. It sets the severity of the fact checks (D-05).
type Mode int

const (
	FromLLM Mode = iota
	FromHuman
)

// Content sources stored in campaigns.content_source.
const (
	SourceLLM   = "llm"
	SourceHuman = "human"
)

// ModeFor maps a stored content_source to the validator mode.
func ModeFor(source string) (Mode, error) {
	switch source {
	case SourceLLM:
		return FromLLM, nil
	case SourceHuman:
		return FromHuman, nil
	}
	return 0, fmt.Errorf("content: unknown content source %q", source)
}

// Severity of an issue. A block disables approval. A warning does not.
type Severity string

const (
	Block   Severity = "block"
	Warning Severity = "warning"
)

// Issue codes. The API returns codes only. The frontend owns the text.
const (
	CodeEmpty              = "empty"
	CodeTooLong            = "too_long"
	CodeUnknownVariable    = "unknown_variable"
	CodeVariableSyntax     = "variable_syntax"
	CodeURL                = "url"
	CodeDiscountMissing    = "discount_missing"
	CodeOtherPercentage    = "other_percentage"
	CodePercentFormat      = "percent_format"
	CodeDiscountNotInBrief = "discount_not_in_brief"
	CodeInventedDiscount   = "invented_discount"
	CodeDiscountRange      = "discount_range"
	CodeInvalidJSON        = "invalid_json"
	CodeMissingSet         = "missing_set"   // a required (variant, lang) set has no texts (D-14)
	CodeLangMismatch       = "lang_mismatch" // an en text has Turkish letters. A warning in both modes (D-15)
)

// Issue is one validation result. Message is English text for the repair prompt and logs.
// Variant and Lang name the set of the issue. They are empty for an issue of the whole content
// (discount_percent) (D-14).
type Issue struct {
	Variant  string   `json:"variant,omitempty"`
	Lang     string   `json:"lang,omitempty"`
	Field    string   `json:"field"`
	Code     string   `json:"code"`
	Severity Severity `json:"severity"`
	Message  string   `json:"-"`
	Length   int      `json:"length,omitempty"`
	Limit    int      `json:"limit,omitempty"`
}

// String is the line of the repair prompt. It names the set of the issue (D-14).
func (i Issue) String() string {
	if i.Variant != "" {
		return fmt.Sprintf("[set %s/%s] %s: %s", i.Variant, i.Lang, i.Field, i.Message)
	}
	return i.Field + ": " + i.Message
}

// Limits are the inputs of a validation besides the content.
// SMSNameRunes and EmailNameRunes: the length of {{first_name}} per channel (D-04).
// Brief: the marketer's brief for the cross-check of discount_percent (LLM output only).
type Limits struct {
	SMSNameRunes   int
	EmailNameRunes int
	Brief          string
}

// HasBlock reports whether any issue blocks.
func HasBlock(is []Issue) bool {
	for _, i := range is {
		if i.Severity == Block {
			return true
		}
	}
	return false
}

var (
	// The checks run on an NFKC copy of the text, so ％ ﹪ and fullwidth digits are ASCII here.
	// signRe finds a percent sign. wordRe finds "yüzde" or "yuzde".
	signRe = regexp.MustCompile(`%`)
	wordRe = regexp.MustCompile(`(?i)y[üu]zde`)
	// percentRe finds the English word, also "per cent". The number is before it ("30 percent").
	percentRe = regexp.MustCompile(`(?i)per ?cent`)
	// A number, or a range of numbers ("30-50", "30 – 50"). Every number of a range counts (D-05).
	afterRe = regexp.MustCompile(`^(\s*)(\d+(?:[.,]\d+)?(?:\s?[-–—]\s?\d+(?:[.,]\d+)?)*)`)
	// beforeRe: the number or range right before a sign. Leftmost-first gives the whole number ("130", not "30").
	beforeRe = regexp.MustCompile(`(\d+(?:[.,]\d+)?(?:\s?[-–—]\s?\d+(?:[.,]\d+)?)*)(\s*)$`)
	numRe    = regexp.MustCompile(`\d+(?:[.,]\d+)?`)
	// zeroWidth: characters that hide a number from the checks. They are removed in the normalized copy.
	zeroWidth = strings.NewReplacer("\u200b", "", "\u200c", "", "\u200d", "", "\u2060", "", "\ufeff", "", "\u00ad", "")

	// urlRe: a scheme, "www.", a domain, or an IPv4 address.
	// Domain labels can hold any letter ("mağaza.com"). The TLD is ASCII letters.
	// A domain must not touch a letter or a digit on either side, so "Merhaba.Bugün" and "10.000 TL"
	// are not URLs. An IP must not have a letter or a digit before it, or a digit or a dot after it.
	// A dot or a dash before a domain or an IP is allowed ("...ornek.com", "-ornek.com").
	urlRe = regexp.MustCompile(`(?i)(?:https?://|www\.)` +
		`|(?:^|[^\p{L}\p{N}])(?:[\p{L}\p{N}](?:[\p{L}\p{N}-]*[\p{L}\p{N}])?\.)+[a-z]{2,63}(?:[^\p{L}\p{N}-]|$)` +
		`|(?:^|[^\p{L}\p{N}])(?:(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)\.){3}(?:25[0-5]|2[0-4]\d|1\d\d|[1-9]?\d)(?:[^\p{N}.]|$)`)
	varRe = regexp.MustCompile(`\{\{[^{}]*\}\}`)
)

// How a percentage is written (D-05, D-15).
type form int

const (
	formLoose   form = iota // any other spelling: "% 30", "30 %", "yüzde30"
	formPrefix              // %30
	formSuffix              // 30%
	formYuzde               // yüzde 30
	formPercent             // 30 percent
)

// percent is one percentage found in a text. A range gives one percent per number.
type percent struct {
	pos   int    // byte offset in the normalized text
	value string // as written, for example "30" or "30,5"
	form  form
}

// acceptedIn reports whether the language accepts the way the percentage is written.
// tr: %30, 30%, yüzde 30 (D-05). en: 30%, 30 percent (D-15).
func (p percent) acceptedIn(lang string) bool {
	if lang == LangEN {
		return p.form == formSuffix || p.form == formPercent
	}
	return p.form == formPrefix || p.form == formSuffix || p.form == formYuzde
}

// addRange adds one percent for each number of a number or range.
func addRange(out []percent, pos int, nums string, f form) []percent {
	for _, n := range numRe.FindAllString(nums, -1) {
		out = append(out, percent{pos: pos, value: n, form: f})
	}
	return out
}

// findPercents finds every percentage in a normalized text. Detection is broad:
// "% 30", "30 %", "yüzde30", "yuzde 30" and "30 percent" are found too. Which format is accepted depends on the language (acceptedIn).
// A sign takes the number that touches it: first after ("2 %30" is 30), then before ("50% 30" is 50).
// Only when no number touches it, a number across a space counts ("% 30", "40 %").
func findPercents(s string) []percent {
	var out []percent
	for _, loc := range signRe.FindAllStringIndex(s, -1) {
		after := afterRe.FindStringSubmatch(s[loc[1]:])
		before := beforeRe.FindStringSubmatch(s[:loc[0]])
		switch {
		case after != nil && after[1] == "":
			out = addRange(out, loc[0], after[2], formPrefix)
		case before != nil && before[2] == "":
			out = addRange(out, loc[0], before[1], formSuffix)
		case after != nil:
			out = addRange(out, loc[0], after[2], formLoose)
		case before != nil:
			out = addRange(out, loc[0], before[1], formLoose)
		}
	}
	for _, loc := range percentRe.FindAllStringIndex(s, -1) {
		if m := beforeRe.FindStringSubmatch(s[:loc[0]]); m != nil {
			f := formLoose
			if m[2] == " " && strings.EqualFold(s[loc[0]:loc[1]], "percent") { // "per cent" is found, but not accepted
				f = formPercent
			}
			out = addRange(out, loc[0], m[1], f)
		}
	}
	for _, loc := range wordRe.FindAllStringIndex(s, -1) {
		if m := afterRe.FindStringSubmatch(s[loc[1]:]); m != nil {
			word := strings.ToLower(s[loc[0]:loc[1]])
			f := formLoose
			if word == "yüzde" && m[1] == " " {
				f = formYuzde
			}
			out = addRange(out, loc[0], m[2], f)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].pos < out[j].pos })
	return out
}

// normalize returns the copy that the fact and URL checks read: NFKC, then zero-width characters removed.
// The stored text does not change. Arabic ٪ and Arabic-Indic digits are not mapped (known limitation).
func normalize(s string) string { return zeroWidth.Replace(norm.NFKC.String(s)) }

// BriefPercents returns the whole-number percentages of a brief in text order.
// The validator and the mock LLM use it, so both read the same formats.
func BriefPercents(brief string) []int {
	var out []int
	for _, p := range findPercents(normalize(brief)) {
		if n, err := strconv.Atoi(p.value); err == nil {
			out = append(out, n)
		}
	}
	return out
}

func briefPercents(brief string) map[int]bool {
	set := map[int]bool{}
	for _, n := range BriefPercents(brief) {
		set[n] = true
	}
	return set
}

// TemplateRunes is the length of a template in runes, with each {{first_name}} counted as nameRunes (D-04).
func TemplateRunes(s string, nameRunes int) int {
	n := strings.Count(s, Variable)
	return utf8.RuneCountInString(strings.ReplaceAll(s, Variable, "")) + n*nameRunes
}

// Render puts the name into a Turkish template. An empty name uses FallbackName (D-04).
func Render(tmpl, firstName string) string { return RenderIn(tmpl, firstName, LangTR) }

// RenderIn puts the name into the template of a language. An empty name uses the fallback of that language (D-15).
func RenderIn(tmpl, firstName, lang string) string {
	name := strings.TrimSpace(firstName)
	if name == "" {
		name = FallbackFor(lang)
	}
	return strings.ReplaceAll(tmpl, Variable, name)
}

// Validate checks the content. LLM output and human edits use the same function (D-05).
// Fact and URL issues block LLM output and are warnings on a human edit.
// A missing or out-of-range discount_percent, variables, length and empty fields block in both modes.
func Validate(c Content, lim Limits, mode Mode) []Issue {
	var out []Issue
	add := func(field, code string, sev Severity, msg string) {
		out = append(out, Issue{Field: field, Code: code, Severity: sev, Message: msg})
	}
	// Facts and URLs: block from the LLM (hallucination risk), warning from a human (on purpose) (D-05).
	factSev := Block
	if mode == FromHuman {
		factSev = Warning
	}
	// A missing or out-of-range discount_percent blocks in both modes (data integrity).
	discountOK := c.DiscountPercent != nil && *c.DiscountPercent >= 0 && *c.DiscountPercent <= 100
	if !discountOK {
		add(FieldDiscount, CodeDiscountRange, Block, "discount_percent must be a whole number 0..100")
	}
	discount := 0
	if discountOK {
		discount = *c.DiscountPercent
	}

	fields := []struct {
		name      string
		text      string
		limit     int
		nameRunes int
	}{
		{FieldSMS, c.SMSText, SMSLimit, lim.SMSNameRunes},
		{FieldSubject, c.EmailSubject, SubjectLimit, lim.EmailNameRunes},
		{FieldBody, c.EmailBody, BodyLimit, lim.EmailNameRunes},
	}
	lang := c.Lang
	if lang == "" {
		lang = LangTR
	}
	found := map[string]bool{} // field has the discount in an accepted format
	for _, f := range fields {
		if strings.TrimSpace(f.text) == "" {
			add(f.name, CodeEmpty, Block, "the text is empty")
			continue
		}
		checkVariables(f.name, f.text, add) // on the original text: only ASCII {{first_name}} renders
		if lang == LangEN && turkishLetters(f.text) {
			add(f.name, CodeLangMismatch, Warning, "the English text has Turkish letters")
		}
		nt := normalize(f.text)
		if urlRe.MatchString(nt) {
			add(f.name, CodeURL, factSev, "the text must not contain a URL, a domain name or an IP address")
		}
		if n := TemplateRunes(f.text, f.nameRunes); n > f.limit {
			out = append(out, Issue{Field: f.name, Code: CodeTooLong, Severity: Block, Length: n, Limit: f.limit,
				Message: fmt.Sprintf("the text has %d characters (%s counts as %d); the limit is %d", n, Variable, f.nameRunes, f.limit)})
		}

		if !discountOK {
			continue // no fact check without a valid discount_percent
		}
		want := strconv.Itoa(discount)
		var other, format bool
		for _, p := range findPercents(nt) {
			switch {
			case discount == 0 || p.value != want:
				other = true
			case !p.acceptedIn(lang):
				format = true
			default:
				found[f.name] = true
			}
		}
		if other {
			if discount == 0 {
				add(f.name, CodeOtherPercentage, factSev, "discount_percent is 0, so the text must not contain any percentage")
			} else {
				add(f.name, CodeOtherPercentage, factSev, fmt.Sprintf("the only allowed percentage is %d", discount))
			}
		}
		if format && !found[f.name] {
			add(f.name, CodePercentFormat, factSev, percentFormatMessage(lang, discount))
		}
	}

	if !discountOK {
		return out
	}
	if discount > 0 {
		if !found[FieldSMS] && !hasCode(out, FieldSMS, CodePercentFormat) && strings.TrimSpace(c.SMSText) != "" {
			add(FieldSMS, CodeDiscountMissing, factSev, fmt.Sprintf("the SMS must contain the discount as %%%d", discount))
		}
		emailFormat := hasCode(out, FieldSubject, CodePercentFormat) || hasCode(out, FieldBody, CodePercentFormat)
		if !found[FieldSubject] && !found[FieldBody] && !emailFormat {
			add(FieldEmail, CodeDiscountMissing, factSev, fmt.Sprintf("the email subject or body must contain the discount as %%%d", discount))
		}
	}
	checkBrief(discount, lim.Brief, factSev, add)
	return out
}

// checkBrief compares discount_percent with the brief (owner rule, D-05).
// Without it the model can invent a discount and the text check passes, because text and field agree.
// Block from the LLM, warning from a human.
func checkBrief(d int, brief string, sev Severity, add func(field, code string, sev Severity, msg string)) {
	inBrief := briefPercents(brief)
	switch {
	case len(inBrief) == 0 && d != 0:
		add(FieldDiscount, CodeInventedDiscount, sev, "the brief has no percentage, so discount_percent must be 0 and the text must not mention a discount percentage")
	case len(inBrief) > 0 && !inBrief[d]:
		add(FieldDiscount, CodeDiscountNotInBrief, sev, "discount_percent must be a percentage written in the brief")
	}
}

func checkVariables(field, text string, add func(field, code string, sev Severity, msg string)) {
	unknown := false
	for _, v := range varRe.FindAllString(text, -1) {
		if v != Variable {
			unknown = true
		}
	}
	if unknown {
		add(field, CodeUnknownVariable, Block, "the only allowed variable is "+Variable)
	}
	rest := varRe.ReplaceAllString(text, "")
	if strings.Contains(rest, "{{") || strings.Contains(rest, "}}") {
		add(field, CodeVariableSyntax, Block, "a variable must be written exactly as "+Variable)
	}
}

func hasCode(is []Issue, field, code string) bool {
	for _, i := range is {
		if i.Field == field && i.Code == code {
			return true
		}
	}
	return false
}

// ValidateSets validates the required sets of a bundle (D-14). Each set goes through Validate, so the rules
// do not change. Issues of a set carry its variant and lang. A missing set blocks with missing_set.
// discount_percent is one fact for all sets: its issues come once, without a set.
func ValidateSets(b Bundle, required []Set, lim Limits, mode Mode) []Issue {
	var out []Issue
	seenDiscount := map[string]bool{} // code of a discount_percent issue that is already in out
	for _, set := range required {
		texts, ok := b.Find(set)
		if !ok {
			out = append(out, Issue{Variant: set.Variant, Lang: set.Lang, Field: FieldSet, Code: CodeMissingSet, Severity: Block,
				Message: "the set " + set.String() + " is missing"})
			continue
		}
		for _, is := range Validate(texts.Content(b.DiscountPercent), lim, mode) {
			if is.Field == FieldDiscount {
				if seenDiscount[is.Code] {
					continue
				}
				seenDiscount[is.Code] = true
				out = append(out, is)
				continue
			}
			is.Variant, is.Lang = set.Variant, set.Lang
			out = append(out, is)
		}
	}
	return out
}

// percentFormatMessage names the accepted formats of a language.
func percentFormatMessage(lang string, d int) string {
	if lang == LangEN {
		return fmt.Sprintf("write the discount as %d%% or %d percent", d, d)
	}
	return fmt.Sprintf("write the discount as %%%d, %d%% or yüzde %d", d, d, d)
}

// turkishLetters reports whether the text, without {{first_name}}, has ş ğ ı İ (or Ş Ğ).
// It is a heuristic for a text in the wrong language. The name is data and can have these letters.
func turkishLetters(text string) bool {
	return strings.ContainsAny(strings.ReplaceAll(text, Variable, ""), "şğıİŞĞ")
}
