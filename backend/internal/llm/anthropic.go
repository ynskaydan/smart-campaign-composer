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

// params builds the request. It sends output_config.effort and output_config.format only (D-03, D-05).
func (a *Anthropic) params(system, user string, schema map[string]any, effort string) (anthropic.MessageNewParams, error) {
	eff, ok := efforts[effort]
	if !ok {
		return anthropic.MessageNewParams{}, fmt.Errorf("llm: unknown effort %q", effort)
	}
	return anthropic.MessageNewParams{
		Model:     a.model,
		MaxTokens: maxTokens,
		System:    []anthropic.TextBlockParam{{Text: system}},
		Messages:  []anthropic.MessageParam{anthropic.NewUserMessage(anthropic.NewTextBlock(user))},
		OutputConfig: anthropic.OutputConfigParam{
			Effort: eff,
			Format: anthropic.JSONOutputFormatParam{Schema: schema},
		},
	}, nil
}

// CompleteJSON runs one non-streaming call. It returns the joined text blocks and the stop reason.
// On a refusal, refusal holds the explanation. ctx cancels the HTTP call (D-05).
// name is for logs and for the mock. The real API does not need it.
func (a *Anthropic) CompleteJSON(ctx context.Context, name, system, user string, schema map[string]any, effort string) (text, stopReason, refusal string, err error) {
	p, err := a.params(system, user, schema, effort)
	if err != nil {
		return "", "", "", err
	}
	msg, err := a.client.Messages.New(ctx, p)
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

// StreamJSON runs one streaming call (D-05). onText gets each text_delta of a text block.
// thinking_delta and signature_delta are skipped. The stop reason and the refusal
// explanation come from message_delta. An error event in the stream returns an error.
// ctx cancels the HTTP call (D-05 F7).
func (a *Anthropic) StreamJSON(ctx context.Context, name, system, user string, schema map[string]any, effort string, onText func(string)) (text, stopReason, refusal string, err error) {
	p, err := a.params(system, user, schema, effort)
	if err != nil {
		return "", "", "", err
	}
	stream := a.client.Messages.NewStreaming(ctx, p)
	defer func() { _ = stream.Close() }()

	textBlocks := map[int64]bool{}
	var b strings.Builder
	write := func(s string) {
		if s == "" {
			return
		}
		b.WriteString(s)
		onText(s)
	}
	for stream.Next() {
		ev := stream.Current()
		switch ev.Type {
		case "content_block_start":
			if ev.ContentBlock.Type == "text" {
				textBlocks[ev.Index] = true
				write(ev.ContentBlock.Text)
			}
		case "content_block_delta":
			if textBlocks[ev.Index] && ev.Delta.Type == "text_delta" {
				write(ev.Delta.Text)
			}
		case "message_delta":
			stopReason = string(ev.Delta.StopReason)
			if stopReason == "refusal" {
				refusal = ev.Delta.StopDetails.Explanation
			}
		}
	}
	if err := stream.Err(); err != nil {
		return "", "", "", fmt.Errorf("llm: %s: %w", name, err)
	}
	return b.String(), stopReason, refusal, nil
}
