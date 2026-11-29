package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/ynskaydan/smart-campaign-composer/backend/internal/content"
)

// mockChunkRunes is the size of one streamed text delta.
const mockChunkRunes = 12

// StreamJSON streams fixed content in parts. The discount comes from the brief. Only name "content" is known.
// ChunkDelay waits between parts, so the UI shows the stream. Tests leave it 0.
func (m Mock) StreamJSON(ctx context.Context, name, _, user string, _ map[string]any, _ string, onText func(string)) (string, string, string, error) {
	if err := ctx.Err(); err != nil {
		return "", "", "", err
	}
	if name != content.CallName {
		return "", "", "", fmt.Errorf("llm: mock does not know call %q", name)
	}
	brief := user
	if mm := briefRe.FindStringSubmatch(user); mm != nil {
		brief = mm[1]
	}
	switch mockTrigger(brief, callContent) {
	case triggerRefused:
		return "", "refusal", mockRefusal, nil
	case triggerTimeout:
		return "", "", "", context.DeadlineExceeded // At once, no wait for the real 90 s timeout.
	}
	needsReview := mockTrigger(brief, callContent) == triggerNeedsReview

	// The first percentage of the brief, read with the validator function. Every format it finds works here.
	discount := 0
	for _, n := range content.BriefPercents(brief) {
		if n > 0 && n <= 100 {
			discount = n
			break
		}
	}

	// A struct keeps the field order of the schema: the SMS streams first.
	var out struct {
		SMSText         string `json:"sms_text"`
		EmailSubject    string `json:"email_subject"`
		EmailBody       string `json:"email_body"`
		DiscountPercent int    `json:"discount_percent"`
	}
	out.DiscountPercent = discount
	if discount > 0 {
		d := "%" + strconv.Itoa(discount)
		out.SMSText = "Merhaba {{first_name}}, sepetindeki ürünler seni bekliyor. Bugün " + d + " indirimle tamamla!"
		out.EmailSubject = "{{first_name}}, sepetine özel " + d + " indirim"
		out.EmailBody = "Merhaba {{first_name}},\n\nSepetine eklediğin ürünler hâlâ seni bekliyor. Bugün " + d +
			" indirimle alışverişini tamamlayabilirsin.\n\nİyi alışverişler!"
	} else {
		out.SMSText = "Merhaba {{first_name}}, sepetindeki ürünler seni bekliyor. Alışverişini bugün tamamla!"
		out.EmailSubject = "{{first_name}}, sepetin seni bekliyor"
		out.EmailBody = "Merhaba {{first_name}},\n\nSepetine eklediğin ürünler hâlâ seni bekliyor. Alışverişini bugün tamamlayabilirsin.\n\nİyi alışverişler!"
	}
	if needsReview {
		// An SMS over 160 runes is a blocking issue on every attempt, so the repair budget runs out.
		out.SMSText = "Merhaba {{first_name}}, " + strings.Repeat("sepetindeki ürünler seni bekliyor. ", 6)
	}
	b, err := json.Marshal(out)
	if err != nil {
		return "", "", "", err
	}
	text := string(b)
	runes := []rune(text)
	var sent strings.Builder
	for i := 0; i < len(runes); i += mockChunkRunes {
		if m.ChunkDelay > 0 {
			select {
			case <-ctx.Done():
				return "", "", "", ctx.Err()
			case <-time.After(m.ChunkDelay):
			}
		}
		part := string(runes[i:min(i+mockChunkRunes, len(runes))])
		sent.WriteString(part)
		onText(part)
	}
	return sent.String(), "end_turn", "", nil
}
