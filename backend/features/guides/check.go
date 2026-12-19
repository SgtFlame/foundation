package guides

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/live"
	"github.com/SgtFlame/foundation/backend/features/text/ssml"
)

var idRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// Catalog is what a guide's check reads: which command types exist.
type Catalog struct {
	Command func(name string) bool
}

func add(ps *[]live.Problem, path, f string, a ...any) {
	*ps = append(*ps, live.Problem{Path: path, Message: fmt.Sprintf(f, a...)})
}

// anchorProblem is what is wrong with an anchor, "" when nothing; marks
// must be ones a page draws.
func anchorProblem(raw string) string {
	a, err := ParseAnchor(raw)
	if err != nil {
		return err.Error()
	}
	if a.Kind == "mark" && !KnownMark(a.Name) {
		return fmt.Sprintf("%s: no page marks it (marks are %s…, or %s)", raw, strings.Join(MarkPrefixes, "…, "), strings.Join(Marks, ", "))
	}
	return ""
}

// shape is what is malformed in a step, whether or not it is finished: a
// command refuses a step with any of these, while Check also asks that it
// is complete.
func shape(s Step, path string) []live.Problem {
	var ps []live.Problem
	if !idRe.MatchString(s.ID) {
		add(&ps, path+".id", "a step's id is 1 to 64 letters, digits, - or _")
	}
	if utf8.RuneCountInString(s.Title) > MaxTitle {
		add(&ps, path+".title", "a title is at most %d characters", MaxTitle)
	}
	if !slices.Contains(Do, s.Do) {
		add(&ps, path+".do", "do is one of %s", strings.Join(Do, ", "))
	}
	for _, f := range []struct{ name, v string }{{"anchor", s.Anchor}, {"to", s.To}} {
		if f.v != "" {
			if p := anchorProblem(f.v); p != "" {
				add(&ps, path+"."+f.name, "%s", p)
			}
		}
	}
	if utf8.RuneCountInString(s.Say) > MaxSay {
		add(&ps, path+".say", "a callout says at most %d characters", MaxSay)
	}
	if utf8.RuneCountInString(s.Text) > MaxText {
		add(&ps, path+".text", "text is at most %d characters", MaxText)
	}
	if u := s.Until; u != nil {
		if !slices.Contains(UntilKinds, u.Kind) {
			add(&ps, path+".until.kind", "until is one of %s", strings.Join(UntilKinds, ", "))
		}
		if u.Anchor != "" {
			if p := anchorProblem(u.Anchor); p != "" {
				add(&ps, path+".until.anchor", "%s", p)
			}
		}
		if u.Side != "" && !slices.Contains(dockSides, u.Side) {
			add(&ps, path+".until.side", "a side is left, right, top, bottom or center")
		}
	}
	if s.Narration != nil {
		for _, p := range ssml.Check(*s.Narration) {
			add(&ps, path+".narration."+p.Path, "%s", p.Message)
		}
	}
	if len(s.Cues) > MaxCues {
		add(&ps, path+".cues", "a step has at most %d cues", MaxCues)
	}
	seen := map[string]bool{}
	for i, c := range s.Cues {
		cp := fmt.Sprintf("%s.cues.%d", path, i)
		ps = append(ps, cueShape(c, cp)...)
		if seen[c.ID] {
			add(&ps, cp+".id", "the cue %s is there twice", c.ID)
		}
		seen[c.ID] = true
	}
	return ps
}

func cueShape(c Cue, path string) []live.Problem {
	var ps []live.Problem
	if !idRe.MatchString(c.ID) {
		add(&ps, path+".id", "a cue's id is 1 to 64 letters, digits, - or _")
	}
	if !slices.Contains(Shows, c.Show) {
		add(&ps, path+".show", "show is one of %s", strings.Join(Shows, ", "))
	}
	if c.Anchor != "" {
		if p := anchorProblem(c.Anchor); p != "" {
			add(&ps, path+".anchor", "%s", p)
		}
	}
	for _, at := range []struct {
		name string
		v    *At
	}{{"at", &c.At}, {"until", c.Until}} {
		if at.v == nil {
			continue
		}
		if at.v.Ms < 0 {
			add(&ps, path+"."+at.name+".ms", "a time is 0 or more milliseconds")
		}
		if at.v.Ms != 0 && at.v.Segment != "" {
			add(&ps, path+"."+at.name, "a moment is a time or a segment's start, not both")
		}
	}
	return ps
}

