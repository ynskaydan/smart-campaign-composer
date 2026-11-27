//go:build apitest

package llm_test

// Real Claude API tests. Run with: ANTHROPIC_API_KEY=... make test-api
// `make test` never builds this file (CLAUDE.md, testing rules).
// A missing key fails the test. It never skips.

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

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
