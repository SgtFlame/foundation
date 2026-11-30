package docsapp_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/ai/services/chatservice"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/cognition/drafts"
	"github.com/SgtFlame/foundation/backend/features/cognition/engine"
	"github.com/SgtFlame/foundation/backend/features/cognition/traces"
	"github.com/SgtFlame/foundation/backend/features/conversation"
	conversationnodes "github.com/SgtFlame/foundation/backend/features/conversation/nodes"
	"github.com/SgtFlame/foundation/backend/features/db"
	"github.com/SgtFlame/foundation/backend/features/docs"
	docstools "github.com/SgtFlame/foundation/backend/features/docs/tools"
	"github.com/SgtFlame/foundation/backend/features/kb/services/collabservice"
	collabimpl "github.com/SgtFlame/foundation/backend/features/kb/services/collabservice/impl"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/records"
	"github.com/SgtFlame/foundation/backend/features/text/prosemirror"
	"github.com/SgtFlame/foundation/backend/features/tools"
	toolsnodes "github.com/SgtFlame/foundation/backend/features/tools/nodes"
)

// scriptedChat answers each streamed call with the next message of its
// script, as a model would, streamed or not.
type scriptedChat struct {
	mu      sync.Mutex
	script  []chatservice.Message
	systems []string // each call's system prompt
}

func (c *scriptedChat) next() chatservice.Message {
	c.mu.Lock()
	defer c.mu.Unlock()
	msg := chatservice.Message{Role: chatservice.RoleAssistant, Content: "end"}
	if len(c.script) > 0 {
		msg, c.script = c.script[0], c.script[1:]
	}
	return msg
}

func (c *scriptedChat) Complete(a chatservice.CompleteArgs) chatservice.CompleteResponse {
	c.mu.Lock()
	c.systems = append(c.systems, a.System)
	c.mu.Unlock()
	return chatservice.CompleteResponse{Common: features.OK(), Message: c.next(), Model: "m", FinishReason: "stop"}
}

func (c *scriptedChat) Stream(a chatservice.StreamArgs) *chatservice.StreamRequest {
	c.mu.Lock()
	c.systems = append(c.systems, a.System)
	c.mu.Unlock()
	msg := c.next()
	deltas := make(chan chatservice.Delta, 1)
	if msg.Content != "" {
		deltas <- chatservice.Delta{Text: msg.Content}
	}
	close(deltas)
	resp := make(chan *chatservice.CompleteResponse, 1)
	resp <- &chatservice.CompleteResponse{Common: features.OK(), Message: msg, Model: "m", FinishReason: "stop"}
	return &chatservice.StreamRequest{Deltas: deltas, Response: resp}
}

// oneAgent is a directory holding agent 77, Editor.
type oneAgent struct{}

func (oneAgent) Agent(_ context.Context, tenant, id uint64) (authz.AgentInfo, bool, error) {
	if id != 77 {
		return authz.AgentInfo{}, false, nil
	}
	return authz.AgentInfo{ID: 77, TenantID: tenant, Name: "Editor", Entity: "agent", CreatedBy: 1}, true, nil
}

func (a oneAgent) List(ctx context.Context, tenant uint64) ([]authz.AgentInfo, error) {
	info, _, _ := a.Agent(ctx, tenant, 77)
	return []authz.AgentInfo{info}, nil
}

type noCalls struct{}

func (noCalls) SaveCall(features.ServiceArgs, *tools.ToolCall) error { return nil }

// writerConfig holds the settings the Writer's graph reads: the chat
// section's; every other section is its defaults.
type writerConfig struct{}

func (writerConfig) Resolved(_ features.ServiceArgs, section string) (json.RawMessage, error) {
	if section == "chat" {
		return json.RawMessage(`{"systemPrompt":"You are a helpful assistant.","titleLevel":""}`), nil
	}
	return nil, errors.New("not set here")
}

