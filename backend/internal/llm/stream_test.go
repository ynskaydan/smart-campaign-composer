package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// sse writes one server-sent event.
func sse(w io.Writer, typ, data string) {
	_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", typ, data)
}

// serveStream starts a fake Messages API that answers with the given events. It records the request body.
func serveStream(t *testing.T, events [][2]string) (*Anthropic, *map[string]any) {
	t.Helper()
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" {
			t.Errorf("path = %s", r.URL.Path)
		}
		b, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(b, &got); err != nil {
			t.Errorf("body: %v", err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, e := range events {
			sse(w, e[0], e[1])
		}
	}))
	t.Cleanup(srv.Close)
	return NewAnthropic("test-key", "claude-sonnet-5-5", srv.URL), &got
}

const msgStart = `{"type":"message_start","message":{"id":"m","type":"message","role":"assistant","model":"claude-sonnet-5-5","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":0}}}`

func stopEvent(reason, details string) [2]string {
	if details == "" {
		details = "null"
	}
	return [2]string{"message_delta", `{"type":"message_delta","delta":{"stop_reason":"` + reason + `","stop_sequence":null,"stop_details":` + details + `},"usage":{"output_tokens":5}}`}
}

func textDelta(i int, s string) [2]string {
	b, _ := json.Marshal(s)
	return [2]string{"content_block_delta", fmt.Sprintf(`{"type":"content_block_delta","index":%d,"delta":{"type":"text_delta","text":%s}}`, i, b)}
}

// A thinking block comes first. Only the text_delta of the text block reaches onText (D-05).
func TestStreamJSONReadsOnlyTextBlock(t *testing.T) {
	a, got := serveStream(t, [][2]string{
		{"message_start", msgStart},
		{"content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}`},
		{"content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"{\"sms_text\":\"WRONG\"}"}}`},
		{"content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"sig"}}`},
		{"content_block_stop", `{"type":"content_block_stop","index":0}`},
		{"ping", `{"type":"ping"}`},
		{"content_block_start", `{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`},
		textDelta(1, `{"sms_text":"Mer`),
		textDelta(1, `haba ş"}`),
		{"content_block_stop", `{"type":"content_block_stop","index":1}`},
		stopEvent("end_turn", ""),
		{"message_stop", `{"type":"message_stop"}`},
	})
	var deltas []string
	text, stop, refusal, err := a.StreamJSON(context.Background(), "content", "SYS", "USER",
		map[string]any{"type": "object"}, "low", func(s string) { deltas = append(deltas, s) })
	if err != nil {
		t.Fatal(err)
	}
	if text != `{"sms_text":"Merhaba ş"}` || stop != "end_turn" || refusal != "" {
		t.Fatalf("text=%q stop=%q refusal=%q", text, stop, refusal)
	}
	if len(deltas) != 2 {
		t.Fatalf("deltas = %q", deltas)
	}
	req := *got
	if req["stream"] != true {
		t.Errorf("stream = %v", req["stream"])
	}
	for _, forbidden := range []string{"thinking", "tool_choice", "tools", "temperature", "top_p", "top_k"} {
		if _, ok := req[forbidden]; ok {
			t.Errorf("request must not send %q (D-05)", forbidden)
		}
	}
	oc, _ := req["output_config"].(map[string]any)
	f, _ := oc["format"].(map[string]any)
	if oc["effort"] != "low" || f["type"] != "json_schema" {
		t.Errorf("output_config = %v", oc)
	}
}

func TestStreamJSONRefusal(t *testing.T) {
	a, _ := serveStream(t, [][2]string{
		{"message_start", msgStart},
		stopEvent("refusal", `{"type":"refusal","category":"cyber","explanation":"Not allowed."}`),
		{"message_stop", `{"type":"message_stop"}`},
	})
	_, stop, refusal, err := a.StreamJSON(context.Background(), "content", "s", "u", map[string]any{"type": "object"}, "low", func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	if stop != "refusal" || refusal != "Not allowed." {
		t.Fatalf("stop=%q refusal=%q", stop, refusal)
	}
}

func TestStreamJSONMaxTokens(t *testing.T) {
	a, _ := serveStream(t, [][2]string{
		{"message_start", msgStart},
		{"content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`},
		textDelta(0, `{"sms_text":"cut`),
		stopEvent("max_tokens", ""),
		{"message_stop", `{"type":"message_stop"}`},
	})
	text, stop, _, err := a.StreamJSON(context.Background(), "content", "s", "u", map[string]any{"type": "object"}, "low", func(string) {})
	if err != nil || stop != "max_tokens" || text != `{"sms_text":"cut` {
		t.Fatalf("text=%q stop=%q err=%v", text, stop, err)
	}
}

// An error event in the middle of the stream is an error. The caller does not repair it.
func TestStreamJSONErrorEvent(t *testing.T) {
	a, _ := serveStream(t, [][2]string{
		{"message_start", msgStart},
		{"content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`},
		textDelta(0, `{"sms`),
		{"error", `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`},
	})
	_, _, _, err := a.StreamJSON(context.Background(), "content", "s", "u", map[string]any{"type": "object"}, "low", func(string) {})
	if err == nil || !strings.Contains(err.Error(), "Overloaded") {
		t.Fatalf("err = %v", err)
	}
}

func TestStreamJSONHTTPError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"type":"error","error":{"type":"invalid_request_error","message":"bad schema"}}`))
	}))
	defer srv.Close()
	a := NewAnthropic("k", "claude-sonnet-5-5", srv.URL)
	_, _, _, err := a.StreamJSON(context.Background(), "content", "s", "u", map[string]any{"type": "object"}, "low", func(string) {})
	if err == nil || !strings.Contains(err.Error(), "bad schema") {
		t.Fatalf("err = %v", err)
	}
}

func TestStreamJSONRejectsUnknownEffort(t *testing.T) {
	a, _ := serveStream(t, nil)
	if _, _, _, err := a.StreamJSON(context.Background(), "content", "s", "u", map[string]any{}, "turbo", func(string) {}); err == nil {
		t.Fatal("want error")
	}
}
