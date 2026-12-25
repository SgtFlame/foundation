package anthropic

import (
	"encoding/json"
	"strings"

	"github.com/SgtFlame/foundation/backend/features/ai/providers"
	"github.com/SgtFlame/foundation/backend/features/ai/services/chatservice"
)

// message is a Messages API reply, whole or as a stream builds it.
type message struct {
	Content    []contentBlock `json:"content"`
	StopReason string         `json:"stop_reason"`
	Usage      usage          `json:"usage"`
}

type contentBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text,omitempty"`
	ID        string          `json:"id,omitempty"`
	Name      string          `json:"name,omitempty"`
	Input     json.RawMessage `json:"input,omitempty"`
	Thinking  string          `json:"thinking,omitempty"`
	Signature string          `json:"signature,omitempty"`
	Data      string          `json:"data,omitempty"` // redacted_thinking

	partial strings.Builder // a streamed tool_use's input
}

type usage struct {
	InputTokens              int `json:"input_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
	OutputTokens             int `json:"output_tokens"`
}

// output is the reply as the chat service's: text, tool calls (the first
// carrying the reply as it came as its signature, when it has thinking), finish reason and
// usage, with input counting the cached and cache-written tokens.
func (m *message) output() chatservice.ChatOutput {
	var out chatservice.ChatOutput
	var text strings.Builder
	var whole []json.RawMessage // every block, in order
	thinking := false
	for i := range m.Content {
		b := &m.Content[i]
		switch b.Type {
		case "text":
			text.WriteString(b.Text)
			if b.Text != "" { // the API refuses an empty one back
				whole = append(whole, block(map[string]any{"type": "text", "text": b.Text}))
			}
		case "tool_use":
			args := b.Input
			if len(args) == 0 || string(args) == "null" {
				args = json.RawMessage(`{}`)
			}
			out.ToolCalls = append(out.ToolCalls, chatservice.ToolCall{ID: b.ID, Name: b.Name, Args: args})
			whole = append(whole, block(map[string]any{"type": "tool_use", "id": b.ID, "name": b.Name, "input": args}))
		case "thinking":
			thinking = true
			whole = append(whole, block(map[string]any{"type": "thinking", "thinking": b.Thinking, "signature": b.Signature}))
		case "redacted_thinking":
			thinking = true
			whole = append(whole, block(map[string]any{"type": "redacted_thinking", "data": b.Data}))
		}
	}
	if thinking && len(out.ToolCalls) > 0 {
		raw, _ := json.Marshal(whole)
		out.ToolCalls[0].Signature = append([]byte(contentPrefix), raw...)
	}
	out.Content = text.String()
	out.FinishReason = finishReason(m.StopReason)
	u := m.Usage
	out.Usage = chatservice.Usage{
		InputTokens:  u.InputTokens + u.CacheCreationInputTokens + u.CacheReadInputTokens,
		CachedTokens: u.CacheReadInputTokens,
		OutputTokens: u.OutputTokens,
	}
	return out
}

func finishReason(r string) string {
	switch r {
	case "end_turn", "stop_sequence", "tool_use", "":
		return "stop"
	case "max_tokens", "model_context_window_exceeded":
		return "length"
	case "refusal":
		return "safety"
	}
	return strings.ToLower(r)
}

// streamed builds a message from the stream's events.
type streamed struct {
	msg      message
	deltaErr error // onDelta's own error, returned as it is
}

type streamEvent struct {
	Type         string          `json:"type"`
	Index        int             `json:"index"`
	Message      *message        `json:"message"`
	ContentBlock *contentBlock   `json:"content_block"`
	Delta        json.RawMessage `json:"delta"`
	Usage        *usage          `json:"usage"`
	Error        *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

type blockDelta struct {
	Type        string `json:"type"`
	Text        string `json:"text"`
	PartialJSON string `json:"partial_json"`
	Thinking    string `json:"thinking"`
	Signature   string `json:"signature"`
	StopReason  string `json:"stop_reason"`
}

func (s *streamed) event(data []byte, onDelta func(chatservice.Delta) error) error {
	var e streamEvent
	if err := json.Unmarshal(data, &e); err != nil {
		return nil // not ours to understand; the API may add events
	}
	switch e.Type {
	case "message_start":
		if e.Message != nil {
			s.msg.Usage = e.Message.Usage
		}
	case "content_block_start":
		if e.ContentBlock != nil {
			for len(s.msg.Content) <= e.Index {
				s.msg.Content = append(s.msg.Content, contentBlock{})
			}
			b := &s.msg.Content[e.Index]
			b.Type, b.ID, b.Name, b.Text, b.Thinking, b.Signature, b.Data =
				e.ContentBlock.Type, e.ContentBlock.ID, e.ContentBlock.Name, e.ContentBlock.Text, e.ContentBlock.Thinking, e.ContentBlock.Signature, e.ContentBlock.Data
		}
	case "content_block_delta":
		if e.Index >= len(s.msg.Content) {
			return nil
		}
		b := &s.msg.Content[e.Index]
		var d blockDelta
		_ = json.Unmarshal(e.Delta, &d)
		switch d.Type {
		case "text_delta":
			b.Text += d.Text
			if d.Text != "" {
				if err := onDelta(chatservice.Delta{Text: d.Text}); err != nil {
					s.deltaErr = err
					return err
				}
			}
		case "input_json_delta":
			b.partial.WriteString(d.PartialJSON)
		case "thinking_delta":
			b.Thinking += d.Thinking
		case "signature_delta":
			b.Signature += d.Signature
		}
	case "content_block_stop":
		if e.Index < len(s.msg.Content) {
			if b := &s.msg.Content[e.Index]; b.Type == "tool_use" && b.partial.Len() > 0 {
				b.Input = json.RawMessage(b.partial.String())
				if !json.Valid(b.Input) {
					b.Input = json.RawMessage(`{}`)
				}
			}
		}
	case "message_delta":
		var d blockDelta
		_ = json.Unmarshal(e.Delta, &d)
		if d.StopReason != "" {
			s.msg.StopReason = d.StopReason
		}
		if e.Usage != nil {
			// message_delta's usage is cumulative; keep the input counts
			// message_start gave when it leaves them out
			s.msg.Usage.OutputTokens = e.Usage.OutputTokens
			if e.Usage.InputTokens > 0 {
				s.msg.Usage.InputTokens = e.Usage.InputTokens
			}
			if e.Usage.CacheReadInputTokens > 0 {
				s.msg.Usage.CacheReadInputTokens = e.Usage.CacheReadInputTokens
			}
			if e.Usage.CacheCreationInputTokens > 0 {
				s.msg.Usage.CacheCreationInputTokens = e.Usage.CacheCreationInputTokens
			}
		}
	case "error":
		msg, kind := "stream failed", ""
		if e.Error != nil {
			msg, kind = e.Error.Message, e.Error.Type
		}
		status := 502
		switch kind {
		case "overloaded_error":
			status = 529
		case "rate_limit_error":
			status = 429
		case "invalid_request_error":
			status = 400
		}
		return providers.FromStatus("anthropic", status, msg)
	}
	return nil
}
