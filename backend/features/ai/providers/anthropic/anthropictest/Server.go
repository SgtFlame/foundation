// Package anthropictest is a stand-in for Anthropic's Messages API (forge
// 64f-1), written from its reference: scripted by contracttest.Script, it
// answers /v1/messages whole or streamed and refuses what the API refuses
// (no key, a tool result answering no call).
package anthropictest

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"

	"github.com/SgtFlame/foundation/backend/features/ai/providers/contracttest"
	"github.com/SgtFlame/foundation/backend/features/ai/services/chatservice"
)

// Server is the stand-in; URL is its base URL.
type Server struct {
	contracttest.Script
	*httptest.Server
	mu   sync.Mutex
	last []byte
}

// Last is the raw body of the last request.
func (s *Server) Last() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.last
}

// New starts a stand-in; Close it when done.
func New() *Server {
	s := &Server{}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	return s
}

type request struct {
	Model    string          `json:"model"`
	System   json.RawMessage `json:"system"`
	Messages []struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	} `json:"messages"`
	Tools []struct {
		Name string `json:"name"`
	} `json:"tools"`
	ToolChoice *struct {
		Type string `json:"type"`
	} `json:"tool_choice"`
	OutputConfig *struct {
		Format json.RawMessage `json:"format"`
	} `json:"output_config"`
	Stream    bool `json:"stream"`
	MaxTokens int  `json:"max_tokens"`
}

type block struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/v1/messages" || r.Method != http.MethodPost {
		fail(w, http.StatusNotFound, "not_found_error", "no such endpoint")
		return
	}
	if r.Header.Get("x-api-key") == "" {
		fail(w, http.StatusUnauthorized, "authentication_error", "x-api-key header is required")
		return
	}
	if r.Header.Get("anthropic-version") == "" {
		fail(w, http.StatusBadRequest, "invalid_request_error", "anthropic-version header is required")
		return
	}
	raw, _ := io.ReadAll(r.Body)
	var req request
	if err := json.Unmarshal(raw, &req); err != nil {
		fail(w, http.StatusBadRequest, "invalid_request_error", err.Error())
		return
	}
	s.mu.Lock()
	s.last = raw
	s.mu.Unlock()
	if req.MaxTokens <= 0 {
		fail(w, http.StatusBadRequest, "invalid_request_error", "max_tokens: field required")
		return
	}
	seen, err := understand(req)
	if err != nil {
		fail(w, http.StatusBadRequest, "invalid_request_error", err.Error())
		return
	}
	reply, status, msg, n := s.Take(seen)
	if status != 0 {
		kind := "api_error"
		switch status {
		case 529:
			kind = "overloaded_error"
		case http.StatusTooManyRequests:
			kind = "rate_limit_error"
		case http.StatusBadRequest:
			kind = "invalid_request_error"
		case http.StatusUnauthorized:
			kind = "authentication_error"
		}
		fail(w, status, kind, msg)
		return
	}
	stop := "end_turn"
	switch {
	case reply.Finish == "length":
		stop = "max_tokens"
	case reply.Finish == "safety":
		stop = "refusal"
	case len(reply.Calls) > 0:
		stop = "tool_use"
	}
	var content []map[string]any
	if reply.Text != "" {
		content = append(content, map[string]any{"type": "text", "text": reply.Text})
	}
	for i, c := range reply.Calls {
		id := c.ID
		if id == "" {
			id = fmt.Sprintf("toolu_%d_%d", n, i)
		}
		content = append(content, map[string]any{"type": "tool_use", "id": id, "name": c.Name, "input": c.Args})
	}
	usage := map[string]any{"input_tokens": reply.Input - reply.Cached, "cache_read_input_tokens": reply.Cached, "cache_creation_input_tokens": 0, "output_tokens": reply.Output}
	if !req.Stream {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": fmt.Sprintf("msg_%d", n), "type": "message", "role": "assistant", "model": req.Model,
			"content": content, "stop_reason": stop, "usage": usage})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	send := func(event string, v any) {
		b, _ := json.Marshal(v)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b)
	}
	send("message_start", map[string]any{"type": "message_start", "message": map[string]any{"id": fmt.Sprintf("msg_%d", n), "type": "message", "role": "assistant",
		"content": []any{}, "model": req.Model, "usage": map[string]any{"input_tokens": reply.Input - reply.Cached, "cache_read_input_tokens": reply.Cached, "output_tokens": 1}}})
	send("ping", map[string]any{"type": "ping"})
	for i, b := range content {
		switch b["type"] {
		case "text":
			send("content_block_start", map[string]any{"type": "content_block_start", "index": i, "content_block": map[string]any{"type": "text", "text": ""}})
			for _, piece := range contracttest.Pieces(reply.Text) {
				send("content_block_delta", map[string]any{"type": "content_block_delta", "index": i, "delta": map[string]any{"type": "text_delta", "text": piece}})
			}
		case "tool_use":
			send("content_block_start", map[string]any{"type": "content_block_start", "index": i, "content_block": map[string]any{"type": "tool_use", "id": b["id"], "name": b["name"], "input": map[string]any{}}})
			args := string(b["input"].(json.RawMessage))
			half := len(args) / 2
			for _, part := range []string{args[:half], args[half:]} {
				send("content_block_delta", map[string]any{"type": "content_block_delta", "index": i, "delta": map[string]any{"type": "input_json_delta", "partial_json": part}})
			}
		}
		send("content_block_stop", map[string]any{"type": "content_block_stop", "index": i})
	}
	send("message_delta", map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": stop}, "usage": map[string]any{"output_tokens": reply.Output}})
	send("message_stop", map[string]any{"type": "message_stop"})
}

