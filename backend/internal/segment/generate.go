package segment

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// Completer is the LLM call that this package needs. The consumer defines it (D-11).
// It returns std types only, so the concrete types in llm need no import of this package.
// stopReason is end_turn, max_tokens, refusal and so on. refusal is the explanation of a refusal.
// The call must not stream and must send output_config.effort only (D-03, D-05).
type Completer interface {
	CompleteJSON(ctx context.Context, name, system, user string, schema map[string]any, effort string) (text, stopReason, refusal string, err error)
}

// MaxBriefRunes is the longest brief. The HTTP layer checks the same limit.
const MaxBriefRunes = 2000

const (
	callName   = "segment_rule"
	effort     = "medium" // D-03
	maxRepairs = 2        // D-05, D-11
)

var (
	// ErrMaxTokens: the output is cut. No parse and no repair attempt (D-03).
	ErrMaxTokens = errors.New("segment: model output hit max_tokens")
	// ErrUnexpectedStop: a stop reason other than end_turn. No parse.
	ErrUnexpectedStop = errors.New("segment: unexpected stop reason")
)

// ErrRefused: the model declined. The UI shows Reason (D-03).
type ErrRefused struct{ Reason string }

func (e *ErrRefused) Error() string { return "segment: model refused: " + e.Reason }

// ErrNeedsReview: the repair budget is used and the output is still invalid.
type ErrNeedsReview struct {
	LastOutput string
	Errors     []string
}

func (e *ErrNeedsReview) Error() string {
	return "segment: invalid output after repairs: " + strings.Join(e.Errors, "; ")
}

// Generate asks the model for a rule and validates it. Invalid output goes back
// to the model with the errors, at most 2 times (D-05). API errors, refusals and
// max_tokens do not use a repair attempt.
func Generate(ctx context.Context, c Completer, brief string) (Result, error) {
	brief = strings.TrimSpace(brief)
	if brief == "" {
		return Result{}, errors.New("segment: brief is empty")
	}
	if n := len([]rune(brief)); n > MaxBriefRunes {
		return Result{}, fmt.Errorf("segment: brief has %d characters, limit is %d", n, MaxBriefRunes)
	}

	schema := OutputSchema()
	user := userPrompt(brief)
	var last string
	var errs []string
	for attempt := 0; attempt <= maxRepairs; attempt++ {
		text, stop, refusal, err := c.CompleteJSON(ctx, callName, systemPrompt, user, schema, effort)
		if err != nil {
			return Result{}, fmt.Errorf("segment: llm call: %w", err)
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

		last = text
		res, derr := Decode(text)
		if derr != nil {
			errs = []string{derr.Error()}
		} else if res.Kind == KindUnsupported {
			return res, nil
		} else if verrs := Validate(res.Rule); len(verrs) > 0 {
			errs = errs[:0]
			for _, e := range verrs {
				errs = append(errs, e.Error())
			}
		} else {
			return res, nil
		}
		user = repairPrompt(brief, last, errs)
	}
	return Result{}, &ErrNeedsReview{LastOutput: last, Errors: errs}
}
