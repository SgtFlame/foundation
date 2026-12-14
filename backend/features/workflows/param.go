package workflows

import (
	"encoding/json"
	"strconv"
	"strings"
)

// ParamValue is how the step settings (forge 50b-1) keep what a person
// typed in a field of a step's input schema of type typ. A boolean is
// kept as a boolean. For a number, list or object field, text is read as
// a JSON value of that kind when it is one (its strings may hold
// {{ expressions }}), else kept as it is when it holds an expression,
// and otherwise as one {{ expression }},
// so the value keeps its type when the step runs. Text for a text field
// is kept as it is. Empty text gives nil, which takes the field out.
func ParamValue(v any, typ string) any {
	if typ == "boolean" {
		b, _ := v.(bool)
		if s, ok := v.(string); ok {
			b = s == "true"
		}
		return b
	}
	s, ok := v.(string)
	if !ok {
		return v
	}
	t := strings.TrimSpace(s)
	if t == "" {
		return nil
	}
	switch typ {
	case "number", "integer", "object", "array":
		var parsed any
		if json.Unmarshal([]byte(t), &parsed) == nil {
			switch parsed.(type) {
			case float64:
				if typ == "number" || typ == "integer" {
					return parsed
				}
			case map[string]any:
				if typ == "object" {
					return parsed
				}
			case []any:
				if typ == "array" {
					return parsed
				}
			}
		}
		if typ == "number" || typ == "integer" {
			if f, err := strconv.ParseFloat(t, 64); err == nil {
				return f
			}
		}
		if strings.Contains(t, "{{") {
			return s
		}
		return "{{ " + t + " }}"
	}
	return s
}
