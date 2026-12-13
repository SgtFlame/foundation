package assignments_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/assignments"
	"github.com/SgtFlame/foundation/backend/features/nexus"
)

// Forge 49g-2: /assign from the main chat. The nexus.assign tool asks one of
// the caller's agents, by name, to take work on in the caller's own
// conversation with it, which the first ask makes; the agent takes it on
// there as in any thread. Only the agent's creator asks it.
func TestAssignFromTheChat(t *testing.T) {
	f := setup(t)
	f.chat.hold(false)
	agent := f.nexusHome()
	out := f.tool(user(ana), "nexus.assign", map[string]any{"agent": "@scout", "goal": "find five podcasts"})
	msg, _ := out["message"].(string)
	chanID := fmt.Sprintf("dma-%d-%s", ana, agent)
	if msg == "" || out["channel"] != chanID || out["link"] != "workbench:nexusChannel/"+chanID+"?message="+msg {
		t.Fatalf("the tool: %v", out)
	}
	if c := f.get(nexus.EntityChannel, chanID); c == nil || c["private"] != true || c["name"] != "Scout" || fmt.Sprint(c["owner"]) != fmt.Sprint(ana) {
		t.Fatalf("the conversation: %v", c)
	}
	if m := f.get(nexus.EntityMember, chanID+"-"+agent); m == nil || m["agent"] != agent {
		t.Fatalf("Scout's membership: %v", m)
	}
	if m := f.get(nexus.EntityMessage, msg); m == nil || fmt.Sprint(m["author"]) != fmt.Sprint(ana) || !strings.Contains(fmt.Sprint(m["text"]), "take this: find five podcasts") {
		t.Fatalf("the message: %v", m)
	}
	id := "tk-" + msg + "-" + agent
	f.eventually("the assignment", func() bool { return f.get(assignments.EntityAssignment, id) != nil })
	a := f.status(id, "waiting", 1)
	if fmt.Sprint(a["askedBy"]) != fmt.Sprint(ana) || a["homeThread"] != msg {
		t.Fatalf("the assignment: %v", a)
	}
	f.eventually("its status message in the thread", func() bool { return byID(f.thread(msg), "ack-"+id) != nil })

	// A second ask reuses the conversation, in a thread of its own.
	out2 := f.tool(user(ana), "nexus.assign", map[string]any{"agent": agent, "goal": "draft a pitch"})
	if out2["channel"] != chanID || out2["message"] == msg {
		t.Fatalf("the second ask: %v", out2)
	}
	// Only the agent's creator asks it.
	if out := f.tool(user(bo), "nexus.assign", map[string]any{"agent": "Scout", "goal": "x"}); !strings.Contains(fmt.Sprint(out["error"]), "no agent named Scout") {
		t.Fatalf("Bo asked Ana's agent: %v", out)
	}
	f.refused(user(bo), "nexus.agent.open", fmt.Sprintf("dma-%d-%s", bo, agent), map[string]any{"agent": agent}, "only the agent's creator")
	f.refused(user(ana), "nexus.agent.open", "dma-x", map[string]any{"agent": agent}, "your conversation with Scout is "+chanID)

	// The assignment tools: list, describe, steer, cancel.
	list := f.tool(user(ana), "assignments.list", map[string]any{})
	if !strings.Contains(fmt.Sprint(list["assignments"]), id) || !strings.Contains(fmt.Sprint(list["assignments"]), "agent:Scout") {
		t.Fatalf("the list: %v", list)
	}
	if none := f.tool(user(bo), "assignments.list", map[string]any{}); strings.Contains(fmt.Sprint(none["assignments"]), id) {
		t.Fatalf("Bo's list: %v", none)
	}
	d := f.tool(user(ana), "assignments.describe", map[string]any{"assignment": id})
	if da, _ := d["assignment"].(map[string]any); da == nil || da["status"] != "waiting" || !strings.Contains(fmt.Sprint(da["goal"]), "find five podcasts") || len(fmt.Sprint(d["journal"])) < 10 {
		t.Fatalf("the description: %v", d)
	}
	if s := f.tool(user(ana), "assignments.steer", map[string]any{"assignment": id, "text": "Go tools first"}); s["assignment"] != id || s["error"] != nil {
		t.Fatalf("the steer: %v", s)
	}
	f.eventually("the steer entry", func() bool {
		for _, e := range f.find(user(ana), assignments.EntityEntry, map[string]any{"assignment": id}) {
			if e["kind"] == "steer" && strings.Contains(fmt.Sprint(e["text"]), "Go tools first") {
				return true
			}
		}
		return false
	})
	if c := f.tool(user(ana), "assignments.cancel", map[string]any{"assignment": id, "reason": "not needed"}); c["assignment"] != id || c["error"] != nil {
		t.Fatalf("the cancel: %v", c)
	}
	f.statusIs(id, "cancelled")
	if c := f.tool(user(bo), "assignments.cancel", map[string]any{"assignment": "nope"}); c["error"] == nil {
		t.Fatalf("a cancel of nothing: %v", c)
	}
}
