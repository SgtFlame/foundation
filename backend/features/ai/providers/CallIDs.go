package providers

import (
	"fmt"
	"slices"

	"github.com/SgtFlame/foundation/backend/features/ai/services/chatservice"
)

// WithCallIDs is msgs with every tool call and result carrying an ID, for
// APIs that pair them by ID (Anthropic, Chat Completions) when the history
// came from one that may not (Gemini). A call without an ID gets one from
// its place, and a result whose ID names no call of the message before it
// takes the ID of the call at its own place. msgs is not changed.
func WithCallIDs(msgs []chatservice.Message) []chatservice.Message {
	out := make([]chatservice.Message, len(msgs))
	var last []string // the IDs of the previous assistant message's calls
	for i, m := range msgs {
		switch {
		case m.Role == chatservice.RoleAssistant && len(m.ToolCalls) > 0:
			m.ToolCalls = slices.Clone(m.ToolCalls)
			last = make([]string, len(m.ToolCalls))
			for j := range m.ToolCalls {
				if m.ToolCalls[j].ID == "" {
					m.ToolCalls[j].ID = fmt.Sprintf("call_%d_%d", i, j)
				}
				last[j] = m.ToolCalls[j].ID
			}
		case m.Role == chatservice.RoleTool:
			m.Results = slices.Clone(m.Results)
			for j := range m.Results {
				if !slices.Contains(last, m.Results[j].CallID) && j < len(last) {
					m.Results[j].CallID = last[j]
				}
			}
		}
		out[i] = m
	}
	return out
}
