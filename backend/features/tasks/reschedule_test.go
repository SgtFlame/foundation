package tasks_test

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/tasks"
)

// Forge 47b: a timeline drag moves a task and what waits on it, in one batch.
func TestReschedule(t *testing.T) {
	f := setup(t)
	f.grantApp(alice, "user")
	web := f.newProject(owner, "Website relaunch", []string{strconv.FormatUint(alice, 10)}, nil)
	mk := func(title, start, due string) string {
		id := fmt.Sprintf("%d", time.Now().UnixNano())
		f.okOn(alice, "tasks.task.create", tasks.EntityTask, id, map[string]any{"project": web, "title": title})
		f.okOn(alice, "tasks.task.update", tasks.EntityTask, id, map[string]any{"start": start, "due": due})
		return id
	}
	// Monday 7 December 2026: copy, then layout, then launch; the FAQ waits on nothing
	copyT := mk("Copy", "2026-12-07", "2026-12-08")
	layout := mk("Layout", "2026-12-09", "2026-12-10")
	launch := mk("Launch", "2026-12-11", "2026-12-14")
	faq := mk("FAQ", "2026-12-08", "2026-12-08")
	f.okOn(alice, "tasks.task.block", tasks.EntityTask, layout, map[string]any{"by": copyT})
	f.okOn(alice, "tasks.task.block", tasks.EntityTask, launch, map[string]any{"by": layout})
	f.okOn(alice, "tasks.task.update", tasks.EntityTask, launch, map[string]any{"milestone": true})
	dates := func(id string) string {
		r := f.get(tasks.EntityTask, id)
		return fmt.Sprint(r["start"], "..", r["due"])
	}

	// two working days later: Monday to Wednesday; layout and launch follow by two working days
	f.okOn(alice, "tasks.task.reschedule", tasks.EntityTask, copyT, map[string]any{"start": "2026-12-09", "due": "2026-12-10"})
	for id, want := range map[string]string{copyT: "2026-12-09..2026-12-10", layout: "2026-12-11..2026-12-14", launch: "2026-12-15..2026-12-16", faq: "2026-12-08..2026-12-08"} {
		if got := dates(id); got != want {
			t.Errorf("%s: %s, want %s", f.get(tasks.EntityTask, id)["title"], got, want)
		}
	}
	// one batch: the three writes are consecutive in the stream
	var seqs []int
	for _, id := range []string{copyT, layout, launch} {
		n, _ := strconv.Atoi(fmt.Sprint(f.get(tasks.EntityTask, id)["_seq"]))
		seqs = append(seqs, n)
	}
	sort.Ints(seqs)
	if seqs[2]-seqs[0] != 2 {
		t.Errorf("not one batch: sequences %v", seqs)
	}
	if r := f.get(tasks.EntityTask, launch); r["milestone"] != true {
		t.Errorf("milestone: %v", r["milestone"])
	}

	// earlier moves only the task
	f.okOn(alice, "tasks.task.reschedule", tasks.EntityTask, copyT, map[string]any{"start": "2026-12-07", "due": "2026-12-08"})
	if got := dates(layout); got != "2026-12-11..2026-12-14" {
		t.Errorf("an earlier move shifted a dependent: %s", got)
	}
	// alone moves only the task
	f.okOn(alice, "tasks.task.reschedule", tasks.EntityTask, layout, map[string]any{"start": "2026-12-14", "due": "2026-12-15", "alone": true})
	if got := dates(launch); got != "2026-12-15..2026-12-16" {
		t.Errorf("alone shifted a dependent: %s", got)
	}

	// a hard deadline on the launch refuses a move that would push it, naming it
	f.okOn(alice, "tasks.task.setPlanning", tasks.EntityTask, launch, map[string]any{"deadlineKind": "hard"})
	res := f.doAs(user(alice), "tasks.task.reschedule", layout, map[string]any{"start": "2026-12-16", "due": "2026-12-17"})
	if res.Common.ErrorCode != "deadline_conflict" || len(res.Problems) == 0 || !strings.Contains(res.Problems[0].Message, "Launch") {
		t.Errorf("hard deadline: %d %s %+v", res.Common.Code, res.Common.ErrorCode, res.Problems)
	}
	if got := dates(layout); got != "2026-12-14..2026-12-15" {
		t.Errorf("a refused move changed the task: %s", got)
	}
	for _, bad := range []map[string]any{{}, {"start": "next week"}, {"start": "2026-12-20", "due": "2026-12-18"}} {
		if res := f.doAs(user(alice), "tasks.task.reschedule", copyT, bad); res.Common.Code < 300 {
			t.Errorf("%v was taken", bad)
		}
	}
}
