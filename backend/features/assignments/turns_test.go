package assignments_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/assignments"
)

// status waits until the assignment reaches a status at a turn.
func (f *fixture) status(id, want string, turn int) map[string]any {
	f.t.Helper()
	var a map[string]any
	deadline := time.Now().Add(15 * time.Second)
	for {
		a = f.get(assignments.EntityAssignment, id)
		if a["status"] == want && fmt.Sprint(a["turn"]) == fmt.Sprint(turn) && a["turnOpen"] != true {
			break
		}
		if time.Now().After(deadline) {
			f.dumpJobs()
			f.t.Fatalf("%s at turn %d did not happen: %v", want, turn, a)
		}
		time.Sleep(50 * time.Millisecond)
	}
	return a
}

func (f *fixture) prompt(i int) string {
	f.t.Helper()
	var p []string
	eventually(f.t, fmt.Sprintf("prompt %d", i+1), 10*time.Second, func() bool { p = f.chat.seen(); return len(p) > i })
	return p[i]
}

// Forge 49a-2: turns run as the agent, one after another, keeping the
// plan and the journal; a turn that ends without a decision continues in
// the next; a wait for a message holds until a steer note wakes it; the
// next turn reads the note first, and finishing ends the assignment.
func TestTurns(t *testing.T) {
	f := setup(t)
	f.chat.hold(false)
	f.chat.push(
		toolCall("assignments.addStep", `{"text":"Find podcasts"}`),
		toolCall("assignments.addStep", `{"text":"Draft pitches"}`),
		toolCall("assignments.note", `{"text":"Started with the dev-tool lists","summary":"Two steps planned"}`),
		say("Planned two steps."),
	)
	id := f.give(f.agent("Scout", ""), nil)
	a := f.status(id, "waiting", 2) // turn 2 waited for a message (the chat's default)
	if fmt.Sprint(a["spentTurns"]) != "2" || a["waitKind"] != "message" || a["summary"] != "Two steps planned" {
		t.Fatalf("after two turns: %v", a)
	}
	steps := f.find(user(owner), assignments.EntityStep, map[string]any{"assignment": id})
	if len(steps) != 2 {
		t.Fatalf("the plan: %v", steps)
	}
	t1 := f.get(assignments.EntityEntry, id+"-t1")
	if t1["decision"] != "continue" || t1["text"] != "Planned two steps." || fmt.Sprint(t1["calls"]) != "3" {
		t.Fatalf("turn 1's entry: %v", t1)
	}
	if t2 := f.get(assignments.EntityEntry, id+"-t2"); t2["decision"] != "wait" {
		t.Fatalf("turn 2's entry: %v", t2)
	}
	if p := f.prompt(1); !strings.Contains(p, "Find podcasts") || !strings.Contains(p, "Two steps planned") || !strings.Contains(p, "Turn 1 (continue): Planned two steps.") {
		t.Fatalf("turn 2's prompt: %s", p)
	}
	if w := f.get(assignments.EntityWait, id+"-w2"); w["kind"] != "message" || w["met"] != false {
		t.Fatalf("its wait: %v", w)
	}

	f.chat.push(toolCall("assignments.finish", `{"result":"Five podcasts, each with a pitch"}`), say("Done."))
	f.okOn(ana, "assignments.steer", assignments.EntityAssignment, id, map[string]any{"text": "Focus on Go tools"})
	a = f.status(id, "done", 3)
	if a["result"] != "Five podcasts, each with a pitch" || a["doneAt"] == "" || fmt.Sprint(a["pendingSteers"]) != "0" {
		t.Fatalf("done: %v", a)
	}
	if p := f.prompt(2); !strings.Contains(p, "Steer: Focus on Go tools") || !strings.Contains(p, "You woke from waiting for a message") {
		t.Fatalf("turn 3's prompt: %s", p)
	}
	if w := f.get(assignments.EntityWait, id+"-w2"); w["met"] != true || w["timedOut"] != false {
		t.Fatalf("its wait, met: %v", w)
	}
	// nothing but its agent takes its turns or decides for it
	f.refused(user(ana), "assignments.agent.note", id, map[string]any{"text": "x"}, "only its agent")
	f.refused(user(ana), "assignments.turn.start", id, map[string]any{"turn": 4}, "only its agent")
}

