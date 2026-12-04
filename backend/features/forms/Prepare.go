package forms

import (
	"encoding/json"
	"fmt"
	"regexp"
	"unicode/utf8"

	"github.com/SgtFlame/foundation/backend/features/records"
)

// Prepare turns a submission's answers into the values form.submit writes
// (forge 45a), against the frozen definition:
//  1. answers to fields whose condition does not hold, to layout fields and
//     to unknown fields are dropped;
//  2. hidden fields take their value from query (the link's query string)
//     or their default, never from the answers;
//  3. the rest are checked: required, options, validation, and the target
//     field's own type (records.CheckValue, which also normalizes);
//  4. each answer goes to its target's field.
//
// The kept answers are returned beside the values, to store on the
// submission.
func Prepare(d Definition, types Types, answers map[string]json.RawMessage, query map[string]string) (Values, map[string]json.RawMessage, []Problem) {
	var probs []Problem
	add := func(id, code, format string, a ...any) {
		probs = append(probs, Problem{Path: "answers." + id, Code: code, Message: fmt.Sprintf(format, a...)})
	}
	kept := map[string]json.RawMessage{}
	values := Values{}
	for _, f := range d.Order() {
		if !Holds(f.Kind) {
			continue
		}
		// a condition reads only earlier answers, as kept so far
		if !f.Condition.Holds(kept) {
			continue
		}
		a := answers[f.ID]
		if f.Kind == KindHidden {
			a = nil
			if q, ok := query[f.FromQuery]; ok && f.FromQuery != "" {
				a, _ = json.Marshal(q)
			} else if len(f.Default) > 0 {
				a = f.Default
			}
		}
		if empty(a) {
			if f.Required {
				add(f.ID, "required", "%s is required", labelOf(f))
			}
			continue
		}
		if msg := validate(f, a); msg != "" {
			add(f.ID, "invalid_answer", "%s: %s", labelOf(f), msg)
			continue
		}
		if f.Target != nil {
			if e, ok := targetType(d, types, f.Target.Record); ok {
				if tf, _, ok := e.FieldByID(f.Target.Field); ok {
					v, err := records.CheckValue(tf, a)
					if err != nil {
						add(f.ID, "invalid_answer", "%s: %v", labelOf(f), err)
						continue
					}
					a = v
					if values[f.Target.Record] == nil {
						values[f.Target.Record] = map[string]json.RawMessage{}
					}
					values[f.Target.Record][f.Target.Field] = v
				}
			}
		}
		kept[f.ID] = a
	}
	return values, kept, probs
}

func labelOf(f Field) string {
	if f.Label != "" {
		return f.Label
	}
	return f.ID
}

func targetType(d Definition, types Types, record string) (records.EntityType, bool) {
	if record == Primary {
		return types(d.Entity)
	}
	for _, t := range d.Targets {
		if t.ID == record {
			return types(t.Entity)
		}
	}
	return records.EntityType{}, false
}

// validate checks an answer against the field's options and validation;
// "" when it passes.
func validate(f Field, a json.RawMessage) string {
	if len(f.Options) > 0 {
		var one string
		var many []string
		ids := map[string]bool{}
		for _, o := range f.Options {
			ids[o.ID] = true
		}
		switch {
		case json.Unmarshal(a, &one) == nil:
			if !ids[one] {
				return "not one of the choices"
			}
		case json.Unmarshal(a, &many) == nil:
			for _, m := range many {
				if !ids[m] {
					return "not one of the choices"
				}
			}
		default:
			return "not one of the choices"
		}
	}
	v := f.Validation
	if v == nil {
		return ""
	}
	var s string
	if json.Unmarshal(a, &s) == nil {
		n := utf8.RuneCountInString(s)
		if v.MinLength != nil && n < *v.MinLength {
			return fmt.Sprintf("at least %d characters", *v.MinLength)
		}
		if v.MaxLength != nil && n > *v.MaxLength {
			return fmt.Sprintf("at most %d characters", *v.MaxLength)
		}
		if v.Pattern != "" {
			re, err := regexp.Compile(v.Pattern)
			if err != nil || !re.MatchString(s) {
				return "not in the expected format"
			}
		}
	}
	if x, ok := number(a); ok && (v.Min != nil || v.Max != nil) {
		if v.Min != nil && x < *v.Min {
			return fmt.Sprintf("at least %v", *v.Min)
		}
		if v.Max != nil && x > *v.Max {
			return fmt.Sprintf("at most %v", *v.Max)
		}
	}
	return ""
}
