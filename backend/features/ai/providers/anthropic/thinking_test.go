package anthropic_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/ai/providers"
	"github.com/SgtFlame/foundation/backend/features/ai/providers/anthropic"
	"github.com/SgtFlame/foundation/backend/features/ai/providers/anthropic/anthropictest"
	"github.com/SgtFlame/foundation/backend/features/ai/providers/contracttest"
	"github.com/SgtFlame/foundation/backend/features/ai/services/chatservice"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/tools"
	toolssettings "github.com/SgtFlame/foundation/backend/features/tools/settings"
)

// scripted is the chat service over a provider, whose stand-in is given
// its next reply before each call.
type scripted struct {
	chatservice.Service
	p     *anthropic.Provider
	srv   *anthropictest.Server
	model string
	next  []contracttest.Reply
}

func (s *scripted) in(args chatservice.CompleteArgs) chatservice.ChatInput {
	s.srv.Reply(s.next[0])
	s.next = s.next[1:]
	return chatservice.ChatInput{Model: s.model, System: args.System, Messages: args.Messages, Tools: args.Tools, ToolChoice: args.ToolChoice}
}

func answer(out chatservice.ChatOutput, err error) chatservice.CompleteResponse {
	if err != nil {
		return chatservice.CompleteResponse{Common: features.ServiceResponse{Code: providers.Code(err), Message: err.Error()}}
	}
	return chatservice.CompleteResponse{Common: features.OK(), Message: chatservice.Message{Role: chatservice.RoleAssistant, Content: out.Content, ToolCalls: out.ToolCalls}}
}

func (s *scripted) Complete(args chatservice.CompleteArgs) chatservice.CompleteResponse {
	return answer(s.p.Complete(context.Background(), s.in(args)))
}

func (s *scripted) Stream(args chatservice.StreamArgs) *chatservice.StreamRequest {
	deltas, resp := make(chan chatservice.Delta, 100), make(chan *chatservice.CompleteResponse, 1)
	r := answer(s.p.Stream(context.Background(), s.in(args), func(d chatservice.Delta) error { deltas <- d; return nil }))
	close(deltas)
	resp <- &r
	return &chatservice.StreamRequest{Deltas: deltas, Response: resp}
}

func provider(t *testing.T) (*anthropic.Provider, *anthropictest.Server) {
	srv := anthropictest.New()
	t.Cleanup(srv.Close)
	srv.Thinks = true
	return anthropic.New(anthropic.WithEndpoint(func(context.Context) anthropic.Endpoint {
		return anthropic.Endpoint{APIKey: "k", BaseURL: srv.URL}
	})), srv
}

func tool(id string, deferred bool) tools.Tool {
	return tools.Tool{Descriptor: extensions.Descriptor{ID: id}, Title: id, Description: "Does " + id + ".", Effect: tools.EffectRead, Deferred: deferred,
		Input: json.RawMessage(`{"type":"object","properties":{"id":{"type":"string"}},"required":["id"]}`),
		Run:   func(tools.Call) (tools.Result, error) { return tools.Result{Content: map[string]any{"ok": true}}, nil }}
}

