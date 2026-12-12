package assignments_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/assignments"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/jobs"
	"github.com/SgtFlame/foundation/backend/features/notifications"
	"github.com/SgtFlame/foundation/backend/features/records"
	"github.com/SgtFlame/foundation/backend/features/records/data"
)

// mine is a person's notifications (forge 49c-2), by key.
func (f *fixture) notified(who uint64) map[string]map[string]any {
	f.t.Helper()
	out := map[string]map[string]any{}
	as := user(who)
	w := map[string]json.RawMessage{"recipient": json.RawMessage(fmt.Sprintf("%q", sid(who)))}
	res, err := data.Find(as, *f.data, data.Query{Entity: notifications.Entity, Where: w, Limit: 1000})
	if err != nil {
		return out // none sent yet: the type is made by the first
	}
	raw, _ := json.Marshal(res.Records)
	var rows []map[string]any
	_ = json.Unmarshal(raw, &rows)
	for _, n := range rows {
		out[fmt.Sprint(n["key"])] = n
	}
	return out
}

// check runs a person's step's daily check now, as the app (the trigger
// enqueued the first at its due date).
func (f *fixture) check(step string, n int) {
	f.t.Helper()
	app := features.ServiceArgs{Ctx: context.Background(), Principal: features.AppPrincipal(features.LocalTenantID, assignments.AppID)}
	id := fmt.Sprintf("asg-%s-check-t%d", step, n)
	if _, err := f.runner.Enqueue(app, jobs.Request{ID: id, Graph: "assignments-personCheck", App: assignments.AppID, Key: "asg-" + step + "-check",
		Inputs: json.RawMessage(fmt.Sprintf(`{"assignment":%q,"n":%d}`, step, n))}); err != nil {
		f.t.Fatal(err)
	}
	eventually(f.t, "check "+id, 10*time.Second, func() bool {
		j := f.job(id)
		return j.Status == jobs.StatusDone || j.Status == jobs.StatusDead
	})
	if j := f.job(id); j.Status != jobs.StatusDone {
		f.dumpJobs()
		f.t.Fatalf("check %s: %s", id, j.Status)
	}
}

// Forge 49c-2: the agent asks its asker to approve a step; she is
// notified with Done, presses it, and the agent's next turn reads what she
// said; the plan step is done. Someone who neither asked, follows nor
// steered it cannot be asked, and only the person says it is done.
func TestAskPersonNotifiesWithDone(t *testing.T) {
	f := setup(t)
	f.chat.hold(false)
	f.chat.route("## Assignment: Launch post",
		toolCall("assignments.addStep", `{"text":"Get the draft approved"}`),
		toolCall("assignments.askPerson", fmt.Sprintf(`{"person":"%s","what":"Approve the launch post draft on the board","title":"Approve the draft","due":"2099-01-31"}`, sid(ana))),
		toolCall("assignments.wait", `{"for":"children"}`),
		say("Asked Ana to approve."),
		toolCall("assignments.finish", `{"result":"Published"}`), say("Done."),
	)
	id := f.give(f.agent("Scout", ""), map[string]any{"title": "Launch post"})
	k := f.statusIs(id+"-k1", "waiting")
	if fmt.Sprint(k["person"]) != sid(ana) || k["agent"] != "" || k["waitKind"] != "person" || k["parent"] != id || !strings.HasPrefix(fmt.Sprint(k["due"]), "2099-01-31T23:59:59") {
		t.Fatalf("the person's step: %v", k)
	}
	var n map[string]any
	eventually(t, "Ana notified with Done", 10*time.Second, func() bool {
		n = f.notified(ana)["assignments:"+id+"-k1:step"]
		return n != nil
	})
	act, _ := n["action"].(map[string]any)
	if act["command"] != "assignments.person.done" || act["target"] != id+"-k1" || !strings.Contains(fmt.Sprint(n["title"]), "Approve the draft") {
		t.Fatalf("the notification: %v", n)
	}
	// Bo did not ask: he may not say it is done
	f.refused(user(bo), "assignments.person.done", id+"-k1", map[string]any{"outcome": "done"}, "only the person")
	f.okOn(ana, "assignments.person.done", assignments.EntityAssignment, id+"-k1", map[string]any{"outcome": "done", "note": "Approved, ship it"})
	a := f.statusIs(id, "done")
	if fmt.Sprint(a["turn"]) != "2" {
		t.Fatalf("the parent: %v", a)
	}
	if k := f.get(assignments.EntityAssignment, id+"-k1"); k["status"] != "done" || k["result"] != "Approved, ship it" {
		t.Fatalf("the step after Done: %v", k)
	}
	var woke string
	for _, p := range f.chat.seen() {
		if strings.Contains(p, "## Assignment: Launch post") && strings.Contains(p, "## Turn 2") {
			woke = p
		}
	}
	if !strings.Contains(woke, "asked of user "+sid(ana)) || !strings.Contains(woke, "Approved, ship it") || !strings.Contains(woke, "Asked by user "+sid(ana)) {
		t.Fatalf("the parent's second turn: %s", woke)
	}
	// Done twice is refused
	f.refused(user(ana), "assignments.person.done", id+"-k1", map[string]any{}, "already ended")
}

