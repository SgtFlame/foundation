package tasks_test

import (
	"fmt"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/tasks"
)

// dues are a project's task due dates, in order, of those with a title.
func (f *fixture) dues(project, title string) []string {
	out := []string{}
	for _, t := range f.find(user(owner), tasks.EntityTask, map[string]any{"project": project}) {
		if t["title"] == title {
			out = append(out, fmt.Sprint(t["due"]))
		}
	}
	slices.Sort(out)
	return out
}

// Forge 30k: completing a repeating task makes its next occurrence once,
// from its rule.
func TestRecurrence(t *testing.T) {
	f := setup(t)
	web := f.newProject(owner, "Website relaunch", []string{strconv.FormatUint(alice, 10)}, nil)
	mk := func(title, due, rule string) string {
		id := fmt.Sprintf("%d", time.Now().UnixNano())
		f.okOn(alice, "tasks.task.create", tasks.EntityTask, id, map[string]any{"project": web, "title": title, "due": due, "start": due, "recurrence": rule})
		return id
	}
	done := func(id string) { f.okOn(alice, "tasks.task.complete", tasks.EntityTask, id, map[string]any{}) }

	weekly := mk("Water the plants", "2026-11-27", "FREQ=WEEKLY;BYDAY=FR")
	done(weekly)
	eventually(t, "next week's task", 30*time.Second, func() bool {
		return slices.Equal(f.dues(web, "Water the plants"), []string{"2026-11-27", "2026-12-04"})
	})
	// completing the same task again (a second job for it) makes no second one
	f.okOn(alice, "tasks.task.move", tasks.EntityTask, weekly, map[string]any{"status": f.statuses(web)["To do"]})
	done(weekly)
	time.Sleep(3 * time.Second)
	if got := f.dues(web, "Water the plants"); len(got) != 2 {
		t.Errorf("after completing twice: %v", got)
	}
	var next map[string]any
	for _, x := range f.find(user(owner), tasks.EntityTask, map[string]any{"project": web}) {
		if x["due"] == "2026-12-04" {
			next = x
		}
	}
	if next == nil || next["recurrence"] != "FREQ=WEEKLY;BYDAY=FR" || next["series"] != weekly || next["start"] != "2026-12-04" || next["state"] != "active" {
		t.Errorf("the next task: %v", next)
	}

	// a monthly rule on the 31st skips February and goes on to March
	monthly := mk("Close the books", "2026-01-31", "FREQ=MONTHLY;BYMONTHDAY=31")
	done(monthly)
	eventually(t, "the next close", 30*time.Second, func() bool {
		return slices.Equal(f.dues(web, "Close the books"), []string{"2026-01-31", "2026-03-31"})
	})

	// COUNT runs down: a rule of two makes one more, and that one makes none
	counted := mk("Two reminders", "2026-12-01", "FREQ=DAILY;COUNT=2")
	done(counted)
	eventually(t, "the second reminder", 30*time.Second, func() bool {
		return slices.Equal(f.dues(web, "Two reminders"), []string{"2026-12-01", "2026-12-02"})
	})
	for _, x := range f.find(user(owner), tasks.EntityTask, map[string]any{"project": web}) {
		if x["title"] == "Two reminders" && x["due"] == "2026-12-02" {
			done(fmt.Sprint(x["_id"]))
		}
	}
	time.Sleep(3 * time.Second)
	if got := f.dues(web, "Two reminders"); len(got) != 2 {
		t.Errorf("the count did not end the series: %v", got)
	}
}
