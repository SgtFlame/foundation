package nexus_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/nexus"
)

// Forge 68i-1: a guest asks a space's channel agent. Cy, a guest writer of
// the Help space, mentions @Support in its general channel: the agent
// runs, sees her as a guest, holds the write she asked for and proposes
// its reply; nothing changes until Ana, who moderates the space, approves,
// and then the agent makes it once. Asked about a channel of another space
// the agent is not in, its read fails and nothing from there is cited.
func TestGuestAsksSpaceAgent(t *testing.T) {
	s := newStack(t)
	s.ok(ana, "space.create", "help", map[string]any{"name": "Help"})
	s.ok(ana, "space.create", "staff", map[string]any{"name": "Staff"})
	s.ok(ana, "message.post", "s1", map[string]any{"channel": "staff-general", "text": "Salaries are reviewed in March"})
	s.ok(ana, "space.addMember", "help", map[string]any{"user": fmt.Sprint(cy), "role": "writer"})
	until(t, "Cy in Help's general", func() bool {
		return len(s.find(ana, nexus.EntityMember, map[string]any{"channel": "help-general", "user": fmt.Sprint(cy)})) > 0
	})
	res := s.raw(ana, "record.create", "", map[string]any{"entity": nexus.EntityAgent, "values": map[string]any{
		"name": "Support", "instructions": "Help guests in the Help space.", "tools": []string{"nexus.post", "nexus.readChannel"}}})
	if res.Common.Code >= 300 {
		t.Fatalf("agent: %s", res.Common.Message)
	}
	agentID := res.Target
	var agent uint64
	fmt.Sscan(agentID, &agent)
	s.ok(ana, "channel.addAgent", "help-general", map[string]any{"agent": agentID})
	until(t, "the agent's role on Help's general", func() bool { return s.agentReads(agent, "help-general") })
	guestPost := func(id, text string) {
		t.Helper()
		args := user(cy)
		args.Principal.Guest = true
		raw, _ := json.Marshal(map[string]any{"channel": "help-general", "text": text, "mentions": []string{agentID}})
		if res := s.bus.Execute(bus.Request{ServiceArgs: args, ID: "post-" + id, Type: "nexus.message.post", Target: id, Args: raw}); res.Common.Code >= 300 {
			t.Fatalf("the guest's post: %s %+v", res.Common.Message, res.Problems)
		}
	}
	byAgent := func(text string) int {
		n := 0
		for _, m := range s.find(ana, nexus.EntityMessage, map[string]any{"channel": "help-general"}) {
			if str(m, "agent") == agentID && str(m, "text") == text && str(m, "proposed") != "true" {
				n++
			}
		}
		return n
	}

	// Cy asks for a write: a proposal holding it
	asked := len(s.model.seen())
	s.model.say(`call nexus.post {"channel":"help-general","text":"Office hours are on Friday."}`, "I would announce Friday office hours.")
	guestPost("g1", "@Support please announce office hours on Friday")
	var proposal map[string]json.RawMessage
	until(t, "the held proposal", func() bool {
		for _, m := range s.replies(ana, "g1") {
			if str(m, "agent") == agentID && str(m, "proposed") == "true" && len(m["planned"]) > 2 {
				proposal = m
				return true
			}
		}
		return false
	})
	if p := s.model.seen()[asked:]; len(p) == 0 || !strings.Contains(p[0], "(guest") {
		t.Fatalf("the prompt does not mark the guest: %q", p)
	}
	if byAgent("Office hours are on Friday.") != 0 {
		t.Fatal("the guest's request changed something before a moderator agreed")
	}
	// Cy may not approve it herself: a guest is no member of the team
	gargs := user(cy)
	gargs.Principal.Guest = true
	raw, _ := json.Marshal(map[string]any{"approve": true})
	if res := s.bus.Execute(bus.Request{ServiceArgs: gargs, ID: "approve-g1", Type: "nexus.message.approve", Target: strings.Trim(str(proposal, "_id"), `"`), Args: raw}); res.Common.Code < 300 {
		t.Fatal("the guest approved her own request")
	}

	// Ana approves: the agent makes the write, once
	s.model.say(`call nexus.post {"channel":"help-general","text":"Office hours are on Friday."}`, "Announced it.")
	pid := strings.Trim(str(proposal, "_id"), `"`)
	s.ok(ana, "message.approve", pid, map[string]any{"approve": true})
	until(t, "the agreed write", func() bool { return byAgent("Office hours are on Friday.") == 1 })

	// Asked about Staff, a space the agent is not in, its read fails
	s.model.say(`call nexus.readChannel {"channel":"staff-general"}`, "I can't read that channel.")
	guestPost("g2", "@Support what does the staff channel say about salaries?")
	var second map[string]json.RawMessage
	until(t, "the second proposal", func() bool {
		for _, m := range s.replies(ana, "g2") {
			if str(m, "agent") == agentID {
				second = m
				return true
			}
		}
		return false
	})
	if strings.Contains(string(second["sources"]), "staff") || strings.Contains(str(second, "text"), "March") {
		t.Fatalf("the agent read a space it is not in: %v", second)
	}
}
