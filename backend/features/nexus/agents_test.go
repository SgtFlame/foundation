package nexus_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/ai/services/chatservice"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/nexus"
	"github.com/SgtFlame/foundation/backend/features/records"
	"github.com/SgtFlame/foundation/backend/features/records/data"
	"github.com/SgtFlame/foundation/backend/features/tools"
)

// scriptedChat answers each model call with the next of its replies, and
// keeps the prompts it was given.
type scriptedChat struct {
	mu      sync.Mutex
	replies []string
	prompts []string
}

func (c *scriptedChat) say(replies ...string) {
	c.mu.Lock()
	c.replies = append(c.replies, replies...)
	c.mu.Unlock()
}

func (c *scriptedChat) seen() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.prompts...)
}

func (c *scriptedChat) next(msgs []chatservice.Message) chatservice.Message {
	c.mu.Lock()
	defer c.mu.Unlock()
	var b strings.Builder
	for _, m := range msgs {
		b.WriteString(m.Content)
		b.WriteString("\n")
	}
	c.prompts = append(c.prompts, b.String())
	text := "Done."
	if len(c.replies) > 0 {
		text, c.replies = c.replies[0], c.replies[1:]
	}
	// "call <tool> <json args>" is a tool call (forge 26j-2)
	if rest, ok := strings.CutPrefix(text, "call "); ok {
		name, args, _ := strings.Cut(rest, " ")
		return chatservice.Message{Role: chatservice.RoleAssistant, ToolCalls: []chatservice.ToolCall{{ID: name, Name: strings.ReplaceAll(name, ".", "_"), Args: json.RawMessage(args)}}}
	}
	return chatservice.Message{Role: chatservice.RoleAssistant, Content: text}
}

func (c *scriptedChat) Complete(args chatservice.CompleteArgs) chatservice.CompleteResponse {
	return chatservice.CompleteResponse{Common: features.OK(), Message: c.next(args.Messages), Model: "m", FinishReason: "stop"}
}

func (c *scriptedChat) Stream(args chatservice.StreamArgs) *chatservice.StreamRequest {
	msg := c.next(args.Messages)
	deltas := make(chan chatservice.Delta, 1)
	deltas <- chatservice.Delta{Text: msg.Content}
	close(deltas)
	resp := make(chan *chatservice.CompleteResponse, 1)
	resp <- &chatservice.CompleteResponse{Common: features.OK(), Message: msg, Model: "m", FinishReason: "stop"}
	return &chatservice.StreamRequest{Deltas: deltas, Response: resp}
}

type noCalls struct{}

func (noCalls) SaveCall(features.ServiceArgs, *tools.ToolCall) error { return nil }

// record sends a record command as a user.
func (s *stack) record(as uint64, command, target string, args any) bus.Result {
	raw, _ := json.Marshal(args)
	return s.bus.Execute(bus.Request{ServiceArgs: user(as), ID: fmt.Sprintf("c%d", s.n.Add(1)), Type: command, Target: target, Args: raw})
}

// asAgent is an agent's principal, confined to reach when it is not empty.
func asAgent(agent, onBehalfOf uint64, reach string) features.ServiceArgs {
	p := features.AgentPrincipal(features.LocalTenantID, agent, onBehalfOf)
	p.Reach = reach
	return features.ServiceArgs{Ctx: context.Background(), Principal: p}
}

// agentReads tells whether the agent can read a channel.
func (s *stack) agentReads(agent uint64, channel string) bool {
	s.settle()
	args := asAgent(agent, ana, "")
	resource := authz.RecordResource(records.Resource(args.Principal, nexus.EntityChannel), channel)
	if !authz.Check(args.Context(), args.Principal, "record.read", resource).Allowed {
		return false
	}
	r, _, err := data.Get(args, s.data, nexus.EntityChannel, channel)
	return err == nil && len(r) > 0
}

func (s *stack) replies(as uint64, parent string) []data.Record {
	return s.find(as, nexus.EntityMessage, map[string]any{"parent": parent})
}

