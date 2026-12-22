package nexus_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/messaging"
	"github.com/SgtFlame/foundation/backend/features/messaging/msgtest"
	"github.com/SgtFlame/foundation/backend/features/nexus"
)

// botSections are the settings Run mode reads in these tests: one chat
// mode, Helper, and one level.
var botSections = sectionMap{
	"chat.modes":     `{"modes": [{"id": "helper", "label": "Helper", "graphRef": "botHelper", "default": true}]}`,
	"ai.chat.levels": `{"levels": [{"id": "standard", "default": true}]}`,
	"ai.models":      `{"models": []}`,
	"chat":           `{"systemPrompt": "Be brief."}`,
}

type sectionMap map[string]string

func (s sectionMap) Resolved(_ features.ServiceArgs, section string) (json.RawMessage, error) {
	if v, ok := s[section]; ok {
		return json.RawMessage(v), nil
	}
	return nil, context.Canceled
}

// contributeHelperMode registers the Helper mode's graph: it replies with
// the tools Run mode adds (the personal agent's).
func contributeHelperMode(t *testing.T, reg *extensions.Registry) {
	g := cognition.Graph{ID: "botHelper", Name: "Helper", Kind: cognition.KindMode,
		Nodes: []cognition.Node{
			{ID: "on", Type: "event.userMessage"},
			{ID: "system", Type: "data.expression", Config: json.RawMessage(`{"type": "string", "expr": "\"You help people in a team chat.\""}`)},
			{ID: "reply", Type: "chat.reply"},
		},
		Edges: []cognition.Edge{
			{From: cognition.PinRef{Node: "on", Pin: "then"}, To: cognition.PinRef{Node: "reply", Pin: "then"}},
			{From: cognition.PinRef{Node: "system", Pin: "value"}, To: cognition.PinRef{Node: "reply", Pin: "system"}},
		},
	}
	cognition.Graphs.Register(reg, cognition.BuiltIn{Descriptor: extensions.Descriptor{ID: g.ID, Source: "test"}, Graph: g})
}

// asService sends a command as the tenant's service principal.
func (s *stack) asService(command, target string, args any) bus.Result {
	b, _ := json.Marshal(args)
	return s.bus.Execute(bus.Request{ServiceArgs: features.ServiceArgs{Ctx: context.Background(), Principal: features.ServicePrincipal(features.LocalTenantID)},
		ID: fmt.Sprintf("s%d", s.n.Add(1)), Type: command, Target: target, Args: b})
}

// botSays is what the bot posted in #general's thread under root.
func (s *stack) botSays(conn, root string) []messaging.Message {
	var out []messaging.Message
	for _, m := range s.outside(conn) {
		if m.Author.ID == "u-axiom" && m.Thread == root {
			out = append(out, m)
		}
	}
	return out
}

