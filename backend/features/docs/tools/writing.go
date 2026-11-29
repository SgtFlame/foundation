package docstools

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/conversation"
	"github.com/SgtFlame/foundation/backend/features/docs"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	livetools "github.com/SgtFlame/foundation/backend/features/live/tools"
	"github.com/SgtFlame/foundation/backend/features/text"
	"github.com/SgtFlame/foundation/backend/features/tools"
)

// The writer modes' shared pieces (forge 35f-1).
const (
	// ProjectContextID is the chat.contextProvider giving a round the
	// writing project of the page it is about: the style profile and the
	// reference pages, read first.
	ProjectContextID = "docsProject"
	// CommentID is the tool a writer mode critiques with: a comment on a
	// quote of the page, as the person.
	CommentID = "docs.comment"
	// CheckID is the tool running the shared style checks over a page.
	CheckID = "docs.check"
	// TemplateID is the writer mode template graph the genre modes and the
	// modes people make from it copy.
	TemplateID = "writerModeTemplate"
)

//go:embed writer_template.json
var templateJSON []byte

// subjectPage is the Docs page the workbench snapshot's chat is about: the
// focused editor's subject, or the one focused before the chat.
func subjectPage(snapshot json.RawMessage) string {
	var s struct {
		Focused  string `json:"focused"`
		Previous string `json:"previous"`
		Editors  []struct {
			Tab     string `json:"tab"`
			Subject *struct {
				Type    string            `json:"type"`
				ID      string            `json:"id"`
				Details map[string]string `json:"details"`
			} `json:"subject"`
		} `json:"editors"`
	}
	if len(snapshot) == 0 || json.Unmarshal(snapshot, &s) != nil {
		return ""
	}
	for _, tab := range []string{s.Focused, s.Previous} {
		for _, e := range s.Editors {
			if e.Tab != tab || tab == "" || e.Subject == nil {
				continue
			}
			if e.Subject.Type == docs.EntityPage && validID(e.Subject.ID) {
				return e.Subject.ID
			}
			if p := e.Subject.Details["page"]; validID(p) {
				return p
			}
		}
	}
	return ""
}

