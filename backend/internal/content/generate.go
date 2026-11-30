package content

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Streamer is the LLM call that this package needs. The consumer defines it (D-11).
// It streams one structured-output call. onText gets each text delta of the text block only.
// It returns the joined text, the stop reason and, on a refusal, the explanation.
// The call sends output_config.effort and output_config.format only (D-05).
type Streamer interface {
	StreamJSON(ctx context.Context, name, system, user string, schema map[string]any, effort string, onText func(string)) (text, stopReason, refusal string, err error)
}

const (
	// CallName names the call for logs and for the mock LLM.
	CallName   = "content"
	effort     = "low" // D-05
	maxRepairs = 2     // D-05

	// MaxBriefRunes is the same limit as the segment brief.
	MaxBriefRunes = 2000
	// MaxFeedbackRunes is the longest marketer feedback for a regeneration.
	MaxFeedbackRunes = 500
)

var (
	// ErrMaxTokens: the output is cut. No parse and no repair attempt (D-05).
	ErrMaxTokens = errors.New("content: model output hit max_tokens")
	// ErrUnexpectedStop: a stop reason other than end_turn. No parse.
	ErrUnexpectedStop = errors.New("content: unexpected stop reason")
)

// ErrRefused: the model declined. The UI shows Reason.
type ErrRefused struct{ Reason string }

func (e *ErrRefused) Error() string { return "content: model refused: " + e.Reason }

// ErrNeedsReview: the repair budget is used and the output is still invalid (D-05).
// Last is the last output. Broken JSON gives the fields that the partial parser read and a nil discount.
// A set with no field in the output is not in Last.
type ErrNeedsReview struct {
	Last   Bundle
	Issues []Issue
	Limits Limits
}

func (e *ErrNeedsReview) Error() string {
	msgs := make([]string, len(e.Issues))
	for i, is := range e.Issues {
		msgs[i] = is.String()
	}
	return "content: invalid output after repairs: " + strings.Join(msgs, "; ")
}

// Input of one generation. Limits.Brief is set from Brief.
type Input struct {
	Brief    string
	RuleText string // generated from the rule tree (D-03)
	Feedback string // optional marketer feedback for a regeneration
	Sets     []Set  // the sets to write: variants times languages (D-14)
	Limits   Limits
}

// Event types sent to the client while the content streams.
const (
	EventAttempt = "attempt" // a new model call starts. The client clears the fields.
	EventField   = "field"   // the current prefix of one field
	EventIssues  = "issues"  // the output is invalid. A repair call follows.
)

// Event is one progress event. It is for the UX only (D-05).
// Variant and Lang name the set of a field event (D-14).
type Event struct {
	Type    string
	Attempt int
	Field   string
	Variant string
	Lang    string
	Text    string
	Issues  []Issue
}

// Result is valid content. Limits are the effective limits (name budget floored at the fallback).
type Result struct {
	Content Bundle
	Limits  Limits
}

