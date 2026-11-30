package llm

import (
	"context"
	"errors"
	"testing"

	"github.com/ynskaydan/smart-campaign-composer/backend/internal/content"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/segment"
)

// The failure triggers of the mock (D-09). The tests run the real repair loops.

type countingCompleter struct{ calls int }

func (c *countingCompleter) CompleteJSON(ctx context.Context, name, sys, user string, schema map[string]any, effort string) (string, string, string, error) {
	c.calls++
	return Mock{}.CompleteJSON(ctx, name, sys, user, schema, effort)
}

type countingStreamer struct{ calls int }

func (c *countingStreamer) StreamJSON(ctx context.Context, name, sys, user string, schema map[string]any, effort string, onText func(string)) (string, string, string, error) {
	c.calls++
	return Mock{}.StreamJSON(ctx, name, sys, user, schema, effort, onText)
}

const caseBrief = "Konya'daki sepet terk edenlere %30 indirim hatırlatması gönder. "

func TestMockSegmentTriggers(t *testing.T) {
	tests := []struct {
		marker    string
		wantCalls int
		check     func(t *testing.T, err error)
	}{
		{"[[mock:segment-refused]]", 1, func(t *testing.T, err error) {
			var r *segment.ErrRefused
			if !errors.As(err, &r) || r.Reason == "" {
				t.Fatalf("err = %v, want ErrRefused with a reason", err)
			}
		}},
		{"[[mock:segment-needs-review]]", 3, func(t *testing.T, err error) { // 1 call + 2 repairs (D-05)
			var nr *segment.ErrNeedsReview
			if !errors.As(err, &nr) || len(nr.Errors) == 0 {
				t.Fatalf("err = %v, want ErrNeedsReview with errors", err)
			}
		}},
		{"[[mock:segment-timeout]]", 1, func(t *testing.T, err error) {
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("err = %v, want DeadlineExceeded", err)
			}
		}},
	}
	for _, tc := range tests {
		t.Run(tc.marker, func(t *testing.T) {
			c := &countingCompleter{}
			_, err := segment.Generate(context.Background(), c, caseBrief+tc.marker)
			tc.check(t, err)
			if c.calls != tc.wantCalls {
				t.Fatalf("calls = %d, want %d", c.calls, tc.wantCalls)
			}
		})
	}
}

func TestMockContentTriggers(t *testing.T) {
	in := func(marker string) content.Input {
		return content.Input{
			Brief:    caseBrief + marker,
			RuleText: "Konya",
			Sets:     mockOneSet,
			Limits:   content.Limits{SMSNameRunes: 29, EmailNameRunes: 29},
		}
	}
	tests := []struct {
		marker    string
		wantCalls int
		check     func(t *testing.T, res content.Result, err error)
	}{
		{"[[mock:content-refused]]", 1, func(t *testing.T, _ content.Result, err error) {
			var r *content.ErrRefused
			if !errors.As(err, &r) || r.Reason == "" {
				t.Fatalf("err = %v, want ErrRefused with a reason", err)
			}
		}},
		{"[[mock:content-needs-review]]", 3, func(t *testing.T, _ content.Result, err error) {
			var nr *content.ErrNeedsReview
			if !errors.As(err, &nr) {
				t.Fatalf("err = %v, want ErrNeedsReview", err)
			}
			if !content.HasBlock(nr.Issues) {
				t.Fatalf("issues = %v, want a blocking issue", nr.Issues)
			}
		}},
		{"[[mock:content-timeout]]", 1, func(t *testing.T, _ content.Result, err error) {
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("err = %v, want DeadlineExceeded", err)
			}
		}},
	}
	for _, tc := range tests {
		t.Run(tc.marker, func(t *testing.T) {
			s := &countingStreamer{}
			res, err := content.Generate(context.Background(), s, in(tc.marker), func(content.Event) {})
			tc.check(t, res, err)
			if s.calls != tc.wantCalls {
				t.Fatalf("calls = %d, want %d", s.calls, tc.wantCalls)
			}
		})
	}
}

// A marker acts on its own call only. A content marker passes the segment step.
func TestMockTriggersAreScopedPerCall(t *testing.T) {
	for _, marker := range []string{"[[mock:content-refused]]", "[[mock:content-needs-review]]", "[[mock:content-timeout]]"} {
		if res, err := segment.Generate(context.Background(), Mock{}, caseBrief+marker); err != nil || res.Kind != segment.KindRule {
			t.Fatalf("%s on segment: res=%+v err=%v, want a normal rule", marker, res, err)
		}
	}
	for _, marker := range []string{"[[mock:segment-refused]]", "[[mock:segment-needs-review]]", "[[mock:segment-timeout]]"} {
		in := content.Input{Brief: caseBrief + marker, RuleText: "Konya", Sets: mockOneSet, Limits: content.Limits{SMSNameRunes: 29, EmailNameRunes: 29}}
		if _, err := content.Generate(context.Background(), Mock{}, in, func(content.Event) {}); err != nil {
			t.Fatalf("%s on content: %v, want normal content", marker, err)
		}
	}
}

// A brief without a marker works as before.
func TestMockWithoutMarkerIsUnchanged(t *testing.T) {
	if res, err := segment.Generate(context.Background(), Mock{}, caseBrief); err != nil || res.Kind != segment.KindRule {
		t.Fatalf("res=%+v err=%v", res, err)
	}
}

// The needs-review marker breaks the SMS of every set, so an A/B run ends in needs_review too (D-14).
func TestMockNeedsReviewTwoSets(t *testing.T) {
	in := content.Input{Brief: caseBrief + "[[mock:content-needs-review]]", RuleText: "Konya", Sets: mockTwoSets,
		Limits: content.Limits{SMSNameRunes: 29, EmailNameRunes: 29}}
	_, err := content.Generate(context.Background(), &countingStreamer{}, in, func(content.Event) {})
	var nr *content.ErrNeedsReview
	if !errors.As(err, &nr) {
		t.Fatalf("err = %v, want ErrNeedsReview", err)
	}
	seen := map[string]bool{}
	for _, is := range nr.Issues {
		if is.Code == content.CodeTooLong {
			seen[is.Variant] = true
		}
	}
	if !seen[content.VariantA] || !seen[content.VariantB] {
		t.Fatalf("too_long issues by variant = %v", seen)
	}
}
