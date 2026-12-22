package assignments_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/assignments"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/nexus"
	"github.com/SgtFlame/foundation/backend/features/records"
	"github.com/SgtFlame/foundation/backend/features/records/data"
)

// nexusHome seeds the Nexus app beside assignments and makes #work with
// Ana and Bo in it and a Nexus agent, Scout, that listens without waiting.
func (f *fixture) nexusHome() string {
	f.t.Helper()
	args := features.ServiceArgs{Ctx: context.Background(), Principal: features.ServicePrincipal(features.LocalTenantID)}
	if err := nexus.Seed(args, f.p, f.svc, f.bus); err != nil {
		f.t.Fatal(err)
	}
	// everyone here is a Nexus user once the app's roles are synced
	var userRole uint64
	eventually(f.t, "Nexus's roles", 10*time.Second, func() bool {
		roles, _ := f.pol.Roles()
		for id, r := range roles {
			if r.App == nexus.AppID && r.AppRole == "user" {
				userRole = id
			}
		}
		return userRole != 0
	})
	for _, u := range []uint64{ana, bo, cy} {
		if _, err := f.pol.Grant(context.Background(), nil, authz.GrantArgs{UserID: u, RoleID: userRole, Resource: "tenant:1"}); err != nil {
			f.t.Fatal(err)
		}
	}
	eventually(f.t, "Nexus's commands", 10*time.Second, func() bool {
		return !strings.Contains(f.doAs(user(ana), "nexus.channel.create", "work", map[string]any{"name": "work"}).Common.Message, "there is no command")
	})
	f.nx(bo, "channel.join", "work", nil)
	res := f.doAs(user(ana), "record.create", "", map[string]any{"entity": nexus.EntityAgent, "values": map[string]any{
		"name": "Scout", "instructions": "Research for the team.", "level": "fast", "listenSeconds": 0}})
	if res.Common.Code >= 300 {
		f.t.Fatalf("the agent: %s %+v", res.Common.Message, res.Problems)
	}
	agent := res.Target
	f.nx(ana, "channel.addAgent", "work", map[string]any{"agent": agent})
	eventually(f.t, "Scout in #work", 10*time.Second, func() bool { return f.get(nexus.EntityMember, "work-"+agent) != nil })
	// Nexus's triggers start once its roles reach the app: a message they
	// shape shows they run
	f.nx(ana, "message.post", "hello", map[string]any{"channel": "work", "text": "hello"})
	eventually(f.t, "Nexus's triggers", 20*time.Second, func() bool { m := f.get(nexus.EntityMessage, "hello"); return m != nil && m["startsDay"] != nil })
	// and one of them lets the agent read the channel it was added to
	eventually(f.t, "Scout may read #work", 10*time.Second, func() bool {
		as := f.asAgent(agent)
		return authz.Check(as.Context(), as.Principal, "record.read", records.Resource(as.Principal, nexus.EntityMessage)).Allowed
	})
	return agent
}

func (f *fixture) nx(as uint64, command, target string, a any) {
	f.t.Helper()
	if a == nil {
		a = map[string]any{}
	}
	if res := f.doAs(user(as), "nexus."+command, target, a); res.Common.Code >= 300 {
		f.t.Fatalf("%s %s: %s %+v", command, target, res.Common.Message, res.Problems)
	}
}

// thread gives a thread's replies, oldest first.
func (f *fixture) thread(root string) []map[string]any {
	f.t.Helper()
	f.settle()
	res, err := data.Find(user(ana), *f.data, data.Query{Entity: nexus.EntityMessage, Where: map[string]json.RawMessage{"parent": json.RawMessage(fmt.Sprintf("%q", root))}, Sort: []data.Sort{{Field: "createdAt"}}, Limit: 100})
	if err != nil {
		f.t.Fatal(err)
	}
	out := make([]map[string]any, 0, len(res.Records))
	for _, r := range res.Records {
		m := map[string]any{}
		for k, v := range r {
			var x any
			_ = json.Unmarshal(v, &x)
			m[k] = x
		}
		out = append(out, m)
	}
	return out
}

func byID(msgs []map[string]any, id string) map[string]any {
	for _, m := range msgs {
		if m["_id"] == id {
			return m
		}
	}
	return nil
}