// understand reads a request as the chat service's terms, refusing a
// tool result that answers no tool_use of the message before it.
func understand(req request) (contracttest.Seen, error) {
	seen := contracttest.Seen{Model: req.Model, Stream: req.Stream, ToolChoice: chatservice.ToolChoiceAuto}
	if len(req.System) > 0 {
		if json.Unmarshal(req.System, &seen.System) != nil {
			var blocks []block
			_ = json.Unmarshal(req.System, &blocks)
			for _, b := range blocks {
				seen.System += b.Text
			}
		}
	}
	for _, t := range req.Tools {
		seen.Tools = append(seen.Tools, t.Name)
	}
	if req.ToolChoice != nil {
		switch req.ToolChoice.Type {
		case "any", "tool":
			seen.ToolChoice = chatservice.ToolChoiceRequired
		case "none":
			seen.ToolChoice = chatservice.ToolChoiceNone
		}
	}
	if strings.Contains(seen.System, contracttest.RequiredHint) {
		seen.ToolChoice = chatservice.ToolChoiceRequired
		seen.System = strings.TrimSpace(strings.ReplaceAll(seen.System, contracttest.RequiredHint, ""))
	}
	seen.JSONSchema = req.OutputConfig != nil && len(req.OutputConfig.Format) > 0
	var lastCalls map[string]bool
	for i, m := range req.Messages {
		var blocks []block
		var text string
		if json.Unmarshal(m.Content, &text) == nil {
			blocks = []block{{Type: "text", Text: text}}
		} else if err := json.Unmarshal(m.Content, &blocks); err != nil {
			return seen, fmt.Errorf("messages.%d.content: %s", i, err)
		}
		msg := chatservice.Message{Role: chatservice.RoleUser}
		if m.Role == "assistant" {
			msg.Role = chatservice.RoleAssistant
		}
		calls := map[string]bool{}
		for j, b := range blocks {
			switch b.Type {
			case "text":
				if b.Text == "" {
					return seen, fmt.Errorf("messages.%d.content.%d: text content blocks must be non-empty", i, j)
				}
				msg.Content += b.Text
			case "tool_use":
				if b.ID == "" {
					return seen, fmt.Errorf("messages.%d.content.%d.id: field required", i, j)
				}
				calls[b.ID] = true
				msg.ToolCalls = append(msg.ToolCalls, chatservice.ToolCall{ID: b.ID, Name: b.Name, Args: b.Input})
			case "tool_result":
				if !lastCalls[b.ToolUseID] {
					return seen, fmt.Errorf("messages.%d.content.%d: unexpected tool_use_id %q in tool_result blocks", i, j, b.ToolUseID)
				}
				var result string
				res := b.Content
				if json.Unmarshal(b.Content, &result) == nil {
					res = json.RawMessage(result)
				}
				msg.Role = chatservice.RoleTool
				msg.Results = append(msg.Results, chatservice.ToolResult{CallID: b.ToolUseID, Result: res})
			case "thinking", "redacted_thinking":
			}
		}
		lastCalls = calls
		seen.Messages = append(seen.Messages, msg)
	}
	return seen, nil
}

func fail(w http.ResponseWriter, status int, kind, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"type": "error", "error": map[string]any{"type": kind, "message": msg}})
}
