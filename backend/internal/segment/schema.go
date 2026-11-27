package segment

// OutputSchema returns the JSON Schema for structured outputs (D-03).
// It uses only the API subset: no minLength, maxLength, minimum, maximum,
// oneOf or recursion. anyOf sits in its own object, as the value of "result".
// Bounds are checked by Validate.
func OutputSchema() map[string]any {
	cityEnum := make([]any, len(Cities))
	for i, c := range Cities {
		cityEnum[i] = c
	}
	// One predicate: its type and one value field. Every property is required (API subset).
	pred := func(typ PredicateType, field string, schema map[string]any) map[string]any {
		return map[string]any{
			"type": "object",
			"properties": map[string]any{
				"type": map[string]any{"type": "string", "enum": []any{string(typ)}},
				field:  schema,
			},
			"required":             []any{"type", field},
			"additionalProperties": false,
		}
	}
	days := map[string]any{"type": "integer"}
	cities := map[string]any{"type": "array", "items": map[string]any{"type": "string", "enum": cityEnum}}

	rule := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"kind": map[string]any{"type": "string", "enum": []any{string(KindRule)}},
			"predicates": map[string]any{"type": "array", "items": map[string]any{
				"anyOf": []any{
					pred(AbandonedCart, "days", days),
					pred(CityIn, "cities", cities),
					pred(PurchasedWithin, "days", days),
					pred(NoPurchaseWithin, "days", days),
				}}},
		},
		"required": []any{"kind", "predicates"}, "additionalProperties": false,
	}
	unsupported := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"kind":   map[string]any{"type": "string", "enum": []any{string(KindUnsupported)}},
			"reason": map[string]any{"type": "string"},
		},
		"required": []any{"kind", "reason"}, "additionalProperties": false,
	}
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"result": map[string]any{"anyOf": []any{rule, unsupported}},
		},
		"required": []any{"result"}, "additionalProperties": false,
	}
}
