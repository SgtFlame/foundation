package nexus_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/nexus"
	"github.com/SgtFlame/foundation/backend/features/notifications"
)

// Forge 26k-3c: moderating a forum. Only moderators (the channel's, the
// space's and a board's own) move, merge, split, remove and note; each action
// is applied by the app in one batch, so merging then splitting leaves every
// post in exactly one topic, numbered in the order written, and the boards'
// counts, watches and notes follow.
func TestForumModeration(t *testing.T) {
	s := newStack(t)
	post := func(as uint64, id string, args map[string]any) {
		s.ok(as, "message.post", id, args)
		time.Sleep(5 * time.Millisecond) // distinct createdAt, so the order is the order written
	}
	topicOf := func(id string) string {
		r := s.get(ana, nexus.EntityMessage, id)
		return fmt.Sprintf("%s#%s", str(r, "parent"), str(r, "number"))
	}
	board := func(id string) string {
		r := s.get(ana, nexus.EntityBoard, id)
		return str(r, "topics") + "/" + str(r, "posts")
	}
	notes := func(id string) string {
		var ns []map[string]any
		_ = json.Unmarshal(s.get(ana, nexus.EntityMessage, id)["modNotes"], &ns)
		var acts []string
		for _, n := range ns {
			acts = append(acts, fmt.Sprint(n["action"]))
		}
		return strings.Join(acts, ",")
	}

	s.ok(ana, "channel.create", "help", map[string]any{"name": "help", "style": "forum"})
	s.ok(bo, "channel.join", "help", nil)
	s.ok(cy, "channel.join", "help", nil)
	s.ok(ana, "board.create", "hw", map[string]any{"channel": "help", "name": "Homework help"})
	s.ok(ana, "board.create", "ex", map[string]any{"channel": "help", "name": "Exam prep"})
	post(bo, "t1", map[string]any{"channel": "help", "board": "hw", "subject": "Cell division"})
	post(cy, "r1", map[string]any{"channel": "help", "parent": "t1", "text": "Which kind?"})
	post(bo, "r2", map[string]any{"channel": "help", "parent": "t1", "text": "Both."})
	post(bo, "t2", map[string]any{"channel": "help", "board": "hw", "subject": "Mitosis vs meiosis"})
	post(cy, "r3", map[string]any{"channel": "help", "parent": "t2", "text": "Meiosis halves them."})
	until(t, "hw counted", func() bool { return board("hw") == "2/5" })
	s.ok(cy, "forum.watch", "help", map[string]any{"topic": "t1"})
	s.ok(bo, "forum.watch", "help", map[string]any{"topic": "t2"})
	s.ok(bo, "forum.markRead", "help", map[string]any{"topic": "t2", "number": 1})

	// Who moderates
	s.refused(cy, "topic.move", "t1", map[string]any{"board": "ex"}, "only moderators move topics")
	s.refused(bo, "board.update", "hw", map[string]any{"moderators": []string{"8"}}, "only the channel's owner")
	s.ok(ana, "board.update", "hw", map[string]any{"moderators": []string{"9"}})
	s.refused(cy, "board.update", "hw", map[string]any{"moderators": []string{"8", "9"}}, "name a board's moderators")
	s.ok(cy, "board.update", "hw", map[string]any{"description": "Ask here"})
	s.refused(cy, "topic.move", "t1", map[string]any{"board": "hw"}, "already on that board")
	s.refused(cy, "topic.move", "t1", map[string]any{"board": "nope"}, "a board of this forum")

	// Move: a board's moderator moves t1 to Exam prep; the counts follow
	s.ok(cy, "topic.move", "t1", map[string]any{"board": "ex"})
	until(t, "t1 moved", func() bool {
		return str(s.get(ana, nexus.EntityMessage, "t1"), "board") == "ex" && board("hw") == "1/2" && board("ex") == "1/3"
	})
	s.refused(cy, "topic.note", "t1", map[string]any{"text": "x"}, "only moderators") // t1 is no longer on her board

	// Merge t2 into t1: every post one topic, numbered in the order written
	s.refused(ana, "topic.merge", "t2", map[string]any{"into": "t2"}, "into itself")
	s.refused(ana, "topic.merge", "t2", map[string]any{"into": "r1"}, "another topic of this forum")
	s.ok(ana, "topic.merge", "t2", map[string]any{"into": "t1"})
	until(t, "t2 merged into t1", func() bool {
		return topicOf("r1") == "t1#1" && topicOf("r2") == "t1#2" && topicOf("t2") == "t1#3" && topicOf("r3") == "t1#4" &&
			str(s.get(ana, nexus.EntityMessage, "t1"), "replies") == "4" && board("hw") == "0/0" && board("ex") == "1/5"
	})
	if s.get(bo, nexus.EntityWatch, "t1-8") == nil || s.get(bo, nexus.EntityWatch, "t2-8") != nil || s.get(bo, nexus.EntityTopicRead, "t2-8") != nil {
		t.Fatalf("Bo's watch and read mark did not follow the merge")
	}

	// Split t2 and r3 back off onto Homework help
	s.refused(ana, "topic.split", "t1", map[string]any{"posts": []string{"t1"}, "subject": "x"}, "only replies of this topic")
	s.refused(ana, "topic.split", "t1", map[string]any{"posts": []string{"r3"}, "subject": " "}, "give the new topic a subject")
	s.ok(ana, "topic.split", "t1", map[string]any{"posts": []string{"r3", "t2"}, "subject": "Mitosis vs meiosis", "board": "hw"})
	until(t, "t2 split off", func() bool {
		t2 := s.get(ana, nexus.EntityMessage, "t2")
		return str(t2, "parent") == "" && str(t2, "board") == "hw" && str(t2, "replies") == "1" && topicOf("r3") == "t2#1" &&
			topicOf("r1") == "t1#1" && topicOf("r2") == "t1#2" && str(s.get(ana, nexus.EntityMessage, "t1"), "replies") == "2" &&
			board("hw") == "1/2" && board("ex") == "1/3"
	})

	// Remove with a reason: blanked, the reason kept, its author told
	s.refused(ana, "message.remove", "r1", map[string]any{"reason": " "}, "give a reason")
	s.refused(bo, "message.remove", "r1", map[string]any{"reason": "no"}, "only moderators")
	s.ok(ana, "message.remove", "r1", map[string]any{"reason": "Off topic"})
	until(t, "r1 removed", func() bool {
		r := s.get(ana, nexus.EntityMessage, "r1")
		return str(r, "deleted") == "true" && str(r, "text") == "" && str(r, "removedReason") == "Off topic" && str(r, "removedBy") == "7"
	})
	until(t, "Cy told why", func() bool {
		raw, _ := json.Marshal(map[string]any{})
		v, _, _ := s.subs.Once(user(cy), notifications.MineQuery, raw)
		b, _ := json.Marshal(v)
		return strings.Contains(string(b), "A moderator removed your post") && strings.Contains(string(b), "Reason: Off topic")
	})
	s.ok(ana, "topic.note", "t1", map[string]any{"text": "Keep it civil"})
	until(t, "t1's notes", func() bool { return notes("t1") == "move,merge,split,remove,note" })
	if notes("t2") != "split" {
		t.Fatalf("t2's notes: %s", notes("t2"))
	}

	// Only the app applies an action
	acts := s.find(ana, nexus.EntityModAction, map[string]any{"channel": "help"})
	if len(acts) != 5 {
		t.Fatalf("actions: %d", len(acts))
	}
	for _, a := range acts {
		if str(a, "applied") != "true" {
			t.Fatalf("not applied: %s", a)
		}
	}
	s.refused(ana, "mod.apply", str(acts[0], "_id"), map[string]any{}, "")
}