// Check is everything wrong with a guide's content, which guide.publish
// refuses: malformed steps, unfinished ones (an action without an anchor,
// a drag without a target, a step that never ends), commands no one can
// send, cues at segments the narration lacks.
func Check(c Content, cat Catalog) []live.Problem {
	var ps []live.Problem
	if strings.TrimSpace(c.Title) == "" {
		add(&ps, "title", "a guide has a title")
	}
	if len(c.Steps) == 0 {
		add(&ps, "steps", "a guide has at least one step")
	}
	if len(c.Steps) > MaxSteps {
		add(&ps, "steps", "a guide has at most %d steps", MaxSteps)
	}
	seen := map[string]bool{}
	for i, s := range c.Steps {
		p := fmt.Sprintf("steps.%d", i)
		ps = append(ps, shape(s, p)...)
		if seen[s.ID] {
			add(&ps, p+".id", "the step %s is there twice", s.ID)
		}
		seen[s.ID] = true
		ps = append(ps, finished(s, p, cat)...)
	}
	return ps
}

func finished(s Step, p string, cat Catalog) []live.Problem {
	var ps []live.Problem
	if strings.TrimSpace(s.Say) == "" {
		add(&ps, p+".say", "a step says what to do")
	}
	needsAnchor := s.Do != "read" && s.Do != "wait"
	if needsAnchor && s.Anchor == "" {
		add(&ps, p+".anchor", "a %s step points at an anchor", s.Do)
	}
	a, _ := ParseAnchor(s.Anchor)
	switch s.Do {
	case "drag", "dock", "connect":
		if s.To == "" {
			add(&ps, p+".to", "a %s step has a target (to)", s.Do)
		}
	case "type", "choose":
		if s.Text == "" {
			add(&ps, p+".text", "a %s step says what to %s (text)", s.Do, s.Do)
		}
	}
	if s.Do == "dock" && s.Anchor != "" && s.To != "" {
		to, _ := ParseAnchor(s.To)
		if a.Kind != "tab" {
			add(&ps, p+".anchor", "a dock step moves a tab (tab:<kind>)")
		}
		if to.Kind != "dock" {
			add(&ps, p+".to", "a dock step drops on a dock zone (dock:<tabset>:<side>)")
		}
	}
	if s.Do == "connect" && s.Anchor != "" && s.To != "" {
		to, _ := ParseAnchor(s.To)
		if a.Kind != "node" || a.Pin == "" || to.Kind != "node" || to.Pin == "" {
			add(&ps, p, "a connect step joins two pins (graph:<g>/node:<n>/pin:<in|out>:<pin>)")
		}
	}
	if s.Do == "maximize" && s.Anchor != "" && a.Kind != "maximize" {
		add(&ps, p+".anchor", "a maximize step points at a maximize button (maximize:<tabset>)")
	}
	u := s.Until
	if u == nil {
		if s.Do != "read" {
			add(&ps, p+".until", "a %s step waits until something holds (until)", s.Do)
		}
		return ps
	}
	up := p + ".until"
	switch u.Kind {
	case "tabOpen":
		if u.Tab == "" {
			add(&ps, up+".tab", "tabOpen names a tab kind")
		}
	case "tabDocked":
		if u.Tab == "" || u.Tabset == "" {
			add(&ps, up, "tabDocked names the tab and the tabset it docks in or beside")
		}
	case "maximized":
		if u.Tabset == "" {
			add(&ps, up+".tabset", "maximized names a tabset")
		}
	case "command":
		switch {
		case u.Command == "":
			add(&ps, up+".command", "command names a command type")
		case cat.Command != nil && !cat.Command(u.Command):
			add(&ps, up+".command", "no command %s exists, so the step could never end", u.Command)
		}
	case "field":
		if u.Anchor == "" {
			add(&ps, up+".anchor", "field names the field's anchor")
		}
	case "shown":
		if u.Anchor == "" {
			add(&ps, up+".anchor", "shown names the anchor that shows")
		}
	}
	segs := map[string]bool{}
	if s.Narration != nil {
		for _, g := range s.Narration.Segments {
			segs[g.ID] = true
		}
	}
	for i, c := range s.Cues {
		for _, at := range []*At{&c.At, c.Until} {
			if at != nil && at.Segment != "" && !segs[at.Segment] {
				add(&ps, fmt.Sprintf("%s.cues.%d", p, i), "the narration has no segment %s", at.Segment)
			}
		}
	}
	return ps
}

// registered tells whether the registry has a command type.
func registered(reg *extensions.Registry, name string) bool {
	for _, c := range live.Commands.All(reg) {
		if c.ID == name {
			return true
		}
	}
	return false
}