// rooms makes the page rooms (once) and gives them to the docs nodes.
func (s *stack) rooms() collabservice.Service {
	if s.collab != nil {
		return s.collab
	}
	docs.ContributeCollab(s.reg, func() docs.CollabDeps { return docs.CollabDeps{Root: s.root, Records: s.data} })
	s.collab = collabimpl.New(collabimpl.WithRoot(s.root), collabimpl.WithFileEvents(s.events), collabimpl.WithGracePeriod(time.Hour),
		collabimpl.WithDocumentKinds(func(kind string) (collabservice.DocumentKind, bool) {
			for _, k := range collabservice.DocumentKinds.All(s.reg) {
				if k.ID == kind {
					return k, true
				}
			}
			return collabservice.DocumentKind{}, false
		}))
	return s.collab
}

// writer adds what the ✍️ Writer mode runs on to the stack: the chat
// nodes, the tool nodes, the page rooms and the docs tools.
func (s *stack) writer() *engine.Engine {
	collab := s.rooms()
	conversationnodes.Contribute(s.reg)
	toolsnodes.Contribute(s.reg, func() toolsnodes.Deps { return toolsnodes.Deps{Calls: noCalls{}, Registry: s.reg} })
	docstools.Contribute(s.reg, func() docstools.Deps {
		return docstools.Deps{Root: s.root, Records: s.data, Collab: collab, Bus: func() *bus.Bus { return s.bus }}
	})
	gdb, err := db.Open(db.WithPath(filepath.Join(s.t.TempDir(), "writer.db")))
	if err != nil {
		s.t.Fatal(err)
	}
	if err := db.Migrate(gdb, cognition.Models()...); err != nil {
		s.t.Fatal(err)
	}
	eng := engine.New(traces.In(gdb), s.reg, writerConfig{})
	eng.SetSource(drafts.Source{Store: s.p})
	return eng
}

// runWriter runs the Writer mode's graph for a message as p, the model
// answering with script.
func (s *stack) runWriter(eng *engine.Engine, p features.Principal, message string, script ...chatservice.Message) conversation.CallOutcome {
	s.t.Helper()
	out, _ := s.runMode(eng, docstools.WriterID, p, message, nil, script...)
	return out
}

// runMode runs a writer mode's graph for a message as p with a workbench
// snapshot, the model answering with script; it gives the outcome and the
// system prompts the model was sent.
func (s *stack) runMode(eng *engine.Engine, graph string, p features.Principal, message string, workbench json.RawMessage, script ...chatservice.Message) (conversation.CallOutcome, []string) {
	s.t.Helper()
	if workbench == nil {
		workbench = json.RawMessage(`{}`)
	}
	args := features.ServiceArgs{Ctx: s.args().Context(), Principal: p}
	chat := &scriptedChat{script: script}
	host := &conversation.CallHost{Args: args, Registry: s.reg, Calls: noCalls{}, Chat: chat,
		ModeID: graph, ModeLabel: "Writer", Message: message, Workbench: workbench,
		ProviderSettings: map[string]json.RawMessage{"workbench": json.RawMessage(`{"enabled":false}`), "rag": json.RawMessage(`{"enabled":false}`), "tools": json.RawMessage(`{"enabled":true}`)}}
	inputs := cognition.Values{
		conversationnodes.PinText: message, conversationnodes.PinWindow: []conversation.Round{}, conversationnodes.PinSettings: host.ProviderSettings,
		conversationnodes.PinWorkbench: workbench, conversationnodes.PinConversation: host.Turn().Conversation, conversationnodes.PinTitle: "Writer",
		conversationnodes.PinLevel: "", conversationnodes.PinRound: host.Turn().Round, conversationnodes.PinActivity: []conversation.Gesture{},
	}
	if _, err := eng.Run(engine.RunArgs{ServiceArgs: args, GraphID: graph, Event: conversationnodes.EventUserMessage, Inputs: inputs, Host: host}); err != nil {
		s.t.Fatalf("the %s run: %v", graph, err)
	}
	return host.Outcome(), chat.systems
}

