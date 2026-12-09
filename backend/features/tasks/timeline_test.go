package tasks_test

import (
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/tasks"
)

// Forge 47b-2: a project's critical path follows the blockers that end
// last back from its latest milestone, and the portfolio gives a bar per
// project the viewer sees with its milestones.
func TestCriticalPathAndPortfolio(t *testing.T) {
	f := setup(t)
	f.grantApp(alice, "user")
	f.grantApp(bob, "user")
	web := f.newProject(owner, "Website relaunch", []string{strconv.FormatUint(alice, 10)}, nil)
	mk := func(project, title, start, due string) string {
		id := fmt.Sprintf("%d", time.Now().UnixNano())
		f.okOn(alice, "tasks.task.create", tasks.EntityTask, id, map[string]any{"project": project, "title": title})
		if due != "" {
			f.okOn(alice, "tasks.task.update", tasks.EntityTask, id, map[string]any{"start": start, "due": due})
		}
		return id
	}
	brief := mk(web, "Brief", "2026-12-07", "2026-12-08")
	design := mk(web, "Design", "2026-12-09", "2026-12-15")
	copyT := mk(web, "Copy", "2026-12-09", "2026-12-10")
	build := mk(web, "Build", "2026-12-16", "2026-12-18")
	beta := mk(web, "Beta", "2026-12-21", "2026-12-21")
	late := mk(web, "Late extra", "2026-12-28", "2026-12-30") // ends after the milestone, but the milestone is the goal
	mk(web, "Undated", "", "")
	f.okOn(alice, "tasks.task.update", tasks.EntityTask, beta, map[string]any{"milestone": true})
	for _, b := range [][2]string{{design, brief}, {copyT, brief}, {build, design}, {build, copyT}, {beta, build}} {
		f.okOn(alice, "tasks.task.block", tasks.EntityTask, b[0], map[string]any{"by": b[1]})
	}
	_ = late

	cp := f.query(alice, "tasks.criticalPath", map[string]any{"project": web})
	if got, want := fmt.Sprint(cp["tasks"]), fmt.Sprint([]string{beta, build, design, brief}); got != want {
		t.Errorf("critical path %v (%v), want %s", got, cp["titles"], want)
	}
	if cp["target"] != beta || cp["end"] != "2026-12-21" {
		t.Errorf("target %v ending %v", cp["target"], cp["end"])
	}

	// the copy runs long: now it drives the build
	f.okOn(alice, "tasks.task.update", tasks.EntityTask, copyT, map[string]any{"due": "2026-12-15"})
	f.okOn(alice, "tasks.task.update", tasks.EntityTask, design, map[string]any{"due": "2026-12-14"})
	cp = f.query(alice, "tasks.criticalPath", map[string]any{"project": web})
	if got, want := fmt.Sprint(cp["tasks"]), fmt.Sprint([]string{beta, build, copyT, brief}); got != want {
		t.Errorf("after the copy moved: %v (%v), want %s", got, cp["titles"], want)
	}

	// a project without a milestone ends at its latest task; an empty one has no path
	empty := f.newProject(owner, "Empty", []string{strconv.FormatUint(alice, 10)}, nil)
	if cp := f.query(alice, "tasks.criticalPath", map[string]any{"project": empty}); fmt.Sprint(cp["tasks"]) != "[]" || cp["target"] != "" {
		t.Errorf("an empty project's path: %v", cp)
	}

	// the portfolio: each project Alice sees, from first start to last due, and its milestones
	bill := f.newProject(bob, "Billing", nil, nil)
	f.okOn(bob, "tasks.task.create", tasks.EntityTask, "inv", map[string]any{"project": bill, "title": "Invoice run"})
	f.okOn(bob, "tasks.task.update", tasks.EntityTask, "inv", map[string]any{"start": "2026-12-01", "due": "2026-12-03"})
	p := f.query(alice, "tasks.portfolio", map[string]any{})
	rows, _ := p["rows"].([]any)
	byID := map[string]map[string]any{}
	for _, r := range rows {
		m := r.(map[string]any)
		byID[fmt.Sprint(m["_id"])] = m
	}
	bar := byID["project_"+web]
	if bar == nil || bar["start"] != "2026-12-07" || bar["end"] != "2026-12-30" || bar["group"] != "Website relaunch" {
		t.Errorf("the project's bar: %v", bar)
	}
	if m := byID[beta]; m == nil || m["milestone"] != true || m["start"] != "2026-12-21" || m["group"] != "Website relaunch" {
		t.Errorf("the milestone: %v", m)
	}
	if byID["project_"+bill] != nil || byID["project_"+empty] != nil {
		t.Errorf("rows Alice should not see, or a project with no dates: %v", rows)
	}
	if b := f.query(bob, "tasks.portfolio", map[string]any{}); fmt.Sprint(b["rows"]) == "[]" {
		t.Errorf("Bob's portfolio is empty: %v", b)
	}
}
