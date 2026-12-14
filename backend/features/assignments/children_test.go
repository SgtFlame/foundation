package assignments_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/assignments"
)

// statusIs waits until an assignment has a status, whatever its turn.
func (f *fixture) statusIs(id, want string) map[string]any {
	f.t.Helper()
	var a map[string]any
	deadline := time.Now().Add(15 * time.Second)
	for {
		a = f.get(assignments.EntityAssignment, id)
		if a["status"] == want && a["turnOpen"] != true {
			break
		}
		if time.Now().After(deadline) {
			f.dumpJobs()
			f.t.Fatalf("%s did not become %s: %v", id, want, a)
		}
		time.Sleep(50 * time.Millisecond)
	}
	return a
}

func spawn(title, extra string) string {
	return fmt.Sprintf(`{"goal":"%s: look into it","title":"%s"%s}`, title, title, extra)
}

// Forge 49c-1: a parent spawns three sub-assignments with budgets set
// aside from its own and waits for all of them; they work in their own
// turns, and its next turn reads the three results; their reports land in
// its journal and what was set aside comes back.
func TestSpawnAndJoinAll(t *testing.T) {
	f := setup(t)
	f.chat.hold(false)
	f.chat.route("## Assignment: Parent job",
		toolCall("assignments.spawn", spawn("Child A", `,"costUsd":0.5`)),
		toolCall("assignments.spawn", spawn("Child B", `,"costUsd":0.5,"mode":"async"`)),
		toolCall("assignments.spawn", spawn("Child C", `,"costUsd":0.5`)),
		toolCall("assignments.wait", `{"for":"children"}`),
		say("Spawned three."),
		toolCall("assignments.finish", `{"result":"All three looked into"}`), say("Done."),
	)
	for _, c := range []string{"A", "B", "C"} {
		f.chat.route("## Assignment: Child "+c, toolCall("assignments.finish", fmt.Sprintf(`{"result":"%s done"}`, c)), say("Finished."))
	}
	id := f.give(f.agent("Scout", ""), map[string]any{"title": "Parent job"})
	a := f.statusIs(id, "done")
	if fmt.Sprint(a["turn"]) != "2" || fmt.Sprint(a["children"]) != "3" || a["result"] != "All three looked into" {
		t.Fatalf("the parent: %v", a)
	}
	var woke string
	for _, p := range f.chat.seen() {
		if strings.Contains(p, "## Assignment: Parent job") && strings.Contains(p, "## Turn 2") {
			woke = p
		}
	}
	if !strings.Contains(woke, "You woke from waiting for your sub-assignments") || !strings.Contains(woke, "A done") || !strings.Contains(woke, "B done") || !strings.Contains(woke, "C done") {
		t.Fatalf("the parent's second turn: %s", woke)
	}
	for i, c := range []string{"A", "B", "C"} {
		k := f.get(assignments.EntityAssignment, fmt.Sprintf("%s-k%d", id, i+1))
		if k["status"] != "done" || k["parent"] != id || k["root"] != id || fmt.Sprint(k["depth"]) != "1" || fmt.Sprint(k["budgetUsd"]) != "0.5" ||
			fmt.Sprint(k["askedBy"]) != fmt.Sprint(ana) || k["result"] != c+" done" || k["title"] != "Child "+c {
			t.Fatalf("child %s: %v", c, k)
		}
	}
	if k := f.get(assignments.EntityAssignment, id+"-k2"); k["mode"] != "async" {
		t.Fatalf("child B's mode: %v", k["mode"])
	}
	eventually(t, "three reports", 10*time.Second, func() bool { return len(byKind(f.journal(id), "child")) == 6 }) // 3 spawned, 3 reported
	if r := f.get(assignments.EntityEntry, id+"-c"+id+"-k1"); r["kind"] != "child" || !strings.Contains(fmt.Sprint(r["text"]), "Child A done: A done") {
		t.Fatalf("child A's report: %v", r)
	}
	eventually(t, "the set-aside budget back", 10*time.Second, func() bool {
		return fmt.Sprint(f.get(assignments.EntityAssignment, id)["carvedUsd"]) == "0"
	})
}