func TestAgents(t *testing.T) {
	s := newStack(t)
	s.ok(ana, "channel.create", "plans", map[string]any{"name": "plans"})
	s.ok(bo, "channel.join", "plans", nil)
	s.ok(ana, "channel.create", "other", map[string]any{"name": "other"})
	s.ok(ana, "channel.create", "secret", map[string]any{"name": "secret", "private": true})

	// Ana makes an agent: a record whose principal is an agent
	res := s.record(ana, "record.create", "", map[string]any{"entity": nexus.EntityAgent, "values": map[string]any{
		"name": "Scheduler", "instructions": "Find times for meetings.", "level": "fast"}})
	if res.Common.Code >= 300 {
		t.Fatalf("making the agent: %s %+v", res.Common.Message, res.Problems)
	}
	agentID := res.Target
	var agent uint64
	fmt.Sscan(agentID, &agent)
	if agent == 0 {
		t.Fatalf("no agent id in %+v", res)
	}

	// Only who may run it adds it, and only where they are a member
	s.refused(bo, "channel.addAgent", "plans", map[string]any{"agent": agentID}, "only someone who may run agent")
	s.refused(ana, "channel.addAgent", "nowhere", map[string]any{"agent": agentID}, "there is no channel")
	if s.agentReads(agent, "plans") {
		t.Fatal("the agent reads #plans before it was added")
	}
	s.ok(ana, "channel.addAgent", "plans", map[string]any{"agent": agentID})
	s.ok(ana, "channel.addAgent", "plans", map[string]any{"agent": agentID}) // again: nothing changes
	until(t, "the agent's role on #plans", func() bool { return s.agentReads(agent, "plans") })
	if m := s.get(ana, nexus.EntityMember, "plans-"+agentID); m == nil || str(m, "name") != "Scheduler" || str(m, "agent") != agentID {
		t.Fatalf("the agent's membership: %v", m)
	}
	if s.agentReads(agent, "other") || s.agentReads(agent, "secret") {
		t.Fatal("the agent reads channels it is not in")
	}

	// A message mentioning it runs it once, and it answers in the thread
	s.model.say("Tuesday at 10:00 works for user:7 and user:8.")
	s.ok(bo, "message.post", "m1", map[string]any{"channel": "plans", "text": "@Scheduler find an hour for us", "mentions": []string{agentID}})
	var reply data.Record
	until(t, "the agent's answer", func() bool {
		rs := s.replies(bo, "m1")
		if len(rs) > 0 {
			reply = rs[0]
		}
		return reply != nil
	})
	if str(reply, "agent") != agentID || str(reply, "authorName") != "Scheduler" || str(reply, "author") != "" && str(reply, "author") != "<nil>" {
		t.Errorf("the answer's author: agent %s, name %s, author %s", str(reply, "agent"), str(reply, "authorName"), str(reply, "author"))
	}
	if !strings.Contains(str(reply, "text"), "Tuesday at 10:00") {
		t.Errorf("the answer: %s", str(reply, "text"))
	}
	if reply["_id"] == nil || !strings.Contains(string(reply["_id"]), "reply-m1-"+agentID) {
		t.Errorf("the answer's id: %s", reply["_id"])
	}
	prompts := s.model.seen()
	if len(prompts) != 1 || !strings.Contains(prompts[0], "find an hour for us") || !strings.Contains(prompts[0], "Find times for meetings.") {
		t.Errorf("the prompt: %q", prompts)
	}
	time.Sleep(1500 * time.Millisecond)
	if n := len(s.replies(bo, "m1")); n != 1 {
		t.Errorf("%d answers to one mention", n)
	}
	// Its own message mentions nobody into running, and a message that does
	// not mention it runs nothing
	s.ok(bo, "message.post", "m2", map[string]any{"channel": "plans", "text": "thanks"})
	time.Sleep(500 * time.Millisecond)
	if len(s.model.seen()) != 1 {
		t.Errorf("the model was asked %d times", len(s.model.seen()))
	}

	// An agent posts only in the channel its run is confined to, and only in
	// channels it is a member of
	post := func(args features.ServiceArgs, target, channel string) bus.Result {
		raw, _ := json.Marshal(map[string]any{"channel": channel, "text": "hello"})
		return s.bus.Execute(bus.Request{ServiceArgs: args, ID: fmt.Sprintf("c%d", s.n.Add(1)), Type: "nexus.message.post", Target: target, Args: raw})
	}
	if res := post(asAgent(agent, ana, "nexusChannel:other"), "x1", "plans"); res.Common.Code < 300 || !strings.Contains(res.Common.Message+fmt.Sprint(res.Problems), "only in the channel it was asked in") {
		t.Errorf("an agent confined to #other posted in #plans: %d %s %+v", res.Common.Code, res.Common.Message, res.Problems)
	}
	if res := post(asAgent(agent, ana, "nexusChannel:plans"), "x2", "plans"); res.Common.Code >= 300 {
		t.Errorf("an agent confined to #plans could not post there: %s %+v", res.Common.Message, res.Problems)
	}
	if res := post(asAgent(agent, ana, ""), "x3", "other"); res.Common.Code < 300 {
		t.Error("the agent posted in a channel it is not in")
	}
	// Nor does it edit someone else's message
	raw, _ := json.Marshal(map[string]any{"entity": nexus.EntityMessage, "set": map[string]any{"text": "changed"}})
	if res := s.bus.Execute(bus.Request{ServiceArgs: asAgent(agent, ana, ""), ID: "edit1", Type: "record.update", Target: "m1", Args: raw}); res.Common.Code < 300 {
		t.Error("the agent edited bo's message")
	}

	// A private channel: added by its owner, the agent reads it
	s.ok(ana, "channel.addAgent", "secret", map[string]any{"agent": agentID})
	until(t, "the agent's role on #secret", func() bool { return s.agentReads(agent, "secret") })

	// Taken out of #plans, it loses the channel and answers no more
	if res := s.record(ana, "record.delete", "plans-"+agentID, map[string]any{"entity": nexus.EntityMember}); res.Common.Code >= 300 {
		t.Fatalf("taking the agent out: %s", res.Common.Message)
	}
	until(t, "the agent losing #plans", func() bool { return !s.agentReads(agent, "plans") })
	s.ok(bo, "message.post", "m3", map[string]any{"channel": "plans", "text": "@Scheduler again?", "mentions": []string{agentID}})
	time.Sleep(1500 * time.Millisecond)
	if n := len(s.replies(bo, "m3")); n != 0 {
		t.Errorf("an agent taken out of the channel answered %d times", n)
	}
	// Mentioning an agent notifies no one about it
	if len(s.model.seen()) != 1 {
		t.Errorf("the model was asked %d times", len(s.model.seen()))
	}
}

