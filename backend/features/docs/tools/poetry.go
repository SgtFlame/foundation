package docstools

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/text/prosody"
	"github.com/SgtFlame/foundation/backend/features/tools"
)

// The poetry writer's prosody tools (forge 35f-5): syllables, stress,
// rhyme and forms counted by Foundation, never by the model.
const (
	ScanID      = "prosody.scan"
	RhymesID    = "prosody.rhymes"
	CheckFormID = "prosody.checkForm"
)

func formIDs() string {
	ids := make([]string, len(prosody.Forms))
	for i, f := range prosody.Forms {
		ids[i] = f.ID
	}
	return strings.Join(ids, ", ")
}

func contributePoetry(reg *extensions.Registry) {
	tools.Tools.Register(reg, tools.Tool{
		Descriptor:  extensions.Descriptor{ID: ScanID, Order: 1295, Source: source},
		Title:       "Scan a poem",
		Description: "Scans a poem or a line, counted by a pronouncing dictionary rather than guessed: each line's syllables, its stresses (1 stressed, 2 secondary, 0 unstressed), the meter it fits best with a confidence, and its rhyme letter, and each stanza's rhyme scheme. Call it before saying anything about a line's syllables, meter or rhymes, and to check an alternative line keeps them. English only.",
		Input:       json.RawMessage(`{"type":"object","properties":{"poem":{"type":"string","minLength":1,"description":"The poem or line: a line a line, stanzas apart by blank lines"}},"required":["poem"]}`),
		Effect:      tools.EffectNone,
		Run: func(call tools.Call) (tools.Result, error) {
			a, err := tools.Decode[struct{ Poem string }](call)
			if err != nil {
				return tools.Result{}, err
			}
			sc := prosody.Scan(a.Poem)
			var lines []map[string]any
			for _, st := range sc.Stanzas {
				for _, l := range st {
					lines = append(lines, map[string]any{"text": l.Text, "syllables": l.Syllables, "stress": l.Stress, "meter": l.Meter, "confidence": l.Confidence, "rhyme": l.Rhyme})
				}
			}
			return tools.Result{Content: map[string]any{"lines": lines, "scheme": sc.Scheme, "meter": sc.Meter},
				Summary: fmt.Sprintf("Scanned %d lines: %s, %s", sc.Lines, sc.Meter, sc.Scheme)}, nil
		},
	})
	tools.Tools.Register(reg, tools.Tool{
		Descriptor:  extensions.Descriptor{ID: RhymesID, Order: 1296, Source: source},
		Title:       "Find rhymes",
		Description: "Finds words in the pronouncing dictionary: perfect rhymes for a word, or words with a stress pattern (1 stressed, 0 not: 01 is an iamb, 100 a dactyl), rhyming with the word when both are given. English only.",
		Input:       json.RawMessage(`{"type":"object","properties":{"word":{"type":"string","description":"The word to rhyme with"},"stress":{"type":"string","pattern":"^[012]+$","description":"A stress pattern the words must have"},"limit":{"type":"integer","minimum":1,"maximum":60,"description":"At most this many, 20 by default"}}}`),
		Effect:      tools.EffectNone,
		Run: func(call tools.Call) (tools.Result, error) {
			a, err := tools.Decode[struct {
				Word   string
				Stress string
				Limit  int
			}](call)
			if err != nil {
				return tools.Result{}, err
			}
			var ws []string
			switch {
			case a.Stress != "":
				ws = prosody.WithStress(a.Stress, a.Word, a.Limit)
			case a.Word != "":
				ws = prosody.Rhymes(a.Word, a.Limit)
			default:
				return tools.Result{}, errors.New("give a word, a stress pattern, or both")
			}
			if ws == nil {
				ws = []string{}
			}
			return tools.Result{Content: map[string]any{"words": ws}, Summary: fmt.Sprintf("Found %d words", len(ws))}, nil
		},
	})
	tools.Tools.Register(reg, tools.Tool{
		Descriptor:  extensions.Descriptor{ID: CheckFormID, Order: 1297, Source: source},
		Title:       "Check a poem's form",
		Description: "Checks a poem against a fixed form (" + formIDs() + "): its lines, stanzas, meter, syllables, rhyme scheme and refrains, giving each departure with its line. A departure may be deliberate: report it, never fix it unasked.",
		Input:       json.RawMessage(`{"type":"object","properties":{"poem":{"type":"string","minLength":1,"description":"The poem, a line a line, stanzas apart by blank lines"},"form":{"type":"string","minLength":1,"description":"The form's id or name"}},"required":["poem","form"]}`),
		Effect:      tools.EffectNone,
		Run: func(call tools.Call) (tools.Result, error) {
			a, err := tools.Decode[struct{ Poem, Form string }](call)
			if err != nil {
				return tools.Result{}, err
			}
			f, ok := prosody.FormOf(a.Form)
			if !ok {
				return tools.Result{}, fmt.Errorf("there is no poem form %q: use one of %s", a.Form, formIDs())
			}
			d := prosody.Check(a.Poem, f)
			if d == nil {
				d = []prosody.Departure{}
			}
			return tools.Result{Content: map[string]any{"form": f.Name, "departures": d}, Summary: fmt.Sprintf("Checked against %s: %d departures", f.Name, len(d))}, nil
		},
	})
}
