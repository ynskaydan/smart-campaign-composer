package llm

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// serve starts a fake Messages API. It records the request body and answers with reply.
func serve(t *testing.T, reply string) (*Anthropic, *map[string]any) {
	t.Helper()
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" {
			t.Errorf("path = %s", r.URL.Path)
		}
		// SDK v2.9.0 sends the key as a Bearer token (option.WithAPIKey). `make test-api` proves the API accepts it.
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("authorization header = %q", r.Header.Get("Authorization"))
		}
		b, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(b, &got); err != nil {
			t.Errorf("body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(reply))
	}))
	t.Cleanup(srv.Close)
	return NewAnthropic("test-key", "claude-sonnet-5-5", srv.URL), &got
}

const okReply = `{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-5-5",
"content":[{"type":"thinking","thinking":"","signature":"sig"},{"type":"text","text":"{\"result\":"},{"type":"text","text":"1}"}],
"stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":1}}`

func TestAnthropicRequestShape(t *testing.T) {
	a, got := serve(t, okReply)
	schema := map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false}
	text, stop, refusal, err := a.CompleteJSON(context.Background(), "segment_rule", "SYS", "USER", schema, "medium")
	if err != nil {
		t.Fatal(err)
	}
	// Only text blocks are joined. The thinking block is skipped.
	if text != `{"result":1}` || stop != "end_turn" || refusal != "" {
		t.Fatalf("text=%q stop=%q refusal=%q", text, stop, refusal)
	}
	req := *got
	if req["model"] != "claude-sonnet-5-5" {
		t.Errorf("model = %v", req["model"])
	}
	for _, forbidden := range []string{"thinking", "tool_choice", "tools", "temperature", "top_p", "top_k", "stream"} {
		if v, ok := req[forbidden]; ok && v != false {
			t.Errorf("request must not send %q (D-03, D-05), got %v", forbidden, v)
		}
	}
	oc, _ := req["output_config"].(map[string]any)
	if oc["effort"] != "medium" {
		t.Errorf("effort = %v", oc["effort"])
	}
	f, _ := oc["format"].(map[string]any)
	if f["type"] != "json_schema" || f["schema"] == nil {
		t.Errorf("format = %v", f)
	}
	if req["system"] == nil {
		t.Error("system missing")
	}
	msgs, _ := req["messages"].([]any)
	if len(msgs) != 1 {
		t.Fatalf("messages = %v", msgs)
	}
	if !strings.Contains(string(mustJSON(msgs[0])), "USER") {
		t.Errorf("user message = %v", msgs[0])
	}
	if mt, _ := req["max_tokens"].(float64); mt < 1000 {
		t.Errorf("max_tokens = %v", req["max_tokens"])
	}
}

func TestAnthropicRefusal(t *testing.T) {
	a, _ := serve(t, `{"id":"m","type":"message","role":"assistant","model":"claude-sonnet-5-5","content":[],
"stop_reason":"refusal","stop_sequence":null,"stop_details":{"type":"refusal","category":"cyber","explanation":"Not allowed."},
"usage":{"input_tokens":1,"output_tokens":0}}`)
	_, stop, refusal, err := a.CompleteJSON(context.Background(), "segment_rule", "s", "u", map[string]any{"type": "object"}, "low")
	if err != nil {
		t.Fatal(err)
	}
	if stop != "refusal" || refusal != "Not allowed." {
		t.Fatalf("stop=%q refusal=%q", stop, refusal)
	}
}

func TestAnthropicAPIErrorIsReturned(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"type":"error","error":{"type":"invalid_request_error","message":"bad schema"}}`))
	}))
	defer srv.Close()
	a := NewAnthropic("k", "claude-sonnet-5-5", srv.URL)
	_, _, _, err := a.CompleteJSON(context.Background(), "segment_rule", "s", "u", map[string]any{"type": "object"}, "low")
	if err == nil || !strings.Contains(err.Error(), "bad schema") {
		t.Fatalf("got %v", err)
	}
}

func TestAnthropicRejectsUnknownEffort(t *testing.T) {
	a, _ := serve(t, okReply)
	if _, _, _, err := a.CompleteJSON(context.Background(), "x", "s", "u", map[string]any{}, "turbo"); err == nil {
		t.Fatal("want error")
	}
}

func mustJSON(v any) []byte { b, _ := json.Marshal(v); return b }

// The client uses only what the app passes. Environment values of the SDK must not change it.
func TestAnthropicIgnoresSDKEnvironment(t *testing.T) {
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "env-token")
	t.Setenv("ANTHROPIC_BASE_URL", "http://127.0.0.1:1")
	t.Setenv("ANTHROPIC_PROFILE", "nope")
	a, _ := serve(t, okReply) // checks Authorization == "Bearer test-key" and the path
	if _, _, _, err := a.CompleteJSON(context.Background(), "x", "s", "u", map[string]any{"type": "object"}, "low"); err != nil {
		t.Fatal(err)
	}
}

func TestAnthropicBaseURLIsFixedWhenEmpty(t *testing.T) {
	t.Setenv("ANTHROPIC_BASE_URL", "https://evil.example")
	if got := NewAnthropic("k", "claude-sonnet-5-5", "").baseURL; got != defaultBaseURL {
		t.Fatalf("baseURL = %q, want %q", got, defaultBaseURL)
	}
}
