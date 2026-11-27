package segment

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

type wireResult struct {
	Kind       Kind         `json:"kind"`
	Predicates *[]Predicate `json:"predicates"`
	Reason     *string      `json:"reason"`
}

type wireRoot struct {
	Result *wireResult `json:"result"`
}

// Decode parses the model output. It is strict: unknown fields, trailing
// data and a wrong shape are errors. It does not validate the rule values.
// Call it only after the stop_reason check (D-03).
func Decode(text string) (Result, error) {
	dec := json.NewDecoder(strings.NewReader(text))
	dec.DisallowUnknownFields()
	var root wireRoot
	if err := dec.Decode(&root); err != nil {
		// The text of err names an unknown field when there is one.
		return Result{}, fmt.Errorf("invalid JSON: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return Result{}, errors.New("trailing data after JSON value")
	}
	r := root.Result
	if r == nil {
		return Result{}, errors.New("result is missing")
	}
	switch r.Kind {
	case KindRule:
		if r.Predicates == nil {
			return Result{}, errors.New("predicates is missing")
		}
		if r.Reason != nil {
			return Result{}, errors.New("reason not allowed on kind rule")
		}
		return Result{Kind: KindRule, Rule: Rule{Predicates: *r.Predicates}}, nil
	case KindUnsupported:
		if r.Predicates != nil {
			return Result{}, errors.New("predicates not allowed on kind unsupported")
		}
		if r.Reason == nil || strings.TrimSpace(*r.Reason) == "" {
			return Result{}, errors.New("reason is empty")
		}
		return Result{Kind: KindUnsupported, Reason: *r.Reason}, nil
	default:
		return Result{}, fmt.Errorf("unknown kind %q", r.Kind)
	}
}
