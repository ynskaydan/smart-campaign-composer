//go:build apitest

package llm_test

// Real Claude API tests. Run with: ANTHROPIC_API_KEY=... make test-api
// `make test` never builds this file (CLAUDE.md, testing rules).
// A missing key fails the test. It never skips.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ynskaydan/smart-campaign-composer/backend/internal/content"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/llm"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/segment"
)

type counting struct {
	inner segment.Completer
	n     int
}

func (c *counting) CompleteJSON(ctx context.Context, name, system, user string, schema map[string]any, effort string) (string, string, string, error) {
	c.n++
	text, stop, refusal, err := c.inner.CompleteJSON(ctx, name, system, user, schema, effort)
	return text, stop, refusal, err
}

func apiKey(t *testing.T) string {
	t.Helper()
	k := os.Getenv("ANTHROPIC_API_KEY")
	if k == "" {
		t.Fatal("ANTHROPIC_API_KEY is not set")
	}
	return k
}

// The API must accept the segment schema (anyOf inside "result", D-03) on both allowlisted models.
func TestAPISegmentSchemaAccepted(t *testing.T) {
	key := apiKey(t)
	for _, model := range []string{"claude-sonnet-5-5", "claude-opus-5-5"} {
		t.Run(model, func(t *testing.T) {
			if _, err := llm.CheckModel(model); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()

			t.Run("case brief", func(t *testing.T) {
				c := &counting{inner: llm.NewAnthropic(key, model, "")}
				res, err := segment.Generate(ctx, c, "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun.")
				if err != nil {
					// A 400 about the schema shows here with the API message.
					t.Fatalf("Generate: %v", err)
				}
				t.Logf("calls=%d kind=%s text=%q", c.n, res.Kind, describe(res))
				if res.Kind != segment.KindRule {
					t.Fatalf("kind = %q, want rule", res.Kind)
				}
				var cart, istanbul bool
				for _, p := range res.Rule.Predicates {
					cart = cart || (p.Type == segment.AbandonedCart && p.Days == 30)
					istanbul = istanbul || (p.Type == segment.CityIn && strings.Join(p.Cities, ",") == "istanbul")
				}
				if !cart || !istanbul {
					t.Errorf("rule = %+v, want abandoned_cart(30) and city_in(istanbul)", res.Rule)
				}
			})

			t.Run("brief outside the predicates", func(t *testing.T) {
				c := &counting{inner: llm.NewAnthropic(key, model, "")}
				res, err := segment.Generate(ctx, c, "Doğum günü bu ay olan kullanıcılara kupon gönder.")
				if err != nil {
					t.Fatalf("Generate: %v", err)
				}
				// No hard assert on the choice. The log shows if the model refuses to guess.
				t.Logf("calls=%d kind=%s text=%q", c.n, res.Kind, describe(res))
			})
		})
	}
}

func describe(r segment.Result) string {
	if r.Kind == segment.KindUnsupported {
		return r.Reason
	}
	return segment.Describe(r.Rule)
}

// streamCounter records the text deltas, the time to the first delta and the stop reason of each streamed call.
type streamCounter struct {
	inner  content.Streamer
	deltas []int
	firsts []time.Duration
	texts  []string
	stops  []string
}

func (s *streamCounter) StreamJSON(ctx context.Context, name, system, user string, schema map[string]any, effort string, onText func(string)) (string, string, string, error) {
	n := 0
	var first time.Duration
	var joined strings.Builder
	start := time.Now()
	text, stop, refusal, err := s.inner.StreamJSON(ctx, name, system, user, schema, effort, func(d string) {
		if n == 0 {
			first = time.Since(start)
		}
		n++
		joined.WriteString(d)
		onText(d)
	})
	s.deltas = append(s.deltas, n)
	s.firsts = append(s.firsts, first)
	s.texts = append(s.texts, joined.String())
	s.stops = append(s.stops, stop)
	if err == nil && joined.String() != text {
		return "", "", "", fmt.Errorf("joined deltas differ from the returned text")
	}
	return text, stop, refusal, err
}

