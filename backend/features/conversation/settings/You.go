package conversationsettings

import (
	"encoding/json"
	"strings"

	"github.com/SgtFlame/foundation/backend/features/cognition/tmpl"
	"github.com/SgtFlame/foundation/backend/features/config"
	"github.com/SgtFlame/foundation/backend/features/extensions"
)

// YouID is the chat.you section's ID (forge 15j).
const YouID = "chat.you"

// The tones of the chat.you section: how the chat talks to the person.
const (
	ToneRelaxed = "relaxed"
	ToneNeutral = "neutral" // says nothing about the tone
	ToneFormal  = "formal"
)

// You is the chat.you section: how the chat addresses the person it talks
// to.
type You struct {
	CallMe string `json:"callMe"` // what to call them; the first word of their display name when empty
	Tone   string `json:"tone"`
	Prompt string `json:"prompt"` // a Go template over displayName, callMe and tone, added to every mode's instructions
}

// maxName bounds a name in the prompt, in bytes.
const maxName = 80

// Name is what to call a person whose display name is displayName: what
// they chose, else the first word of the display name.
func (y You) Name(displayName string) string {
	if name := cleanName(y.CallMe); name != "" {
		return name
	}
	first, _, _ := strings.Cut(cleanName(displayName), " ")
	return first
}

// Render is the prompt for a person whose display name is displayName;
// empty when there is nothing to say.
func (y You) Render(displayName string) (string, error) {
	out, err := tmpl.Render(y.Prompt, map[string]any{
		"displayName": cleanName(displayName), "callMe": y.Name(displayName), "tone": y.Tone,
	}, tmpl.Env{})
	return strings.TrimSpace(out), err
}

// cleanName is a name on one line, cut to maxName.
func cleanName(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > maxName {
		s = strings.TrimSpace(strings.ToValidUTF8(s[:maxName], ""))
	}
	return s
}

// youPrompt is the default prompt. The names are quoted: they are data.
const youPrompt = `{{if or .callMe (eq .tone "relaxed" "formal")}}# The person you are talking to
{{end}}{{if and .displayName (ne .displayName .callMe)}}Their full name is {{json .displayName}}.
{{end}}{{if .callMe}}Call them {{json .callMe}}, and nothing longer or more formal. Use the name only where a person would, not in every reply.
{{end}}{{if eq .tone "relaxed"}}Talk to them as a friendly colleague would: relaxed, in plain words and contractions, without stiff or ceremonious phrases. This is about how you talk to them; text you write for them to use keeps the tone it needs.
{{else if eq .tone "formal"}}Talk to them politely and formally: full sentences, no slang, contractions or jokes.
{{end}}`

const youSchema = `{
  "type": "object",
  "properties": {
    "callMe": {"type": "string", "title": "What to call you", "scopes": ["user"], "description": "The name the assistant uses for you. Empty uses the first word of your display name"},
    "tone": {"type": "enum", "title": "Tone", "options": [{"value": "relaxed", "label": "Relaxed"}, {"value": "neutral", "label": "Neutral"}, {"value": "formal", "label": "Formal"}], "description": "How the assistant talks to you. Neutral leaves it to the chat mode. What it writes for you, such as an email, keeps the tone that needs"},
    "prompt": {"type": "string", "title": "Instructions", "format": "multiline", "scopes": ["app", "tenant"], "description": "What every chat mode is told about the person: a Go template over displayName, callMe and tone"}
  }
}`

func contributeYou(reg *extensions.Registry) {
	defaults, _ := json.Marshal(You{Tone: ToneRelaxed, Prompt: youPrompt})
	config.Sections.Register(reg, config.Section{
		Descriptor:  extensions.Descriptor{ID: YouID, Order: 129, Source: "conversation"},
		Title:       "How the chat talks to you",
		Description: "What the assistant calls you (at the User level), and how relaxed or formal it is.",
		Category:    []string{"AI", "Chat"},
		Scopes:      []string{"app", "tenant", "user"},
		Schema:      json.RawMessage(youSchema),
		Defaults:    defaults,
		Version:     1,
	})
}