// Generate streams content from the model and validates it. Invalid output goes back
// to the model with the issues, at most 2 times (D-05). API errors, refusals and
// max_tokens do not use a repair attempt. ctx cancels the call (D-05 F7).
func Generate(ctx context.Context, s Streamer, in Input, emit func(Event)) (Result, error) {
	in.Brief = strings.TrimSpace(in.Brief)
	in.Feedback = strings.TrimSpace(in.Feedback)
	if in.Brief == "" {
		return Result{}, errors.New("content: brief is empty")
	}
	if n := utf8.RuneCountInString(in.Brief); n > MaxBriefRunes {
		return Result{}, fmt.Errorf("content: brief has %d characters, limit is %d", n, MaxBriefRunes)
	}
	if n := utf8.RuneCountInString(in.Feedback); n > MaxFeedbackRunes {
		return Result{}, fmt.Errorf("content: feedback has %d characters, limit is %d", n, MaxFeedbackRunes)
	}
	if len(in.Sets) == 0 {
		return Result{}, errors.New("content: no sets to write")
	}
	seen := map[Set]bool{}
	for _, set := range in.Sets {
		if !KnownSet(set) || seen[set] {
			return Result{}, fmt.Errorf("content: bad set %q", set.String())
		}
		seen[set] = true
	}
	in.Limits = EffectiveLimits(in.Limits)
	in.Limits.Brief = in.Brief

	schema := OutputSchema(in.Sets)
	user := userPrompt(in)
	var last Bundle
	var issues []Issue
	for attempt := 1; attempt <= 1+maxRepairs; attempt++ {
		emit(Event{Type: EventAttempt, Attempt: attempt})
		p := NewParser(in.Sets)
		onText := func(delta string) {
			for _, u := range p.Feed(delta) {
				emit(Event{Type: EventField, Attempt: attempt, Field: u.Field, Variant: u.Variant, Lang: u.Lang, Text: u.Text})
			}
		}
		text, stop, refusal, err := s.StreamJSON(ctx, CallName, systemPrompt, user, schema, effort, onText)
		if err != nil {
			return Result{}, fmt.Errorf("content: llm call: %w", err)
		}
		switch stop {
		case "end_turn":
		case "refusal":
			return Result{}, &ErrRefused{Reason: refusal}
		case "max_tokens":
			return Result{}, ErrMaxTokens
		default:
			return Result{}, fmt.Errorf("%w: %q", ErrUnexpectedStop, stop)
		}

		c, derr := Decode(text, in.Sets)
		if derr != nil {
			last = partialBundle(text, in.Sets)
			issues = []Issue{{Code: CodeInvalidJSON, Severity: Block, Message: "the answer is not valid JSON for the schema: " + derr.Error()}}
		} else {
			last = c
			issues = ValidateSets(c, in.Sets, in.Limits, FromLLM)
			if !HasBlock(issues) {
				return Result{Content: c, Limits: in.Limits}, nil
			}
		}
		if attempt <= maxRepairs {
			emit(Event{Type: EventIssues, Attempt: attempt, Issues: issues})
			user = repairPrompt(in, text, issues)
		}
	}
	return Result{}, &ErrNeedsReview{Last: last, Issues: issues, Limits: in.Limits}
}

// EffectiveLimits floors the name budget at the fallback length (D-04).
func EffectiveLimits(l Limits) Limits {
	fb := max(utf8.RuneCountInString(FallbackFor(LangTR)), utf8.RuneCountInString(FallbackFor(LangEN)))
	l.SMSNameRunes = max(l.SMSNameRunes, fb)
	l.EmailNameRunes = max(l.EmailNameRunes, fb)
	return l
}

// Decode reads the model output strictly: one object, the fields of the sets and discount_percent, nothing else.
func Decode(text string, sets []Set) (Bundle, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(text), &raw); err != nil {
		return Bundle{}, err
	}
	fields := StreamFields(sets)
	known := map[string]bool{FieldDiscount: true}
	for _, f := range fields {
		known[f.Name] = true
	}
	for name := range raw {
		if !known[name] {
			return Bundle{}, fmt.Errorf("unknown field %s", name)
		}
	}
	if _, ok := raw[FieldDiscount]; !ok {
		return Bundle{}, fmt.Errorf("field %s is missing", FieldDiscount)
	}
	var b Bundle
	if err := json.Unmarshal(raw[FieldDiscount], &b.DiscountPercent); err != nil {
		return Bundle{}, fmt.Errorf("field %s: %w", FieldDiscount, err)
	}
	for _, set := range sets {
		t := SetTexts{Variant: set.Variant, Lang: set.Lang}
		for _, dst := range []struct {
			base string
			to   *string
		}{{FieldSMS, &t.SMSText}, {FieldSubject, &t.EmailSubject}, {FieldBody, &t.EmailBody}} {
			name := FieldName(dst.base, set)
			v, ok := raw[name]
			if !ok {
				return Bundle{}, fmt.Errorf("field %s is missing", name)
			}
			if err := json.Unmarshal(v, dst.to); err != nil {
				return Bundle{}, fmt.Errorf("field %s: %w", name, err)
			}
		}
		b.Sets = append(b.Sets, t)
	}
	return b, nil
}

// partialBundle reads what it can from broken output, for needs_review.
// A set with no field read is left out. The discount is nil.
func partialBundle(text string, sets []Set) Bundle {
	got := map[Set]*SetTexts{}
	for _, u := range NewParser(sets).Feed(text) {
		set := Set{Variant: u.Variant, Lang: u.Lang}
		t := got[set]
		if t == nil {
			t = &SetTexts{Variant: u.Variant, Lang: u.Lang}
			got[set] = t
		}
		switch u.Field {
		case FieldSMS:
			t.SMSText = u.Text
		case FieldSubject:
			t.EmailSubject = u.Text
		case FieldBody:
			t.EmailBody = u.Text
		}
	}
	var b Bundle
	for _, set := range sets {
		if t := got[set]; t != nil {
			b.Sets = append(b.Sets, *t)
		}
	}
	return b
}
