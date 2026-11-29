package llm

import "strings"

// Failure triggers of the mock (D-09). A reviewer without an API key can reach the
// refused, needs_review and timeout states with a fixed marker in the brief.
// The marker is per call: "[[mock:segment-refused]]" acts on the segment call only.
// The stored brief goes to the content call, so a content marker passes the segment step.
// Only the mock reads markers. llm.Anthropic ignores them.
const (
	triggerRefused     = "refused"
	triggerNeedsReview = "needs-review"
	triggerTimeout     = "timeout"

	callSegment = "segment"
	callContent = "content"
)

// mockTrigger returns the failure that the brief asks for in this call, or "".
func mockTrigger(brief, call string) string {
	for _, kind := range []string{triggerRefused, triggerNeedsReview, triggerTimeout} {
		if strings.Contains(brief, "[[mock:"+call+"-"+kind+"]]") {
			return kind
		}
	}
	return ""
}

// mockRefusal is the explanation that a mock refusal returns.
const mockRefusal = "Mock LLM: istek reddedildi (tetikleyici: refused)."
