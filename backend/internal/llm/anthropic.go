package llm

import (
	"context"
	"fmt"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

// maxTokens is the output ceiling of one call. A segment rule or a message is far smaller.
const maxTokens = 16000

// Anthropic calls the Messages API with structured outputs (D-03, D-05).
// A request sends output_config.effort and output_config.format only.
// It never sends thinking, tools or tool_choice.
// defaultBaseURL is set in code. ANTHROPIC_BASE_URL in the environment must not redirect the key.
const defaultBaseURL = "https://api.anthropic.com"

type Anthropic struct {
	client  anthropic.Client
	model   string
	baseURL string
}

// NewAnthropic builds the client. baseURL is empty for the real API. Tests set it.
// The caller checks the model with CheckModel first.
func NewAnthropic(apiKey, model, baseURL string) *Anthropic {
	if baseURL == "" {
		baseURL = defaultBaseURL
	}
	// The SDK reads ANTHROPIC_API_KEY, ANTHROPIC_AUTH_TOKEN, ANTHROPIC_PROFILE and ANTHROPIC_BASE_URL by default.
	// The client uses only what the app passes.
	client := anthropic.NewClient(
		option.WithoutEnvironmentDefaults(),
		option.WithAPIKey(apiKey),
		option.WithBaseURL(baseURL),
	)
	return &Anthropic{client: client, model: model, baseURL: baseURL}
}

var efforts = map[string]anthropic.OutputConfigEffort{
	"low":    anthropic.OutputConfigEffortLow,
	"medium": anthropic.OutputConfigEffortMedium,
	"high":   anthropic.OutputConfigEffortHigh,
}

// CompleteJSON runs one non-streaming call. It returns the joined text blocks and the stop reason.
// On a refusal, refusal holds the explanation. ctx cancels the HTTP call (D-05).
// name is for logs and for the mock. The real API does not need it.
func (a *Anthropic) CompleteJSON(ctx context.Context, name, system, user string, schema map[string]any, effort string) (text, stopReason, refusal string, err error) {
	eff, ok := efforts[effort]
	if !ok {
		return "", "", "", fmt.Errorf("llm: unknown effort %q", effort)
	}
	msg, err := a.client.Messages.New(ctx, anthropic.MessageNewParams{
		Model:     a.model,
		MaxTokens: maxTokens,
		System:    []anthropic.TextBlockParam{{Text: system}},
		Messages:  []anthropic.MessageParam{anthropic.NewUserMessage(anthropic.NewTextBlock(user))},
		OutputConfig: anthropic.OutputConfigParam{
			Effort: eff,
			Format: anthropic.JSONOutputFormatParam{Schema: schema},
		},
	})
	if err != nil {
		return "", "", "", fmt.Errorf("llm: %s: %w", name, err)
	}
	// Thinking blocks can come before the text block. Only text blocks are read (D-05).
	var b strings.Builder
	for _, block := range msg.Content {
		if block.Type == "text" {
			b.WriteString(block.Text)
		}
	}
	stopReason = string(msg.StopReason)
	if stopReason == "refusal" {
		refusal = msg.StopDetails.Explanation
	}
	return b.String(), stopReason, refusal, nil
}