// A wait for a time wakes at its timeout, which can be far longer than a
// run may last: the next turn is a scheduled job, not a sleeping run.
func TestWaitForTime(t *testing.T) {
	f := setup(t)
	f.chat.hold(false)
	f.chat.push(toolCall("assignments.wait", `{"for":"time","minutes":0.02}`), say("Checking back shortly."))
	id := f.give(f.agent("Scout", ""), nil)
	f.status(id, "waiting", 2)
	if p := f.prompt(1); !strings.Contains(p, "You woke from waiting for a time, and the wait timed out") {
		t.Fatalf("turn 2's prompt: %s", p)
	}
	if w := f.get(assignments.EntityWait, id+"-w1"); w["kind"] != "time" || w["met"] != true || w["timedOut"] != true {
		t.Fatalf("its wait: %v", w)
	}
}

// Asking: the question waits for an answer, which the next turn reads.
func TestAskAndAnswer(t *testing.T) {
	f := setup(t)
	f.chat.hold(false)
	f.chat.push(toolCall("assignments.wait", `{"for":"answer","question":"Which list first?","choices":["Go","Rust"]}`), say("Asked which list."))
	id := f.give(f.agent("Scout", ""), nil)
	a := f.status(id, "waiting", 1)
	if a["question"] != "Which list first?" || fmt.Sprint(a["choices"]) != "[Go Rust]" {
		t.Fatalf("asked: %v", a)
	}
	if q := byKind(f.journal(id), "question"); len(q) != 1 || q[0]["text"] != "Which list first?" {
		t.Fatalf("the question in the journal: %v", q)
	}
	f.okOn(ana, "assignments.answer", assignments.EntityAssignment, id, map[string]any{"choice": "Rust"})
	f.status(id, "waiting", 2)
	if p := f.prompt(1); !strings.Contains(p, "Answer: Rust") || !strings.Contains(p, "an answer to: Which list first?") {
		t.Fatalf("turn 2's prompt: %s", p)
	}
}

// The budget: a turn that spends the last of it pauses the assignment;
// raising it sends it back to work.
func TestBudgetPauses(t *testing.T) {
	f := setup(t)
	f.chat.hold(false)
	f.chat.push(say("Turn one."), say("Turn two."))
	id := f.give(f.agent("Scout", ""), map[string]any{"budget": map[string]any{"turns": 2}})
	a := f.status(id, "paused", 2)
	if a["pausedWhy"] != "budget" || a["pausedFrom"] != "working" {
		t.Fatalf("paused: %v", a)
	}
	if p := byKind(f.journal(id), "system"); len(p) != 2 || p[1]["text"] != "Paused: its budget is spent" && p[0]["text"] != "Paused: its budget is spent" {
		t.Fatalf("the journal: %v", p)
	}
	f.okOn(ana, "assignments.setBudget", assignments.EntityAssignment, id, map[string]any{"turns": 5})
	f.status(id, "waiting", 3) // turn 3 ran (and waited, the chat's default)
}

// A person paused it while a turn ran: the turn ends, it stays paused, and
// resuming goes back to what the turn decided.
func TestPausedDuringATurn(t *testing.T) {
	f := setup(t) // held: turn 1 stays running
	id := f.give(f.agent("Scout", ""), nil)
	// turn 1 is at the model before it is paused, so releasing it answers it
	f.eventually("turn 1 at the model", func() bool { return len(f.chat.seen()) > 0 })
	f.okOn(ana, "assignments.pause", assignments.EntityAssignment, id, map[string]any{})
	f.chat.hold(false)
	f.chat.release <- struct{}{} // turn 1 answers
	a := f.status(id, "paused", 1)
	if a["pausedFrom"] != "working" {
		t.Fatalf("paused: %v", a)
	}
	f.okOn(ana, "assignments.resume", assignments.EntityAssignment, id, map[string]any{})
	f.status(id, "waiting", 2)
}
