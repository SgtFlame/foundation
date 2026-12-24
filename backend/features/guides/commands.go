package guides

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/live"
	"github.com/SgtFlame/foundation/backend/features/text/ssml"
)

// Events of a guide.
const (
	EventCreated     = "created"     // {content}
	EventImported    = "imported"    // {content}
	EventInfo        = "info"        // {title?, description?, voice?}
	EventStepAdded   = "stepAdded"   // {step, after}
	EventStepSet     = "stepSet"     // {step}: the whole step, replaced
	EventStepMoved   = "stepMoved"   // {id, after}
	EventStepRemoved = "stepRemoved" // {id}
	EventPublished   = "published"   // {published}
	EventDeleted     = "deleted"
	EventRestored    = "restored"
	// EventNarrationAsked marks a guide.narrate; it changes nothing, its
	// commit carries the jobs (forge 170k-5).
	EventNarrationAsked = "narrationAsked"
)

const guideFields = `{id, title, description, voice, steps: [{id, title, do, anchor, to, text, until: {kind, tab, tabset, side, command, args, anchor, value}, say, narration: {segments: [{id, style, spans}]}, cues: [{id, at: {ms, segment}, show, anchor, until}], clips: {<segment>: {key, file, durationMs, voice, provider, recorded, madeAt}}}], rev, published: {version, rev, content, publishedAt}, deleted, createdAt, updatedAt}`

type change struct {
	Content     *Content   `json:"content,omitempty"`
	Title       *string    `json:"title,omitempty"`
	Description *string    `json:"description,omitempty"`
	Voice       *string    `json:"voice,omitempty"`
	Step        *Step      `json:"step,omitempty"`
	ID          string     `json:"id,omitempty"`
	After       string     `json:"after,omitempty"`
	Published   *Published `json:"published,omitempty"`
}

// ContentOf is a guide's content.
func (g Guide) ContentOf() Content {
	return Content{Title: g.Title, Description: g.Description, Voice: g.Voice, Steps: g.Steps}
}

func (g *Guide) index(id string) int {
	return slices.IndexFunc(g.Steps, func(s Step) bool { return s.ID == id })
}

// insertAfter puts s after the step after ("" first).
func insertAfter(steps []Step, s Step, after string) []Step {
	i := 0
	if after != "" {
		i = slices.IndexFunc(steps, func(x Step) bool { return x.ID == after }) + 1
		if i == 0 {
			i = len(steps)
		}
	}
	return slices.Insert(slices.Clone(steps), i, s)
}

func fold(f live.Fold) (json.RawMessage, error) {
	var g Guide
	if f.State != nil {
		if err := json.Unmarshal(f.State, &g); err != nil {
			return nil, err
		}
	}
	var c change
	if err := json.Unmarshal(f.Event.Data, &c); err != nil {
		return nil, err
	}
	switch f.Event.Type {
	case EventCreated, EventImported:
		if c.Content == nil {
			return f.State, nil
		}
		if f.Event.Type == EventCreated {
			g = Guide{ID: f.Event.Target.ID, CreatedAt: f.Event.Time, Rev: g.Rev}
		}
		g.Title, g.Description, g.Voice, g.Steps = c.Content.Title, c.Content.Description, c.Content.Voice, c.Content.Steps
		g.Deleted = false
	case EventInfo:
		if c.Title != nil {
			g.Title = *c.Title
		}
		if c.Description != nil {
			g.Description = *c.Description
		}
		if c.Voice != nil {
			g.Voice = *c.Voice
		}
	case EventStepAdded:
		if c.Step != nil {
			g.Steps = insertAfter(g.Steps, *c.Step, c.After)
		}
	case EventStepSet:
		if c.Step != nil {
			if i := g.index(c.Step.ID); i >= 0 {
				g.Steps = slices.Clone(g.Steps)
				g.Steps[i] = *c.Step
			}
		}
	case EventStepMoved:
		if i := g.index(c.ID); i >= 0 {
			s := g.Steps[i]
			g.Steps = insertAfter(slices.Delete(slices.Clone(g.Steps), i, i+1), s, c.After)
		}
	case EventStepRemoved:
		if i := g.index(c.ID); i >= 0 {
			g.Steps = slices.Delete(slices.Clone(g.Steps), i, i+1)
		}
	case EventPublished:
		g.Published = c.Published
		g.UpdatedAt = f.Event.Time
		return json.Marshal(g)
	case EventDeleted:
		g.Deleted = true
	case EventRestored:
		g.Deleted = false
	default:
		return f.State, nil
	}
	if g.Steps == nil {
		g.Steps = []Step{}
	}
	g.Rev++
	g.UpdatedAt = f.Event.Time
	return json.Marshal(g)
}