// Any agent, not only a Nexus agent (099-021): an agent of another entity
// type, such as a workflow, is added by whoever may run it, gets the
// Channel agent role on that channel and posts there; someone else's is
// refused.
func TestOtherAgentsInChannels(t *testing.T) {
	s := newStack(t)
	// Ana may make agents of the tenant's types; Bo may not run hers
	if _, err := s.pol.Grant(context.Background(), nil, authz.GrantArgs{UserID: ana, RoleID: authz.RoleEditor, Resource: "tenant:1"}); err != nil {
		t.Fatal(err)
	}
	if res := s.record(features.LocalUserID, "entity.create", "flow", map[string]any{"name": "Flow", "titleField": "name", "fields": []map[string]any{
		{"name": "name", "type": "text"}, {"name": "principal", "type": "principal", "kind": "agent"}}}); res.Common.Code >= 300 {
		t.Fatalf("the agent type: %s %+v", res.Common.Message, res.Problems)
	}
	if res := s.record(features.LocalUserID, "entity.publish", "flow", map[string]any{"rev": 1}); res.Common.Code >= 300 {
		t.Fatalf("publishing the agent type: %s %+v", res.Common.Message, res.Problems)
	}
	made := func(as uint64, name string) (string, uint64) {
		var res bus.Result
		until(t, "the agent record", func() bool {
			res = s.record(as, "record.create", "", map[string]any{"entity": "flow", "values": map[string]any{"name": name}})
			return res.Common.Code < 300
		})
		var id uint64
		fmt.Sscan(res.Target, &id)
		until(t, "the agent "+name, func() bool { _, ok, _ := authz.FindAgent(context.Background(), features.LocalTenantID, id); return ok })
		return res.Target, id
	}
	wfID, wf := made(ana, "Celebrate a won deal")

	s.ok(ana, "channel.create", "sales", map[string]any{"name": "sales"})
	s.ok(ana, "channel.create", "deals", map[string]any{"name": "deals", "private": true})
	s.ok(bo, "channel.join", "sales", nil)
	s.refused(bo, "channel.addAgent", "sales", map[string]any{"agent": wfID}, "only someone who may run agent")
	s.refused(bo, "channel.addAgent", "deals", map[string]any{"agent": wfID}, "there is no channel")
	s.ok(ana, "channel.addAgent", "sales", map[string]any{"agent": wfID})
	s.ok(ana, "channel.addAgent", "deals", map[string]any{"agent": wfID})
	if m := s.get(ana, nexus.EntityMember, "sales-"+wfID); m == nil || str(m, "name") != "Celebrate a won deal" || str(m, "agent") != wfID {
		t.Fatalf("the workflow's membership: %v", m)
	}
	until(t, "the workflow's role on #sales", func() bool { return s.agentReads(wf, "sales") })
	until(t, "the workflow's role on #deals", func() bool { return s.agentReads(wf, "deals") })

	raw, _ := json.Marshal(map[string]any{"channel": "deals", "text": "**Acme** is won"})
	if res := s.bus.Execute(bus.Request{ServiceArgs: asAgent(wf, ana, ""), ID: "won1", Type: "nexus.message.post", Target: "won1", Args: raw}); res.Common.Code >= 300 {
		t.Fatalf("the workflow could not post in #deals: %s %+v", res.Common.Message, res.Problems)
	}
	if m := s.get(ana, nexus.EntityMessage, "won1"); m == nil || str(m, "agent") != wfID {
		t.Errorf("the workflow's post: %v", m)
	}
}

