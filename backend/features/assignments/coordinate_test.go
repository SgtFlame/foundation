package assignments_test

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/assignments"
	"github.com/SgtFlame/foundation/backend/features/authz"
)

// toolOutputs gives an assignment's tool calls of one tool, their outputs
// as text.
func (f *fixture) toolOutputs(id, tool string) []string {
	var out []string
	for _, c := range f.find(user(owner), assignments.EntityCall, map[string]any{"assignment": id}) {
		if c["kind"] == "tool" && c["tool"] == tool {
			out = append(out, fmt.Sprint(c["output"]))
		}
	}
	return out
}

// Forge 49e-2: two sub-assignments claim the same item of their tree's
// board; one holds it and the other is told who does; the claims go when
// their holders end.
func TestClaims(t *testing.T) {
	f := setup(t)
	f.chat.hold(false)
	f.chat.route("## Assignment: Two pickers",
		toolCall("assignments.spawn", spawn("Picker A", `,"costUsd":0.5`)),
		toolCall("assignments.spawn", spawn("Picker B", `,"costUsd":0.5`)),
		toolCall("assignments.wait", `{"for":"message"}`), say("Spawned two."),
	)
	for _, c := range []string{"A", "B"} {
		f.chat.route("## Assignment: Picker "+c, toolCall("assignments.claim", `{"item":"Changelog podcast"}`), toolCall("assignments.wait", `{"for":"message"}`), say("Waiting."))
	}
	id := f.give(f.agent("Scout", ""), map[string]any{"title": "Two pickers"})
	f.statusIs(id+"-k1", "waiting")
	f.statusIs(id+"-k2", "waiting")
	cid := id + "-board-c-changelog-podcast"
	c := f.get(assignments.EntityClaim, cid)
	holder := fmt.Sprint(c["assignment"])
	if c["status"] != "held" || (holder != id+"-k1" && holder != id+"-k2") || c["item"] != "Changelog podcast" {
		t.Fatalf("the claim: %v", c)
	}
	other := id + "-k1"
	if holder == other {
		other = id + "-k2"
	}
	if outs := f.toolOutputs(other, "assignments.claim"); len(outs) != 1 || !strings.Contains(outs[0], "already claimed by "+holder) {
		t.Fatalf("the other's claim: %v", outs)
	}
	if outs := f.toolOutputs(holder, "assignments.claim"); len(outs) != 1 || !strings.Contains(outs[0], cid) {
		t.Fatalf("the holder's claim: %v", outs)
	}
	// the other's next turn sees who holds it
	f.okOn(ana, "assignments.cancel", assignments.EntityAssignment, id, map[string]any{})
	f.eventually("the claim released", func() bool { return f.get(assignments.EntityClaim, cid)["status"] == "released" })
}

// A person on a board starts a discussion that mentions the waiting root
// and suggests a change; the root wakes with it in its prompt, replies and
// applies the suggestion, which the app edits into the draft.
func TestDiscussionMentionsAndSuggestion(t *testing.T) {
	f := setup(t)
	f.chat.hold(false)
	f.chat.route("## Assignment: Pitch list",
		toolCall("assignments.wait", `{"for":"message"}`), say("Waiting."),
	)
	id := f.give(f.agent("Scout", ""), map[string]any{"title": "Pitch list"})
	f.status(id, "waiting", 1)
	board := id + "-board"
	f.okOn(ana, "record.update", assignments.EntityBoard, board, map[string]any{"entity": assignments.EntityBoard, "set": map[string]any{"markdown": "## Shows\n- Changelog\n- Syntax\n"}})
	did := board + "-dq1"
	f.chat.route("## Assignment: Pitch list",
		toolCall("assignments.reply", fmt.Sprintf(`{"discussion":%q,"text":"Agreed, Syntax is a better fit."}`, did)),
		toolCall("assignments.applySuggestion", fmt.Sprintf(`{"discussion":%q}`, did)),
		toolCall("assignments.wait", `{"for":"message"}`), say("Applied."),
	)
	f.okOn(ana, "assignments.board.discuss", assignments.EntityDiscussion, did, map[string]any{"board": board, "text": "Put Syntax first?", "quote": "- Changelog",
		"mentions": []string{id}, "suggestion": map[string]any{"find": "- Changelog\n- Syntax", "replace": "- Syntax\n- Changelog"}})
	f.status(id, "waiting", 2)
	var woke string
	for _, p := range f.chat.seen() {
		if strings.Contains(p, "## Assignment: Pitch list") && strings.Contains(p, "## Turn 2") {
			woke = p
		}
	}
	if !strings.Contains(woke, "In discussion "+did+" on the board Pitch list (about \"- Changelog\"), user 2 wrote: Put Syntax first?") ||
		!strings.Contains(woke, "Discussion "+did+" about \"- Changelog\"; suggests: replace - Changelog\n- Syntax with") {
		t.Fatalf("the woken turn's prompt: %s", woke)
	}
	f.eventually("the suggestion applied", func() bool {
		d := f.get(assignments.EntityDiscussion, did)
		return d["status"] == "resolved" && d["outcome"] == "applied"
	})
	if b := f.get(assignments.EntityBoard, board); !strings.HasPrefix(fmt.Sprint(b["markdown"]), "## Shows\n- Syntax\n- Changelog") {
		t.Fatalf("the draft: %v", b["markdown"])
	}
	d := f.get(assignments.EntityDiscussion, did)
	posts := d["posts"].([]any)
	if len(posts) != 3 || posts[1].(map[string]any)["byId"] != id || posts[1].(map[string]any)["text"] != "Agreed, Syntax is a better fit." ||
		!strings.Contains(fmt.Sprint(posts[2]), "The suggestion was applied") {
		t.Fatalf("the posts: %v", posts)
	}
	// Bo is not on the board: he neither reads nor joins the discussion
	if rows := f.find(user(bo), assignments.EntityDiscussion, map[string]any{"board": board}); len(rows) != 0 {
		t.Fatalf("Bo reads the discussion: %v", rows)
	}
	f.refused(user(bo), "assignments.board.reply", did, map[string]any{"text": "me too"}, "you are not on it")
	f.refused(user(ana), "assignments.board.discuss", board+"-dq2", map[string]any{"board": board, "text": "x", "quote": "not in it"}, "the quote is not in the board's draft")
}

