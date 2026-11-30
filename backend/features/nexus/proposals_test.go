package nexus_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/nexus"
	"github.com/SgtFlame/foundation/backend/features/records/data"
)

// An agent cites what its tools found on its message, and one whose
// autonomy is propose waits for a member of the channel (forge 26j-2).
func TestAgentCitesAndProposes(t *testing.T) {
	s := newStack(t)
	s.ok(ana, "channel.create", "help", map[string]any{"name": "help"})
	s.ok(bo, "channel.join", "help", nil)
	s.ok(ana, "message.post", "m0", map[string]any{"channel": "help", "text": "The mockups are up for review"})
	res := s.record(ana, "record.create", "", map[string]any{"entity": nexus.EntityAgent, "values": map[string]any{
		"name": "Helper", "instructions": "Answer from the channel.", "level": "fast", "autonomy": "propose", "tools": []string{"nexus.readChannel"},
		"volumes": []string{"110000000000000002"}}}) // volumes as ids, as the Channel agents page keeps them
	if res.Common.Code >= 300 {
		t.Fatalf("making the agent: %s %+v", res.Common.Message, res.Problems)
	}
	agentID := res.Target
	s.ok(ana, "channel.addAgent", "help", map[string]any{"agent": agentID})
	var agent uint64
	fmt.Sscan(agentID, &agent)
	until(t, "the agent's role on #help", func() bool { return s.agentReads(agent, "help") })

	// It reads the channel and cites the message it used
	s.model.say(`call nexus.readChannel {"channel":"help"}`, "The mockups are up for review [1].")
	s.ok(bo, "message.post", "q1", map[string]any{"channel": "help", "text": "@Helper what's new?", "mentions": []string{agentID}})
	var reply data.Record
	until(t, "the proposed reply", func() bool {
		if rs := s.replies(bo, "q1"); len(rs) > 0 {
			reply = rs[0]
		}
		return reply != nil
	})
	if str(reply, "proposed") != "true" {
		t.Fatalf("the reply is not proposed: %v", reply)
	}
	src := string(reply["sources"])
	if !strings.Contains(src, `"number":1`) || !strings.Contains(src, "app:nexus") || !strings.Contains(src, "workbench:nexusChannel/help?message=m0") {
		t.Fatalf("the reply's sources: %s", src)
	}
	id := strings.Trim(str(reply, "_id"), `"`)

	// Only a person who is a member answers it, once
	s.refused(cy, "message.approve", id, map[string]any{"approve": true}, "only a member")
	s.refused(bo, "message.approve", "m0", map[string]any{"approve": true}, "not a proposed reply")
	s.ok(bo, "message.approve", id, map[string]any{"approve": true})
	until(t, "the reply approved", func() bool {
		r := s.get(bo, nexus.EntityMessage, id)
		return str(r, "proposed") == "false" && str(r, "approvedBy") == "8"
	})
	s.refused(ana, "message.approve", id, map[string]any{"approve": false}, "not a proposed reply")

	// A dismissed proposal is deleted
	s.model.say("Nothing else is new.")
	s.ok(ana, "message.post", "q2", map[string]any{"channel": "help", "text": "@Helper anything else?", "mentions": []string{agentID}})
	var second data.Record
	until(t, "the second proposal", func() bool {
		if rs := s.replies(ana, "q2"); len(rs) > 0 {
			second = rs[0]
		}
		return second != nil
	})
	if src := string(second["sources"]); src != "" && src != "null" {
		t.Errorf("a reply citing nothing has sources: %s", src)
	}
	id2 := strings.Trim(str(second, "_id"), `"`)
	s.ok(ana, "message.approve", id2, map[string]any{"approve": false})
	until(t, "the proposal dismissed", func() bool {
		r := s.get(ana, nexus.EntityMessage, id2)
		return str(r, "deleted") == "true" && str(r, "text") == ""
	})

	// A person's own message carries no sources and is never proposed
	s.ok(bo, "message.post", "m9", map[string]any{"channel": "help", "text": "mine", "proposed": true, "sources": []any{map[string]any{"number": 1}}})
	time.Sleep(200 * time.Millisecond)
	if r := s.get(bo, nexus.EntityMessage, "m9"); str(r, "proposed") == "true" || (string(r["sources"]) != "" && string(r["sources"]) != "null") {
		t.Errorf("a person proposed or cited: %v", r)
	}
}
