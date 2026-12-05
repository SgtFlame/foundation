package nexus_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/nexus"
	"github.com/SgtFlame/foundation/backend/features/notifications"
)

// Forge 26k-3b: reading and watching a forum. A member's read mark on a topic
// only moves forward and is theirs alone; a board's mark is when it was seen;
// watching a forum, a board or a topic tells the watcher of new topics and
// replies there, once each; 👍 counts as helpful.
func TestForumReadingWatching(t *testing.T) {
	s := newStack(t)
	told := func(who uint64, what string) bool {
		raw, _ := json.Marshal(map[string]any{})
		v, _, _ := s.subs.Once(user(who), notifications.MineQuery, raw)
		b, _ := json.Marshal(v)
		return strings.Count(string(b), what) == 1
	}
	heard := func(who uint64, what string) bool {
		raw, _ := json.Marshal(map[string]any{})
		v, _, _ := s.subs.Once(user(who), notifications.MineQuery, raw)
		b, _ := json.Marshal(v)
		return strings.Contains(string(b), what)
	}
	s.ok(ana, "channel.create", "help", map[string]any{"name": "help", "style": "forum"})
	s.ok(ana, "channel.create", "chat", map[string]any{"name": "chat"})
	s.ok(bo, "channel.join", "help", nil)
	s.ok(cy, "channel.join", "help", nil)
	s.ok(ana, "board.create", "hw", map[string]any{"channel": "help", "name": "Homework help"})

	s.refused(cy, "forum.watch", "chat", map[string]any{}, "only a forum")
	s.refused(cy, "forum.watch", "help", map[string]any{"board": "nope"}, "no such board")
	s.ok(cy, "forum.watch", "help", map[string]any{"board": "hw"})
	s.ok(cy, "forum.watch", "help", map[string]any{"board": "hw"}) // again: nothing new
	if w := s.find(cy, nexus.EntityWatch, map[string]any{"channel": "help"}); len(w) != 1 || str(w[0], "kind") != "board" {
		t.Fatalf("Cy's watches: %v", w)
	}

	s.ok(ana, "message.post", "t1", map[string]any{"channel": "help", "board": "hw", "subject": "Mitosis or meiosis?"})
	until(t, "Cy told of the new topic", func() bool { return told(cy, "New topic on Homework help: Mitosis or meiosis?") })

	s.refused(bo, "forum.markRead", "help", map[string]any{}, "name a topic or a board")
	s.refused(bo, "forum.markRead", "help", map[string]any{"topic": "nope"}, "no such topic")
	s.ok(bo, "forum.markRead", "help", map[string]any{"topic": "t1"})
	s.ok(bo, "forum.watch", "help", map[string]any{"topic": "t1"})

	s.ok(ana, "message.post", "r1", map[string]any{"channel": "help", "parent": "t1", "text": "Meiosis halves them."})
	until(t, "Bo and Cy told of the reply", func() bool {
		return told(bo, "New reply to Mitosis or meiosis?") && told(cy, "New reply to Mitosis or meiosis?")
	})

	s.ok(bo, "forum.markRead", "help", map[string]any{"topic": "t1", "number": 1})
	s.ok(bo, "forum.markRead", "help", map[string]any{"topic": "t1", "number": 0}) // never back
	if r := s.get(bo, nexus.EntityTopicRead, "t1-8"); str(r, "read") != "1" || str(r, "kind") != "topic" || str(r, "board") != "hw" {
		t.Fatalf("Bo's read mark: %s", r)
	}
	if r := s.get(cy, nexus.EntityTopicRead, "t1-8"); r != nil {
		t.Fatalf("Cy sees Bo's read mark: %s", r)
	}
	s.ok(bo, "forum.markRead", "help", map[string]any{"board": "hw"})
	if r := s.get(bo, nexus.EntityTopicRead, "hw-8"); str(r, "kind") != "board" || str(r, "at") == "<nil>" {
		t.Fatalf("Bo's board mark: %s", r)
	}

	// 👍 is helpful
	s.ok(bo, "reaction.toggle", "r1", map[string]any{"emoji": "👍"})
	s.ok(cy, "reaction.toggle", "r1", map[string]any{"emoji": "👍"})
	until(t, "r1 helpful to two", func() bool { return str(s.get(ana, nexus.EntityMessage, "r1"), "helpful") == "2" })
	s.ok(bo, "reaction.toggle", "r1", map[string]any{"emoji": "👍"})
	until(t, "r1 helpful to one", func() bool { return str(s.get(ana, nexus.EntityMessage, "r1"), "helpful") == "1" })

	// Cy stops watching: the next topic tells her nothing
	s.ok(cy, "forum.watch", "help", map[string]any{"board": "hw", "on": false})
	if w := s.find(cy, nexus.EntityWatch, map[string]any{"channel": "help"}); len(w) != 0 {
		t.Fatalf("Cy still watches: %v", w)
	}
	s.ok(ana, "message.post", "t2", map[string]any{"channel": "help", "board": "hw", "subject": "Exam dates"})
	s.ok(bo, "forum.watch", "help", map[string]any{})
	s.ok(ana, "message.post", "t3", map[string]any{"channel": "help", "board": "hw", "subject": "Lab safety"})
	if w := s.find(bo, nexus.EntityWatch, map[string]any{"channel": "help"}); len(w) != 2 {
		t.Fatalf("Bo's watches: %v", w)
	}
	until(t, "Bo, watching the forum, told of t3", func() bool { return told(bo, "New topic on Homework help: Lab safety") })
	time.Sleep(200 * time.Millisecond)
	if heard(cy, "Exam dates") || heard(cy, "Lab safety") {
		t.Fatal("Cy was told after she stopped watching")
	}
}
