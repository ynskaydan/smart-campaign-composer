package content

// OutputSchema returns the JSON Schema for structured outputs (D-05).
// It is a flat object. It uses only the API subset: no minLength, maxLength,
// minimum, maximum, oneOf, anyOf or recursion. Validate checks the limits.
func OutputSchema() map[string]any {
	str := map[string]any{"type": "string"}
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			FieldSMS:      str,
			FieldSubject:  str,
			FieldBody:     str,
			FieldDiscount: map[string]any{"type": "integer"},
		},
		"required":             []any{FieldSMS, FieldSubject, FieldBody, FieldDiscount},
		"additionalProperties": false,
	}
}
