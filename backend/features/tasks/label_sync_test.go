package tasks_test

import (
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/tasks"
	"github.com/SgtFlame/foundation/backend/features/tasks/tracker"
	"github.com/SgtFlame/foundation/backend/features/tasks/tracker/trackerfake"
)

// Forge 30h: a board's labels become the project's labels (kept by their
// outside id), a card's labels become its task's, and a change to either
// side's labels reaches the other once.
func TestLabelSync(t *testing.T) {
	f := setup(t)
	conn := f.serveTracker()
	f.mustTracker(conn, trackerfake.ControlRef, "seed", map[string]any{
		"board": map[string]any{"id": "b2", "name": "Labels", "lists": []string{"To do", "Done"}, "labels": []string{"Launch", "Bug", "Docs"}},
		"cards": []map[string]any{{"title": "One"}, {"title": "Two"}, {"title": "Three"}}})
	cardIDs := map[string]string{}
	var b map[string]any
	b = f.mustTracker(conn, tracker.Ref, "card.list", map[string]any{"board": "b2"})
	for _, c := range b["cards"].([]any) {
		m := c.(map[string]any)
		cardIDs[fmt.Sprint(m["title"])] = fmt.Sprint(m["id"])
	}
	if len(cardIDs) != 3 {
		t.Fatalf("cards: %v", b)
	}
	f.mustTracker(conn, trackerfake.ControlRef, "change", map[string]any{"card": cardIDs["One"], "set": map[string]any{"labels": []string{"b2-lb1", "b2-lb2"}}})
	f.mustTracker(conn, trackerfake.ControlRef, "change", map[string]any{"card": cardIDs["Two"], "set": map[string]any{"labels": []string{"b2-lb3"}}})

	pr := f.newProject(owner, "Labelled", nil, nil)
	f.okOn(owner, "record.update", tasks.EntityProject, pr, map[string]any{"entity": tasks.EntityProject, "set": map[string]any{"connection": conn, "board": "b2"}})
	eventually(t, "the import", 30*time.Second, func() bool {
		s, _ := f.get(tasks.EntityProject, pr)["sync"].(map[string]any)
		return s != nil && s["state"] == "ok"
	})

	names := func(task map[string]any) string {
		var out []string
		for _, id := range anyList(task["labels"]) {
			out = append(out, str(f.get("taskLabel", id)["name"]))
		}
		sort.Strings(out)
		return strings.Join(out, ",")
	}
	byTitle := func(title string) map[string]any {
		for _, tk := range f.find(user(owner), tasks.EntityTask, map[string]any{"project": pr}) {
			if tk["title"] == title {
				return tk
			}
		}
		t.Fatalf("no task %q", title)
		return nil
	}

	// The board's labels became the project's, each holding its outside id
	got := map[string]string{}
	for _, l := range f.find(user(owner), "taskLabel", map[string]any{"project": pr}) {
		got[str(l["name"])] = str(l["outsideId"])
	}
	if len(got) != 3 || got["Launch"] != "b2-lb1" || got["Bug"] != "b2-lb2" || got["Docs"] != "b2-lb3" {
		t.Errorf("labels: %v", got)
	}
	if n := names(byTitle("One")); n != "Bug,Launch" {
		t.Errorf("One has %q", n)
	}
	if n := names(byTitle("Two")); n != "Docs" {
		t.Errorf("Two has %q", n)
	}
	if n := names(byTitle("Three")); n != "" {
		t.Errorf("Three has %q", n)
	}

	// A label added to a card outside reaches its task, and is not pushed back
	f.mustTracker(conn, trackerfake.ControlRef, "change", map[string]any{"card": cardIDs["Three"], "set": map[string]any{"labels": []string{"b2-lb2"}}})
	eventually(t, "the outside label", 20*time.Second, func() bool { return names(byTitle("Three")) == "Bug" })
	v := fmt.Sprint(f.mustTracker(conn, tracker.Ref, "card.get", map[string]any{"id": cardIDs["Three"]})["version"])
	time.Sleep(time.Second)
	if c := f.mustTracker(conn, tracker.Ref, "card.get", map[string]any{"id": cardIDs["Three"]}); fmt.Sprint(c["version"]) != v {
		t.Errorf("the pulled labels were pushed back: %v, was %v", c["version"], v)
	}

	// A label given to a task here reaches its card
	var docs string
	for _, l := range f.find(user(owner), "taskLabel", map[string]any{"project": pr}) {
		if l["name"] == "Docs" {
			docs = fmt.Sprint(l["_id"])
		}
	}
	one := fmt.Sprint(byTitle("One")["_id"])
	f.okOn(owner, "record.update", tasks.EntityTask, one, map[string]any{"entity": tasks.EntityTask, "set": map[string]any{"labels": []string{docs}}})
	eventually(t, "our label on the card", 20*time.Second, func() bool {
		c := f.mustTracker(conn, tracker.Ref, "card.get", map[string]any{"id": cardIDs["One"]})
		ls := anyList(c["labels"])
		return len(ls) == 1 && ls[0] == "b2-lb3"
	})
}

func anyList(v any) []string {
	var out []string
	if l, ok := v.([]any); ok {
		for _, x := range l {
			out = append(out, fmt.Sprint(x))
		}
	}
	return out
}