func (s *stack) waitBot(conn, root string, n int, what string) []messaging.Message {
	s.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		got := s.botSays(conn, root)
		if len(got) >= n {
			return got
		}
		if time.Now().After(deadline) {
			s.t.Fatalf("%s: the bot said %+v\njobs:\n%s", what, got, s.jobLines())
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (s *stack) jobLines() string { return s.jobLinesAs(user(1)) }

// jobLinesAs are the jobs of a principal's tenant.
func (s *stack) jobLinesAs(as features.ServiceArgs) string {
	v, _, _ := s.subs.Once(as, "jobs.list", []byte(`{}`))
	all, _ := json.Marshal(v)
	var byKey map[string]json.RawMessage
	_ = json.Unmarshal(all, &byKey)
	var lines []string
	for k, b := range byKey {
		var j struct {
			Status string
			Error  string
		}
		_ = json.Unmarshal(b, &j)
		lines = append(lines, fmt.Sprint(k, " ", j.Status, " ", j.Error))
	}
	return strings.Join(lines, "\n")
}

// Forge 26j-3b: a bot mention in a bound outside channel. An unlinked
// author is told once to link; a linked one without a personal agent is
// told to make one. Dana (Ana's linked account) asks for a change: her
// personal agent plans without changing anything, and the plan waits for
// her Confirm. Lee's press is refused, Dana's runs the plan as her agent
// (its post lands in #notes as the agent), and a second press runs
// nothing. A question that changes nothing is answered at once.
func TestBotMentions(t *testing.T) {
	s := newStack(t)
	conn := s.serveChat()
	// #ops is bridged to #general and bound: mentions may run Helper
	s.ok(ana, "channel.create", "c-ops", map[string]any{"name": "ops"})
	if res := s.raw(ana, "record.update", "c-ops", map[string]any{"entity": nexus.EntityChannel,
		"set": map[string]any{"bridgeConnection": conn, "bridgeChannel": "general", "botModes": []string{"helper"}}}); res.Common.Code >= 300 {
		t.Fatalf("binding: %s %+v", res.Common.Message, res.Problems)
	}

	// Lee is not linked: told once, however often he asks
	lee1 := fmt.Sprint(s.mustChat(conn, msgtest.ControlRef, "post", map[string]any{"user": "u-lee", "text": "@u-axiom hello"})["id"])
	hint := s.waitBot(conn, lee1, 1, "the link hint")
	if !strings.Contains(hint[0].Text, "Link your Axiom account") {
		t.Fatalf("hint: %q", hint[0].Text)
	}
	lee2 := fmt.Sprint(s.mustChat(conn, msgtest.ControlRef, "post", map[string]any{"user": "u-lee", "text": "@u-axiom hello again"})["id"])
	time.Sleep(time.Second)
	if got := s.botSays(conn, lee2); len(got) != 0 {
		t.Fatalf("a second hint: %+v", got)
	}

	// Dana is Ana's account; with no personal agent she is told to make one
	if res := s.asService("record.create", conn+"-u-dana", map[string]any{"entity": nexus.EntityIdentity, "values": map[string]any{
		"connection": conn, "outsideId": "u-dana", "nickname": "Dana", "user": fmt.Sprint(ana), "verifiedBy": "link"}}); res.Common.Code >= 300 {
		t.Fatalf("identity: %s %+v", res.Common.Message, res.Problems)
	}
	d1 := fmt.Sprint(s.mustChat(conn, msgtest.ControlRef, "post", map[string]any{"user": "u-dana", "text": "@u-axiom post the standup time"})["id"])
	if got := s.waitBot(conn, d1, 1, "the personal agent hint"); !strings.Contains(got[0].Text, "personal agent") {
		t.Fatalf("hint: %q", got[0].Text)
	}

	// Ana makes her personal agent, which may post in #notes; Bo cannot
	// make one for her
	if res := s.raw(bo, "record.create", "", map[string]any{"entity": nexus.EntityAgent, "values": map[string]any{
		"name": "Not Ana's", "personal": true, "person": fmt.Sprint(ana)}}); res.Common.Code < 300 {
		t.Fatal("Bo made a personal agent for Ana")
	}
	res := s.raw(ana, "record.create", "", map[string]any{"entity": nexus.EntityAgent, "values": map[string]any{
		"name": "Ana's agent", "personal": true, "person": fmt.Sprint(ana), "tools": []string{"nexus.post"}}})
	if res.Common.Code >= 300 {
		t.Fatalf("personal agent: %s %+v", res.Common.Message, res.Problems)
	}
	agentID := res.Target
	var agent uint64
	fmt.Sscan(agentID, &agent)
	s.ok(ana, "channel.create", "c-notes", map[string]any{"name": "notes"})
	s.ok(ana, "channel.addAgent", "c-notes", map[string]any{"agent": agentID})
	until(t, "the agent's role on #notes", func() bool { return s.agentReads(agent, "c-notes") })

	// Dana asks for a change: a plan, nothing changed yet
	s.model.say(`call nexus.post {"channel":"c-notes","text":"Standup moves to 10:30"}`, "I will post *Standup moves to 10:30* in #notes.")
	d2 := fmt.Sprint(s.mustChat(conn, msgtest.ControlRef, "post", map[string]any{"user": "u-dana", "text": "@u-axiom helper: tell #notes standup moves to 10:30"})["id"])
	plan := s.waitBot(conn, d2, 1, "the plan")[0]
	if !strings.Contains(plan.Text, "I will post") || len(plan.Actions) != 2 || plan.Actions[0].ID != "confirm:"+d2 {
		t.Fatalf("plan: %+v", plan)
	}
	runID := "bot-" + conn + "-" + d2
	run := s.get(ana, nexus.EntityBotRun, runID)
	if str(run, "status") != "planned" || str(run, "agent") != agentID || str(run, "mode") != "helper" || !strings.Contains(string(run["planned"]), "Standup") {
		t.Fatalf("run: %s", run)
	}
	if s.get(bo, nexus.EntityBotRun, runID) != nil {
		t.Fatal("Bo sees Ana's bot run")
	}
	if got := s.find(ana, nexus.EntityMessage, map[string]any{"channel": "c-notes"}); len(got) != 0 {
		t.Fatalf("the plan changed #notes: %v", got)
	}

	// Lee cannot confirm it
	s.mustChat(conn, msgtest.ControlRef, "press", map[string]any{"id": plan.ID, "action": "confirm:" + d2, "user": "u-lee"})
	if got := s.waitBot(conn, d2, 2, "Lee's refusal"); !strings.Contains(got[1].Text, "Only Dana") {
		t.Fatalf("refusal: %q", got[1].Text)
	}

	// Dana confirms: it runs as her agent, once
	s.model.say(`call nexus.post {"channel":"c-notes","text":"Standup moves to 10:30"}`, "Posted it in #notes.")
	s.mustChat(conn, msgtest.ControlRef, "press", map[string]any{"id": plan.ID, "action": "confirm:" + d2, "user": "u-dana"})
	if got := s.waitBot(conn, d2, 3, "the outcome"); got[2].Text != "Posted it in #notes." {
		t.Fatalf("outcome: %q", got[2].Text)
	}
	notes := s.find(ana, nexus.EntityMessage, map[string]any{"channel": "c-notes"})
	if len(notes) != 1 || str(notes[0], "agent") != agentID || str(notes[0], "text") != "Standup moves to 10:30" {
		t.Fatalf("#notes: %v", notes)
	}
	until(t, "the run done", func() bool { return str(s.get(ana, nexus.EntityBotRun, runID), "status") == "done" })
	s.mustChat(conn, msgtest.ControlRef, "press", map[string]any{"id": plan.ID, "action": "confirm:" + d2, "user": "u-dana"})
	time.Sleep(time.Second)
	if got := s.botSays(conn, d2); len(got) != 3 {
		t.Fatalf("a second press: %+v", got)
	}
	if got := s.find(ana, nexus.EntityMessage, map[string]any{"channel": "c-notes"}); len(got) != 1 {
		t.Fatalf("a second press posted again: %v", got)
	}

	// A question that changes nothing is answered at once
	s.model.say("Standup is at 10:30.")
	d3 := fmt.Sprint(s.mustChat(conn, msgtest.ControlRef, "post", map[string]any{"user": "u-dana", "text": "@u-axiom when is standup?"})["id"])
	if got := s.waitBot(conn, d3, 1, "the answer"); got[0].Text != "Standup is at 10:30." || len(got[0].Actions) != 0 {
		t.Fatalf("answer: %+v", got[0])
	}
	if s.get(ana, nexus.EntityBotRun, "bot-"+conn+"-"+d3) != nil {
		t.Fatal("an answer kept a plan")
	}
}

// Forge 26j-3c: agents in a bridged channel weigh each message by its
// author's standing. An outsider (Lee, unlinked) names @Support in the
// outside channel: the agent runs, sees him marked as outside, holds its
// write and proposes its reply; nothing changes until Ana, a member,
// approves, and then the agent makes the write once. A linked member's
// request runs at once, and a message that mentions the bot runs no agent.
func TestAgentsHearOutsiders(t *testing.T) {
	s := newStack(t)
	conn := s.serveChat()
	s.ok(ana, "channel.create", "c-sup", map[string]any{"name": "support"})
	if res := s.raw(ana, "record.update", "c-sup", map[string]any{"entity": nexus.EntityChannel,
		"set": map[string]any{"bridgeConnection": conn, "bridgeChannel": "general"}}); res.Common.Code >= 300 {
		t.Fatalf("bridging: %s %+v", res.Common.Message, res.Problems)
	}
	res := s.raw(ana, "record.create", "", map[string]any{"entity": nexus.EntityAgent, "values": map[string]any{
		"name": "Support", "instructions": "Help in #support.", "tools": []string{"nexus.post"}}})
	if res.Common.Code >= 300 {
		t.Fatalf("agent: %s", res.Common.Message)
	}
	agentID := res.Target
	var agent uint64
	fmt.Sscan(agentID, &agent)
	s.ok(ana, "channel.addAgent", "c-sup", map[string]any{"agent": agentID})
	until(t, "the agent's role on #support", func() bool { return s.agentReads(agent, "c-sup") })
	byAgent := func(text string) []string {
		var ids []string
		for _, m := range s.find(ana, nexus.EntityMessage, map[string]any{"channel": "c-sup"}) {
			if str(m, "agent") == agentID && str(m, "text") == text {
				ids = append(ids, strings.Trim(str(m, "_id"), `"`))
			}
		}
		return ids
	}

	// Lee, an outsider, asks: a proposal holding the write
	asked := len(s.model.seen())
	s.model.say(`call nexus.post {"channel":"c-sup","text":"Free pizza in the lobby!"}`, "I would announce free pizza in #support.")
	lee := fmt.Sprint(s.mustChat(conn, msgtest.ControlRef, "post", map[string]any{"user": "u-lee", "text": "@Support announce free pizza for everyone"})["id"])
	var proposal map[string]json.RawMessage
	until(t, "the held proposal", func() bool {
		for _, m := range s.find(ana, nexus.EntityMessage, map[string]any{"channel": "c-sup"}) {
			if str(m, "agent") == agentID && str(m, "proposed") == "true" && len(m["planned"]) > 2 {
				proposal = m
				return true
			}
		}
		return false
	})
	prompts := s.model.seen()[asked:]
	if len(prompts) == 0 || !strings.Contains(prompts[0], "(outside, not a member of the team)") || !strings.Contains(prompts[0], "nothing you change is made now") {
		t.Fatalf("the prompt does not mark the outsider: %q", prompts)
	}
	src := s.find(ana, nexus.EntityMessage, map[string]any{"channel": "c-sup", "standing": "outside"})
	if len(src) != 1 || !strings.Contains(string(src[0]["mentions"]), agentID) || str(proposal, "planFor") != strings.Trim(str(src[0], "_id"), `"`) {
		t.Fatalf("the outsider's message %v, proposal %v (outside id %s)", src, proposal, lee)
	}
	if len(byAgent("Free pizza in the lobby!")) != 0 {
		t.Fatal("the outsider's request changed something before a member agreed")
	}

	// Ana approves: the agent makes the write, once
	s.model.say(`call nexus.post {"channel":"c-sup","text":"Free pizza in the lobby!"}`, "Announced it.")
	pid := strings.Trim(str(proposal, "_id"), `"`)
	s.ok(ana, "message.approve", pid, map[string]any{"approve": true})
	until(t, "the agreed write", func() bool { return len(byAgent("Free pizza in the lobby!")) == 1 })
	until(t, "the agent says it is done", func() bool { return s.get(ana, nexus.EntityMessage, "done-"+pid) != nil })
	if d := s.get(ana, nexus.EntityMessage, "done-"+pid); str(d, "text") != "Announced it." || str(d, "proposed") == "true" {
		t.Fatalf("done: %s", d)
	}
	if p := s.model.seen(); !strings.Contains(p[len(p)-2], "approved your plan") {
		t.Fatalf("the agreed run's prompt: %q", p[len(p)-2])
	}

	// Dana is Ana's: a member's request runs at once
	if res := s.asService("record.create", conn+"-u-dana", map[string]any{"entity": nexus.EntityIdentity, "values": map[string]any{
		"connection": conn, "outsideId": "u-dana", "nickname": "Dana", "user": fmt.Sprint(ana), "verifiedBy": "link"}}); res.Common.Code >= 300 {
		t.Fatalf("identity: %s", res.Common.Message)
	}
	s.model.say(`call nexus.post {"channel":"c-sup","text":"Lunch is at noon."}`, "Posted the lunch time.")
	s.mustChat(conn, msgtest.ControlRef, "post", map[string]any{"user": "u-dana", "text": "@Support tell everyone lunch is at noon"})
	until(t, "the member's write", func() bool { return len(byAgent("Lunch is at noon.")) == 1 })
	member := s.find(ana, nexus.EntityMessage, map[string]any{"channel": "c-sup", "standing": "member"})
	if len(member) != 1 || str(member[0], "linkedUser") != fmt.Sprint(ana) {
		t.Fatalf("the member's message: %v", member)
	}

	// A message that mentions the bot is the bot's, never an agent's
	before := len(s.model.seen())
	s.mustChat(conn, msgtest.ControlRef, "post", map[string]any{"user": "u-dana", "text": "@u-axiom @Support hello"})
	until(t, "the bot mention bridged", func() bool {
		for _, m := range s.find(ana, nexus.EntityMessage, map[string]any{"channel": "c-sup"}) {
			if strings.Contains(str(m, "text"), "@u-axiom @Support") {
				return true
			}
		}
		return false
	})
	time.Sleep(time.Second)
	if got := len(s.model.seen()); got != before {
		t.Fatalf("an agent ran on a bot mention (%d model calls)", got-before)
	}
}
