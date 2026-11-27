package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Name of the content call. Same value as content.CallName. llm does not import content outside tests.
const contentCall = "content"

// mockPercentRe reads the discount of the brief: %N, N% or yüzde N.
var mockPercentRe = regexp.MustCompile(`(?i)%(\d+)|(\d+)%|yüzde\s+(\d+)`)

// mockChunkRunes is the size of one streamed text delta.
const mockChunkRunes = 12

// StreamJSON streams fixed content in parts. The discount comes from the brief. Only name "content" is known.
// ChunkDelay waits between parts, so the UI shows the stream. Tests leave it 0.
func (m Mock) StreamJSON(ctx context.Context, name, _, user string, _ map[string]any, _ string, onText func(string)) (string, string, string, error) {
	if err := ctx.Err(); err != nil {
		return "", "", "", err
	}
	if name != contentCall {
		return "", "", "", fmt.Errorf("llm: mock does not know call %q", name)
	}
	brief := user
	if mm := briefRe.FindStringSubmatch(user); mm != nil {
		brief = mm[1]
	}
	discount := 0
	if mm := mockPercentRe.FindStringSubmatch(brief); mm != nil {
		for _, g := range mm[1:] {
			if n, err := strconv.Atoi(g); err == nil && n > 0 && n <= 100 {
				discount = n
				break
			}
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
