package forms

import (
	"encoding/json"
	"os"
	"testing"
)

// The shared table the browser's conditions.ts is tested against too.
func TestConditionsTable(t *testing.T) {
	raw, err := os.ReadFile("testdata/conditions.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name      string                     `json:"name"`
		Condition *Condition                 `json:"condition"`
		Answers   map[string]json.RawMessage `json:"answers"`
		Holds     bool                       `json:"holds"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		if got := c.Condition.Holds(c.Answers); got != c.Holds {
			t.Errorf("%s: holds = %v, want %v", c.Name, got, c.Holds)
		}
	}
}