func validID(id string) bool {
	if id == "" || len(id) > 40 {
		return false
	}
	for _, r := range id {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

func contributeWriting(reg *extensions.Registry, deps func() Deps) {
	var template cognition.Graph
	if err := json.Unmarshal(templateJSON, &template); err != nil {
		panic("docstools: writer_template.json: " + err.Error()) // embedded, so a test catches it
	}
	cognition.Graphs.Register(reg, cognition.BuiltIn{Descriptor: extensions.Descriptor{ID: TemplateID, Order: 710, Source: source}, Graph: template, Editable: true})
	for i, m := range GenreModes {
		g, err := m.Graph(template)
		if err != nil {
			panic("docstools: " + m.ID + ": " + err.Error()) // embedded, so a test catches it
		}
		cognition.Graphs.Register(reg, cognition.BuiltIn{Descriptor: extensions.Descriptor{ID: m.ID, Order: 711 + i, Source: source}, Graph: g, Editable: true})
		conversation.Modes.Register(reg, conversation.ModeEntry{Descriptor: extensions.Descriptor{ID: m.ID, Order: 701 + i, Source: source},
			Label: m.Label, Icon: m.Icon, GraphRef: m.ID, Purpose: m.Purpose,
			Focus: &conversation.Focus{Kinds: WriterKinds, OfferOnly: true, OfferIn: []string{"*"}}})
	}

	conversation.ContextProviders.Register(reg, conversation.ContextProvider{
		Descriptor: extensions.Descriptor{ID: ProjectContextID, Order: 720, Source: source},
		Title:      "Writing project",
		Schema: json.RawMessage(`{"type":"object","properties":{
  "enabled":{"type":"boolean","title":"Read the writing project","description":"When the chat is about a Docs page in a writing project, reads the project's style profile and its reference pages (glossary, characters, places, rules) first"}}}`),
		Defaults: json.RawMessage(`{"enabled": true}`),
		Gather: func(a conversation.GatherArgs) ([]conversation.ContextItem, error) {
			var set struct {
				Enabled *bool `json:"enabled"`
			}
			_ = json.Unmarshal(a.Settings, &set)
			if set.Enabled != nil && !*set.Enabled {
				return nil, nil
			}
			page := subjectPage(a.Workbench)
			if page == "" {
				return nil, nil
			}
			d := deps()
			project, refs, ok, err := docs.Deps{Root: d.Root, Records: d.Records}.WritingContext(a.ServiceArgs, page)
			if err != nil || !ok {
				return nil, err
			}
			items := []conversation.ContextItem{{Kind: ProjectContextID, Ref: "workbench:docsPage/" + project.Page, Title: "Writing project: " + project.Name,
				Text: project.Profile() + "\nThe page the person has open is " + page + ".", Score: 1000}}
			if title, md := (docs.Deps{Root: d.Root, Records: d.Records}).StyleGuide(a.ServiceArgs, project); md != "" {
				item := conversation.ContextItem{Kind: "docsStyleGuide", Title: "Style guide: " + title, Text: md, Score: 950}
				if project.StyleGuide != "" {
					item.Ref = "workbench:docsPage/" + project.StyleGuide
				}
				items = append(items, item)
			}
			for i, r := range refs {
				items = append(items, conversation.ContextItem{Kind: "docsReference", Ref: "workbench:docsPage/" + r.ID, Title: "Reference: " + r.Title,
					Text: r.Markdown, Score: 900 - float64(i)})
			}
			return items, nil
		},
	})

	tools.Tools.Register(reg, tools.Tool{
		Descriptor:  extensions.Descriptor{ID: CommentID, Order: 1230, Source: source},
		Title:       "Comment on a Docs page",
		Description: "Adds a comment on a Docs page about a quote of it, as the person you work for, for a critique the person reads beside the text rather than a change: quote is text copied exactly from the page (docs.read), body says what you noticed and, when it helps, what to do. Use docs.suggest for changes. Each call is one comment thread; it never asks first, since the person resolves it.",
		Input: json.RawMessage(`{"type":"object","properties":{
  "page":{"type":"string","description":"The page's id"},
  "quote":{"type":"string","description":"The text the comment is about, copied exactly from the page; empty for the whole page"},
  "body":{"type":"string","description":"What the comment says, in Markdown, short"}},
 "required":["page","body"]}`),
		Effect: tools.EffectWrite,
		// A comment changes nothing in the page and its people resolve it,
		// as a suggestion is accepted or rejected, so it never asks first
		Asks: func(json.RawMessage) bool { return false },
		Run: func(call tools.Call) (tools.Result, error) {
			a, err := tools.Decode[struct {
				Page  string `json:"page"`
				Quote string `json:"quote"`
				Body  string `json:"body"`
			}](call)
			if err != nil {
				return tools.Result{}, err
			}
			d := deps()
			if d.Bus == nil {
				return tools.Result{}, fmt.Errorf("comments cannot be added here")
			}
			b := d.Bus()
			if b == nil {
				return tools.Result{}, fmt.Errorf("comments cannot be added here")
			}
			body := strings.TrimSpace(a.Body)
			if body == "" {
				return tools.Result{}, fmt.Errorf("say something in body")
			}
			args, _ := json.Marshal(map[string]any{"page": a.Page, "body": body, "quote": strings.TrimSpace(a.Quote)})
			id := fmt.Sprint(features.NewTSID())
			res := b.Execute(bus.Request{ServiceArgs: call.ServiceArgs, ID: "tool-" + id, Type: "docs.comment.add", Target: id, Args: args,
				RequestID: livetools.RequestOf(call), Actor: livetools.ActorOf(call)})
			if res.Common.Code >= 300 {
				msg := res.Common.Message
				if len(res.Problems) > 0 {
					msg = res.Problems[0].Message
				}
				return tools.Result{}, fmt.Errorf("the comment was not added: %s", msg)
			}
			quote := a.Quote
			if quote == "" {
				quote = "the page"
			} else if len([]rune(quote)) > 60 {
				quote = string([]rune(quote)[:60]) + "…"
			}
			return tools.Result{Content: map[string]any{"comment": id, "page": a.Page}, Summary: fmt.Sprintf("Commented on “%s”", quote)}, nil
		},
	})

	tools.Tools.Register(reg, tools.Tool{
		Descriptor:  extensions.Descriptor{ID: CheckID, Order: 1240, Source: source},
		Title:       "Check a Docs page's style",
		Description: "Runs the writer modes' style checks over a Docs page, without a model: readability (sentence length, Flesch reading ease, passive voice), repetition (words repeated close together, sentences opening alike), in a writing project its glossary, and for technical writing (forge 35f-2) the house style (sentence-case headings, you, present tense, one idea per step: in a technical project or when asked) and the page's kind (the sections a tutorial, how-to, reference, explanation, SOP, release notes or decision record expects: when the page has a kind). Gives the measures and findings [{kind, quote, message}], quotes copied exactly from the page; turn the ones worth the person's time into docs.comment calls, a few at most.",
		Input: json.RawMessage(`{"type":"object","properties":{
  "page":{"type":"string","description":"The page's id"},
  "checks":{"type":"array","items":{"type":"string","enum":["readability","repetition","glossary","technical","kind"]},"description":"Which checks; all that apply when left out"},
  "maxWords":{"type":"integer","description":"The longest sentence readability lets pass; 25 when left out"}},
 "required":["page"]}`),
		Effect: tools.EffectRead,
		Run: func(call tools.Call) (tools.Result, error) {
			a, err := tools.Decode[struct {
				Page     string   `json:"page"`
				Checks   []string `json:"checks"`
				MaxWords int      `json:"maxWords"`
			}](call)
			if err != nil {
				return tools.Result{}, err
			}
			d := deps()
			page, err := Read(call.ServiceArgs, d, a.Page)
			if err != nil {
				return tools.Result{}, err
			}
			md, _ := page["markdown"].(string)
			want := func(c string) bool { return len(a.Checks) == 0 || slices.Contains(a.Checks, c) }
			content := map[string]any{"page": a.Page}
			findings := []text.Finding{}
			if want("readability") {
				r := text.ReadabilityOf(md, a.MaxWords)
				content["readability"] = map[string]any{"readingEase": r.ReadingEase, "wordsPerSentence": r.WordsPerSentence, "passiveShare": r.PassiveShare, "sentences": r.Sentences, "words": r.Words}
				findings = append(findings, r.Findings...)
			}
			if want("repetition") {
				findings = append(findings, text.Repetitions(md, 0)...)
			}
			project, _, inProject, _ := (docs.Deps{Root: d.Root, Records: d.Records}).WritingContext(call.ServiceArgs, a.Page)
			if want("glossary") && inProject && len(project.Glossary) > 0 {
				findings = append(findings, text.GlossaryCheck(md, project.Glossary)...)
			}
			if slices.Contains(a.Checks, "technical") || (len(a.Checks) == 0 && inProject && project.Kind == "technical") {
				findings = append(findings, text.TechnicalStyle(md)...)
			}
			if kind, _ := page["docKind"].(string); kind != "" && want("kind") {
				content["docKind"] = kind
				findings = append(findings, text.KindCheck(md, kind)...)
			}
			const most = 60
			if len(findings) > most {
				content["more"] = len(findings) - most
				findings = findings[:most]
			}
			out := make([]map[string]any, 0, len(findings))
			for _, f := range findings {
				out = append(out, map[string]any{"kind": f.Kind, "quote": f.Quote, "message": f.Message})
			}
			content["findings"] = out
			return tools.Result{Content: content, Summary: fmt.Sprintf("Checked the page: %d findings", len(findings))}, nil
		},
	})
}
