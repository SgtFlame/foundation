package anthropic

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/ai/providers/anthropic/anthropictest"
	"github.com/SgtFlame/foundation/backend/features/ai/providers/contracttest"
	"github.com/SgtFlame/foundation/backend/features/ai/services/chatservice"
)

func stubbed(t *testing.T) (*Provider, *anthropictest.Server) {
	srv := anthropictest.New()
	t.Cleanup(srv.Close)
	return New(WithEndpoint(func(context.Context) Endpoint { return Endpoint{APIKey: "k", BaseURL: srv.URL} })), srv
}

func TestContract(t *testing.T) {
	for _, model := range []string{"claude-sonnet-5-5", "claude-haiku-4-5", "claude-opus-4-6"} {
		t.Run(model, func(t *testing.T) {
			p, srv := stubbed(t)
			contracttest.Run(t, contracttest.Case{P: p, Stub: srv, Model: model, Unconfigured: New(), Busy: []int{429, 529, 503}})
		})
	}
}

// lastBody is the last request's JSON as a map.
func lastBody(t *testing.T, srv *anthropictest.Server) map[string]any {
	var m map[string]any
	if err := json.Unmarshal(srv.Last(), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestModelRules(t *testing.T) {
	p, srv := stubbed(t)
	temp, budget, zero, max := float32(0.3), 20000, 0, 2000
	user := []chatservice.Message{{Role: chatservice.RoleUser, Content: "hi"}}
	srv.Reply(contracttest.Reply{Text: "ok"})

	// The newest models think adaptively: no temperature, a budget as effort
	if _, err := p.Complete(context.Background(), chatservice.ChatInput{Model: "claude-opus-5-5", Messages: user, Temperature: &temp, ThinkingBudget: &budget}); err != nil {
		t.Fatal(err)
	}
	b := lastBody(t, srv)
	if _, ok := b["temperature"]; ok {
		t.Errorf("temperature sent to opus 5.5: %v", b)
	}
	if th, _ := b["thinking"].(map[string]any); th["type"] != "adaptive" {
		t.Errorf("thinking %v", b["thinking"])
	}
	if oc, _ := b["output_config"].(map[string]any); oc["effort"] != "high" {
		t.Errorf("output_config %v", b["output_config"])
	}
	if _, err := p.Complete(context.Background(), chatservice.ChatInput{Model: "claude-opus-5-5", Messages: user, ThinkingBudget: &zero}); err != nil {
		t.Fatal(err)
	}
	if oc, _ := lastBody(t, srv)["output_config"].(map[string]any); oc["effort"] != "low" {
		t.Errorf("budget 0: output_config %v", oc)
	}

	// Before 4.6 a budget is budget_tokens, below max_tokens, and a
	// temperature goes only without thinking
	if _, err := p.Complete(context.Background(), chatservice.ChatInput{Model: "claude-haiku-4-5", Messages: user, Temperature: &temp, ThinkingBudget: &budget, MaxTokens: &max}); err != nil {
		t.Fatal(err)
	}
	b = lastBody(t, srv)
	th, _ := b["thinking"].(map[string]any)
	if th["type"] != "enabled" || th["budget_tokens"] != float64(budget) || b["max_tokens"].(float64) <= float64(budget) {
		t.Errorf("legacy thinking %v, max_tokens %v", th, b["max_tokens"])
	}
	if _, ok := b["temperature"]; ok {
		t.Errorf("temperature with thinking: %v", b["temperature"])
	}
	if _, err := p.Complete(context.Background(), chatservice.ChatInput{Model: "claude-haiku-4-5", Messages: user, Temperature: &temp}); err != nil {
		t.Fatal(err)
	}
	b = lastBody(t, srv)
	if b["temperature"] == nil || b["thinking"] != nil {
		t.Errorf("legacy without thinking: %v", b)
	}

	// A JSON reply's objects are closed, as structured outputs require
	if _, err := p.Complete(context.Background(), chatservice.ChatInput{Model: "claude-sonnet-5-5", Messages: user, JSONSchema: json.RawMessage(`{"type":"object","properties":{"a":{"type":"object"}}}`)}); err != nil {
		t.Fatal(err)
	}
	format := lastBody(t, srv)["output_config"].(map[string]any)["format"].(map[string]any)
	schema := format["schema"].(map[string]any)
	if schema["additionalProperties"] != false || schema["properties"].(map[string]any)["a"].(map[string]any)["additionalProperties"] != false {
		t.Errorf("schema %v", schema)
	}
}

func TestForcedToolChoice(t *testing.T) {
	p, srv := stubbed(t)
	tools := []chatservice.ToolSpec{{Name: "f"}}
	user := []chatservice.Message{{Role: chatservice.RoleUser, Content: "hi"}}
	srv.Reply(contracttest.Reply{Text: "ok"})
	for model, want := range map[string]bool{"claude-opus-4-6": true, "claude-sonnet-5": true, "claude-opus-5-5": false, "claude-fable-5-2": false, "claude-fable-5": true} {
		if _, err := p.Complete(context.Background(), chatservice.ChatInput{Model: model, Messages: user, Tools: tools, ToolChoice: chatservice.ToolChoiceRequired}); err != nil {
			t.Fatal(err)
		}
		_, forced := lastBody(t, srv)["tool_choice"]
		if forced != want {
			t.Errorf("%s: tool_choice sent %v, want %v", model, forced, want)
		}
	}
}

// A reply's thinking blocks ride on its first tool call and go back
// before its tool_use blocks.
func TestThinkingRoundTrip(t *testing.T) {
	m := message{Content: []contentBlock{
		{Type: "thinking", Thinking: "weigh it", Signature: "sig"},
		{Type: "tool_use", ID: "toolu_1", Name: "f", Input: json.RawMessage(`{"x":1}`)},
	}, StopReason: "tool_use"}
	out := m.output()
	if len(out.ToolCalls) != 1 || len(out.ToolCalls[0].Signature) == 0 {
		t.Fatalf("out %+v", out)
	}
	raw, err := request(chatservice.ChatInput{Model: "claude-opus-5-5", Messages: []chatservice.Message{
		{Role: chatservice.RoleUser, Content: "go"},
		{Role: chatservice.RoleAssistant, ToolCalls: out.ToolCalls},
		{Role: chatservice.RoleTool, Results: []chatservice.ToolResult{{CallID: "toolu_1", Name: "f", Result: json.RawMessage(`{}`)}}},
	}}, false, true)
	if err != nil {
		t.Fatal(err)
	}
	var b struct {
		Messages []struct {
			Content []map[string]any `json:"content"`
		} `json:"messages"`
	}
	_ = json.Unmarshal(raw, &b)
	got := b.Messages[1].Content
	if len(got) != 2 || got[0]["type"] != "thinking" || got[0]["signature"] != "sig" || got[1]["type"] != "tool_use" {
		t.Fatalf("assistant content %v", got)
	}
}

func TestVersion(t *testing.T) {
	for model, want := range map[string]modelVersion{
		"claude-opus-5-5":               {"opus", 5, 5},
		"claude-sonnet-4-5-20250929":    {"sonnet", 4, 5},
		"claude-opus-4-20250514":        {"opus", 4, 0},
		"claude-3-5-sonnet-20241022":    {"", 3, 5},
		"us.anthropic.claude-haiku-4-5": {"haiku", 4, 5},
		"claude-fable-5-2":              {"fable", 5, 2},
	} {
		if got := version(model); got != want {
			t.Errorf("%s: %+v, want %+v", model, got, want)
		}
	}
}
