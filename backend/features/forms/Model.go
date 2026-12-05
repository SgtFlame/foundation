// Package forms is the form model of the forms library app (forge 45a):
// a form's fields, pages and targets, the structured conditions that show
// or hide a field (evaluated by the same rules here, at submit, and in the
// browser), the definition check that form.publish runs, and the answers'
// validation and mapping onto target records that form.submit applies.
package forms

import (
	"encoding/json"

	"github.com/SgtFlame/foundation/backend/features/logging"
)

var log = logging.In("forms")

// Primary names the form's primary target in a field's Target.Record.
const Primary = "primary"

// Layout kinds: fields that hold no answer, or a hidden one.
const (
	KindHeading   = "heading"
	KindParagraph = "paragraph"
	KindPageBreak = "pageBreak"
	KindHidden    = "hidden"
)

// Definition is a form as form.publish freezes it: the form's own settings,
// its fields in page and rank order, and its extra targets.
type Definition struct {
	ID      string   `json:"id"`
	Title   string   `json:"title"`
	Entity  string   `json:"entity"`
	Match   string   `json:"match,omitempty"`
	Pages   []Page   `json:"pages,omitempty"`
	Fields  []Field  `json:"fields"`
	Targets []Target `json:"targets,omitempty"`
}

// Page is one step of a form.
type Page struct {
	ID    string `json:"id"`
	Title string `json:"title,omitempty"`
}

// Field is one field of a form (a formsField record).
type Field struct {
	ID         string          `json:"id"`
	Page       string          `json:"page,omitempty"`
	Kind       string          `json:"kind"`
	Label      string          `json:"label,omitempty"`
	Help       string          `json:"help,omitempty"`
	Required   bool            `json:"required,omitempty"`
	Options    []Option        `json:"options,omitempty"`
	Condition  *Condition      `json:"condition,omitempty"`
	Target     *FieldTarget    `json:"target,omitempty"`
	Default    json.RawMessage `json:"default,omitempty"`
	FromQuery  string          `json:"fromQuery,omitempty"`
	Validation *Validation     `json:"validation,omitempty"`
}

// Option is one choice of an enum-like field.
type Option struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

// Validation narrows an answer beyond its kind.
type Validation struct {
	MinLength *int     `json:"minLength,omitempty"`
	MaxLength *int     `json:"maxLength,omitempty"`
	Min       *float64 `json:"min,omitempty"`
	Max       *float64 `json:"max,omitempty"`
	Pattern   string   `json:"pattern,omitempty"`
	// Accept lists the files a file field takes (forge 45b-2): content
	// types such as application/pdf or image/*, or extensions such as
	// .docx; empty takes the public pages' safe defaults.
	Accept []string `json:"accept,omitempty"`
	// MaxMB is the largest file a file field takes, in MB (at most the
	// public pages' limit, 10).
	MaxMB float64 `json:"maxMB,omitempty"`
}

// KindFile is a field whose answer is a file a visitor attaches.
const KindFile = "file"

// FieldTarget is where a field's answer goes: a field of the primary
// record or of an extra target.
type FieldTarget struct {
	Record string `json:"record"`
	Field  string `json:"field"`
}

// Target is an extra record a submission makes or updates (a formsTarget
// record): of type Entity, matched on Match for an upsert, and linked to
// the primary record through its relation field Link.
type Target struct {
	ID     string `json:"id"`
	Entity string `json:"entity"`
	Match  string `json:"match,omitempty"`
	Link   string `json:"link,omitempty"`
}

// Holds tells whether a field of kind holds an answer.
func Holds(kind string) bool {
	return kind != KindHeading && kind != KindParagraph && kind != KindPageBreak
}
