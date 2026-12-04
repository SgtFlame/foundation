package forms

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strconv"
)

// Condition shows a field only when it holds: all of All and any of Any
// (forge 45a question 1, structured JSON rather than expr, so that the
// public page's script evaluates it by the same rules,
// frontend/common/src/forms/conditions.ts, checked against
// testdata/conditions.json by both).
type Condition struct {
	All []Clause `json:"all,omitempty"`
	Any []Clause `json:"any,omitempty"`
}

// Clause compares one earlier answer.
type Clause struct {
	Field string          `json:"field"`
	Op    string          `json:"op"`
	Value json.RawMessage `json:"value,omitempty"`
}

// The operators of a Clause.
const (
	OpEq       = "eq"
	OpNe       = "ne"
	OpIn       = "in"
	OpGt       = "gt"
	OpLt       = "lt"
	OpEmpty    = "empty"
	OpNotEmpty = "notEmpty"
)

// Ops are the operators a clause may use.
var Ops = []string{OpEq, OpNe, OpIn, OpGt, OpLt, OpEmpty, OpNotEmpty}

// Holds evaluates c over answers; a nil condition holds.
func (c *Condition) Holds(answers map[string]json.RawMessage) bool {
	if c == nil {
		return true
	}
	for _, cl := range c.All {
		if !cl.holds(answers) {
			return false
		}
	}
	if len(c.Any) == 0 {
		return true
	}
	for _, cl := range c.Any {
		if cl.holds(answers) {
			return true
		}
	}
	return false
}

// Fields are the fields the condition reads.
func (c *Condition) Fields() []string {
	if c == nil {
		return nil
	}
	var out []string
	for _, cl := range append(append([]Clause{}, c.All...), c.Any...) {
		out = append(out, cl.Field)
	}
	return out
}

func (cl Clause) holds(answers map[string]json.RawMessage) bool {
	a := answers[cl.Field]
	switch cl.Op {
	case OpEmpty:
		return empty(a)
	case OpNotEmpty:
		return !empty(a)
	case OpEq:
		return equal(a, cl.Value)
	case OpNe:
		return !equal(a, cl.Value)
	case OpIn:
		var list []json.RawMessage
		if json.Unmarshal(cl.Value, &list) != nil {
			return false
		}
		for _, v := range list {
			if equal(a, v) {
				return true
			}
		}
		return false
	case OpGt, OpLt:
		x, ok1 := number(a)
		y, ok2 := number(cl.Value)
		if !ok1 || !ok2 {
			return false
		}
		if cl.Op == OpGt {
			return x > y
		}
		return x < y
	}
	return false
}

// empty: no answer, null, "", [] or {}.
func empty(raw json.RawMessage) bool {
	t := bytes.TrimSpace(raw)
	switch string(t) {
	case "", "null", `""`, "[]", "{}":
		return true
	}
	return false
}

// equal compares two JSON values; a list answer (a multi-choice field)
// equals a value it contains.
func equal(a, b json.RawMessage) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	if list, ok := x.([]any); ok {
		if _, isList := y.([]any); !isList {
			for _, v := range list {
				if same(v, y) {
					return true
				}
			}
			return false
		}
	}
	return same(x, y)
}

func same(x, y any) bool {
	if xn, ok := num(x); ok {
		if yn, ok := num(y); ok {
			return xn == yn
		}
	}
	xb, _ := json.Marshal(x)
	yb, _ := json.Marshal(y)
	return bytes.Equal(xb, yb)
}

// decimal is the number syntax both sides accept in a string (conditions.ts
// uses the same pattern).
var decimal = regexp.MustCompile(`^[+-]?(\d+\.?\d*|\.\d+)([eE][+-]?\d+)?$`)

// num reads a number, or a string holding one (decimals travel as strings).
func num(v any) (float64, bool) {
	switch t := v.(type) {
	case float64:
		return t, true
	case string:
		if !decimal.MatchString(t) {
			return 0, false
		}
		f, err := strconv.ParseFloat(t, 64)
		return f, err == nil
	}
	return 0, false
}

func number(raw json.RawMessage) (float64, bool) {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return 0, false
	}
	return num(v)
}
