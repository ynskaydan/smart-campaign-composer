package content

import (
	"bytes"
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
type ErrNeedsReview struct {
	Last   Content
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
	Limits   Limits
}

// Event types sent to the client while the content streams.
const (
	EventAttempt = "attempt" // a new model call starts. The client clears the fields.
	EventField   = "field"   // the current prefix of one field
	EventIssues  = "issues"  // the output is invalid. A repair call follows.
)

// Event is one progress event. It is for the UX only (D-05).
type Event struct {
	Type    string
	Attempt int
	Field   string
	Text    string
	Issues  []Issue
}

// Result is valid content. Limits are the effective limits (name budget floored at the fallback).
type Result struct {
	Content Content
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
	in.Limits = EffectiveLimits(in.Limits)
	in.Limits.Brief = in.Brief

	schema := OutputSchema()
	user := userPrompt(in)
	var last Content
	var issues []Issue
	for attempt := 1; attempt <= 1+maxRepairs; attempt++ {
		emit(Event{Type: EventAttempt, Attempt: attempt})
		p := NewParser()
		onText := func(delta string) {
			for _, u := range p.Feed(delta) {
				emit(Event{Type: EventField, Attempt: attempt, Field: u.Field, Text: u.Text})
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

		c, derr := Decode(text)
		if derr != nil {
			last = partialContent(text)
			issues = []Issue{{Code: CodeInvalidJSON, Severity: Block, Message: "the answer is not valid JSON for the schema: " + derr.Error()}}
		} else {
			last = c
			issues = Validate(c, in.Limits, FromLLM)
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
	fb := utf8.RuneCountInString(FallbackName)
	l.SMSNameRunes = max(l.SMSNameRunes, fb)
	l.EmailNameRunes = max(l.EmailNameRunes, fb)
	return l
}

// Decode reads the model output strictly: one object, known fields only.
func Decode(text string) (Content, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(text), &raw); err != nil {
		return Content{}, err
	}
	for _, f := range []string{FieldSMS, FieldSubject, FieldBody, FieldDiscount} {
		if _, ok := raw[f]; !ok {
			return Content{}, fmt.Errorf("field %s is missing", f)
		}
	}
	dec := json.NewDecoder(bytes.NewReader([]byte(text)))
	dec.DisallowUnknownFields()
	var c Content
	if err := dec.Decode(&c); err != nil {
		return Content{}, err
	}
	return c, nil
}

// partialContent reads what it can from broken output, for needs_review.
func partialContent(text string) Content {
	var c Content
	for _, u := range NewParser().Feed(text) {
		switch u.Field {
		case FieldSMS:
			c.SMSText = u.Text
		case FieldSubject:
			c.EmailSubject = u.Text
		case FieldBody:
			c.EmailBody = u.Text
		}
	}
	return c
}
