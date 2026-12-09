package tasks_test

import (
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/tasks"
)

// Forge 46a: what the planner needs on tasks and projects.
func TestPlanningFields(t *testing.T) {
	f := setup(t)
	for _, who := range []uint64{alice, bob} {
		f.grantApp(who, "user")
	}
	web := f.newProject(owner, "Website relaunch", []string{strconv.FormatUint(alice, 10)}, nil)
	mk := func(title string) string {
		id := fmt.Sprintf("%d", time.Now().UnixNano())
		f.okOn(alice, "tasks.task.create", tasks.EntityTask, id, map[string]any{"project": web, "title": title})
		return id
	}
	outline, draft, review := mk("Draft outline"), mk("Write the report"), mk("Review the report")

	// planning fields: set, checked, cleared
	f.okOn(alice, "tasks.task.setPlanning", tasks.EntityTask, draft, map[string]any{"estimateMinutes": 270, "minChunkMinutes": 90, "deadlineKind": "hard", "hours": "work"})
	got := f.get(tasks.EntityTask, draft)
	if fmt.Sprintf("%v %v %v %v %v", got["estimateMinutes"], got["minChunkMinutes"], got["deadlineKind"], got["hours"], got["autoSchedule"]) != "270 90 hard work project" {
		t.Errorf("planning fields: %v", got)
	}
	for _, bad := range []map[string]any{{"estimateMinutes": -5}, {"estimateMinutes": 1.5}, {"deadlineKind": "firm"}, {"autoSchedule": "yes"}, {}} {
		if res := f.doAs(user(alice), "tasks.task.setPlanning", draft, bad); res.Common.Code < 300 {
			t.Errorf("%v was taken", bad)
		}
	}
	f.okOn(alice, "tasks.task.setPlanning", tasks.EntityTask, draft, map[string]any{"minChunkMinutes": nil})
	if got := f.get(tasks.EntityTask, draft); got["minChunkMinutes"] != nil || fmt.Sprint(got["estimateMinutes"]) != "270" {
		t.Errorf("clearing one field: %v", got)
	}

	// the tool gives back what it changed, so the chat can put it back
	out := f.tool(user(alice), "tasks.setPlanning", map[string]any{"task": draft, "estimateMinutes": 120, "clear": []string{"hours"}})
	prev, _ := out["previous"].(map[string]any)
	if out["changed"] != true || fmt.Sprint(prev["estimateMinutes"]) != "270" || prev["hours"] != "work" {
		t.Errorf("setPlanning tool: %#v", out)
	}
	f.settle()
	if got := f.get(tasks.EntityTask, draft); fmt.Sprint(got["estimateMinutes"]) != "120" || got["hours"] != nil {
		t.Errorf("after the tool: %v", got)
	}

	// blockers: review waits for draft, which waits for outline
	f.okOn(alice, "tasks.task.block", tasks.EntityTask, review, map[string]any{"by": draft})
	f.okOn(alice, "tasks.task.block", tasks.EntityTask, draft, map[string]any{"by": outline})
	f.okOn(alice, "tasks.task.block", tasks.EntityTask, draft, map[string]any{"by": outline}) // again: no change
	if got := f.get(tasks.EntityTask, draft); fmt.Sprint(got["blockedBy"]) != "["+outline+"]" {
		t.Errorf("blocked by: %v", got["blockedBy"])
	}
	// a cycle through three tasks is refused naming each
	res := f.doAs(user(alice), "tasks.task.block", outline, map[string]any{"by": review})
	if res.Common.Code < 300 || res.Common.ErrorCode != "blocked_cycle" {
		t.Fatalf("a cycle was taken: %+v", res.Common)
	}
	msg := res.Common.Message
	if len(res.Problems) > 0 {
		msg = res.Problems[0].Message
	}
	for _, n := range []string{"Draft outline", "Write the report", "Review the report"} {
		if !strings.Contains(msg, n) {
			t.Errorf("the cycle's message names no %q: %s", n, msg)
		}
	}
	if res := f.doAs(user(alice), "tasks.task.block", outline, map[string]any{"by": outline}); res.Common.Code < 300 {
		t.Error("a task blocked by itself was taken")
	}
	// the tool refuses the same way, and unblocks
	if out := f.tool(user(alice), "tasks.block", map[string]any{"task": outline, "by": review}); out["changed"] == true {
		t.Errorf("the tool made a cycle: %v", out)
	}
	if out := f.tool(user(alice), "tasks.block", map[string]any{"task": draft, "by": outline, "unblock": true}); out["changed"] != true {
		t.Errorf("unblock: %v", out)
	}
	f.settle()
	if got := f.get(tasks.EntityTask, draft); got["blockedBy"] != nil && fmt.Sprint(got["blockedBy"]) != "[]" {
		t.Errorf("after unblocking: %v", got["blockedBy"])
	}
	// now outline may wait for review (no cycle left)
	f.okOn(alice, "tasks.task.block", tasks.EntityTask, outline, map[string]any{"by": review})

	// a blocker the caller cannot read is no task to them
	billing := f.newProject(bob, "Billing", nil, nil)
	invoice := fmt.Sprintf("%d", time.Now().UnixNano())
	f.okOn(bob, "tasks.task.create", tasks.EntityTask, invoice, map[string]any{"project": billing, "title": "Send invoices"})
	if res := f.doAs(user(bob), "tasks.task.block", invoice, map[string]any{"by": draft}); res.Common.Code < 300 || !strings.Contains(res.Common.Message+fmt.Sprint(res.Problems), "there is no task") {
		t.Errorf("blocked by a task bob cannot read: %+v", res)
	}

	// a project's planning
	f.okOn(owner, "tasks.project.setPlanning", tasks.EntityProject, web, map[string]any{"autoSchedule": true, "priorityWeight": 4})
	if p := f.get(tasks.EntityProject, web); p["autoSchedule"] != true || fmt.Sprint(p["priorityWeight"]) != "4" {
		t.Errorf("project planning: %v", p)
	}
	if res := f.doAs(user(owner), "tasks.project.setPlanning", web, map[string]any{"priorityWeight": 9}); res.Common.Code < 300 {
		t.Error("a weight of 9 was taken")
	}
	if res := f.doAs(user(alice), "tasks.project.setPlanning", web, map[string]any{"autoSchedule": false}); res.Common.Code < 300 {
		t.Error("a member changed the project's planning")
	}
}
