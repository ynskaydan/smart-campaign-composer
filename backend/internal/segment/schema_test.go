package segment

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// Keywords that the structured outputs API rejects (D-03, CLAUDE.md).
var forbiddenKeywords = []string{"minLength", "maxLength", "minimum", "maximum", "oneOf", "$ref", "$defs", "definitions"}

func TestOutputSchemaUsesOnlyTheAPISubset(t *testing.T) {
	s := OutputSchema()
	// The schema must survive a JSON round trip (the SDK sends it as JSON).
	if _, err := json.Marshal(s); err != nil {
		t.Fatalf("marshal: %v", err)
	}
	walk(t, "#", s)
}

func walk(t *testing.T, path string, node map[string]any) {
	t.Helper()
	for _, k := range forbiddenKeywords {
		if _, ok := node[k]; ok {
			t.Errorf("%s: forbidden keyword %q", path, k)
		}
	}
	if _, ok := node["anyOf"]; ok {
		if _, ok := node["type"]; ok {
			t.Errorf("%s: anyOf next to type", path)
		}
		if _, ok := node["properties"]; ok {
			t.Errorf("%s: anyOf next to properties", path)
		}
		for i, b := range node["anyOf"].([]any) {
			walk(t, path+"/anyOf/"+strconv.Itoa(i), b.(map[string]any))
		}
	}
	if node["type"] == "object" {
		if node["additionalProperties"] != false {
			t.Errorf("%s: additionalProperties must be false", path)
		}
		props, _ := node["properties"].(map[string]any)
		var keys []string
		for k := range props {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		req := map[string]bool{}
		for _, r := range node["required"].([]any) {
			req[r.(string)] = true
		}
		for _, k := range keys {
			if !req[k] {
				t.Errorf("%s: property %q not in required", path, k)
			}
			walk(t, path+"/properties/"+k, props[k].(map[string]any))
		}
	}
	if items, ok := node["items"].(map[string]any); ok {
		walk(t, path+"/items", items)
	}
}

func TestOutputSchemaCoversAllPredicatesAndCities(t *testing.T) {
	b, _ := json.Marshal(OutputSchema())
	s := string(b)
	for _, p := range []PredicateType{AbandonedCart, CityIn, PurchasedWithin, NoPurchaseWithin} {
		if !strings.Contains(s, `"`+string(p)+`"`) {
			t.Errorf("schema misses predicate %q", p)
		}
	}
	for _, c := range Cities {
		if !strings.Contains(s, `"`+c+`"`) {
			t.Errorf("schema misses city %q", c)
		}
	}
}