// Forge 49b-1: a member asks a Nexus agent in a thread to take the work
// on; the agent makes it an assignment homed in that thread, says so with
// an assignment card, reports each turn there, and a member's reply in the
// thread (a mention too) steers it and wakes it rather than running the
// agent's ordinary answer.
func TestTakeOnInAThread(t *testing.T) {
	f := setup(t)
	f.chat.hold(false)
	agent := f.nexusHome()
	f.chat.route("## Assignment: find five podcasts", say("Listed twelve candidates."))
	f.nx(bo, "message.post", "m1", map[string]any{"channel": "work", "text": "@Scout take this on: find five podcasts", "mentions": []string{agent}})
	id := "tk-m1-" + agent
	f.eventually("the assignment", func() bool { return f.get(assignments.EntityAssignment, id) != nil })
	a := f.status(id, "waiting", 2)
	if fmt.Sprint(a["askedBy"]) != fmt.Sprint(bo) || a["homeThread"] != "m1" || a["takenFrom"] != "m1" || a["agentEntity"] != nexus.EntityAgent {
		t.Fatalf("the assignment: %v", a)
	}
	var msgs []map[string]any
	f.eventually("the ack and two turn reports", func() bool {
		msgs = f.thread("m1")
		return byID(msgs, "ack-"+id) != nil && byID(msgs, id+"-p1") != nil && byID(msgs, id+"-p2") != nil
	})
	ack := byID(msgs, "ack-"+id)
	if card, _ := ack["card"].(map[string]any); card["kind"] != "assignment" || card["assignment"] != id || ack["agent"] != agent {
		t.Fatalf("the ack: %v", ack)
	}
	if p1 := byID(msgs, id+"-p1"); !strings.Contains(fmt.Sprint(p1["text"]), "Turn 1") || !strings.Contains(fmt.Sprint(p1["text"]), "Listed twelve candidates.") {
		t.Fatalf("turn 1's report: %v", p1)
	}
	for _, m := range msgs {
		if strings.HasPrefix(fmt.Sprint(m["_id"]), "reply-") {
			t.Fatalf("the agent also answered as a mention: %v", m)
		}
	}

	// Bo's reply steers it and wakes it; a mention in the thread does the
	// same rather than running the agent's ordinary answer
	f.chat.route("## Assignment: find five podcasts", toolCall("assignments.finish", `{"result":"Five podcasts, Go tools first"}`), say("Done."))
	f.nx(bo, "message.post", "m2", map[string]any{"channel": "work", "parent": "m1", "text": "@Scout focus on Go tools", "mentions": []string{agent}})
	a = f.statusIs(id, "done")
	if a["result"] != "Five podcasts, Go tools first" {
		t.Fatalf("done: %v", a)
	}
	if e := f.get(assignments.EntityEntry, id+"-hm2"); e["kind"] != "steer" || fmt.Sprint(e["byUser"]) != fmt.Sprint(bo) {
		t.Fatalf("the steer: %v", e)
	}
	var woke string
	for _, p := range f.chat.seen() {
		if strings.Contains(p, "## Turn 3") {
			woke = p
		}
	}
	if !strings.Contains(woke, "focus on Go tools") {
		t.Fatalf("turn 3's prompt: %s", woke)
	}
	f.eventually("the last report", func() bool { return byID(f.thread("m1"), id+"-p3") != nil })
	if p3 := byID(f.thread("m1"), id+"-p3"); !strings.Contains(fmt.Sprint(p3["text"]), "Five podcasts, Go tools first") {
		t.Fatalf("the last report: %v", p3)
	}
	time.Sleep(500 * time.Millisecond)
	for _, m := range f.thread("m1") {
		if strings.HasPrefix(fmt.Sprint(m["_id"]), "reply-") {
			t.Fatalf("the agent answered a mention in its assignment's thread: %v", m)
		}
	}

	// only its agent passes on what its thread hears, and only replies there
	f.refused(user(bo), "assignments.agent.heard", id, map[string]any{"message": "m2"}, "only its agent")
	f.nx(bo, "message.post", "m9", map[string]any{"channel": "work", "text": "unrelated"})
	other := f.give(agent, map[string]any{"agentEntity": nexus.EntityAgent, "home": map[string]any{"kind": "nexusThread", "entity": nexus.EntityMessage, "id": "m1", "channel": "work"}})
	f.refused(f.asAgent(agent), "assignments.agent.heard", other, map[string]any{"message": "m9"}, "not a reply in its home thread")
}

