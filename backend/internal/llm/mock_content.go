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
// It writes every set that the schema asks for (D-14, D-15). Variant b has a different angle and the same facts.
// A set in language en is in English, with the discount written as N%.
// ChunkDelay waits between parts, so the UI shows the stream. Tests leave it 0.
func (m Mock) StreamJSON(ctx context.Context, name, _, user string, schema map[string]any, _ string, onText func(string)) (string, string, string, error) {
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
	trigger := mockTrigger(brief, callContent)
	switch trigger {
	case triggerRefused:
		return "", "refusal", mockRefusal, nil
	case triggerTimeout:
		return "", "", "", context.DeadlineExceeded // At once, no wait for the real 90 s timeout.
	}
	needsReview := trigger == triggerNeedsReview

	// The first percentage of the brief, read with the validator function. Every format it finds works here.
	discount := 0
	for _, n := range content.BriefPercents(brief) {
		if n > 0 && n <= 100 {
			discount = n
			break
		}
	}

	sets := setsOfSchema(schema)
	var b strings.Builder
	b.WriteString("{")
	// The schema order is kept: set by set, SMS first, so the UI streams in reading order.
	for _, set := range sets {
		sms, subject, body := mockTexts(set, discount)
		if needsReview {
			// An SMS over 160 runes is a blocking issue on every attempt, so the repair budget runs out.
			sms = "Merhaba {{first_name}}, " + strings.Repeat("sepetindeki ürünler seni bekliyor. ", 6)
		}
		for _, f := range []struct{ base, text string }{{content.FieldSMS, sms}, {content.FieldSubject, subject}, {content.FieldBody, body}} {
			if err := writeField(&b, content.FieldName(f.base, set), f.text); err != nil {
				return "", "", "", err
			}
		}
	}
	if err := writeField(&b, content.FieldDiscount, discount); err != nil {
		return "", "", "", err
	}
	b.WriteString("}")
	text := b.String()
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

// setsOfSchema returns the known sets whose fields are in the schema, in table order. No schema: variant a only.
func setsOfSchema(schema map[string]any) []content.Set {
	props, _ := schema["properties"].(map[string]any)
	var out []content.Set
	for _, set := range content.KnownSets() {
		if _, ok := props[content.FieldName(content.FieldSMS, set)]; ok {
			out = append(out, set)
		}
	}
	if len(out) == 0 {
		return content.RequiredSets(false)
	}
	return out
}

// writeField appends one JSON member. The first member has no comma: the builder holds only "{" then.
func writeField(b *strings.Builder, name string, v any) error {
	key, err := json.Marshal(name)
	if err != nil {
		return err
	}
	val, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if b.Len() > 1 {
		b.WriteString(",")
	}
	b.Write(key)
	b.WriteString(":")
	b.Write(val)
	return nil
}

// mockTexts returns the SMS, the subject and the body of a variant. discount 0: no percentage in the text.
func mockTexts(set content.Set, discount int) (sms, subject, body string) {
	variant := set.Variant
	if set.Lang == content.LangEN {
		return mockTextsEN(variant, discount)
	}
	d := "%" + strconv.Itoa(discount)
	switch {
	case variant == content.VariantB && discount > 0:
		return "{{first_name}}, fırsatı kaçırma! Sepetin için bugün " + d + " indirim seni bekliyor.",
			"Sepetinde " + d + " indirim var, {{first_name}}",
			"Merhaba {{first_name}},\n\nBu fırsat kısa süre geçerli. Sepetindeki ürünler için " + d +
				" indirimle alışverişini hemen tamamla.\n\nGörüşmek üzere!"
	case variant == content.VariantB:
		return "{{first_name}}, sepetin seni özledi! Alışverişini bugün tamamla.",
			"Sepetin seni özledi, {{first_name}}",
			"Merhaba {{first_name}},\n\nSepetindeki ürünler seni özledi. Alışverişini bugün tamamlayabilirsin.\n\nGörüşmek üzere!"
	case discount > 0:
		return "Merhaba {{first_name}}, sepetindeki ürünler seni bekliyor. Bugün " + d + " indirimle tamamla!",
			"{{first_name}}, sepetine özel " + d + " indirim",
			"Merhaba {{first_name}},\n\nSepetine eklediğin ürünler hâlâ seni bekliyor. Bugün " + d +
				" indirimle alışverişini tamamlayabilirsin.\n\nİyi alışverişler!"
	}
	return "Merhaba {{first_name}}, sepetindeki ürünler seni bekliyor. Alışverişini bugün tamamla!",
		"{{first_name}}, sepetin seni bekliyor",
		"Merhaba {{first_name}},\n\nSepetine eklediğin ürünler hâlâ seni bekliyor. Alışverişini bugün tamamlayabilirsin.\n\nİyi alışverişler!"
}

// mockTextsEN is the English form of mockTexts. The discount is written as N% (D-15).
func mockTextsEN(variant string, discount int) (sms, subject, body string) {
	d := strconv.Itoa(discount) + "%"
	switch {
	case variant == content.VariantB && discount > 0:
		return "{{first_name}}, do not miss it! " + d + " off is waiting for your cart today.",
			d + " off is in your cart, {{first_name}}",
			"Hi {{first_name}},\n\nThis offer ends soon. Finish your order now and get " + d + " off.\n\nSee you soon!"
	case variant == content.VariantB:
		return "{{first_name}}, your cart misses you! Finish your order today.",
			"Your cart misses you, {{first_name}}",
			"Hi {{first_name}},\n\nThe items in your cart miss you. You can finish your order today.\n\nSee you soon!"
	case discount > 0:
		return "Hi {{first_name}}, your cart is waiting. Finish today and get " + d + " off!",
			"{{first_name}}, " + d + " off for your cart",
			"Hi {{first_name}},\n\nThe items you added are still waiting for you. Finish your order today and get " + d +
				" off.\n\nHappy shopping!"
	}
	return "Hi {{first_name}}, your cart is waiting. Finish your order today!",
		"{{first_name}}, your cart is waiting",
		"Hi {{first_name}},\n\nThe items you added are still waiting for you. You can finish your order today.\n\nHappy shopping!"
}
