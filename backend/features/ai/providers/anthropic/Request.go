package anthropic

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/SgtFlame/foundation/backend/features/ai/providers"
	"github.com/SgtFlame/foundation/backend/features/ai/services/chatservice"
)

// thinkingPrefix marks a tool call's Signature as this provider's: the
// thinking blocks of the reply that made the call, sent back unchanged in
// the history so the model continues its reasoning. A signature without it
// (Gemini's) is left out.
const thinkingPrefix = "anthropic-thinking:"

type body struct {
	Model        string         `json:"model"`
	MaxTokens    int            `json:"max_tokens"`
	System       string         `json:"system,omitempty"`
	Messages     []msgParam     `json:"messages"`
	Temperature  *float32       `json:"temperature,omitempty"`
	Thinking     *thinkingParam `json:"thinking,omitempty"`
	Tools        []toolParam    `json:"tools,omitempty"`
	ToolChoice   *toolChoice    `json:"tool_choice,omitempty"`
	OutputConfig *outputConfig  `json:"output_config,omitempty"`
	CacheControl *cacheControl  `json:"cache_control,omitempty"`
	Stream       bool           `json:"stream,omitempty"`
}

type msgParam struct {
	Role    string            `json:"role"`
	Content []json.RawMessage `json:"content"`
}

type thinkingParam struct {
	Type         string `json:"type"`
	BudgetTokens int    `json:"budget_tokens,omitempty"`
}

