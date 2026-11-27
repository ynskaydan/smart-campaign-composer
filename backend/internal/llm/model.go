// Package llm holds the concrete LLM types: Anthropic and Mock (D-01, D-11).
// It is the only package that imports the Anthropic SDK.
// The consumer packages define their own interfaces. There is no shared LLMClient.
package llm

import (
	"fmt"
	"strings"
)

// DefaultModel is used when ANTHROPIC_MODEL is empty (D-01).
const DefaultModel = "claude-sonnet-5-5"

// allowedModels is the allowlist of D-01. A new model needs a change here and a test run.
var allowedModels = []string{"claude-sonnet-5-5", "claude-opus-5-5"}

// CheckModel returns the model to use. An empty value gives the default.
// A model outside the allowlist is an error. The app fails at startup (D-01).
func CheckModel(m string) (string, error) {
	m = strings.TrimSpace(m)
	if m == "" {
		return DefaultModel, nil
	}
	for _, a := range allowedModels {
		if m == a {
			return m, nil
		}
	}
	return "", fmt.Errorf("llm: model %q is not allowed (allowed: %s)", m, strings.Join(allowedModels, ", "))
}
