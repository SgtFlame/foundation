package tools

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"unicode"

	"github.com/SgtFlame/foundation/backend/features/ai/services/chatservice"
	"github.com/SgtFlame/foundation/backend/features/extensions"
)

// FinderID is the tool a loop adds when some of its tools are Deferred
// (forge 15k): the model finds the others with it, by what they do.
const FinderID = "tools.find"

const (
	findDefault = 8  // tools a search loads
	findMost    = 25 // the most one search may ask for
)

// offered is what one run of the loop may call: every tool by wire name,
// and which of them the model is sent. A deferred tool is sent from the
// step after it was found, or called by its name.
type offered struct {
	mu     sync.Mutex
	tools  []Tool
	byWire map[string]Tool
	sent   map[string]bool // by ID
	found  []Tool          // the deferred tools sent since, in the order they were loaded
}

func offer(list []Tool) *offered {
	o := &offered{byWire: map[string]Tool{}, sent: map[string]bool{}}
	var deferred []Tool
	for _, t := range list {
		if t.ID == FinderID {
			continue
		}
		o.tools = append(o.tools, t)
		if t.Deferred {
			deferred = append(deferred, t)
		} else {
			o.sent[t.ID] = true
		}
	}
	if len(deferred) > 0 {
		o.tools = append([]Tool{o.finder(deferred)}, o.tools...)
		o.sent[FinderID] = true
	}
	for _, t := range o.tools {
		o.byWire[wireName(t.ID)] = t
	}
	return o
}

// specs are the tools the model is sent now: those it began with, in the
// order they were given, then those found since, in the order they were
// found. What was sent before never changes or moves within a run.
func (o *offered) specs() []chatservice.ToolSpec {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := make([]chatservice.ToolSpec, 0, len(o.sent))
	for _, t := range o.tools {
		if o.sent[t.ID] && !t.Deferred {
			out = append(out, specFor(t))
		}
	}
	for _, t := range o.found {
		s := specFor(t)
		s.Found = true
		out = append(out, s)
	}
	return out
}

func specFor(t Tool) chatservice.ToolSpec {
	return chatservice.ToolSpec{Name: wireName(t.ID), Description: t.Description, Parameters: t.Input}
}

// load has a tool sent from the next step on, and says whether it was not
// sent before.
func (o *offered) load(t Tool) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.sent[t.ID] {
		return false
	}
	o.sent[t.ID] = true
	o.found = append(o.found, t)
	return true
}

// finder is the tools.find tool over the deferred tools.
func (o *offered) finder(deferred []Tool) Tool {
	return Tool{
		Descriptor: extensions.Descriptor{ID: FinderID, Source: "tools"}, Title: "Find tools", Effect: EffectNone,
		Description: "Finds more tools by what they do; the ones found can be called from your next step. You are sent only the everyday tools, and there are " +
			fmt.Sprint(len(deferred)) + " more. Search before you say that something cannot be done, with the thing and the action (\"calendar create event\"), and search again in other words when nothing fits. " +
			"How many there are by the start of their name: " + groups(deferred) + ".",
		Input: json.RawMessage(`{"type":"object","properties":{` +
			`"query":{"type":"string","description":"What the tool should do, in a few words, or the start of its name, such as calendar"},` +
			`"limit":{"type":"integer","minimum":1,"maximum":25,"description":"At most this many tools (8)"}},"required":["query"]}`),
		Run: func(call Call) (Result, error) {
			args, err := Decode[struct {
				Query string
				Limit int
			}](call)
			if err != nil {
				return Result{}, err
			}
			if args.Limit <= 0 {
				args.Limit = findDefault
			}
			matches := Find(deferred, args.Query)
			more := max(0, len(matches)-min(args.Limit, findMost))
			found, names := []map[string]any{}, []string{}
			for _, t := range matches[:len(matches)-more] {
				o.load(t)
				names = append(names, wireName(t.ID))
				found = append(found, map[string]any{"name": wireName(t.ID), "description": firstSentence(t.Description)})
			}
			content := map[string]any{"found": found}
			switch {
			case len(found) == 0:
				content["note"] = "No tool matches. Try other words, or the start of a name from this tool's description."
			case more > 0:
				content["more"] = more
			}
			return Result{Content: content, Summary: fmt.Sprintf("Found %d tools for *%s*", len(found), args.Query), found: names}, nil
		},
	}
}

