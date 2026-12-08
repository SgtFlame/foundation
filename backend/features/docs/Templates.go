package docs

import (
	"embed"
	"encoding/json"
	"strings"

	"github.com/SgtFlame/foundation/backend/features/text/prosemirror"
)

// The built-in templates (forge 35a-3; go-to-market pages, forge 62a-2): SOP, Meeting notes, Project brief
// and Policy, kept as Markdown and read into documents when a page is made
// from one. createPage takes them as builtin:<id>; a tenant's own
// templates are its pages marked template.
//
//go:embed templates/*.md
var templateFiles embed.FS

// BuiltinPrefix marks a built-in template's id where a page id may go.
const BuiltinPrefix = "builtin:"

// Template is one built-in template.
type Template struct {
	ID          string `json:"id"` // builtin:<name>
	Title       string `json:"title"`
	Icon        string `json:"icon"`
	Description string `json:"description"`
	// Kind is the page kind a page made from it has (forge 35f-2)
	Kind string `json:"kind,omitempty"`
	file string
}

// Templates are the built-in templates, in the order the gallery shows.
var Templates = []Template{
	{ID: BuiltinPrefix + "sop", Title: "Standard operating procedure", Icon: "📋", Description: "Purpose, scope, roles, numbered steps and checks", file: "sop.md"},
	{ID: BuiltinPrefix + "meeting-notes", Title: "Meeting notes", Icon: "🗓️", Description: "Agenda, notes, decisions and action items", file: "meeting-notes.md"},
	{ID: BuiltinPrefix + "project-brief", Title: "Project brief", Icon: "🚀", Description: "Summary, goals, scope, stakeholders, milestones and risks", file: "project-brief.md"},
	{ID: BuiltinPrefix + "policy", Title: "Policy", Icon: "📜", Description: "Purpose, who it applies to, the rules, responsibilities, exceptions and review", file: "policy.md"},
	// Technical page kinds (forge 35f-2), each with the sections its kind check expects
	{ID: BuiltinPrefix + "tutorial", Title: "Tutorial", Icon: "🎓", Description: "Learning by doing: before you begin, steps with results, next steps", file: "tutorial.md", Kind: "tutorial"},
	{ID: BuiltinPrefix + "how-to", Title: "How-to guide", Icon: "🛠️", Description: "One task: numbered steps and how to check it worked", file: "how-to.md", Kind: "howto"},
	{ID: BuiltinPrefix + "reference", Title: "Reference", Icon: "📖", Description: "Facts to look up: an overview table and each item in full", file: "reference.md", Kind: "reference"},
	{ID: BuiltinPrefix + "explanation", Title: "Explanation", Icon: "💡", Description: "Understanding: background, how it works and its trade-offs", file: "explanation.md", Kind: "explanation"},
	{ID: BuiltinPrefix + "release-notes", Title: "Release notes", Icon: "🏷️", Description: "A release: what is new, changed and fixed", file: "release-notes.md", Kind: "releaseNotes"},
	{ID: BuiltinPrefix + "adr", Title: "Decision record", Icon: "⚖️", Description: "An architecture decision: status, context, decision and consequences", file: "adr.md", Kind: "adr"},
	{ID: BuiltinPrefix + "house-style", Title: "House style", Icon: "🖋️", Description: "A short style guide the technical writer follows: voice, structure, words and accuracy", file: "house-style.md"},
	// Go-to-market pages (forge 62a-2), so agents cite a plan's positioning and messaging
	{ID: BuiltinPrefix + "positioning", Title: "Positioning", Icon: "🎯", Description: "Who it is for, their problem, the category, what it does, the alternative and why us", file: "positioning.md"},
	{ID: BuiltinPrefix + "messaging", Title: "Messaging", Icon: "📣", Description: "One line, a short description, the message pillars with proof, and messages by persona", file: "messaging.md"},
	{ID: BuiltinPrefix + "battlecard", Title: "Battlecard", Icon: "⚔️", Description: "A competitor: where they win, where we win, objections and answers, questions and proof", file: "battlecard.md"},
	{ID: BuiltinPrefix + "icp", Title: "Ideal customer profile", Icon: "🧭", Description: "Who they are, why they buy, triggers, who decides, who is not a fit and how to find them", file: "icp.md"},
	{ID: BuiltinPrefix + "social-media-strategy", Title: "Social media strategy", Icon: "📱", Description: "Goals, audience, networks, content pillars, voice, schedule and measures", file: "social-media-strategy.md"},
}

