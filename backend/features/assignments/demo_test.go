package assignments_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/assignments"
	"github.com/SgtFlame/foundation/backend/features/nexus"
)

// Forge 49h-1: iteration 49's demo end to end on the scripted model. Ana
// asks Scout in #work to take the podcasts on; Scout adds a step, gives two
// podcasts to its Researcher agent as sub-assignments and waits for both.
// While they run, Bo steers it in the thread; Scout's next turn reads the
// steer first, tells the researcher still working the new rule and asks Bo
// (who steered it) for an intro. The researchers finish, Bo says his step
// is done, and Scout's next turn drafts the pitches and holds the send
// (autonomy propose); Ana approves it on the status card, the app makes it
// as Scout, and Scout finishes. The card, the thread, the journal and the
// transcript show every turn.
func TestTheDemo(t *testing.T) {
	f := setup(t)
	f.chat.hold(false)
	scout := f.nexusHome()
	res := f.doAs(user(ana), "record.update", scout, map[string]any{"entity": nexus.EntityAgent, "set": map[string]any{
		"autonomy": "propose", "tools": []string{"test.send"}, "description": "Researches and pitches podcasts"}})
	if res.Common.Code >= 300 {
		t.Fatalf("Scout's settings: %s %+v", res.Common.Message, res.Problems)
	}
	res = f.doAs(user(ana), "record.create", "", map[string]any{"entity": nexus.EntityAgent, "values": map[string]any{
		"name": "Researcher", "description": "Looks one podcast up", "instructions": "Research one podcast.", "level": "fast", "listenSeconds": 0}})
	if res.Common.Code >= 300 {
		t.Fatalf("the researcher: %s %+v", res.Common.Message, res.Problems)
	}
	researcher := res.Target
	f.mayUse(scout, researcher)

	spawnTo := func(title string) string {
		return fmt.Sprintf(`{"goal":"%s: listeners, past guests, the host's contact","title":"%s","agent":%q,"agentEntity":%q,"costUsd":0.4}`, title, title, researcher, nexus.EntityAgent)
	}
	const parent = "## Assignment: find five podcasts"
	f.chat.route(parent,
		toolCall("assignments.addStep", `{"text":"Look each podcast up"}`),
		toolCall("assignments.spawn", spawnTo("Go Time")),
		toolCall("assignments.spawn", spawnTo("Changelog")),
		toolCall("assignments.wait", `{"for":"children","minutes":60}`),
		say("Gave Go Time and Changelog to the researcher."),
	)
	f.chat.route("## Assignment: Go Time\n", toolCall("assignments.finish", `{"result":"Go Time: 40k listeners, had a dev-tools founder in May"}`), say("Looked it up."))
	// Changelog's researcher waits for a message (the scripted default)

	f.nx(ana, "message.post", "m1", map[string]any{"channel": "work", "text": "@Scout take this: find five podcasts that interview dev-tool founders and draft a pitch for each", "mentions": []string{scout}})
	id := "tk-m1-" + scout
	f.eventually("the assignment", func() bool { return f.get(assignments.EntityAssignment, id) != nil })
	f.statusIs(id, "waiting")
	f.statusIs(id+"-k1", "done")
	f.statusIs(id+"-k2", "waiting")
	if c := f.get(assignments.EntityAssignment, id+"-k2"); c["agent"] != researcher || c["parent"] != id {
		t.Fatalf("Changelog's sub-assignment: %v", c)
	}
	f.eventually("the card shows the tree", func() bool {
		text := cardJSON(f.card(user(ana), id))
		return strings.Contains(text, "Go Time") && strings.Contains(text, "Changelog")
	})

	// Bo steers in the thread; Scout tells the researcher and asks Bo
	f.chat.route(parent,
		toolCall("assignments.message", fmt.Sprintf(`{"to":%q,"text":"Skip it if it has under 1k listeners"}`, id+"-k2")),
		toolCall("assignments.askPerson", fmt.Sprintf(`{"person":"%s","what":"Introduce us to the Changelog hosts","title":"Intro to Changelog"}`, sid(bo))),
		toolCall("assignments.wait", `{"for":"children"}`),
		say("Told the researcher the 1k rule and asked Bo for an intro."),
	)
	f.chat.route("## Assignment: Changelog\n", toolCall("assignments.finish", `{"result":"Changelog: 90k listeners, Bo knows the hosts"}`), say("Looked it up."))
	f.nx(bo, "message.post", "m2", map[string]any{"channel": "work", "parent": "m1", "text": "Skip anything with under 1k listeners, and I already know the Changelog hosts"})
	if e := f.get(assignments.EntityEntry, id+"-hm2"); e == nil {
		f.eventually("Bo's steer", func() bool { e := f.get(assignments.EntityEntry, id+"-hm2"); return e != nil && e["kind"] == "steer" })
	}
	f.statusIs(id+"-k2", "done")
	step := id + "-k3"
	k := f.statusIs(step, "waiting")
	if fmt.Sprint(k["person"]) != sid(bo) {
		t.Fatalf("Bo's step: %v", k)
	}
	var steered string
	for _, p := range f.chat.seen() {
		if strings.Contains(p, parent) && strings.Contains(p, "## Turn 2") {
			steered = p
		}
	}
	if !strings.Contains(steered, "under 1k listeners") {
		t.Fatalf("turn 2 did not read the steer: %s", steered)
	}
	if !strings.Contains(strings.Join(f.chat.seen(), "\n"), "Skip it if it has under 1k listeners") {
		t.Fatal("the researcher never read Scout's message")
	}

	// Bo's step done: Scout drafts and holds the send for Ana's approval
	before := len(sent())
	f.chat.route(parent,
		toolCall("test.send", `{"to":"podcast hosts"}`),
		say("Drafted two pitches; holding the send for your approval."),
	)
	f.okOn(bo, "assignments.person.done", assignments.EntityAssignment, step, map[string]any{"outcome": "done", "note": "Intro sent to Adam and Jerod"})
	var held []any
	f.eventually("the held send on the card", func() bool {
		c, _ := f.card(user(ana), id)
		held, _ = c["held"].([]any)
		return len(held) == 1
	})
	if len(sent()) != before {
		t.Fatalf("the send was made before approval: %v", sent())
	}
	call := fmt.Sprint(held[0].(map[string]any)["id"])
	f.chat.route(parent, toolCall("assignments.finish", `{"result":"Pitched Go Time and Changelog; Bo introduced us to Changelog"}`), say("Done."))
	f.okOn(ana, "assignments.held.decide", assignments.EntityCall, call, map[string]any{"decision": "approve"})
	a := f.statusIs(id, "done")
	if s := sent(); len(s) != before+1 || !strings.Contains(s[len(s)-1], "podcast hosts") {
		t.Fatalf("the approved send: %v", s)
	}
	if a["result"] != "Pitched Go Time and Changelog; Bo introduced us to Changelog" || fmt.Sprint(a["children"]) != "3" {
		t.Fatalf("the demo's end: %v", a)
	}

	// what Ana sees: the card, the thread's reports, the journal and the
	// transcript of every turn
	text := cardJSON(f.card(user(ana), id))
	if !strings.Contains(text, `"status":"done"`) {
		t.Fatalf("the card at the end: %s", text)
	}
	f.eventually("the thread's reports", func() bool { m := f.thread("m1"); return byID(m, "ack-"+id) != nil && byID(m, id+"-p1") != nil })
	kinds := map[string]bool{}
	for _, e := range f.journal(id) {
		kinds[fmt.Sprint(e["kind"])] = true
	}
	for _, want := range []string{"turn", "steer", "child"} {
		if !kinds[want] {
			t.Fatalf("no %s entry in the journal: %v", want, kinds)
		}
	}
	if calls := f.find(user(ana), assignments.EntityCall, map[string]any{"assignment": id}); len(calls) < 8 {
		t.Fatalf("the transcript holds %d calls", len(calls))
	}
	t.Logf("spent $%v over %v turns", a["spentUsd"], a["turn"])
}

// cardJSON is the status card query's answer as text, for looking for
// what it names.
func cardJSON(c map[string]any, failed string) string {
	if failed != "" {
		return failed
	}
	b, _ := json.Marshal(c)
	return string(b)
}
