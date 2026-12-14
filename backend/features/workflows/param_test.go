package workflows

import (
	"reflect"
	"testing"
)

func TestParamValue(t *testing.T) {
	for _, c := range []struct {
		v    any
		typ  string
		want any
	}{
		{true, "boolean", true},
		{"true", "boolean", true},
		{"ana@example.com", "string", "ana@example.com"},
		{"  ", "string", nil},
		{"", "object", nil},
		{"12.5", "number", 12.5},
		{"{{ $json.amount }}", "number", "{{ $json.amount }}"},
		{"$json.amount * 2", "number", "{{ $json.amount * 2 }}"},
		{`{"email": "ana@example.com"}`, "object", map[string]any{"email": "ana@example.com"}},
		{`{email: $json.email}`, "object", "{{ {email: $json.email} }}"},
		{`["a", "b"]`, "array", []any{"a", "b"}},
		{`["a"]`, "object", `{{ ["a"] }}`},
		{3.0, "number", 3.0},
		{`{"greeting": "Hi {{ $trigger.name }}"}`, "object", map[string]any{"greeting": "Hi {{ $trigger.name }}"}},
	} {
		if got := ParamValue(c.v, c.typ); !reflect.DeepEqual(got, c.want) {
			t.Errorf("ParamValue(%#v, %s) = %#v, want %#v", c.v, c.typ, got, c.want)
		}
	}
}
