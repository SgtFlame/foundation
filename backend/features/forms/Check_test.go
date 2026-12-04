package forms

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/records"
)

func testTypes() Types {
	contact := records.EntityType{ID: "contact", Name: "Contact", Fields: []records.Field{
		{ID: "email", Name: "Email", Type: "text", Required: true},
		{ID: "name", Name: "Name", Type: "text"},
		{ID: "size", Name: "Size", Type: "number"},
		{ID: "kind", Name: "Kind", Type: "enum", Options: []records.Option{{ID: "cafe", Name: "Café"}, {ID: "trade", Name: "Trade"}}},
		{ID: "made", Name: "Made", Type: "createdAt"},
	}}
	task := records.EntityType{ID: "task", Name: "Task", Fields: []records.Field{
		{ID: "title", Name: "Title", Type: "text", Required: true},
		{ID: "contact", Name: "Contact", Type: "relation", Relation: &records.Relation{Entity: "contact"}},
	}}
	return func(id string) (records.EntityType, bool) {
		switch id {
		case "contact":
			return contact, true
		case "task":
			return task, true
		}
		return records.EntityType{}, false
	}
}

func cond(t *testing.T, s string) *Condition {
	var c Condition
	if err := json.Unmarshal([]byte(s), &c); err != nil {
		t.Fatal(err)
	}
	return &c
}

func goodForm(t *testing.T) Definition {
	return Definition{ID: "f", Entity: "contact",
		Pages:   []Page{{ID: "p1"}, {ID: "p2"}},
		Targets: []Target{{ID: "followUp", Entity: "task", Link: "contact"}},
		Fields: []Field{
			{ID: "email", Page: "p1", Kind: "text", Label: "Email", Required: true, Target: &FieldTarget{Record: Primary, Field: "email"},
				Validation: &Validation{Pattern: `^[^@\s]+@[^@\s]+$`}},
			{ID: "kind", Page: "p1", Kind: "enum", Options: []Option{{ID: "cafe"}, {ID: "trade"}}, Target: &FieldTarget{Record: Primary, Field: "kind"}},
			{ID: "size", Page: "p2", Kind: "number", Condition: cond(t, `{"all":[{"field":"kind","op":"eq","value":"cafe"}]}`), Target: &FieldTarget{Record: Primary, Field: "size"}},
			{ID: "ask", Page: "p2", Kind: "text", Required: true, Target: &FieldTarget{Record: "followUp", Field: "title"}},
			{ID: "campaign", Page: "p2", Kind: KindHidden, FromQuery: "utm_campaign", Target: &FieldTarget{Record: Primary, Field: "name"}},
			{ID: "intro", Page: "p1", Kind: KindHeading, Label: "Hello"},
		}}
}

func codes(ps []Problem) string {
	var s []string
	for _, p := range ps {
		s = append(s, p.Path+":"+p.Code)
	}
	return strings.Join(s, ", ")
}

func TestCheckGoodForm(t *testing.T) {
	if ps := Check(goodForm(t), testTypes()); len(ps) != 0 {
		t.Fatalf("problems: %s", codes(ps))
	}
}

func TestCheckProblems(t *testing.T) {
	d := goodForm(t)
	// a condition naming a later field (size is on page 2, kind moved after it)
	d.Fields[1].Page = "p2"
	d.Fields = append(d.Fields[:1], d.Fields[2], d.Fields[1], d.Fields[3], d.Fields[4])
	d.Fields = append(d.Fields,
		Field{ID: "made", Kind: "createdAt", Target: &FieldTarget{Record: Primary, Field: "made"}},
		Field{ID: "nope", Kind: "text", Target: &FieldTarget{Record: "other", Field: "x"}},
		Field{ID: "loose", Kind: KindHidden},
		Field{ID: "wrong", Kind: "number", Target: &FieldTarget{Record: Primary, Field: "name"}},
	)
	d.Targets = append(d.Targets, Target{ID: "bad", Entity: "task", Link: "title"})
	got := codes(Check(d, testTypes()))
	for _, want := range []string{
		"fields.size.condition:bad_condition",
		"fields.made.target.field:computed_field",
		"fields.nope.target.record:unknown_target",
		"fields.loose.fromQuery:hidden_unfilled",
		"fields.wrong.kind:kind_mismatch",
		"targets.bad.link:bad_link",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in %s", want, got)
		}
	}
}

func TestCheckUncoveredRequired(t *testing.T) {
	d := goodForm(t)
	d.Fields = d.Fields[1:] // no email field
	if got := codes(Check(d, testTypes())); !strings.Contains(got, "targets.primary:required_uncovered") {
		t.Fatalf("got %s", got)
	}
}

func TestPrepare(t *testing.T) {
	d := goodForm(t)
	answers := map[string]json.RawMessage{
		"email":    json.RawMessage(`"dana@ledgerly.test"`),
		"kind":     json.RawMessage(`"trade"`),
		"size":     json.RawMessage(`12`), // hidden by its condition: dropped
		"ask":      json.RawMessage(`"Call me"`),
		"campaign": json.RawMessage(`"forged"`), // hidden fields never take an answer
		"intro":    json.RawMessage(`"x"`),      // layout
		"other":    json.RawMessage(`"x"`),      // unknown
	}
	values, kept, probs := Prepare(d, testTypes(), answers, map[string]string{"utm_campaign": "launch"})
	if len(probs) != 0 {
		t.Fatalf("problems: %s", codes(probs))
	}
	if _, ok := values[Primary]["size"]; ok {
		t.Error("an answer to a hidden-by-condition field was kept")
	}
	if string(values[Primary]["name"]) != `"launch"` {
		t.Errorf("hidden field = %s", values[Primary]["name"])
	}
	if string(values["followUp"]["title"]) != `"Call me"` {
		t.Errorf("extra target = %v", values["followUp"])
	}
	for _, id := range []string{"size", "intro", "other"} {
		if _, ok := kept[id]; ok {
			t.Errorf("kept %s", id)
		}
	}
}

func TestPrepareRefuses(t *testing.T) {
	d := goodForm(t)
	_, _, probs := Prepare(d, testTypes(), map[string]json.RawMessage{
		"email": json.RawMessage(`"not an email"`),
		"kind":  json.RawMessage(`"castle"`),
	}, nil)
	got := codes(probs)
	for _, want := range []string{"answers.email:invalid_answer", "answers.kind:invalid_answer", "answers.ask:required"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in %s", want, got)
		}
	}
}

func TestPrepareShownByCondition(t *testing.T) {
	d := goodForm(t)
	values, _, probs := Prepare(d, testTypes(), map[string]json.RawMessage{
		"email": json.RawMessage(`"a@b.c"`), "kind": json.RawMessage(`"cafe"`), "size": json.RawMessage(`12`), "ask": json.RawMessage(`"x"`),
	}, nil)
	if len(probs) != 0 || string(values[Primary]["size"]) != "12" {
		t.Fatalf("values %v problems %s", values, codes(probs))
	}
}