func problem(code, path, message, fix string) []live.Problem {
	return []live.Problem{{Code: code, Path: path, Message: message, Fix: fix}}
}

// slug is an id made from a title: lowercase words joined by -.
func slug(title string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(title) {
		if r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(r)
			dash = false
		} else {
			dash = true
		}
		if b.Len() >= 56 {
			break
		}
	}
	if b.Len() == 0 {
		return "guide"
	}
	return b.String()
}

// pred is the id of the step before id ("" when it is first).
func pred(steps []Step, id string) string {
	i := slices.IndexFunc(steps, func(s Step) bool { return s.ID == id })
	if i <= 0 {
		return ""
	}
	return steps[i-1].ID
}

// newStepID is the first s<n> no step has.
func newStepID(steps []Step) string {
	for n := 1; ; n++ {
		id := fmt.Sprintf("s%d", n)
		if !slices.ContainsFunc(steps, func(s Step) bool { return s.ID == id }) {
			return id
		}
	}
}

func checkTitle(t, path string) (string, []live.Problem) {
	t = strings.TrimSpace(t)
	switch {
	case t == "":
		return "", problem("", path, "a guide has a title", "")
	case utf8.RuneCountInString(t) > MaxTitle:
		return "", problem("", path, fmt.Sprintf("a title is at most %d characters", MaxTitle), "")
	}
	return t, nil
}

// contentShape checks a whole content's shape, as guide.import takes it.
func contentShape(c *Content) []live.Problem {
	t, ps := checkTitle(c.Title, "args.content.title")
	if ps != nil {
		return ps
	}
	c.Title = t
	if len(c.Steps) > MaxSteps {
		return problem("", "args.content.steps", fmt.Sprintf("a guide has at most %d steps", MaxSteps), "")
	}
	seen := map[string]bool{}
	for i := range c.Steps {
		s := &c.Steps[i]
		if s.ID == "" {
			s.ID = newStepID(c.Steps)
		}
		sortCues(s)
		path := fmt.Sprintf("args.content.steps.%d", i)
		if ps := shape(*s, path); len(ps) > 0 {
			return ps
		}
		if seen[s.ID] {
			return problem("", path+".id", "the step "+s.ID+" is there twice", "")
		}
		seen[s.ID] = true
	}
	if c.Steps == nil {
		c.Steps = []Step{}
	}
	return nil
}

func sortCues(s *Step) {
	if len(s.Cues) == 0 {
		s.Cues = nil
		return
	}
	s.Cues = slices.Clone(s.Cues)
	slices.SortFunc(s.Cues, func(a, b Cue) int { return strings.Compare(a.ID, b.ID) })
}

// stepFields are the fields guide.updateStep changes; null clears the
// optional ones.
var stepFields = []string{"title", "do", "anchor", "to", "text", "until", "say"}

func stepMap(s Step) map[string]json.RawMessage {
	raw, _ := json.Marshal(s)
	var m map[string]json.RawMessage
	_ = json.Unmarshal(raw, &m)
	return m
}

const stepSchema = `{"type":"object","description":"A step: {id?, title?, do, anchor?, to?, text?, until?, say?, narration?, cues?}","properties":{
  "id":{"type":"string","description":"The step's id (s<n> when left out)"},
  "title":{"type":"string","description":"A short title for the step list"},
  "do":{"type":"string","enum":["open","click","drag","connect","dock","maximize","type","choose","wait","read"],"description":"What the learner does"},
  "anchor":{"type":"string","description":"Where: an anchor such as editors:open-chat, tab:chat, ui:lessons.newSection, graph:g/node:n"},
  "to":{"type":"string","description":"A drag's or dock's target (dock:chat:right), or a connect's second pin"},
  "text":{"type":"string","description":"What a type step types, or the option a choose step picks"},
  "until":` + untilSchema + `,
  "say":{"type":"string","description":"The callout's text, short Markdown"},
  "narration":{"type":"object","description":"What the narrator says: {segments: [{id, style?, spans: [{text, emphasis?, breakMs?, rate?, pitch?, volume?, sayAs?, alias?, phoneme?}]}]}"},
  "cues":{"type":"array","description":"What shows when: [{id, at: {ms|segment}, show, anchor?, until?}]","items":{"type":"object"}}}}`

const untilSchema = `{"type":"object","description":"What must hold for the step to end: {kind: next|tabOpen|tabDocked|maximized|command|field|shown, tab?, tabset?, side?, command?, args?, anchor?, value?}","properties":{
  "kind":{"type":"string","enum":["next","tabOpen","tabDocked","maximized","command","field","shown"],"description":"The kind of condition"},
  "tab":{"type":"string","description":"A tab kind (tabOpen, tabDocked)"},
  "tabset":{"type":"string","description":"A tabset ref (tabDocked, maximized)"},
  "side":{"type":"string","description":"tabDocked: the side of tabset it docks on; left out, in it"},
  "command":{"type":"string","description":"A command type the learner sends (command)"},
  "args":{"type":"object","description":"Values the command's args hold (command)"},
  "anchor":{"type":"string","description":"The field (field) or the element that shows (shown)"},
  "value":{"type":"string","description":"The value the field holds (field); left out, anything"}},"required":["kind"]}`

