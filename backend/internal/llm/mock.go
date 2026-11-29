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

// Mock is a deterministic LLM for tests and for runs without an API key (D-01).
// It is visible in the UI and in /readyz (D-09). It reads keywords, not meaning.
type Mock struct {
	ChunkDelay time.Duration // wait between streamed parts. Zero in tests.
}

var (
	daysRe   = regexp.MustCompile(`(\d+)\s*gun`)
	weeksRe  = regexp.MustCompile(`(\d+)\s*hafta`)
	monthsRe = regexp.MustCompile(`(\d+)\s*ay\b`)
	cartRe   = regexp.MustCompile(`sepet`)
	notBuyRe = regexp.MustCompile(`(satin alma(yan|mis)|alisveris yapma(yan|mis))`)
	buyRe    = regexp.MustCompile(`(satin alan|alisveris yapan)`)
	briefRe  = regexp.MustCompile(`(?s)<brief>(.*?)</brief>`)
)

// Same city list as segment.Cities. llm does not import segment outside tests.
var mockCities = []string{"istanbul", "ankara", "izmir", "bursa", "antalya",
	"adana", "konya", "gaziantep", "kocaeli", "eskisehir"}

var fold = strings.NewReplacer("İ", "i", "I", "i", "ı", "i", "ş", "s", "Ş", "s",
	"ğ", "g", "Ğ", "g", "ü", "u", "Ü", "u", "ö", "o", "Ö", "o", "ç", "c", "Ç", "c")

// CompleteJSON answers by keywords. Only name "segment_rule" is known.
func (Mock) CompleteJSON(ctx context.Context, name, _, user string, _ map[string]any, _ string) (string, string, string, error) {
	if err := ctx.Err(); err != nil {
		return "", "", "", err
	}
	if name != "segment_rule" {
		return "", "", "", fmt.Errorf("llm: mock does not know call %q", name)
	}
	brief := user
	if m := briefRe.FindStringSubmatch(user); m != nil {
		brief = m[1] // A repair prompt also holds the previous answer and the errors. Read the brief only.
	}
	switch mockTrigger(brief, callSegment) {
	case triggerRefused:
		return "", "refusal", mockRefusal, nil
	case triggerTimeout:
		// Returns at once. A reviewer does not wait for the real 60 s timeout.
		return "", "", "", context.DeadlineExceeded
	case triggerNeedsReview:
		// A rule that the validator rejects (days over 365), on every attempt. The repair loop runs in full.
		return `{"result":{"kind":"rule","predicates":[{"type":"abandoned_cart","days":999}]}}`, "end_turn", "", nil
	}
	text := strings.ToLower(fold.Replace(brief))

	days := 30
	switch {
	case daysRe.MatchString(text):
		days = atoi(daysRe.FindStringSubmatch(text)[1])
	case weeksRe.MatchString(text):
		days = 7 * atoi(weeksRe.FindStringSubmatch(text)[1])
	case monthsRe.MatchString(text):
		days = 30 * atoi(monthsRe.FindStringSubmatch(text)[1])
	}
	if days < 1 || days > 365 {
		days = 30
	}

	var preds []map[string]any
	cart := cartRe.MatchString(text)
	if cart {
		preds = append(preds, map[string]any{"type": "abandoned_cart", "days": days})
	}
	var cities []string
	for _, c := range mockCities {
		if strings.Contains(text, c) {
			cities = append(cities, c)
		}
	}
	if len(cities) > 0 {
		preds = append(preds, map[string]any{"type": "city_in", "cities": cities})
	}
	if !cart {
		switch {
		case notBuyRe.MatchString(text):
			preds = append(preds, map[string]any{"type": "no_purchase_within", "days": days})
		case buyRe.MatchString(text):
			preds = append(preds, map[string]any{"type": "purchased_within", "days": days})
		}
	}

	var result map[string]any
	if len(preds) == 0 {
		result = map[string]any{"kind": "unsupported",
			"reason": "Bu istek mevcut koşullarla (sepet, şehir, satın alma) ifade edilemiyor."}
	} else {
		result = map[string]any{"kind": "rule", "predicates": preds}
	}
	b, err := json.Marshal(map[string]any{"result": result})
	if err != nil {
		return "", "", "", err
	}
	return string(b), "end_turn", "", nil
}

func atoi(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0
	}
	return n
}