// Forge 49b-1: an agent makes an assignment for someone only from a
// message of theirs in the thread that asks it: the message must mention
// it and be theirs.
func TestTakeOnIsChecked(t *testing.T) {
	f := setup(t)
	agent := f.nexusHome()
	f.chat.hold(false)
	f.nx(ana, "message.post", "q1", map[string]any{"channel": "work", "text": "what do we know about podcasts?"})
	home := map[string]any{"kind": "nexusThread", "entity": nexus.EntityMessage, "id": "q1", "channel": "work", "message": "q1"}
	args := map[string]any{"goal": "x", "title": "x", "agentEntity": nexus.EntityAgent, "agent": agent, "askedFor": fmt.Sprint(ana), "home": home}
	// not mentioned
	if res := f.doAs(f.asAgent(agent), "assignments.create", "tk-x1", args); res.Common.Code < 300 || a(f.get(assignments.EntityAssignment, "tk-x1"))["askedBy"] == fmt.Sprint(ana) {
		t.Fatalf("an agent made an assignment no message asked for: %+v", res)
	}
	// mentioned, but asked for someone else
	f.nx(ana, "message.post", "q2", map[string]any{"channel": "work", "text": "@Scout take this on", "mentions": []string{agent}})
	f.statusIs("tk-q2-"+agent, "waiting")
	home["id"], home["message"], args["askedFor"] = "q2", "q2", fmt.Sprint(bo)
	if res := f.doAs(f.asAgent(agent), "assignments.create", "tk-x2", args); res.Common.Code < 300 {
		t.Fatalf("an agent made an assignment for someone who did not ask: %+v", res)
	}
}

func a(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}

// Forge 49b-1: a sub-assignment of one homed in a thread gets a thread of
// its own in the channel, started with its card, and an assignment sends
// another of its tree a message its next turn reads.
func TestChildThreadsAndMessages(t *testing.T) {
	f := setup(t)
	f.chat.hold(false)
	agent := f.nexusHome()
	f.chat.route("## Assignment: plan the launch",
		toolCall("assignments.spawn", spawn("Child A", `,"costUsd":0.5`)),
		toolCall("assignments.wait", `{"for":"children"}`),
		say("Spawned one."),
		toolCall("assignments.finish", `{"result":"Launch planned"}`), say("Done."),
	)
	parent := "tk-p1-" + agent
	f.chat.route("## Assignment: Child A",
		toolCall("assignments.message", fmt.Sprintf(`{"to":"%s","text":"Venue booked"}`, parent)),
		toolCall("assignments.finish", `{"result":"A done"}`), say("Finished."))
	f.nx(ana, "message.post", "p1", map[string]any{"channel": "work", "text": "@Scout take this on: plan the launch", "mentions": []string{agent}})
	var child string
	f.eventually("the child", func() bool {
		cs := f.find(user(owner), assignments.EntityAssignment, map[string]any{"parent": parent})
		if len(cs) > 0 {
			child = fmt.Sprint(cs[0]["_id"])
		}
		return child != ""
	})
	f.statusIs(parent, "done")
	c := f.get(assignments.EntityAssignment, child)
	if c["homeThread"] != child+"-h" {
		t.Fatalf("the child's home: %v", c)
	}
	f.settle()
	start := f.get(nexus.EntityMessage, child+"-h")
	if start == nil || start["channel"] != "work" || start["agent"] != agent {
		t.Fatalf("the child's thread: %v", start)
	}
	if card, _ := start["card"].(map[string]any); card["assignment"] != child {
		t.Fatalf("its card: %v", start["card"])
	}
	var e map[string]any
	for _, x := range f.find(user(ana), assignments.EntityEntry, map[string]any{"assignment": parent}) {
		if x["kind"] == "message" {
			e = x
		}
	}
	if e == nil || !strings.Contains(fmt.Sprint(e["text"]), "Venue booked") || e["byId"] != child {
		t.Fatalf("the message in the parent's journal: %v", e)
	}
	var woke string
	for _, p := range f.chat.seen() {
		if strings.Contains(p, "## Assignment: plan the launch") && strings.Contains(p, "## Turn 2") {
			woke = p
		}
	}
	if !strings.Contains(woke, "Venue booked") {
		t.Fatalf("the parent's turn 2: %s", woke)
	}
	f.eventually("the message mirrored in the parent's thread", func() bool {
		for _, m := range f.thread("p1") {
			if strings.Contains(fmt.Sprint(m["text"]), "Venue booked") {
				return true
			}
		}
		return false
	})
}

// eventually waits as eventually does, and logs the jobs when it gives up.
func (f *fixture) eventually(what string, ok func() bool) {
	f.t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			f.dumpJobs()
			f.t.Fatalf("%s did not happen in 15s", what)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