// The person must be one the assignment knows, never a stranger or a
// guest; a named plan step becomes theirs and ends with them.
func TestAskPersonWho(t *testing.T) {
	f := setup(t) // held: turn 1 stays running
	agent := f.agent("Scout", "")
	id := f.give(agent, map[string]any{"title": "Parent job", "followers": []string{sid(cy)}})
	as := f.asAgent(agent)
	f.refused(user(ana), "assignments.agent.askPerson", id, map[string]any{"person": sid(cy), "goal": "x"}, "only its agent")
	f.refused(as, "assignments.agent.askPerson", id, map[string]any{"person": sid(bo), "goal": "x"}, "none of them")
	f.refused(as, "assignments.agent.askPerson", id, map[string]any{"person": sid(gus), "goal": "x"}, "none of them")
	f.refused(as, "assignments.agent.askPerson", id, map[string]any{"person": sid(cy), "goal": "x", "due": "next week"}, "due is a date")
	f.refused(as, "assignments.agent.askPerson", id, map[string]any{"person": sid(cy), "goal": "x", "step": "nope"}, "no step nope")
	step := "s1"
	f.okOn(ana, "assignments.step.add", assignments.EntityStep, step, map[string]any{"assignment": id, "text": "Sign the contract"})
	if res := f.doAs(as, "assignments.agent.askPerson", id, map[string]any{"person": sid(cy), "goal": "Sign the contract", "step": step}); res.Common.Code >= 300 {
		t.Fatalf("asking a follower: %s %+v", res.Common.Message, res.Problems)
	}
	f.settle()
	if s := f.get(assignments.EntityStep, step); s["ownerKind"] != "person" || fmt.Sprint(s["owner"]) != sid(cy) || s["status"] != "doing" {
		t.Fatalf("the step is not Cy's: %v", s)
	}
	f.okOn(cy, "assignments.person.done", assignments.EntityAssignment, id+"-k1", map[string]any{"outcome": "declined", "note": "not this quarter"})
	k := f.statusIs(id+"-k1", "failed")
	if k["error"] != "declined: not this quarter" {
		t.Fatalf("declined: %v", k)
	}
	if s := f.get(assignments.EntityStep, step); s["status"] != "skipped" {
		t.Fatalf("the declined step: %v", s)
	}
	eventually(t, "the parent's report", 10*time.Second, func() bool {
		return f.get(assignments.EntityEntry, id+"-c"+id+"-k1")["kind"] == "child"
	})
}

// From its due date the step reminds the person once a day, four times,
// then times out, which wakes the agent; a parent that ended cancels it.
func TestPersonStepRemindsThenTimesOut(t *testing.T) {
	f := setup(t)
	f.chat.hold(false)
	f.chat.route("## Assignment: Parent job",
		toolCall("assignments.askPerson", fmt.Sprintf(`{"person":"%s","what":"Send me the logo files","due":"2020-01-01"}`, sid(ana))),
		toolCall("assignments.wait", `{"for":"children"}`),
		say("Asked."),
		toolCall("assignments.finish", `{"result":"Went without"}`), say("Done."),
	)
	id := f.give(f.agent("Scout", ""), map[string]any{"title": "Parent job"})
	step := id + "-k1"
	// The first check runs at once, the due date being past
	eventually(t, "the first reminder", 10*time.Second, func() bool {
		return f.notified(ana)["assignments:"+step+":remind1"] != nil
	})
	for i := 2; i <= 4; i++ {
		f.check(step, 10+i)
		if f.notified(ana)[fmt.Sprintf("assignments:%s:remind%d", step, i)] == nil {
			t.Fatalf("reminder %d: %v", i, f.notified(ana))
		}
	}
	if r := f.notified(ana)["assignments:"+step+":remind4"]; !strings.Contains(fmt.Sprint(r["title"]), "last reminder") {
		t.Fatalf("the last reminder: %v", r)
	}
	f.check(step, 20)
	k := f.statusIs(step, "failed")
	if !strings.HasPrefix(fmt.Sprint(k["error"]), "no answer by") {
		t.Fatalf("timed out: %v", k)
	}
	f.statusIs(id, "done")

	// A parent that ended takes its person's step with it
	f.chat.route("## Assignment: Other job",
		toolCall("assignments.askPerson", fmt.Sprintf(`{"person":"%s","what":"Look at this","mode":"async"}`, sid(ana))),
		toolCall("assignments.finish", `{"result":"Did not need it"}`), say("Done."),
	)
	other := f.give(f.agent("Scout", ""), map[string]any{"title": "Other job"})
	f.statusIs(other, "done")
	f.check(other+"-k1", 1)
	if k := f.statusIs(other+"-k1", "cancelled"); k["error"] != "its parent ended" {
		t.Fatalf("an orphaned step: %v", k)
	}
}