// groups are the tools counted by the first part of their name, such as
// "calendar 20, crm 13", in alphabetical order.
func groups(list []Tool) string {
	count := map[string]int{}
	for _, t := range list {
		first, _, _ := strings.Cut(t.ID, ".")
		count[first]++
	}
	names := make([]string, 0, len(count))
	for n := range count {
		names = append(names, n)
	}
	slices.Sort(names)
	for i, n := range names {
		names[i] = fmt.Sprintf("%s %d", n, count[n])
	}
	return strings.Join(names, ", ")
}

// Find is the tools that match a query's words, best first: a word counts
// most in the name, then in the title, then in the description, and more
// the fewer tools have it. Tools that match equally keep their order.
func Find(list []Tool, query string) []Tool {
	wanted := words(query)
	type doc struct {
		tool  Tool
		words [3][]string // name, title, description
		score float64
	}
	weights := [3]float64{4, 3, 1}
	docs := make([]doc, len(list))
	for i, t := range list {
		docs[i] = doc{tool: t, words: [3][]string{words(t.ID), words(t.Title), words(t.Description)}}
	}
	for _, w := range wanted {
		scores, having := make([]float64, len(docs)), 0
		for i, d := range docs {
			for part, have := range d.words {
				for _, h := range have {
					scores[i] = max(scores[i], weights[part]*likeness(w, h))
				}
			}
			if scores[i] > 0 {
				having++
			}
		}
		if having == 0 {
			continue
		}
		rare := math.Log(1 + float64(len(docs))/float64(having))
		for i := range docs {
			docs[i].score += scores[i] * rare
		}
	}
	docs = slices.DeleteFunc(docs, func(d doc) bool { return d.score == 0 })
	slices.SortStableFunc(docs, func(a, b doc) int {
		switch {
		case a.score > b.score:
			return -1
		case a.score < b.score:
			return 1
		}
		return 0
	})
	out := make([]Tool, len(docs))
	for i, d := range docs {
		out[i] = d.tool
	}
	return out
}

// likeness is 1 for the same word and less for one that begins the other
// ("invoice" and "invoicing" share a stem of five letters or more).
func likeness(a, b string) float64 {
	if a == b {
		return 1
	}
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	if short := min(len(a), len(b)); n >= 4 && n >= short-1 && max(len(a), len(b))-n <= 4 {
		return 0.7
	}
	return 0
}

// common are words that say nothing about what a tool does.
var common = map[string]bool{"a": true, "an": true, "and": true, "are": true, "as": true, "at": true, "be": true, "by": true, "can": true, "do": true, "for": true, "have": true, "please": true, "some": true,
	"from": true, "how": true, "i": true, "in": true, "is": true, "it": true, "its": true, "me": true, "my": true, "of": true, "on": true, "or": true, "that": true,
	"the": true, "there": true, "this": true, "to": true, "tool": true, "tools": true, "what": true, "with": true, "you": true, "your": true}

// words are a text's words in lower case, camelCase and dots split, a
// plural's s dropped, without the common ones, each once.
func words(text string) []string {
	var out []string
	var b strings.Builder
	end := func() {
		w := strings.ToLower(b.String())
		b.Reset()
		if len(w) > 3 && strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") {
			w = w[:len(w)-1]
		}
		if w != "" && !common[w] && !slices.Contains(out, w) {
			out = append(out, w)
		}
	}
	lower := false
	for _, r := range text {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) || unicode.IsUpper(r) && lower {
			end()
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
		lower = unicode.IsLower(r)
	}
	end()
	return out
}

// firstSentence is a description's first sentence, at most 200 bytes: the
// whole of it goes to the model with the tool.
func firstSentence(text string) string {
	if i := strings.Index(text, ". "); i > 0 {
		text = text[:i+1]
	}
	if len(text) > 200 {
		text = strings.ToValidUTF8(text[:200], "") + "…"
	}
	return text
}
