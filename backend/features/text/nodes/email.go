package textnodes

import (
	"encoding/json"

	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/text/emailhtml"
)

// EmailRenderID is Render email HTML (forge 62d-1).
const EmailRenderID = "email.render"

func contributeEmail(reg *extensions.Registry) {
	cognition.Nodes.Register(reg, cognition.NodeType{
		Descriptor: extensions.Descriptor{ID: EmailRenderID, Source: source, Order: 490}, Title: "Render email HTML", Category: "Text",
		Description: "Draws an email design (a list of blocks with a theme) as the HTML mail clients show: tables with inline CSS that Outlook and Gmail keep, a hidden preheader, and a plain-text twin. Block types: header {logo, title, text}, text {text: small Markdown with # and ## headings, - lists, **bold**, *italic*, [label](address)}, image {src, alt, href, width}, button {label, href}, columns {columns: [{blocks}], two or three, of text, image, button, divider or spacer}, divider, spacer {height}, offer {src, title, text, code, label, href}, footer {text}; align left|center|right. A footer with {{postalAddress}} and an unsubscribe link to {{preferences}} is added when the design has none. Merge fields ({{field}}) are kept for the send to fill; addresses must be https://, mailto: or a lone merge field, and anything else is left out and named in problems.",
		Example:     "Render email HTML of a campaign's blocks and theme before Bulk send, its html and text going to the send",
		Tags:        []string{"email", "html", "newsletter", "campaign", "render", "template"},
		Config:      json.RawMessage(`{"type":"object","properties":{"noFooter":{"type":"boolean","title":"No footer","description":"Do not add a footer when the design has none (only for previewing a part of a design)"}}}`),
		Sample:      cognition.Values{"html": "<!DOCTYPE html>…", "text": "Hello {{firstName}}", "links": 1, "problems": []any{}, "ok": true},
		Pins: cognition.Pins{
			In: []cognition.Pin{
				{ID: "blocks", Name: "Blocks", Type: "json", Optional: true, Description: "The blocks in order: [{type, …}]"},
				{ID: "theme", Name: "Theme", Type: "json", Optional: true, Description: "{background, body, text, muted, accent, line, buttonText (#rrggbb), font, width (480-800), radius}; the default fills what is left out"},
				{ID: "preheader", Name: "Preheader", Type: "string", Optional: true, Description: "The line inboxes show after the subject"},
				{ID: "title", Name: "Title", Type: "string", Optional: true, Description: "The HTML document's title, usually the subject"},
			},
			Out: []cognition.Pin{
				cognition.DataPin("html", "HTML", "string", "The email's HTML, merge fields kept"),
				cognition.DataPin("text", "Text", "string", "The plain-text twin, merge fields kept"),
				cognition.DataPin("links", "Links", "number", "How many links it holds"),
				cognition.DataPin("problems", "Problems", "json", "What was left out: [{path, message}], path like blocks[2].href"),
				cognition.DataPin("ok", "OK", "bool", "Whether nothing was left out"),
			},
		},
		Run: func(x *cognition.Exec, in cognition.Values) (cognition.Values, string, error) {
			var c struct {
				NoFooter bool `json:"noFooter"`
			}
			if err := x.Config(&c); err != nil {
				return nil, "", err
			}
			d := emailhtml.Design{}
			if err := decode(in["blocks"], &d.Blocks); err != nil {
				return nil, "", err
			}
			if err := decode(in["theme"], &d.Theme); err != nil {
				return nil, "", err
			}
			d.Preheader, _ = in["preheader"].(string)
			d.Title, _ = in["title"].(string)
			res := emailhtml.Render(d, emailhtml.Options{NoFooter: c.NoFooter})
			probs, err := plain(res.Problems)
			if err != nil {
				return nil, "", err
			}
			return cognition.Values{"html": res.HTML, "text": res.Text, "links": res.Links, "problems": probs, "ok": len(res.Problems) == 0}, "", nil
		},
	})
}

// decode reads a json pin's value into v; nil leaves v alone.
func decode(val any, v any) error {
	if val == nil {
		return nil
	}
	raw, err := json.Marshal(val)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, v)
}