// Defect 099-052: a round that finds tools partway keeps its thinking. The
// stand-in refuses a thinking block once anything before it has changed.
func TestThinkingSurvivesFindingTools(t *testing.T) {
	call := func(name, args string) []chatservice.ToolCall {
		return []chatservice.ToolCall{{Name: name, Args: json.RawMessage(args)}}
	}
	for _, stream := range []bool{false, true} {
		p, srv := provider(t)
		chat := &scripted{p: p, srv: srv, model: "claude-opus-5-6", next: []contracttest.Reply{
			{Text: "I'll look for a tool.", Calls: call("tools_find", `{"query":"calendar"}`)},
			{Text: "Found it.", Calls: call("calendar_createEvent", `{"id":"1"}`)},
			{Calls: call("crm_createDeal", `{}`)}, // never found, and its arguments are wrong
			{Calls: call("crm_createDeal", `{"id":"2"}`)},
			{Calls: call("tools_find", `{"query":"spaceship"}`)}, // finds nothing
			{Text: "Done."},
		}}
		out := tools.Loop{Chat: chat}.Run(tools.RunArgs{
			CompleteArgs: chatservice.CompleteArgs{ServiceArgs: features.ServiceArgs{Principal: features.LocalPrincipal()}, System: "Help.",
				Messages: []chatservice.Message{{Role: chatservice.RoleUser, Content: "Plan <my> day & week"}}},
			Tools:    []tools.Tool{tool("calendar.createEvent", true), tool("kb.search", false), tool("crm.createDeal", true)},
			Settings: toolssettings.Defaults, Stream: stream})
		if out.Response.Common.Code != 200 || !strings.HasSuffix(out.Reply, "Done.") {
			t.Fatalf("stream %v: %d %s, reply %q", stream, out.Response.Common.Code, out.Response.Common.Message, out.Reply)
		}
		bodies := srv.Bodies()
		if len(bodies) != 6 {
			t.Fatalf("stream %v: %d requests for 6 steps, so some were refused", stream, len(bodies))
		}
		last := string(bodies[5])
		if !strings.Contains(last, `{"tool_name":"calendar_createEvent","type":"tool_reference"}`) || strings.Count(last, `"defer_loading":true`) != 2 {
			t.Fatalf("stream %v: the last request is %s", stream, last)
		}
		if strings.Count(last, `"type":"thinking"`) < 5 {
			t.Fatalf("stream %v: thinking was left out: %s", stream, last)
		}
	}
}

// A thinking block refused all the same is left out, once, rather than
// failing the reply.
func TestRefusedThinkingIsLeftOut(t *testing.T) {
	p, srv := provider(t)
	ctx := context.Background()
	in := chatservice.ChatInput{Model: "claude-opus-5-6", System: "One.", Tools: []chatservice.ToolSpec{{Name: "f"}},
		Messages: []chatservice.Message{{Role: chatservice.RoleUser, Content: "go"}}}
	srv.Reply(contracttest.Reply{Text: "Calling.", Calls: []chatservice.ToolCall{{Name: "f", Args: json.RawMessage(`{}`)}}})
	out, err := p.Complete(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	in.System = "Two." // what the thinking is bound to
	in.Messages = append(in.Messages, chatservice.Message{Role: chatservice.RoleAssistant, Content: out.Content, ToolCalls: out.ToolCalls},
		chatservice.Message{Role: chatservice.RoleTool, Results: []chatservice.ToolResult{{CallID: out.ToolCalls[0].ID, Name: "f", Result: json.RawMessage(`{}`)}}})
	srv.Reply(contracttest.Reply{Text: "ok"})
	if out, err = p.Complete(ctx, in); err != nil || out.Content != "ok" {
		t.Fatalf("%+v, %v", out, err)
	}
	bodies := srv.Bodies()
	if len(bodies) != 3 || strings.Contains(string(bodies[2]), `"signature"`) || !strings.Contains(string(bodies[2]), "Calling.") {
		t.Fatalf("%d requests, the last %s", len(bodies), bodies[len(bodies)-1])
	}
	// Any other refusal is given as it is
	srv.Fail(400, "messages: too long")
	if _, err = p.Complete(ctx, in); err == nil || !strings.Contains(err.Error(), "too long") {
		t.Fatalf("got %v", err)
	}
}

// Models before 4.5 have no deferred tools: they get what was found as text.
func TestOlderModelsGetFoundToolsWhole(t *testing.T) {
	p, srv := provider(t)
	srv.Reply(contracttest.Reply{Text: "ok"})
	_, err := p.Complete(context.Background(), chatservice.ChatInput{Model: "claude-opus-4-1", Tools: []chatservice.ToolSpec{{Name: "tools_find"}, {Name: "f", Found: true}},
		Messages: []chatservice.Message{{Role: chatservice.RoleUser, Content: "go"},
			{Role: chatservice.RoleAssistant, ToolCalls: []chatservice.ToolCall{{ID: "a", Name: "tools_find", Args: json.RawMessage(`{}`)}}},
			{Role: chatservice.RoleTool, Results: []chatservice.ToolResult{{CallID: "a", Name: "tools_find", Result: json.RawMessage(`{"found":[{"name":"f"}]}`), Found: []string{"f"}}}}}})
	if err != nil {
		t.Fatal(err)
	}
	if b := string(srv.Last()); strings.Contains(b, "defer_loading") || strings.Contains(b, "tool_reference") {
		t.Fatalf("sent %s", b)
	}
}
