package textnodes

import (
	"encoding/json"

	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/text"
)

// PlainID is the Plain text node (forge 68w-1).
const PlainID = "text.plain"

func contributePlain(reg *extensions.Registry) {
	cognition.Nodes.Register(reg, cognition.NodeType{
		Descriptor: extensions.Descriptor{ID: PlainID, Source: source, Order: 492}, Title: "Plain text", Category: "Text",
		Description: "A Markdown text as one line of plain text, for where Markdown is not drawn: a notification's body, a push, an email's subject. A link keeps its label, an image its alt text and code its characters; emphasis, heading, quote, bullet and code marks go, and so do citation markers such as [1]. Max cuts it after that many characters with an ellipsis, once the marks are out, so no half of one is left: never cut a message with an expression before this node.",
		Example:     "Plain text of a message, at most 140 characters, as its notification's body",
		Tags:        []string{"markdown", "plain", "strip", "excerpt", "notification", "text"},
		Config:      json.RawMessage(`{"type":"object","properties":{"max":{"type":"integer","title":"Most characters","minimum":0,"description":"Cut after this many characters, with an ellipsis; 0 or empty keeps the whole text. The Most characters pin wins"}}}`),
		Sample:      cognition.Values{"text": "Is this right?"},
		Pins: cognition.Pins{
			In: []cognition.Pin{
				{ID: "markdown", Name: "Markdown", Type: "string", Optional: true, Description: "The Markdown text; empty when unconnected"},
				{ID: "max", Name: "Most characters", Type: "int", Optional: true, Description: "In place of its config's"},
			},
			Out: []cognition.Pin{cognition.DataPin("text", "Text", "string", "The plain text, on one line")},
		},
		Run: func(x *cognition.Exec, in cognition.Values) (cognition.Values, string, error) {
			var c struct{ Max int }
			if err := x.Config(&c); err != nil {
				return nil, "", err
			}
			if in["max"] != nil {
				m, err := cognition.Get[int](in, "max")
				if err != nil {
					return nil, "", err
				}
				c.Max = m
			}
			md, _ := cognition.Get[string](in, "markdown")
			return cognition.Values{"text": text.Plain(md, c.Max)}, "", nil
		},
	})
}