// HouseStyle is the built-in house style's Markdown (forge 35f-2), which
// a technical project without a style guide page follows.
func HouseStyle() string {
	md, _ := templateFiles.ReadFile("templates/house-style.md")
	return string(md)
}

// BuiltinTemplate is a built-in template by its id (builtin:<name>) with
// its document file's content.
func BuiltinTemplate(id string) (Template, []byte, bool) {
	for _, t := range Templates {
		if t.ID == id {
			md, err := templateFiles.ReadFile("templates/" + t.file)
			if err != nil {
				return Template{}, nil, false
			}
			return t, MarkdownDocument(string(md)), true
		}
	}
	return Template{}, nil, false
}

// MarkdownDocument is a document file read from Markdown
// (prosemirror.FromMarkdown), with its bound fences made bound blocks
// (BoundFences).
func MarkdownDocument(md string) []byte {
	raw, _ := json.Marshal(prosemirror.File{Format: prosemirror.Format, Doc: BoundFences(prosemirror.FromMarkdown(md))})
	return raw
}

// BoundFences makes each top-level code block fenced as boundTable or
// boundFigure (forge 62m-2c) a bound block of that type: its text is
// {binding, title?}, the binding as docs.Binding takes it and the title
// the block's caption. A fence that is not such an object stays a code
// block. So a template or a graph writing Markdown (the GTM plan page)
// can start a page with live tables, which the editor fills as its reader.
func BoundFences(doc prosemirror.Node) prosemirror.Node {
	for i, n := range doc.Content {
		if n.Type != "codeBlock" {
			continue
		}
		typ, _ := n.Attrs["language"].(string)
		if typ != prosemirror.BoundTable && typ != prosemirror.BoundFigure {
			continue
		}
		var code strings.Builder
		for _, c := range n.Content {
			code.WriteString(c.Text)
		}
		var spec struct {
			Binding map[string]any `json:"binding"`
			Title   string         `json:"title"`
		}
		if json.Unmarshal([]byte(code.String()), &spec) != nil || spec.Binding == nil {
			continue
		}
		b := prosemirror.Node{Type: typ, Attrs: map[string]any{"binding": spec.Binding}}
		if t := strings.TrimSpace(spec.Title); t != "" {
			b.Content = []prosemirror.Node{{Type: "text", Text: t}}
		}
		doc.Content[i] = b
	}
	return doc
}

// LinkPrefix starts a link to a page (a pageLink block's href, a link
// mark's): workbench:docsPage/<id>.
const LinkPrefix = "workbench:docsPage/"

// Links are the pages a document links to, each once, in order: pageLink
// blocks and links (marks) to workbench:docsPage/<id> (forge 35a-3: what
// backlinks are kept from).
func Links(doc prosemirror.Node) []string {
	var out []string
	seen := map[string]bool{}
	add := func(id string) {
		if validID(id) && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	var walk func(n prosemirror.Node)
	walk = func(n prosemirror.Node) {
		if n.Type == "chip" && n.Attrs["kind"] == "record" && n.Attrs["entity"] == EntityPage {
			if id, ok := n.Attrs["id"].(string); ok {
				add(id) // a chip to a page is a link to it (35b-4)
			}
		}
		if n.Type == "pageLink" {
			if id, ok := n.Attrs["page"].(string); ok {
				add(id)
			}
		}
		for _, m := range n.Marks {
			if m.Type == "link" {
				if href, ok := m.Attrs["href"].(string); ok {
					if id, ok := strings.CutPrefix(href, LinkPrefix); ok {
						add(strings.SplitN(id, "?", 2)[0])
					}
				}
			}
		}
		for _, c := range n.Content {
			walk(c)
		}
	}
	walk(doc)
	return out
}
