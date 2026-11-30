package textnodes

import (
	"fmt"

	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/text/prosody"
)

// The poetry writer's prosody nodes (forge 35f-5): deterministic, no model,
// English only.
const (
	ScanID      = "text.scan"
	RhymesID    = "text.rhymes"
	FormCheckID = "text.formCheck"
)

func contributePoetry(reg *extensions.Registry) {
	poemPin := cognition.Pin{ID: "poem", Name: "Poem", Type: "string", Optional: true, Description: "The poem: a line a line, stanzas apart by blank lines (a trailing backslash, Markdown's hard break, is dropped)"}
	cognition.Nodes.Register(reg, cognition.NodeType{
		Descriptor: extensions.Descriptor{ID: ScanID, Source: source, Order: 487}, Title: "Scan poem", Category: "Text",
		Description: "Scans a poem without a model, from the CMU Pronouncing Dictionary (rules for words it lacks): each line's words, syllables and stresses (1 primary, 2 secondary, 0 none; a word's pronunciation chosen to fit the meter), its best fitting meter (iambic, trochaic, anapestic or dactylic, with its feet and a confidence from 0 to 1) and its rhyme letter, each stanza's rhyme scheme, and the meter most lines have. English only.",
		Example:     "Scan poem over the page's text, then a reply showing each line's stresses and the scheme",
		Tags:        []string{"writing", "poetry", "prosody", "meter", "rhyme", "syllables"},
		Sample:      cognition.Values{"stanzas": []any{}, "schemes": []any{"abab"}, "scheme": "abab", "lines": 4, "meter": "iambic pentameter"},
		Pins: cognition.Pins{
			In: []cognition.Pin{poemPin},
			Out: []cognition.Pin{
				cognition.DataPin("stanzas", "Stanzas", "json", "[[{text, words [{text, syllables, stress, known}], syllables, stress, foot, feet, meter, confidence, rhyme, end}]]"),
				cognition.DataPin("schemes", "Schemes", "json", "Each stanza's rhyme scheme, e.g. [\"abab\", \"cdcd\"]"),
				cognition.DataPin("scheme", "Scheme", "string", "Every stanza's scheme, spaced"),
				cognition.DataPin("lines", "Lines", "number", "How many lines"),
				cognition.DataPin("meter", "Meter", "string", "The meter most lines have, e.g. iambic pentameter"),
			},
		},
		Run: func(x *cognition.Exec, in cognition.Values) (cognition.Values, string, error) {
			poem, _ := cognition.Get[string](in, "poem")
			sc := prosody.Scan(poem)
			stanzas, err := plain(sc.Stanzas)
			if err != nil {
				return nil, "", err
			}
			schemes, _ := plain(sc.Schemes)
			return cognition.Values{"stanzas": stanzas, "schemes": schemes, "scheme": sc.Scheme, "lines": sc.Lines, "meter": sc.Meter}, "", nil
		},
	})
	cognition.Nodes.Register(reg, cognition.NodeType{
		Descriptor: extensions.Descriptor{ID: RhymesID, Source: source, Order: 488}, Title: "Rhymes", Category: "Text",
		Description: "Finds words without a model, from the CMU Pronouncing Dictionary: those that rhyme perfectly with Word, or with Stress given, those whose stress pattern is Stress (1 stressed, 0 not, e.g. 01 for an iamb), rhyming with Word when it is given too. Spellings like Word's come first, then shorter words; empty for a word the dictionary lacks.",
		Example:     "Rhymes for the line's last word with Stress 01, to offer an iamb that rhymes",
		Tags:        []string{"writing", "poetry", "rhyme", "words"},
		Sample:      cognition.Values{"words": []any{"away", "today", "delay"}},
		Pins: cognition.Pins{
			In: []cognition.Pin{
				{ID: "word", Name: "Word", Type: "string", Optional: true, Description: "The word to rhyme with"},
				{ID: "stress", Name: "Stress", Type: "string", Optional: true, Description: "A stress pattern the words must have, digits 0 and 1"},
				{ID: "limit", Name: "Limit", Type: "number", Optional: true, Description: "At most this many; 20 when 0"},
			},
			Out: []cognition.Pin{cognition.DataPin("words", "Words", "json", "The words found")},
		},
		Run: func(x *cognition.Exec, in cognition.Values) (cognition.Values, string, error) {
			word, _ := cognition.Get[string](in, "word")
			stress, _ := cognition.Get[string](in, "stress")
			limit, _ := cognition.Get[float64](in, "limit")
			var ws []string
			if stress != "" {
				ws = prosody.WithStress(stress, word, int(limit))
			} else {
				ws = prosody.Rhymes(word, int(limit))
			}
			out, err := plain(ws)
			if err != nil {
				return nil, "", err
			}
			return cognition.Values{"words": out}, "", nil
		},
	})
	cognition.Nodes.Register(reg, cognition.NodeType{
		Descriptor: extensions.Descriptor{ID: FormCheckID, Source: source, Order: 489}, Title: "Check poem form", Category: "Text",
		Description: "Checks a poem against a fixed form without a model: its lines, stanzas, meter, syllables, rhyme scheme and refrains, by Form's id (shakespeareanSonnet, petrarchanSonnet, villanelle, sestina, ghazal, haiku, tanka, limerick, balladStanza, terzaRima, blankVerse, freeVerse) or name. Gives each departure with its line and text, to comment on; a departure may be deliberate, so nothing is changed. Fails for a form it does not know.",
		Example:     "Check poem form of the page's text with Form villanelle, then a comment on each departure",
		Tags:        []string{"writing", "poetry", "form", "sonnet", "check"},
		Sample:      cognition.Values{"departures": []any{map[string]any{"line": 2, "quote": "an old pond", "message": "Line 2 has 3 syllables; a Haiku's line 2 has 7.", "severity": "warning"}}, "form": "Haiku"},
		Pins: cognition.Pins{
			In: []cognition.Pin{cognition.ExecPin(cognition.Then, "Then"), poemPin,
				{ID: "form", Name: "Form", Type: "string", Optional: true, Description: "The form's id or name"}},
			Out: []cognition.Pin{
				cognition.ExecPin(cognition.Then, "Then"), cognition.ExecPin("failed", "Failed"),
				cognition.DataPin("departures", "Departures", "json", "[{line, quote, message, severity}], line 0 for the whole poem"),
				cognition.DataPin("form", "Form", "string", "The form's name"),
				cognition.DataPin("error", "Error", "string", "Why it could not check"),
			},
		},
		Run: func(x *cognition.Exec, in cognition.Values) (cognition.Values, string, error) {
			poem, _ := cognition.Get[string](in, "poem")
			id, _ := cognition.Get[string](in, "form")
			f, ok := prosody.FormOf(id)
			if !ok {
				return cognition.Values{"error": fmt.Sprintf("there is no poem form %q", id)}, "failed", nil
			}
			out, err := plain(prosody.Check(poem, f))
			if err != nil {
				return nil, "", err
			}
			return cognition.Values{"departures": out, "form": f.Name}, cognition.Then, nil
		},
	})
}