// Need any wakes the parent on the first child to end while the other
// keeps going; cancelling the parent cancels the child still running.
func TestJoinAnyAndCancelCascades(t *testing.T) {
	f := setup(t)
	f.chat.hold(false)
	f.chat.route("## Assignment: Parent job",
		toolCall("assignments.spawn", spawn("Fast", "")),
		toolCall("assignments.spawn", spawn("Slow", "")),
		toolCall("assignments.wait", `{"for":"children","need":"any"}`),
		say("Waiting for the first."),
	)
	f.chat.route("## Assignment: Fast", toolCall("assignments.finish", `{"result":"fast result"}`), say("Finished."))
	// Slow has no script: it waits for a message
	id := f.give(f.agent("Scout", ""), map[string]any{"title": "Parent job"})
	f.statusIs(id+"-k2", "waiting")
	eventually(t, "the parent's second turn", 15*time.Second, func() bool {
		a := f.get(assignments.EntityAssignment, id)
		return fmt.Sprint(a["turn"]) == "2" && a["turnOpen"] != true
	})
	var woke string
	for _, p := range f.chat.seen() {
		if strings.Contains(p, "## Assignment: Parent job") && strings.Contains(p, "## Turn 2") {
			woke = p
		}
	}
	if !strings.Contains(woke, "your sub-assignments") || !strings.Contains(woke, "fast result") || !strings.Contains(woke, "[waiting, sync] Slow") {
		t.Fatalf("the parent's second turn: %s", woke)
	}
	f.okOn(ana, "assignments.cancel", assignments.EntityAssignment, id, map[string]any{"reason": "no longer needed"})
	if k := f.statusIs(id+"-k2", "cancelled"); k["error"] != "its parent was cancelled" {
		t.Fatalf("the slow child: %v", k)
	}
	if k := f.get(assignments.EntityAssignment, id+"-k1"); k["status"] != "done" {
		t.Fatalf("the fast child, already done, stays so: %v", k)
	}
}

// A wait on children has a timeout like any other: the parent wakes with
// the child still running.
func TestJoinTimesOut(t *testing.T) {
	f := setup(t)
	f.chat.hold(false)
	f.chat.route("## Assignment: Parent job",
		toolCall("assignments.spawn", spawn("Slow", "")),
		toolCall("assignments.wait", `{"for":"children","minutes":0.05}`),
		say("Waiting a little."),
	)
	id := f.give(f.agent("Scout", ""), map[string]any{"title": "Parent job"})
	eventually(t, "the parent's second turn", 20*time.Second, func() bool {
		a := f.get(assignments.EntityAssignment, id)
		return fmt.Sprint(a["turn"]) == "2" && a["turnOpen"] != true
	})
	if w := f.get(assignments.EntityWait, id+"-w1"); w["kind"] != "children" || w["met"] != true || w["timedOut"] != true || w["need"] != "all" {
		t.Fatalf("its wait: %v", w)
	}
	if k := f.get(assignments.EntityAssignment, id+"-k1"); k["status"] == "done" || k["status"] == "cancelled" {
		t.Fatalf("the child: %v", k)
	}
}

// Spawning is the running turn's agent's, within the app's limits and
// what the parent's budget has left.
func TestSpawnLimits(t *testing.T) {
	f := setup(t) // held: turn 1 stays running
	f.setting(`{"maxChildren":1}`)
	agent := f.agent("Scout", "")
	id := f.give(agent, map[string]any{"title": "Parent job", "budget": map[string]any{"costUsd": 1}})
	as := f.asAgent(agent)
	f.refused(user(ana), "assignments.agent.spawn", id, map[string]any{"goal": "x"}, "only its agent")
	f.refused(as, "assignments.agent.spawn", id, map[string]any{"goal": "x", "budget": map[string]any{"costUsd": 5}}, "at most the $1")
	if res := f.doAs(as, "assignments.agent.spawn", id, map[string]any{"goal": "first", "budget": map[string]any{"costUsd": 0.75}}); res.Common.Code >= 300 {
		t.Fatalf("the first spawn: %s %+v", res.Common.Message, res.Problems)
	}
	f.settle()
	if a := f.get(assignments.EntityAssignment, id); fmt.Sprint(a["carvedUsd"]) != "0.75" || fmt.Sprint(a["children"]) != "1" {
		t.Fatalf("after one spawn: %v", a)
	}
	f.refused(as, "assignments.agent.spawn", id, map[string]any{"goal": "second", "budget": map[string]any{"costUsd": 0.1}}, "at most 1 sub-assignments")
	f.setting(`{"maxChildren":10,"maxDepth":0}`)
	f.refused(as, "assignments.agent.spawn", id, map[string]any{"goal": "deep"}, "levels deep")
	// the child's agent, the same agent, reads it; a stranger does not
	if k := f.find(as, assignments.EntityAssignment, map[string]any{"parent": id}); len(k) != 1 {
		t.Fatalf("its agent reads its children: %v", k)
	}
	if k := f.find(user(bo), assignments.EntityAssignment, map[string]any{"parent": id}); len(k) != 0 {
		t.Fatalf("a stranger reads them: %v", k)
	}
}