type toolParam struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"input_schema"`
}

type toolChoice struct {
	Type string `json:"type"`
}

type outputConfig struct {
	Effort string        `json:"effort,omitempty"`
	Format *outputFormat `json:"format,omitempty"`
}

type outputFormat struct {
	Type   string `json:"type"`
	Schema any    `json:"schema"`
}

type cacheControl struct {
	Type string `json:"type"`
}

// request is the Messages API body for in.
func request(in chatservice.ChatInput, stream bool) ([]byte, error) {
	v := version(in.Model)
	b := body{Model: in.Model, System: in.System, Stream: stream, CacheControl: &cacheControl{Type: "ephemeral"}}
	b.MaxTokens = defaultMaxTokens
	if stream {
		b.MaxTokens = defaultStreamMaxTokens
	}
	if in.MaxTokens != nil && *in.MaxTokens > 0 {
		b.MaxTokens = *in.MaxTokens
	}

	thinkingOn := false
	switch {
	case v.legacyThinking():
		// Before 4.6 a model thinks only with a budget, below max_tokens
		if in.ThinkingBudget != nil && *in.ThinkingBudget != 0 {
			budget := *in.ThinkingBudget
			if budget < 0 {
				budget = 8192
			}
			budget = max(budget, 1024)
			if b.MaxTokens <= budget {
				b.MaxTokens = budget + 4096
			}
			b.Thinking = &thinkingParam{Type: "enabled", BudgetTokens: budget}
			thinkingOn = true
		}
	default:
		// Later models think adaptively, as deeply as their effort says;
		// a budget is translated into an effort, and 0 into the lowest,
		// since the newest models refuse to turn thinking off
		b.Thinking = &thinkingParam{Type: "adaptive"}
		thinkingOn = true
		if in.ThinkingBudget != nil {
			b.OutputConfig = &outputConfig{Effort: effort(*in.ThinkingBudget)}
		}
	}
	if in.Temperature != nil && v.sampling() && !thinkingOn {
		b.Temperature = in.Temperature
	}

	if len(in.JSONSchema) > 0 {
		var schema any
		if err := json.Unmarshal(in.JSONSchema, &schema); err != nil {
			return nil, providers.Errorf(http.StatusBadRequest, "jsonSchema: %s", err)
		}
		if b.OutputConfig == nil {
			b.OutputConfig = &outputConfig{}
		}
		b.OutputConfig.Format = &outputFormat{Type: "json_schema", Schema: closed(schema)}
	}

	for _, t := range in.Tools {
		schema := t.Parameters
		if len(schema) == 0 {
			schema = json.RawMessage(`{"type": "object", "properties": {}}`)
		}
		b.Tools = append(b.Tools, toolParam{Name: t.Name, Description: t.Description, InputSchema: schema})
	}
	if len(b.Tools) > 0 {
		switch in.ToolChoice {
		case chatservice.ToolChoiceNone:
			b.ToolChoice = &toolChoice{Type: "none"}
		case chatservice.ToolChoiceRequired:
			if v.forcedToolChoice() {
				b.ToolChoice = &toolChoice{Type: "any"}
			} else {
				// The newest models refuse a forced choice: ask for a call
				b.System = strings.TrimSpace(b.System + "\n\n" + requiredHint)
			}
		}
	}

	msgs, err := messages(providers.WithCallIDs(in.Messages))
	if err != nil {
		return nil, err
	}
	b.Messages = msgs
	return json.Marshal(b)
}

// messages maps the history to the API's: tool results are the user's
// tool_result blocks, and a reply's tool calls are tool_use blocks after
// its thinking blocks.
func messages(in []chatservice.Message) ([]msgParam, error) {
	out := make([]msgParam, 0, len(in))
	for _, m := range in {
		var content []json.RawMessage
		role := "user"
		switch m.Role {
		case chatservice.RoleAssistant:
			role = "assistant"
			for _, c := range m.ToolCalls {
				if s := string(c.Signature); strings.HasPrefix(s, thinkingPrefix) {
					var blocks []json.RawMessage
					if json.Unmarshal([]byte(strings.TrimPrefix(s, thinkingPrefix)), &blocks) == nil {
						content = append(content, blocks...)
					}
					break
				}
			}
			if m.Content != "" {
				content = append(content, block(map[string]any{"type": "text", "text": m.Content}))
			}
			for _, c := range m.ToolCalls {
				args := c.Args
				if len(args) == 0 || !json.Valid(args) {
					args = json.RawMessage(`{}`)
				}
				content = append(content, block(map[string]any{"type": "tool_use", "id": c.ID, "name": c.Name, "input": args}))
			}
			if len(content) == 0 {
				content = append(content, block(map[string]any{"type": "text", "text": "…"}))
			}
		case chatservice.RoleTool:
			for _, r := range m.Results {
				result := string(r.Result)
				if result == "" {
					result = "{}"
				}
				content = append(content, block(map[string]any{"type": "tool_result", "tool_use_id": r.CallID, "content": result}))
			}
		default:
			content = append(content, block(map[string]any{"type": "text", "text": nonEmpty(m.Content)}))
		}
		out = append(out, msgParam{Role: role, Content: content})
	}
	return out, nil
}

func block(v map[string]any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

// nonEmpty keeps a message valid: the API refuses empty text blocks.
func nonEmpty(s string) string {
	if strings.TrimSpace(s) == "" {
		return "…"
	}
	return s
}

// effort is a thinking budget as an effort level.
func effort(budget int) string {
	switch {
	case budget < 0:
		return "" // the model's default
	case budget <= 2048:
		return "low"
	case budget <= 8192:
		return "medium"
	case budget <= 32768:
		return "high"
	}
	return "xhigh"
}

// closed makes every object in a JSON reply's schema refuse properties it
// does not list, as structured outputs require.
func closed(schema any) any {
	switch s := schema.(type) {
	case map[string]any:
		out := make(map[string]any, len(s)+1)
		for k, v := range s {
			out[k] = closed(v)
		}
		if t, _ := s["type"].(string); t == "object" {
			if _, set := s["additionalProperties"]; !set {
				out["additionalProperties"] = false
			}
		}
		return out
	case []any:
		out := make([]any, len(s))
		for i, v := range s {
			out[i] = closed(v)
		}
		return out
	}
	return schema
}

// modelVersion is what the request depends on in a model's name.
type modelVersion struct {
	family       string // opus, sonnet, haiku, fable, mythos; empty for claude-3 names
	major, minor int
}

var versionRE = regexp.MustCompile(`claude-(?:([a-z]+)-)?(\d+)(?:-(\d)(?:\D|$))?`)

// version reads a model's family and version from its ID, with or without
// a platform's prefix (anthropic., us.anthropic.); a name it cannot read is
// taken for a newer model than any it knows.
func version(model string) modelVersion {
	m := versionRE.FindStringSubmatch(model)
	if m == nil {
		return modelVersion{major: 99}
	}
	v := modelVersion{family: m[1]}
	v.major, _ = strconv.Atoi(m[2])
	if m[3] != "" {
		v.minor, _ = strconv.Atoi(m[3])
	}
	return v
}

func (v modelVersion) atLeast(major, minor int) bool {
	return v.major > major || (v.major == major && v.minor >= minor)
}

// legacyThinking: before 4.6 thinking takes budget_tokens.
func (v modelVersion) legacyThinking() bool { return !v.atLeast(4, 6) }

// sampling: from 4.7 a temperature is refused.
func (v modelVersion) sampling() bool { return !v.atLeast(4, 7) }

// forcedToolChoice: Opus and Sonnet 5.5, Fable and Mythos 5.1 and later
// refuse tool_choice any.
func (v modelVersion) forcedToolChoice() bool {
	if v.family == "fable" || v.family == "mythos" {
		return !v.atLeast(5, 1)
	}
	return !v.atLeast(5, 5)
}

// requiredHint asks for a tool call where the model refuses a forced choice
// (contracttest.RequiredHint).
const requiredHint = "Answer by calling one of the tools."