// With a Tasks project named, the step becomes a task assigned to the
// person and linked back; completing it ends the step at the next check,
// which wakes the agent. A task that is gone falls back to a notification
// with Done.
func TestAskPersonMakesATask(t *testing.T) {
	f := setupWith(t, true)
	f.chat.hold(false)
	proj := "p49c2"
	f.okOn(owner, "tasks.project.create", "tasksProject", proj, map[string]any{"name": "Launch", "members": []string{sid(ana)}})
	agent := f.agent("Scout", "draft")
	f.grantTasks(agent, "member", "tasksProject", proj)
	f.chat.route("## Assignment: Launch post",
		toolCall("assignments.askPerson", fmt.Sprintf(`{"person":"%s","what":"Approve the draft","title":"Approve the draft","due":"2099-01-31","project":"%s"}`, sid(ana), proj)),
		toolCall("assignments.wait", `{"for":"children"}`),
		say("Asked Ana."),
		toolCall("assignments.finish", `{"result":"Published"}`), say("Done."),
	)
	id := f.give(agent, map[string]any{"title": "Launch post"})
	step := id + "-k1"
	k := f.statusIs(step, "waiting")
	task := fmt.Sprint(k["task"])
	if task == "" || task == "<nil>" {
		f.dumpJobs()
		t.Fatalf("no task: %v", k)
	}
	ti := f.get("taskItem", task)
	src, _ := ti["source"].(map[string]any)
	if ti["state"] != "active" || fmt.Sprint(src["link"]) != "workbench:asgAssignment/"+step || !strings.Contains(fmt.Sprint(ti["assignees"]), sid(ana)) {
		t.Fatalf("the task: %v", ti)
	}
	if f.notified(ana)["assignments:"+step+":step"] != nil {
		t.Fatalf("a task's person is not also notified: %v", f.notified(ana))
	}
	f.check(step, 2) // not done yet: waits
	f.statusIs(step, "waiting")
	f.okOn(ana, "tasks.task.complete", "taskItem", task, map[string]any{})
	f.check(step, 3)
	if k := f.statusIs(step, "done"); !strings.Contains(fmt.Sprint(k["result"]), "task") {
		t.Fatalf("done by its task: %v", k)
	}
	f.statusIs(id, "done")

	// A task deleted under the step: Ana gets Done instead
	f.chat.route("## Assignment: Second post",
		toolCall("assignments.askPerson", fmt.Sprintf(`{"person":"%s","what":"Check the copy","project":"%s"}`, sid(ana), proj)),
		toolCall("assignments.wait", `{"for":"children"}`),
		say("Asked."),
	)
	other := f.give(agent, map[string]any{"title": "Second post"})
	step = other + "-k1"
	k = f.statusIs(step, "waiting")
	task = fmt.Sprint(k["task"])
	f.okOn(owner, "record.delete", "taskItem", task, map[string]any{"entity": "taskItem"})
	f.check(step, 2)
	if n := f.notified(ana)["assignments:"+step+":fallback"]; n == nil || n["action"] == nil {
		t.Fatalf("the fallback: %v", f.notified(ana))
	}
	if k := f.get(assignments.EntityAssignment, step); k["task"] != "" && k["task"] != nil {
		t.Fatalf("the task kept: %v", k)
	}
}

// grantTasks gives an agent a Tasks app role on one record.
func (f *fixture) grantTasks(agent, role, entity, record string) {
	f.t.Helper()
	var rid uint64
	eventually(f.t, "the Tasks role "+role, 5*time.Second, func() bool {
		all, _ := f.pol.Roles()
		for _, r := range all {
			if r.App == "tasks" && r.AppRole == role {
				rid = r.ID
				return true
			}
		}
		return false
	})
	aid, _ := strconv.ParseUint(agent, 10, 64)
	resource := authz.RecordResource(records.Resource(user(owner).Principal, entity), record)
	if _, err := f.pol.Grant(context.Background(), nil, authz.GrantArgs{AgentID: aid, RoleID: rid, Resource: resource, By: owner}); err != nil {
		f.t.Fatal(err)
	}
	f.pol.Changed()
}
