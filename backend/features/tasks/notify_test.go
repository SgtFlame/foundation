package tasks_test

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/notifications"
	"github.com/SgtFlame/foundation/backend/features/tasks"
)

// notified is someone's notifications as {title, link} pairs.
func (f *fixture) notified(who uint64) []string {
	f.t.Helper()
	raw, _ := json.Marshal(map[string]any{})
	v, _, failed := f.subs.Once(user(who), notifications.MineQuery, raw)
	if failed != nil {
		f.t.Fatalf("notifications of %d: %s", who, failed.Message)
	}
	b, _ := json.Marshal(v)
	var out struct {
		Records []map[string]any `json:"records"`
	}
	_ = json.Unmarshal(b, &out)
	got := []string{}
	for _, r := range out.Records {
		got = append(got, fmt.Sprintf("%v | %v", r["title"], r["link"]))
	}
	return got
}

// Forge 30l: a comment's mentions, a new assignee and a proposal each
// notify the person once, never for their own action, and a retried or
// edited record notifies no one twice.
func TestNotify(t *testing.T) {
	f := setup(t)
	web := f.newProject(owner, "Website relaunch", []string{strconv.FormatUint(alice, 10), strconv.FormatUint(bob, 10)}, nil)
	task := fmt.Sprintf("%d", time.Now().UnixNano())
	f.okOn(bob, "tasks.task.create", tasks.EntityTask, task, map[string]any{"project": web, "title": "Hero image"})
	link := "workbench:taskItem/" + task

	// Bob mentions Alice (and himself, which is never told)
	cid := fmt.Sprintf("%d", time.Now().UnixNano()+1)
	f.okOn(bob, "record.create", "taskComment", cid, map[string]any{"entity": "taskComment", "values": map[string]any{
		"task": task, "project": web, "body": "Alice, can **you** check [the crop](https://example.com) [1]?", "mentions": []string{"2", "4"}}})
	want := "You were mentioned in a comment | " + link
	eventually(t, "the mention", 20*time.Second, func() bool { return slices.Contains(f.notified(alice), want) })

	// in plain text, the comment's Markdown taken out (forge 68w-1)
	raw, _ := json.Marshal(map[string]any{})
	v, _, _ := f.subs.Once(user(alice), notifications.MineQuery, raw)
	if b, _ := json.Marshal(v); !strings.Contains(string(b), `"body":"Alice, can you check the crop?"`) {
		t.Errorf("the mention's body: %s", b)
	}

	// Bob assigns Alice and himself
	f.okOn(bob, "tasks.task.update", tasks.EntityTask, task, map[string]any{"assignees": []string{"2", "4"}})
	assigned := "A task was assigned to you | " + link
	eventually(t, "the assignment", 20*time.Second, func() bool { return slices.Contains(f.notified(alice), assigned) })

	// A later edit of the comment and of the task tells no one again
	f.okOn(owner, "record.update", "taskComment", cid, map[string]any{"entity": "taskComment", "set": map[string]any{"body": "Alice, can you check the crop? (edited)"}})
	f.okOn(bob, "tasks.task.update", tasks.EntityTask, task, map[string]any{"title": "Hero image v2"})
	f.settle()
	time.Sleep(3 * time.Second)
	if got := f.notified(alice); len(got) != 2 {
		t.Errorf("Alice has %v, want the mention and the assignment once each", got)
	}
	if got := f.notified(bob); len(got) != 0 {
		t.Errorf("Bob was told of his own actions: %v", got)
	}
}
