package assignments_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/assignments"
)

// boardDiff answers the board diff job's model call (its prompt names the
// board version) with a summary and one change quoting the new text.
func (f *fixture) boardDiff(version int, summary, after string) {
	f.chat.route(fmt.Sprintf("Version %d", version), say(fmt.Sprintf(`{"summary":%q,"changes":[{"kind":"added","section":[],"summary":%q,"after":%q},{"kind":"changed","section":[],"summary":"made up","after":"text that is not there"}]}`, summary, summary, after)))
}

// logCalls logs an assignment's tool calls with their arguments and output.
func (f *fixture) logCalls(id string) {
	for _, c := range f.find(user(owner), assignments.EntityCall, map[string]any{"assignment": id}) {
		if c["kind"] == "tool" {
			f.t.Logf("%v %v -> %v", c["tool"], c["args"], c["output"])
		}
	}
}

// Forge 49e-1: a tree's board is made with its root, on it alone; its
// agent writes on it and commits versions in its turns, each described by
// the app (only quotes found in the text kept); a person on the board
// edits and commits it too; someone not on it neither reads nor commits.
func TestBoardEditCommit(t *testing.T) {
	f := setup(t)
	f.chat.hold(false)
	f.boardDiff(1, "Lists two podcasts", "Changelog")
	f.chat.route("## Assignment: Podcasts",
		toolCall("assignments.boardEdit", `{"append":"## Podcasts\n- Changelog\n- Software Engineering Daily"}`),
		toolCall("assignments.boardCommit", `{"summary":"The first two podcasts"}`),
		toolCall("assignments.boardCommit", `{"summary":"Again, with no change"}`),
		toolCall("assignments.wait", `{"for":"message"}`), say("Two found."),
	)
	id := f.give(f.agent("Scout", ""), map[string]any{"title": "Podcasts"})
	f.status(id, "waiting", 1)

	b := f.get(assignments.EntityBoard, id+"-board")
	if b["root"] != id || fmt.Sprint(b["head"]) != "1" || b["headVersion"] != id+"-board-v1" || !strings.Contains(fmt.Sprint(b["markdown"]), "- Changelog\n") ||
		fmt.Sprint(b["members"]) != "["+id+"]" || fmt.Sprint(b["people"]) != fmt.Sprintf("[%d]", ana) {
		f.logCalls(id)
		t.Fatalf("the board: %v", b)
	}
	v := f.get(assignments.EntityBoardVersion, id+"-board-v1")
	if fmt.Sprint(v["number"]) != "1" || v["summary"] != "The first two podcasts" || v["byKind"] != "agent" || v["assignment"] != id || v["markdown"] != b["markdown"] {
		t.Fatalf("version 1: %v", v)
	}
	f.eventually("version 1's changes", func() bool { return f.get(assignments.EntityBoardVersion, id+"-board-v1")["diff"] != nil })
	diff := f.get(assignments.EntityBoardVersion, id+"-board-v1")["diff"].(map[string]any)
	changes := diff["changes"].([]any)
	if diff["summary"] != "Lists two podcasts" || len(changes) != 2 || changes[0].(map[string]any)["after"] != "Changelog" || changes[1].(map[string]any)["after"] != nil {
		t.Fatalf("version 1's diff: %v", diff)
	}
	// the second commit changed nothing and was refused; the agent saw why
	calls := f.find(user(owner), assignments.EntityCall, map[string]any{"assignment": id})
	var refusal string
	for _, c := range calls {
		if c["tool"] == "assignments.boardCommit" && strings.Contains(fmt.Sprint(c["output"]), "has not changed since version 1") {
			refusal = fmt.Sprint(c["output"])
		}
	}
	if refusal == "" {
		t.Fatalf("the second commit was not refused as unchanged: %v", calls)
	}

	// Ana is on the board: she edits the draft and commits version 2
	f.okOn(ana, "record.update", assignments.EntityBoard, id+"-board", map[string]any{"entity": assignments.EntityBoard,
		"set": map[string]any{"markdown": fmt.Sprint(b["markdown"]) + "\n## Decided\n- Start with Changelog\n"}})
	f.boardDiff(2, "Decides where to start", "Start with Changelog")
	f.okOn(ana, "assignments.board.commit", assignments.EntityBoard, id+"-board", map[string]any{"summary": "Where we start"})
	v2 := f.get(assignments.EntityBoardVersion, id+"-board-v2")
	if v2["byKind"] != "person" || fmt.Sprint(v2["byUser"]) != fmt.Sprint(ana) || v2["parent"] != id+"-board-v1" {
		t.Fatalf("version 2: %v", v2)
	}
	f.eventually("version 2's changes", func() bool {
		d, _ := f.get(assignments.EntityBoardVersion, id+"-board-v2")["diff"].(map[string]any)
		return d != nil && d["summary"] == "Decides where to start"
	})
	// Bo is not on it: he neither reads it nor commits it
	if rows := f.find(user(bo), assignments.EntityBoard, map[string]any{"root": id}); len(rows) != 0 {
		t.Fatalf("Bo reads the board: %v", rows)
	}
	if rows := f.find(user(bo), assignments.EntityBoardVersion, map[string]any{"board": id + "-board"}); len(rows) != 0 {
		t.Fatalf("Bo reads its versions: %v", rows)
	}
	f.refused(user(bo), "assignments.board.commit", id+"-board", map[string]any{"summary": "mine"}, "only a person on this board commits it")
	// the agent holds Board member on it, granted by the app
	f.eventually("the agent's Board member role", func() bool {
		return len(f.find(f.asAgent(fmt.Sprint(f.get(assignments.EntityAssignment, id)["agent"])), assignments.EntityBoardVersion, map[string]any{"board": id + "-board"})) == 2
	})
	f.eventually("Ana's Board member role", func() bool { return has(ana, "boardMember", id+"-board") })
}

