package content

// OutputSchema returns the JSON Schema for structured outputs (D-05, D-14).
// It is a flat object: three string fields for each set, and discount_percent.
// Field names come from the fixed table (FieldName). It uses only the API subset:
// no minLength, maxLength, minimum, maximum, oneOf, anyOf or recursion. Validate checks the limits.
func OutputSchema(sets []Set) map[string]any {
	str := map[string]any{"type": "string"}
	props := map[string]any{}
	var required []any
	for _, f := range StreamFields(sets) {
		props[f.Name] = str
		required = append(required, f.Name)
	}
	props[FieldDiscount] = map[string]any{"type": "integer"}
	required = append(required, FieldDiscount)
	return map[string]any{
		"type":                 "object",
		"properties":           props,
		"required":             required,
		"additionalProperties": false,
	}
}