func contributeCommands(reg *extensions.Registry, deps func() Deps) {
	live.Projectors.Register(reg, live.Projector{
		Descriptor: extensions.Descriptor{ID: Projector, Source: source}, Title: "Guides",
		Description: "Each guide's draft with its last published version, keyed guide.<id>: " + guideFields,
		Area:        live.AreaDefinitions, Types: []string{TargetType}, Fold: fold,
	})
	catalog := func(args features.ServiceArgs) Catalog {
		return Catalog{Command: func(name string) bool {
			if registered(reg, name) {
				return true
			}
			d := deps()
			return d.Command != nil && d.Command(args, name)
		}}
	}
	register := func(c live.Command, decide func(d live.Decision, g Guide, exists bool) ([]live.NewEvent, []live.Problem)) {
		c.Source = source
		c.Area, c.TargetType, c.Projection = live.AreaDefinitions, TargetType, Projector
		if c.Action == "" {
			c.Action = "guide.write"
		}
		c.Resource = func(p features.Principal, _ live.Target) string { return Resource(p) }
		c.Decide = func(d live.Decision) ([]live.NewEvent, []live.Problem) {
			var g Guide
			exists := d.State != nil
			if exists {
				if err := json.Unmarshal(d.State, &g); err != nil {
					return nil, problem("", "", "the guide cannot be read: "+err.Error(), "")
				}
			}
			return decide(d, g, exists)
		}
		live.Commands.Register(reg, c)
	}
	missing := func(d live.Decision) []live.Problem {
		return problem("guide_not_found", "target", fmt.Sprintf("there is no guide %q", d.Target.ID), "list the guides with the guide.list query")
	}
	newTarget := func(args features.ServiceArgs, raw json.RawMessage) string {
		var a struct {
			Title   string
			Content struct{ Title string }
		}
		_ = json.Unmarshal(raw, &a)
		if a.Title == "" {
			a.Title = a.Content.Title
		}
		base := slug(a.Title)
		st := deps().Store
		for n := 1; ; n++ {
			id := base
			if n > 1 {
				id = fmt.Sprintf("%s-%d", base, n)
			}
			if st == nil {
				return id
			}
			if _, ok, err := st.Get(args.Context(), args.Principal.TenantID, Projector, TargetType+"."+id); err != nil || !ok {
				return id
			}
		}
	}
	// live: a guide that exists and is not deleted, else a problem
	live_ := func(d live.Decision, g Guide, exists bool) []live.Problem {
		if !exists || g.Deleted {
			return missing(d)
		}
		return nil
	}
	stepOf := func(d live.Decision, g Guide, id, path string) (int, []live.Problem) {
		i := g.index(id)
		if i < 0 {
			return -1, problem("step_not_found", path, fmt.Sprintf("the guide has no step %q", id), "describe the guide with guide.describe")
		}
		return i, nil
	}

	register(live.Command{
		Descriptor: extensions.Descriptor{ID: "guide.create"}, Title: "Make a guide",
		Description: "Makes an empty guide draft: a series of steps that teach a task in the workbench, each pointing at an anchor, saying what to do and waiting until the learner has done it. Its id is made from the title when no target is given.",
		Args: json.RawMessage(`{"type":"object","properties":{
  "title":{"type":"string","description":"The guide's title, e.g. Create a lesson"},
  "description":{"type":"string","description":"What the learner will be able to do"}},"required":["title"]}`),
		Examples:     []json.RawMessage{json.RawMessage(`{"title":"Create a lesson","description":"Make a lesson in a space's Lessons channel and publish it"}`)},
		Events:       []string{EventCreated},
		NewTargetFor: newTarget,
	}, func(d live.Decision, g Guide, exists bool) ([]live.NewEvent, []live.Problem) {
		if exists {
			if g.Deleted {
				return nil, problem("guide_deleted", "target", fmt.Sprintf("the guide %q is deleted", d.Target.ID), "bring it back with guide.restore")
			}
			return nil, problem("guide_exists", "target", fmt.Sprintf("the guide %q exists", d.Target.ID), "change it with guide.setInfo")
		}
		var a struct {
			Title, Description string
		}
		if err := json.Unmarshal(d.Args, &a); err != nil {
			return nil, problem("", "args", err.Error(), "")
		}
		t, ps := checkTitle(a.Title, "args.title")
		if ps != nil {
			return nil, ps
		}
		d.Undo("", live.OpOf("guide.delete", d.Target.ID, map[string]any{}))
		return []live.NewEvent{{Type: EventCreated, Data: change{Content: &Content{Title: t, Description: strings.TrimSpace(a.Description), Steps: []Step{}}}}}, nil
	})

	register(live.Command{
		Descriptor: extensions.Descriptor{ID: "guide.import"}, Title: "Import a guide",
		Description: "Replaces a guide's whole draft with the content given (title, description, voice, steps), or makes the guide: how a guide kept as a file is loaded. Narration a step already has audio for, and says the same, keeps it. Steps without ids get s<n>.",
		Args: json.RawMessage(`{"type":"object","properties":{
  "content":{"type":"object","description":"The guide: {title, description?, voice?, steps: [step]}","properties":{"title":{"type":"string","description":"The title"},"description":{"type":"string","description":"What it teaches"},"voice":{"type":"string","description":"The narration's voice id"},"steps":{"type":"array","description":"The steps in order","items":` + stepSchema + `}},"required":["title","steps"]}},"required":["content"]}`),
		Examples:     []json.RawMessage{json.RawMessage(`{"content":{"title":"Open the chat","steps":[{"id":"s1","do":"click","anchor":"editors:open-chat","say":"Open **Chat**","until":{"kind":"tabOpen","tab":"chat"}}]}}`)},
		Events:       []string{EventImported},
		NewTargetFor: newTarget,
	}, func(d live.Decision, g Guide, exists bool) ([]live.NewEvent, []live.Problem) {
		if exists && g.Deleted {
			return nil, problem("guide_deleted", "target", fmt.Sprintf("the guide %q is deleted", d.Target.ID), "bring it back with guide.restore first")
		}
		var a struct {
			Content Content `json:"content"`
		}
		if err := json.Unmarshal(d.Args, &a); err != nil {
			return nil, problem("", "args", err.Error(), "")
		}
		if ps := contentShape(&a.Content); ps != nil {
			return nil, ps
		}
		for i := range a.Content.Steps {
			ownClips(d, deps(), &a.Content.Steps[i])
			keepClips(&a.Content.Steps[i], g.Steps, a.Content.Voice)
		}
		enqueueNarrations(d, deps(), Guide{ID: d.Target.ID, Voice: a.Content.Voice, Steps: a.Content.Steps}, nil, "")
		typ := EventImported
		if !exists {
			typ = EventCreated
			d.Undo("", live.OpOf("guide.delete", d.Target.ID, map[string]any{}))
		} else {
			d.Undo("", live.OpOf("guide.import", d.Target.ID, map[string]any{"content": g.ContentOf()}))
		}
		return []live.NewEvent{{Type: typ, Data: change{Content: &a.Content}}}, nil
	})

	register(live.Command{
		Descriptor: extensions.Descriptor{ID: "guide.setInfo"}, Title: "Change a guide's title",
		Description: "Changes a guide's title, description or narration voice; fields left out keep their value.",
		Args: json.RawMessage(`{"type":"object","properties":{
  "title":{"type":"string","description":"The new title"},
  "description":{"type":"string","description":"What the learner will be able to do"},
  "voice":{"type":"string","description":"The narration's voice id, from the speech connection's voices"}}}`),
		Examples: []json.RawMessage{json.RawMessage(`{"title":"Make your first lesson"}`), json.RawMessage(`{"voice":"en-US-AvaNeural"}`)},
		Events:   []string{EventInfo},
	}, func(d live.Decision, g Guide, exists bool) ([]live.NewEvent, []live.Problem) {
		if ps := live_(d, g, exists); ps != nil {
			return nil, ps
		}
		var a struct {
			Title, Description, Voice *string
		}
		if err := json.Unmarshal(d.Args, &a); err != nil {
			return nil, problem("", "args", err.Error(), "")
		}
		c, undo := change{}, map[string]any{}
		if a.Title != nil {
			t, ps := checkTitle(*a.Title, "args.title")
			if ps != nil {
				return nil, ps
			}
			if t != g.Title {
				c.Title, undo["title"] = &t, g.Title
			}
		}
		if a.Description != nil && strings.TrimSpace(*a.Description) != g.Description {
			v := strings.TrimSpace(*a.Description)
			c.Description, undo["description"] = &v, g.Description
		}
		if a.Voice != nil && *a.Voice != g.Voice {
			c.Voice, undo["voice"] = a.Voice, g.Voice
		}
		if len(undo) == 0 {
			d.Undo("")
			return nil, nil
		}
		if c.Voice != nil {
			after := g
			after.Voice = *c.Voice
			enqueueNarrations(d, deps(), after, nil, "")
		}
		d.Undo("", live.OpOf("guide.setInfo", d.Target.ID, undo))
		return []live.NewEvent{{Type: EventInfo, Data: c}}, nil
	})

	register(live.Command{
		Descriptor: extensions.Descriptor{ID: "guide.addStep"}, Title: "Add a step to a guide",
		Description: "Adds a step after another (after: \"\" puts it first; left out, last). A step may be unfinished: guide.check and guide.publish ask that it is complete.",
		Args: json.RawMessage(`{"type":"object","properties":{
  "step":` + stepSchema + `,
  "after":{"type":"string","description":"The step it follows; \"\" for first, left out for last"}},"required":["step"]}`),
		Examples: []json.RawMessage{json.RawMessage(`{"step":{"do":"click","anchor":"ui:lessons.newSection","say":"Press **New section**","until":{"kind":"shown","anchor":"ui:lessons.section.title"}}}`)},
		Events:   []string{EventStepAdded},
	}, func(d live.Decision, g Guide, exists bool) ([]live.NewEvent, []live.Problem) {
		if ps := live_(d, g, exists); ps != nil {
			return nil, ps
		}
		var a struct {
			Step  Step    `json:"step"`
			After *string `json:"after"`
		}
		if err := json.Unmarshal(d.Args, &a); err != nil {
			return nil, problem("", "args", err.Error(), "")
		}
		if len(g.Steps) >= MaxSteps {
			return nil, problem("", "args.step", fmt.Sprintf("a guide has at most %d steps", MaxSteps), "")
		}
		s := a.Step
		if s.ID == "" {
			s.ID = newStepID(g.Steps)
		}
		if g.index(s.ID) >= 0 {
			return nil, problem("step_exists", "args.step.id", "the guide has a step "+s.ID, "give the step another id, or change it with guide.updateStep")
		}
		sortCues(&s)
		if ps := shape(s, "args.step"); len(ps) > 0 {
			return nil, ps
		}
		after := ""
		switch {
		case a.After == nil:
			if n := len(g.Steps); n > 0 {
				after = g.Steps[n-1].ID
			}
		case *a.After != "":
			if g.index(*a.After) < 0 {
				return nil, problem("step_not_found", "args.after", "the guide has no step "+*a.After, "")
			}
			after = *a.After
		}
		ownClips(d, deps(), &s)
		enqueueNarrations(d, deps(), Guide{ID: g.ID, Voice: g.Voice, Steps: []Step{s}}, nil, "")
		d.Undo("", live.OpOf("guide.removeStep", d.Target.ID, map[string]any{"id": s.ID}))
		return []live.NewEvent{{Type: EventStepAdded, Data: change{Step: &s, After: after}}}, nil
	})

	register(live.Command{
		Descriptor: extensions.Descriptor{ID: "guide.updateStep"}, Title: "Change a guide step",
		Description: "Changes a step's fields (title, do, anchor, to, text, until, say); null clears one. Narration and cues change with guide.setNarration and guide.setCue.",
		Args: json.RawMessage(`{"type":"object","properties":{
  "id":{"type":"string","description":"The step's id"},
  "title":{"description":"A short title"},
  "do":{"type":"string","description":"What the learner does"},
  "anchor":{"description":"Where"},
  "to":{"description":"A drag's, dock's or connect's target"},
  "text":{"description":"What to type or choose"},
  "until":{"description":"What must hold for the step to end"},
  "say":{"description":"The callout's text"}},"required":["id"]}`),
		Examples: []json.RawMessage{json.RawMessage(`{"id":"s1","say":"Press **New lesson**","anchor":"ui:lessons.addLesson"}`)},
		Events:   []string{EventStepSet},
	}, func(d live.Decision, g Guide, exists bool) ([]live.NewEvent, []live.Problem) {
		if ps := live_(d, g, exists); ps != nil {
			return nil, ps
		}
		var a map[string]json.RawMessage
		if err := json.Unmarshal(d.Args, &a); err != nil {
			return nil, problem("", "args", err.Error(), "")
		}
		var id string
		_ = json.Unmarshal(a["id"], &id)
		i, ps := stepOf(d, g, id, "args.id")
		if ps != nil {
			return nil, ps
		}
		old := stepMap(g.Steps[i])
		next := stepMap(g.Steps[i])
		undo := map[string]any{"id": id}
		for _, f := range stepFields {
			v, ok := a[f]
			if !ok {
				continue
			}
			if string(v) == "null" {
				if f == "do" {
					return nil, problem("", "args.do", "a step always does something", "")
				}
				delete(next, f)
			} else {
				next[f] = v
			}
			if string(next[f]) == string(old[f]) {
				continue
			}
			if o, had := old[f]; had {
				undo[f] = o
			} else {
				undo[f] = nil
			}
		}
		if len(undo) == 1 {
			d.Undo("")
			return nil, nil
		}
		raw, _ := json.Marshal(next)
		var s Step
		if err := json.Unmarshal(raw, &s); err != nil {
			return nil, problem("", "args", err.Error(), "")
		}
		if ps := shape(s, "args"); len(ps) > 0 {
			return nil, ps
		}
		d.Undo("", live.OpOf("guide.updateStep", d.Target.ID, undo))
		return []live.NewEvent{{Type: EventStepSet, Data: change{Step: &s}}}, nil
	})

	register(live.Command{
		Descriptor: extensions.Descriptor{ID: "guide.moveStep"}, Title: "Move a guide step",
		Description: "Moves a step to after another (after: \"\" moves it first).",
		Args: json.RawMessage(`{"type":"object","properties":{
  "id":{"type":"string","description":"The step to move"},
  "after":{"type":"string","description":"The step it follows; \"\" for first"}},"required":["id","after"]}`),
		Examples: []json.RawMessage{json.RawMessage(`{"id":"s3","after":""}`)},
		Events:   []string{EventStepMoved},
	}, func(d live.Decision, g Guide, exists bool) ([]live.NewEvent, []live.Problem) {
		if ps := live_(d, g, exists); ps != nil {
			return nil, ps
		}
		var a struct{ ID, After string }
		if err := json.Unmarshal(d.Args, &a); err != nil {
			return nil, problem("", "args", err.Error(), "")
		}
		if _, ps := stepOf(d, g, a.ID, "args.id"); ps != nil {
			return nil, ps
		}
		if a.After == a.ID {
			return nil, problem("", "args.after", "a step does not follow itself", "")
		}
		if a.After != "" && g.index(a.After) < 0 {
			return nil, problem("step_not_found", "args.after", "the guide has no step "+a.After, "")
		}
		was := pred(g.Steps, a.ID)
		if was == a.After {
			d.Undo("")
			return nil, nil
		}
		d.Undo("", live.OpOf("guide.moveStep", d.Target.ID, map[string]any{"id": a.ID, "after": was}))
		return []live.NewEvent{{Type: EventStepMoved, Data: change{ID: a.ID, After: a.After}}}, nil
	})

	register(live.Command{
		Descriptor: extensions.Descriptor{ID: "guide.removeStep"}, Title: "Remove a guide step",
		Description: "Removes a step with its narration and cues; undoing puts it back where it was.",
		Args:        json.RawMessage(`{"type":"object","properties":{"id":{"type":"string","description":"The step's id"}},"required":["id"]}`),
		Examples:    []json.RawMessage{json.RawMessage(`{"id":"s2"}`)},
		Events:      []string{EventStepRemoved},
	}, func(d live.Decision, g Guide, exists bool) ([]live.NewEvent, []live.Problem) {
		if ps := live_(d, g, exists); ps != nil {
			return nil, ps
		}
		var a struct{ ID string }
		if err := json.Unmarshal(d.Args, &a); err != nil {
			return nil, problem("", "args", err.Error(), "")
		}
		i, ps := stepOf(d, g, a.ID, "args.id")
		if ps != nil {
			return nil, ps
		}
		d.Undo("", live.OpOf("guide.addStep", d.Target.ID, map[string]any{"step": g.Steps[i], "after": pred(g.Steps, a.ID)}))
		return []live.NewEvent{{Type: EventStepRemoved, Data: change{ID: a.ID}}}, nil
	})

	register(live.Command{
		Descriptor: extensions.Descriptor{ID: "guide.setCue"}, Title: "Set a cue on a guide step",
		Description: "Adds or replaces (by id) a cue on a step's timeline: what it shows (callout, pointer, spotlight, arrow, highlight, caption) at a moment of the narration (ms from the step's start, or a segment's start), until another moment or the step's end.",
		Args: json.RawMessage(`{"type":"object","properties":{
  "step":{"type":"string","description":"The step's id"},
  "cue":{"type":"object","description":"{id, at: {ms|segment}, show, anchor?, until?: {ms|segment}}","properties":{"id":{"type":"string","description":"The cue's id"},"at":{"type":"object","description":"When it shows: {ms} or {segment}"},"show":{"type":"string","enum":["callout","pointer","spotlight","arrow","highlight","caption"],"description":"What it shows"},"anchor":{"type":"string","description":"Where; the step's anchor when left out"},"until":{"type":"object","description":"When it hides: {ms} or {segment}; the step's end when left out"}},"required":["id","at","show"]}},"required":["step","cue"]}`),
		Examples: []json.RawMessage{json.RawMessage(`{"step":"s1","cue":{"id":"c1","at":{"segment":"s2"},"show":"pointer"}}`)},
		Events:   []string{EventStepSet},
	}, func(d live.Decision, g Guide, exists bool) ([]live.NewEvent, []live.Problem) {
		if ps := live_(d, g, exists); ps != nil {
			return nil, ps
		}
		var a struct {
			Step string `json:"step"`
			Cue  Cue    `json:"cue"`
		}
		if err := json.Unmarshal(d.Args, &a); err != nil {
			return nil, problem("", "args", err.Error(), "")
		}
		i, ps := stepOf(d, g, a.Step, "args.step")
		if ps != nil {
			return nil, ps
		}
		if ps := cueShape(a.Cue, "args.cue"); len(ps) > 0 {
			return nil, ps
		}
		s := g.Steps[i]
		j := slices.IndexFunc(s.Cues, func(c Cue) bool { return c.ID == a.Cue.ID })
		if j >= 0 {
			if same(s.Cues[j], a.Cue) {
				d.Undo("")
				return nil, nil
			}
			d.Undo("", live.OpOf("guide.setCue", d.Target.ID, map[string]any{"step": a.Step, "cue": s.Cues[j]}))
			s.Cues = slices.Clone(s.Cues)
			s.Cues[j] = a.Cue
		} else {
			if len(s.Cues) >= MaxCues {
				return nil, problem("", "args.cue", fmt.Sprintf("a step has at most %d cues", MaxCues), "")
			}
			d.Undo("", live.OpOf("guide.removeCue", d.Target.ID, map[string]any{"step": a.Step, "id": a.Cue.ID}))
			s.Cues = append(slices.Clone(s.Cues), a.Cue)
		}
		sortCues(&s)
		return []live.NewEvent{{Type: EventStepSet, Data: change{Step: &s}}}, nil
	})

	register(live.Command{
		Descriptor: extensions.Descriptor{ID: "guide.removeCue"}, Title: "Remove a cue from a guide step",
		Description: "Removes a cue from a step's timeline.",
		Args: json.RawMessage(`{"type":"object","properties":{
  "step":{"type":"string","description":"The step's id"},
  "id":{"type":"string","description":"The cue's id"}},"required":["step","id"]}`),
		Examples: []json.RawMessage{json.RawMessage(`{"step":"s1","id":"c1"}`)},
		Events:   []string{EventStepSet},
	}, func(d live.Decision, g Guide, exists bool) ([]live.NewEvent, []live.Problem) {
		if ps := live_(d, g, exists); ps != nil {
			return nil, ps
		}
		var a struct{ Step, ID string }
		if err := json.Unmarshal(d.Args, &a); err != nil {
			return nil, problem("", "args", err.Error(), "")
		}
		i, ps := stepOf(d, g, a.Step, "args.step")
		if ps != nil {
			return nil, ps
		}
		s := g.Steps[i]
		j := slices.IndexFunc(s.Cues, func(c Cue) bool { return c.ID == a.ID })
		if j < 0 {
			return nil, problem("cue_not_found", "args.id", "the step has no cue "+a.ID, "")
		}
		d.Undo("", live.OpOf("guide.setCue", d.Target.ID, map[string]any{"step": a.Step, "cue": s.Cues[j]}))
		s.Cues = slices.Delete(slices.Clone(s.Cues), j, j+1)
		sortCues(&s)
		return []live.NewEvent{{Type: EventStepSet, Data: change{Step: &s}}}, nil
	})

	register(live.Command{
		Descriptor: extensions.Descriptor{ID: "guide.setNarration"}, Title: "Set a guide step's narration",
		Description: "Sets what the narrator says in a step: narration (segments of marked spans, never SSML), or text, made into a segment per sentence; null or empty text removes it.",
		Args: json.RawMessage(`{"type":"object","properties":{
  "step":{"type":"string","description":"The step's id"},
  "narration":{"description":"{segments: [{id, style?, spans: [{text, emphasis?, breakMs?, rate?, pitch?, volume?, sayAs?, alias?, phoneme?}]}]}"},
  "text":{"type":"string","description":"Plain text in place of narration, a segment per sentence"}},"required":["step"]}`),
		Examples: []json.RawMessage{json.RawMessage(`{"step":"s1","text":"Open the Lessons channel. Then press New lesson."}`)},
		Events:   []string{EventStepSet},
	}, func(d live.Decision, g Guide, exists bool) ([]live.NewEvent, []live.Problem) {
		if ps := live_(d, g, exists); ps != nil {
			return nil, ps
		}
		var a struct {
			Step      string          `json:"step"`
			Narration json.RawMessage `json:"narration"`
			Text      *string         `json:"text"`
		}
		if err := json.Unmarshal(d.Args, &a); err != nil {
			return nil, problem("", "args", err.Error(), "")
		}
		i, ps := stepOf(d, g, a.Step, "args.step")
		if ps != nil {
			return nil, ps
		}
		var n *ssml.Narration
		switch {
		case a.Text != nil:
			if t := ssml.FromText(*a.Text); len(t.Segments) > 0 {
				n = &t
			}
		case len(a.Narration) > 0 && string(a.Narration) != "null":
			x, err := ssml.Parse(a.Narration)
			if err != nil {
				return nil, problem("", "args.narration", err.Error(), "")
			}
			if len(x.Segments) > 0 {
				n = &x
			}
		}
		s := g.Steps[i]
		s.Narration = n
		carryClips(&s, g.Voice)
		pruneClips(&s)
		if ps := shape(s, "args"); len(ps) > 0 {
			return nil, ps
		}
		if sameNarration(g.Steps[i].Narration, n) {
			d.Undo("")
			return nil, nil
		}
		after := g
		after.Steps = slices.Clone(g.Steps)
		after.Steps[i] = s
		enqueueNarrations(d, deps(), after, []string{s.ID}, "")
		var was any
		if g.Steps[i].Narration != nil {
			was = g.Steps[i].Narration
		}
		d.Undo("", live.OpOf("guide.setNarration", d.Target.ID, map[string]any{"step": a.Step, "narration": was}))
		return []live.NewEvent{{Type: EventStepSet, Data: change{Step: &s}}}, nil
	})

	register(live.Command{
		Descriptor: extensions.Descriptor{ID: "guide.publish"}, Title: "Publish a guide",
		Description: "Publishes the guide's draft at rev as its next version, which lessons and the player play; refused when the draft moved since rev or guide.check finds problems.",
		Args:        json.RawMessage(`{"type":"object","properties":{"rev":{"type":"integer","description":"The draft's rev the publisher saw (guide.describe)"}},"required":["rev"]}`),
		Examples:    []json.RawMessage{json.RawMessage(`{"rev":12}`)},
		Events:      []string{EventPublished},
		Action:      "guide.publish",
		NoBranch:    true,
	}, func(d live.Decision, g Guide, exists bool) ([]live.NewEvent, []live.Problem) {
		if ps := live_(d, g, exists); ps != nil {
			return nil, ps
		}
		var a struct{ Rev int }
		if err := json.Unmarshal(d.Args, &a); err != nil {
			return nil, problem("", "args", err.Error(), "")
		}
		if a.Rev != g.Rev {
			return nil, problem("stale_rev", "args.rev", fmt.Sprintf("the draft is at rev %d, not %d", g.Rev, a.Rev), "describe the guide again and check what changed")
		}
		if ps := Check(g.ContentOf(), catalog(d.ServiceArgs)); len(ps) > 0 {
			for i := range ps {
				ps[i].Code = "guide_problems"
			}
			return nil, ps
		}
		v := 1
		if g.Published != nil {
			v = g.Published.Version + 1
		}
		d.NoUndo("", "a published version stays; publish the draft again to replace it")
		return []live.NewEvent{{Type: EventPublished, Data: change{Published: &Published{Version: v, Rev: g.Rev, Content: g.ContentOf()}}}}, nil
	})

	register(live.Command{
		Descriptor: extensions.Descriptor{ID: "guide.delete"}, Title: "Delete a guide",
		Description: "Deletes a guide; guide.restore brings it back with its versions.",
		Args:        json.RawMessage(`{"type":"object","properties":{}}`), Examples: []json.RawMessage{json.RawMessage(`{}`)},
		Events: []string{EventDeleted},
	}, func(d live.Decision, g Guide, exists bool) ([]live.NewEvent, []live.Problem) {
		if !exists {
			return nil, missing(d)
		}
		if g.Deleted {
			d.Undo("")
			return nil, nil
		}
		d.Undo("", live.OpOf("guide.restore", d.Target.ID, map[string]any{}))
		return []live.NewEvent{{Type: EventDeleted, Data: change{}}}, nil
	})

	register(live.Command{
		Descriptor: extensions.Descriptor{ID: "guide.restore"}, Title: "Restore a guide",
		Description: "Brings back a deleted guide.",
		Args:        json.RawMessage(`{"type":"object","properties":{}}`), Examples: []json.RawMessage{json.RawMessage(`{}`)},
		Events: []string{EventRestored},
	}, func(d live.Decision, g Guide, exists bool) ([]live.NewEvent, []live.Problem) {
		if !exists {
			return nil, missing(d)
		}
		if !g.Deleted {
			d.Undo("")
			return nil, nil
		}
		d.Undo("", live.OpOf("guide.delete", d.Target.ID, map[string]any{}))
		return []live.NewEvent{{Type: EventRestored, Data: change{}}}, nil
	})
	contributeNarration(reg, deps, register, live_, stepOf)
}

func same(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

func sameNarration(a, b *ssml.Narration) bool {
	if a == nil || b == nil {
		return a == b
	}
	return same(a, b)
}