// The boards an assignment is on are in every turn's prompt; a parent
// opens a board for a sub-team and spawns a child onto it, and the child
// reads both boards and writes on the sub-team's, which the parent's next
// turn reads; a child cannot be spawned onto a board its parent is not on.
func TestBoardsAcrossATree(t *testing.T) {
	f := setup(t)
	f.chat.hold(false)
	f.chat.route("## Assignment: Launch plan",
		toolCall("assignments.boardEdit", `{"append":"Goal: a launch plan by Friday."}`),
		toolCall("assignments.boardOpen", `{"title":"Press list","role":"press"}`),
		toolCall("assignments.spawn", spawn("Press child", `,"costUsd":0.5,"board":"BOARD"`)),
		toolCall("assignments.spawn", spawn("Lost child", `,"costUsd":0.5,"board":"nope-board-x"`)),
		toolCall("assignments.wait", `{"for":"children"}`), say("Spawned the press child."),
		toolCall("assignments.finish", `{"result":"Planned"}`), say("Done."),
	)
	f.chat.route("## Assignment: Press child",
		toolCall("assignments.boardRead", `{"board":"BOARD"}`),
		toolCall("assignments.boardEdit", `{"board":"BOARD","append":"- The Verge"}`),
		toolCall("assignments.finish", `{"result":"Listed one"}`), say("Finished."),
	)
	agent := f.agent("Lead", "")
	// the ids are known before the run: the parent's is asg<n>
	id := fmt.Sprintf("asg%d", f.n.Load()+1)
	board := id + "-board-press-list"
	f.chat.mu.Lock()
	for k, script := range f.chat.routes {
		for i, m := range script {
			for j, c := range m.ToolCalls {
				script[i].ToolCalls[j].Args = []byte(strings.ReplaceAll(string(c.Args), "BOARD", board))
			}
		}
		f.chat.routes[k] = script
	}
	f.chat.mu.Unlock()
	if got := f.give(agent, map[string]any{"title": "Launch plan"}); got != id {
		t.Fatalf("the id %s, want %s", got, id)
	}
	f.statusIs(id, "done")

	pb := f.get(assignments.EntityBoard, board)
	if pb["root"] != id || pb["role"] != "press" || pb["openedBy"] != id || fmt.Sprint(pb["members"]) != "["+id+" "+id+"-k1]" || !strings.Contains(fmt.Sprint(pb["markdown"]), "- The Verge") {
		f.logCalls(id)
		f.logCalls(id + "-k1")
		t.Fatalf("the press board: %v", pb)
	}
	if tb := f.get(assignments.EntityBoard, id+"-board"); fmt.Sprint(tb["members"]) != "["+id+" "+id+"-k1]" {
		t.Fatalf("the tree's board: %v", tb)
	}
	if k2 := f.get(assignments.EntityAssignment, id+"-k2"); k2 != nil && k2["_id"] != nil {
		t.Fatalf("a child was spawned onto a board its parent is not on: %v", k2)
	}
	var child, second string
	for _, p := range f.chat.seen() {
		if strings.Contains(p, "## Assignment: Press child") {
			child = p
		}
		if strings.Contains(p, "## Assignment: Launch plan") && strings.Contains(p, "## Turn 2") {
			second = p
		}
	}
	if !strings.Contains(child, "## Board: Launch plan ("+id+"-board; version 0, with changes since)") || !strings.Contains(child, "Goal: a launch plan by Friday.") ||
		!strings.Contains(child, "## Board: Press list ("+board+", for press; version 0)") {
		t.Fatalf("the child's prompt: %s", child)
	}
	if !strings.Contains(second, "- The Verge") {
		t.Fatalf("the parent's second turn does not read the press board: %s", second)
	}
}