// mayUse lets agent run work as other (agent.use on its record, through
// Editor there).
func (f *fixture) mayUse(agent, other string) {
	f.t.Helper()
	a, _ := strconv.ParseUint(agent, 10, 64)
	o, _ := strconv.ParseUint(other, 10, 64)
	info, ok, err := authz.FindAgent(context.Background(), features.LocalTenantID, o)
	if err != nil || !ok {
		f.t.Fatalf("agent %s: %v", other, err)
	}
	if _, err := f.pol.Grant(context.Background(), nil, authz.GrantArgs{AgentID: a, RoleID: authz.RoleEditor, Resource: info.Resource, By: owner}); err != nil {
		f.t.Fatal(err)
	}
	f.pol.Changed()
}

// An agent hands its assignment to another; the next turn is the new
// agent's, which holds the Assignee role and is on the board, with the
// plan and journal kept.
func TestHandOff(t *testing.T) {
	f := setup(t)
	f.chat.hold(false)
	scout, writer := f.agent("Scout", ""), f.agent("Writer", "")
	f.mayUse(scout, writer)
	f.chat.route("## Assignment: Draft pitches",
		toolCall("assignments.addStep", `{"text":"Write the pitches"}`),
		toolCall("assignments.handOff", fmt.Sprintf(`{"agent":%q,"note":"You write better"}`, writer)), say("Handed over."),
		toolCall("assignments.finish", `{"result":"Pitches written"}`), say("Done."),
	)
	id := f.give(scout, map[string]any{"title": "Draft pitches"})
	a := f.statusIs(id, "done")
	if a["agent"] != writer || a["result"] != "Pitches written" || fmt.Sprint(a["turn"]) != "2" {
		f.logCalls(id)
		t.Fatalf("the assignment: %v", a)
	}
	ho, _ := a["handOff"].(map[string]any)
	if ho["from"] != scout || ho["to"] != writer {
		t.Fatalf("its hand-off: %v", a["handOff"])
	}
	f.eventually("the writer on the board", func() bool {
		return strings.Contains(fmt.Sprint(f.get(assignments.EntityBoard, id+"-board")["agents"]), writer)
	})
	f.eventually("the writer's Assignee role", func() bool {
		return len(f.find(f.asAgent(writer), assignments.EntityStep, map[string]any{"assignment": id})) == 1
	})
	var turn2 string
	for _, p := range f.chat.seen() {
		if strings.Contains(p, "## Assignment: Draft pitches") && strings.Contains(p, "## Turn 2") {
			turn2 = p
		}
	}
	if !strings.Contains(turn2, "Write the pitches") || !strings.Contains(turn2, "You write better") {
		t.Fatalf("turn 2's prompt: %s", turn2)
	}
	f.refused(user(ana), "assignments.agent.handOff", id, map[string]any{"agent": scout}, "only its agent")
}