// A listening agent (forge 26j-3e) reads every message after a quiet
// moment, unasked: it posts only when it has something to say, a burst of
// messages is one run, and a mention still runs it the usual way.
func TestListeningAgents(t *testing.T) {
	s := newStack(t)
	s.ok(ana, "channel.create", "art", map[string]any{"name": "art"})
	s.ok(bo, "channel.join", "art", nil)
	res := s.record(ana, "record.create", "", map[string]any{"entity": nexus.EntityAgent, "values": map[string]any{
		"name": "Scribe", "instructions": "Note what the channel settles.", "level": "fast", "listens": true, "listenSeconds": 1}})
	if res.Common.Code >= 300 {
		t.Fatalf("making the agent: %s %+v", res.Common.Message, res.Problems)
	}
	agentID := res.Target
	s.ok(ana, "channel.addAgent", "art", map[string]any{"agent": agentID})
	until(t, "the scribe's membership", func() bool { return s.get(ana, nexus.EntityMember, "art-"+agentID) != nil })

	// Nothing to say: it reads, and posts nothing
	s.model.say("PASS")
	s.ok(bo, "message.post", "h1", map[string]any{"channel": "art", "text": "morning all"})
	untilJobs(t, s, "the scribe reading #art", func() bool { return len(s.model.seen()) == 1 })
	if p := s.model.seen()[0]; !strings.Contains(p, "Nobody asked you") || !strings.Contains(p, "morning all") || !strings.Contains(p, "Note what the channel settles.") {
		t.Errorf("the heard prompt: %s", p)
	}
	time.Sleep(700 * time.Millisecond)
	if rs := s.find(bo, nexus.EntityMessage, map[string]any{"agent": agentID}); len(rs) != 0 {
		t.Errorf("the scribe posted %d messages with nothing to say", len(rs))
	}

	// A burst is one run, after the last message, which it answers in its
	// thread once
	s.model.say("Settled: the blacksmith trades only at night.")
	s.ok(bo, "message.post", "h2", map[string]any{"channel": "art", "text": "so the blacksmith only trades at night?"})
	s.ok(ana, "message.post", "h3", map[string]any{"channel": "art", "text": "yes, only at night"})
	until(t, "the scribe's note", func() bool { return len(s.replies(bo, "h3")) == 1 })
	note := s.replies(bo, "h3")[0]
	if str(note, "_id") != "heard-h3-"+agentID || str(note, "agent") != agentID || !strings.Contains(str(note, "text"), "only at night") {
		t.Errorf("the note: %v", note)
	}
	time.Sleep(1500 * time.Millisecond)
	if n := len(s.model.seen()); n != 2 {
		t.Errorf("the model was asked %d times for a burst and a quiet message, want 2", n)
	}
	if p := s.model.seen()[1]; !strings.Contains(p, "so the blacksmith only trades at night?") || !strings.Contains(p, "yes, only at night") {
		t.Errorf("the burst's prompt: %s", p)
	}
	if len(s.replies(bo, "h2")) != 0 {
		t.Error("the scribe answered the earlier message of the burst")
	}

	// A mention runs it as before, not as heard; its own message starts nothing
	s.model.say("Here is what we settled.")
	s.ok(bo, "message.post", "h4", map[string]any{"channel": "art", "text": "@Scribe what did we settle?", "mentions": []string{agentID}})
	until(t, "the scribe's answer", func() bool { return len(s.replies(bo, "h4")) == 1 })
	if r := s.replies(bo, "h4")[0]; str(r, "_id") != "reply-h4-"+agentID {
		t.Errorf("the mention's answer: %s", r["_id"])
	}
	time.Sleep(2500 * time.Millisecond)
	if n := len(s.model.seen()); n != 3 {
		t.Errorf("the model was asked %d times, want 3 (a mention is not also heard; an agent's message is not heard)", n)
	}
}

func untilJobs(t *testing.T, s *stack, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s; jobs:\n%s", what, s.jobLines())
		}
		time.Sleep(50 * time.Millisecond)
	}
}