// A scripted round in Writer mode suggests a rewrite of one paragraph: the
// derived Markdown is unchanged until accepted, and an agent's suggestions
// carry its own author (forge 35b-5).
func TestWriterSuggests(t *testing.T) {
	s := newStack(t)
	eng := s.writer()
	page := s.create("", "Plan")
	file := filepath.Join(s.volume, docs.PagesFolder, page+".doc.json")
	if err := os.WriteFile(file, []byte(`{"format":1,"doc":{"type":"doc","content":[
	 {"type":"heading","attrs":{"level":1},"content":[{"type":"text","text":"Plan"}]},
	 {"type":"paragraph","content":[{"type":"text","text":"We will maybe ship it at some point."}]}]}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	read := func() (prosemirror.Node, string) {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		doc, err := prosemirror.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		return doc, prosemirror.Markdown(doc)
	}
	_, before := read()

	call := func(args string) chatservice.Message {
		return chatservice.Message{Role: chatservice.RoleAssistant, ToolCalls: []chatservice.ToolCall{{ID: "c1", Name: "docs_suggest", Args: json.RawMessage(args)}}}
	}
	out := s.runWriter(eng, features.LocalPrincipal(), "Rewrite the second paragraph of page "+page+" to be firm.",
		call(`{"page":"`+page+`","edits":[{"find":"We will maybe ship it at some point.","replace":"We ship it on Friday."}]}`),
		chatservice.Message{Role: chatservice.RoleAssistant, Content: "I suggested a firmer sentence; accept or reject it in the page."})
	if out.Failed != "" || len(out.Calls) != 1 || out.Calls[0].Status != "done" {
		t.Fatalf("the round: failed %q, calls %+v, reply %q", out.Failed, out.Calls, out.Reply)
	}
	_, after := read()
	if after != before {
		t.Errorf("the derived markdown changed before anyone accepted:\n%s", after)
	}
	raw, _ := os.ReadFile(file)
	if !strings.Contains(string(raw), `"text":"We ship it on Friday.","marks":[{"type":"insertion","attrs":{"author":"1"`) {
		t.Errorf("no insertion by user 1: %s", raw)
	}

	// An agent's suggestions are its own; its table is added whole. It may
	// comment on the page: suggesting is all a Commenter may do
	authz.SetAgents(oneAgent{})
	t.Cleanup(func() { authz.SetAgents(nil) })
	resource := authz.RecordResource(records.Resource(s.args().Principal, docs.EntityPage), page)
	if _, err := s.pol.Grant(context.Background(), nil, authz.GrantArgs{AgentID: 77, RoleID: s.appRole(docs.RoleCommenter), Resource: resource, By: owner}); err != nil {
		t.Fatal(err)
	}
	s.pol.Changed()
	agent := features.AgentPrincipal(features.LocalTenantID, 77, 1)
	out = s.runWriter(eng, agent, "Add a table of dates after the heading of page "+page+".",
		call(`{"page":"`+page+`","edits":[{"after":"Plan","markdown":"| Step | Date |\n| --- | --- |\n| Ship | Friday |"}]}`),
		chatservice.Message{Role: chatservice.RoleAssistant, Content: "Suggested a table."})
	if out.Failed != "" || len(out.Calls) != 1 || out.Calls[0].Status != "done" {
		t.Fatalf("the agent's round: failed %q, calls %+v", out.Failed, out.Calls)
	}
	doc, after := read()
	if after != before {
		t.Errorf("the derived markdown changed with the agent's table:\n%s", after)
	}
	if len(doc.Content) != 3 || doc.Content[1].Type != "table" {
		t.Fatalf("the table is not after the heading: %+v", doc.Content)
	}
	if raw, _ := json.Marshal(doc.Content[1]); !strings.Contains(string(raw), `"author":"agent:77"`) || !strings.Contains(string(raw), `"name":"Editor"`) {
		t.Errorf("the table's suggestions are not the agent's: %s", raw)
	}
}
