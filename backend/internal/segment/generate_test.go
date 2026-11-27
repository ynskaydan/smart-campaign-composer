package segment

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type call struct {
	name, system, user, effort string
	schema                     map[string]any
}

type fakeCompleter struct {
	replies []fakeReply
	calls   []call
}

type fakeReply struct {
	text, stop, refusal string
	err                 error
}

func (f *fakeCompleter) CompleteJSON(_ context.Context, name, system, user string, schema map[string]any, effort string) (string, string, string, error) {
	f.calls = append(f.calls, call{name, system, user, effort, schema})
	if len(f.calls) > len(f.replies) {
		return "", "", "", errors.New("fake: no reply left")
	}
	r := f.replies[len(f.calls)-1]
	return r.text, r.stop, r.refusal, r.err
}

func end(text string) fakeReply { return fakeReply{text: text, stop: "end_turn"} }

const (
	validRule   = `{"result":{"kind":"rule","predicates":[{"type":"abandoned_cart","days":30}]}}`
	unsupported = `{"result":{"kind":"unsupported","reason":"Doğum günü verisi yok."}}`
	badJSON     = `{"result":`
	badRule     = `{"result":{"kind":"rule","predicates":[{"type":"abandoned_cart","days":999}]}}`
	empty       = `{"result":{"kind":"rule","predicates":[]}}`
)

func TestGenerate(t *testing.T) {
	apiErr := errors.New("429 rate limited")
	tests := []struct {
		name      string
		replies   []fakeReply
		wantCalls int
		wantKind  Kind
		check     func(t *testing.T, err error)
	}{
		{"valid rule", []fakeReply{end(validRule)}, 1, KindRule, nil},
		{"unsupported is final, no repair", []fakeReply{end(unsupported)}, 1, KindUnsupported, nil},
		{"invalid JSON repaired on try 2", []fakeReply{end(badJSON), end(validRule)}, 2, KindRule, nil},
		{"invalid rule repaired on try 3", []fakeReply{end(badRule), end(empty), end(validRule)}, 3, KindRule, nil},
		{"3 invalid outputs: needs review", []fakeReply{end(badRule), end(badJSON), end(empty)}, 3, "",
			func(t *testing.T, err error) {
				var nr *ErrNeedsReview
				if !errors.As(err, &nr) {
					t.Fatalf("want ErrNeedsReview, got %v", err)
				}
				if nr.LastOutput != empty || len(nr.Errors) == 0 {
					t.Fatalf("got %+v", nr)
				}
			}},
		{"API error: no repair", []fakeReply{{err: apiErr}}, 1, "",
			func(t *testing.T, err error) {
				if !errors.Is(err, apiErr) {
					t.Fatalf("got %v", err)
				}
			}},
		{"API error during repair passes through", []fakeReply{end(badRule), {err: apiErr}}, 2, "",
			func(t *testing.T, err error) {
				if !errors.Is(err, apiErr) {
					t.Fatalf("got %v", err)
				}
			}},
		{"refusal: no parse, no repair",
			[]fakeReply{{text: validRule, stop: "refusal", refusal: "policy"}}, 1, "",
			func(t *testing.T, err error) {
				var r *ErrRefused
				if !errors.As(err, &r) || r.Reason != "policy" {
					t.Fatalf("got %v", err)
				}
			}},
		{"max_tokens: no parse, no repair",
			[]fakeReply{{text: validRule, stop: "max_tokens"}}, 1, "",
			func(t *testing.T, err error) {
				if !errors.Is(err, ErrMaxTokens) {
					t.Fatalf("got %v", err)
				}
			}},
		{"other stop reason is not parsed",
			[]fakeReply{{text: validRule, stop: "pause_turn"}}, 1, "",
			func(t *testing.T, err error) {
				if !errors.Is(err, ErrUnexpectedStop) {
					t.Fatalf("got %v", err)
				}
			}},
		{"refusal during repair", []fakeReply{end(badRule), {stop: "refusal", refusal: "x"}}, 2, "",
			func(t *testing.T, err error) {
				var r *ErrRefused
				if !errors.As(err, &r) {
					t.Fatalf("got %v", err)
				}
			}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeCompleter{replies: tc.replies}
			res, err := Generate(context.Background(), f, "Son 30 günde sepetini terk edenlere indirim")
			if len(f.calls) != tc.wantCalls {
				t.Fatalf("calls = %d, want %d", len(f.calls), tc.wantCalls)
			}
			if tc.check != nil {
				tc.check(t, err)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if res.Kind != tc.wantKind {
				t.Fatalf("kind = %q, want %q", res.Kind, tc.wantKind)
			}
		})
	}
}

func TestGenerateRequestShape(t *testing.T) {
	f := &fakeCompleter{replies: []fakeReply{end(validRule)}}
	brief := "İstanbul'daki sepet terk edenler"
	if _, err := Generate(context.Background(), f, brief); err != nil {
		t.Fatal(err)
	}
	c := f.calls[0]
	if c.name != "segment_rule" || c.effort != "medium" {
		t.Errorf("name=%q effort=%q", c.name, c.effort)
	}
	if !strings.Contains(c.user, brief) {
		t.Errorf("brief missing in user message: %q", c.user)
	}
	if c.system == "" || strings.Contains(c.system, brief) {
		t.Error("system prompt must be fixed and must not hold the brief")
	}
	if c.schema == nil {
		t.Error("schema missing")
	}
}

func TestRepairPromptCarriesErrorsAndPreviousOutput(t *testing.T) {
	f := &fakeCompleter{replies: []fakeReply{end(badRule), end(validRule)}}
	if _, err := Generate(context.Background(), f, "brief X"); err != nil {
		t.Fatal(err)
	}
	u := f.calls[1].user
	for _, want := range []string{"brief X", badRule, "days must be 1..365"} {
		if !strings.Contains(u, want) {
			t.Errorf("repair prompt misses %q:\n%s", want, u)
		}
	}
}

func TestGenerateRejectsEmptyBrief(t *testing.T) {
	f := &fakeCompleter{}
	if _, err := Generate(context.Background(), f, "   "); err == nil {
		t.Fatal("want error")
	}
	if len(f.calls) != 0 {
		t.Fatal("must not call the LLM")
	}
}