// D-05: structured output streams as text_delta of a text block. The API must accept the content schema.
func TestAPIContentStreamsTextDelta(t *testing.T) {
	key := apiKey(t)
	for _, model := range []string{"claude-sonnet-5-5", "claude-opus-5-5"} {
		t.Run(model, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			s := &streamCounter{inner: llm.NewAnthropic(key, model, "")}
			in := content.Input{
				Brief:    "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun.",
				RuleText: "son 30 günde sepete ürün ekleyip sonra satın almayan ve İstanbul'da yaşayan",
				Sets:     content.RequiredSets(false),
				Limits:   content.Limits{SMSNameRunes: 29, EmailNameRunes: 29},
			}
			fields := 0
			start := time.Now()
			res, err := content.Generate(ctx, s, in, func(e content.Event) {
				if e.Type == content.EventField {
					fields++
				}
			})
			t.Logf("calls=%d deltas=%v first_delta=%v stops=%v field events=%d time=%s", len(s.deltas), s.deltas, s.firsts, s.stops, fields, time.Since(start))
			var nr *content.ErrNeedsReview
			switch {
			case errors.As(err, &nr):
				t.Logf("needs_review (not a failure of this test): %v", nr)
			case err != nil:
				// A 400 about the schema shows here with the API message.
				t.Fatalf("Generate: %v", err)
			default:
				logBundle(t, res.Content)
			}
			if len(s.deltas) == 0 || s.deltas[0] < 2 {
				t.Fatalf("first call had %v text deltas, want more than 1", s.deltas)
			}
			if s.stops[0] != "end_turn" {
				t.Fatalf("stop_reason = %q", s.stops[0])
			}
			if _, err := content.Decode(s.texts[0], in.Sets); err != nil {
				t.Fatalf("joined text_delta does not decode: %v\n%s", err, s.texts[0])
			}
			if fields < 3 {
				t.Fatalf("field events = %d, the partial parser saw no stream", fields)
			}
		})
	}
}

func logBundle(t *testing.T, b content.Bundle) {
	t.Helper()
	discount := "nil"
	if b.DiscountPercent != nil {
		discount = fmt.Sprint(*b.DiscountPercent)
	}
	t.Logf("discount_percent=%s", discount)
	for _, c := range b.Sets {
		t.Logf("set %s/%s\nsms: %s\nsubject: %s\nbody:\n%s", c.Variant, c.Lang, c.SMSText, c.EmailSubject, c.EmailBody)
	}
}

// D-14, D-15: the A/B schema has 12 text fields (2 variants times 2 languages times 3) and discount_percent.
// The API must accept it and stream it as text_delta. The log has the latency for README ("LLM latency").
// The owner runs this test (make test-api). It spends tokens.
func TestAPIContentABStreamsTextDelta(t *testing.T) {
	key := apiKey(t)
	for _, model := range []string{"claude-sonnet-5-5", "claude-opus-5-5"} {
		t.Run(model, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			s := &streamCounter{inner: llm.NewAnthropic(key, model, "")}
			in := content.Input{
				Brief:    "Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun.",
				RuleText: "son 30 günde sepete ürün ekleyip sonra satın almayan ve İstanbul'da yaşayan",
				Sets:     content.RequiredSets(true),
				Limits:   content.Limits{SMSNameRunes: 29, EmailNameRunes: 29},
			}
			seen := map[string]bool{}
			start := time.Now()
			res, err := content.Generate(ctx, s, in, func(e content.Event) {
				if e.Type == content.EventField {
					seen[content.FieldName(e.Field, content.Set{Variant: e.Variant, Lang: e.Lang})] = true
				}
			})
			t.Logf("calls=%d deltas=%v first_delta=%v stops=%v fields streamed=%d time=%s", len(s.deltas), s.deltas, s.firsts, s.stops, len(seen), time.Since(start))
			var nr *content.ErrNeedsReview
			switch {
			case errors.As(err, &nr):
				t.Logf("needs_review (not a failure of this test): %v", nr)
			case err != nil:
				t.Fatalf("Generate: %v", err) // a 400 about the schema shows here with the API message
			default:
				logBundle(t, res.Content)
				if len(res.Content.Sets) != 4 {
					t.Fatalf("sets = %d, want 4", len(res.Content.Sets))
				}
			}
			if len(s.deltas) == 0 || s.deltas[0] < 2 {
				t.Fatalf("first call had %v text deltas, want more than 1", s.deltas)
			}
			if s.stops[0] != "end_turn" {
				t.Fatalf("stop_reason = %q", s.stops[0])
			}
			if _, err := content.Decode(s.texts[0], in.Sets); err != nil {
				t.Fatalf("joined text_delta does not decode: %v\n%s", err, s.texts[0])
			}
			if len(seen) < 12 {
				t.Fatalf("streamed fields = %d, want all 12 text fields", len(seen))
			}
		})
	}
}
