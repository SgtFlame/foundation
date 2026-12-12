package assignments_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/assignments"
)

// Forge 49e-3: a lead assignment runs the Lead's graph: it lists the
// agents it may give work to with their descriptions, spawns a part to
// the one that fits, reviews its result, asks for rework and finishes once
// the rework is good. Sub-assignments on another agent wake it only when
// its wait times out (until 49i), so it waits with minutes.
func TestLead(t *testing.T) {
	f := setup(t)
	f.chat.hold(false)
	lead, writer := f.agent("Lead", ""), f.agent("Writer", "")
	res := f.doAs(user(owner), "record.update", writer, map[string]any{"entity": "bot", "set": map[string]any{"description": "Writes launch copy and press releases"}})
	if res.Common.Code >= 300 {
		t.Fatalf("the writer's description: %s", res.Common.Message)
	}
	f.wait("bot."+writer, res.Seq)
	f.mayUse(lead, writer)
	id := "launch-1"
	f.chat.route("## Assignment: Launch\n",
		toolCall("assignments.agents", `{}`),
		toolCall("assignments.spawn", fmt.Sprintf(`{"goal":"Write the launch copy","title":"Copy","agent":%q,"agentEntity":"bot","costUsd":0.5}`, writer)),
		toolCall("assignments.wait", `{"for":"children","minutes":0.05}`), say("Gave the copy to the writer."),
		toolCall("assignments.rework", fmt.Sprintf(`{"child":%q,"feedback":"Shorter, one paragraph"}`, id+"-k1")),
		toolCall("assignments.wait", `{"for":"children","minutes":0.05}`), say("Asked for a shorter draft."),
		toolCall("assignments.finish", `{"result":"Launch copy written"}`), say("Done."),
	)
	f.chat.route("## Assignment: Copy\n", toolCall("assignments.finish", `{"result":"Draft v1, three paragraphs"}`), say("Wrote it."))
	f.chat.route("## Assignment: Copy (rework)\n", toolCall("assignments.finish", `{"result":"Draft v2, one paragraph"}`), say("Shorter."))
	res = f.doAs(user(ana), "assignments.create", id, map[string]any{"title": "Launch", "goal": "Plan the launch copy", "agentEntity": "bot", "agent": lead, "lead": true})
	if res.Common.Code >= 300 {
		t.Fatalf("create: %s %+v", res.Common.Message, res.Problems)
	}
	a := f.statusIs(id, "done")
	if a["result"] != "Launch copy written" || a["lead"] != true {
		f.logCalls(id)
		t.Fatalf("the lead: %v", a)
	}
	// its turns ran the Lead's graph
	var leads int
	for _, s := range f.chat.systems {
		if strings.Contains(s, "the lead of a lasting assignment") {
			leads++
		}
	}
	if leads != 3 {
		t.Fatalf("lead turns: %d of %v", leads, len(f.chat.systems))
	}
	// it saw the writer by its description, and not as itself
	out := f.toolOutputs(id, "assignments.agents")
	if len(out) != 1 || !strings.Contains(out[0], "Writes launch copy") || !strings.Contains(out[0], "Writer") {
		t.Fatalf("agents: %v", out)
	}
	k1, k2 := f.get(assignments.EntityAssignment, id+"-k1"), f.get(assignments.EntityAssignment, id+"-k2")
	if k1["agent"] != writer || k1["result"] != "Draft v1, three paragraphs" || k1["lead"] == true {
		t.Fatalf("the first draft: %v", k1)
	}
	g := fmt.Sprint(k2["goal"])
	if k2["reworkOf"] != id+"-k1" || k2["agent"] != writer || k2["status"] != "done" || !strings.Contains(g, "Write the launch copy") ||
		!strings.Contains(g, "Draft v1, three paragraphs") || !strings.Contains(g, "What to change: Shorter, one paragraph") {
		t.Fatalf("the rework: %v", k2)
	}
	// the lead's prompt after the rework names it
	var last string
	for _, p := range f.chat.seen() {
		if strings.Contains(p, "## Assignment: Launch\n") {
			last = p
		}
	}
	if !strings.Contains(last, "rework of "+id+"-k1") || !strings.Contains(last, "Draft v2, one paragraph") {
		t.Fatalf("the lead's last prompt: %s", last)
	}
	// only an ended sub-assignment of its own is reworked
	f.refused(f.asAgent(lead), "assignments.agent.spawn", id, map[string]any{"goal": "x", "reworkOf": "nope"}, "it has no turn running")
}
