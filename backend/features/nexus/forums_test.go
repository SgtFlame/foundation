package nexus_test

import (
	"testing"

	"github.com/SgtFlame/foundation/backend/features/nexus"
)

// Forge 26k-3a: forum boards and topics. Moderators make boards; a topic
// needs a subject and a board of its forum and keeps only the forum's tags;
// replies are numbered and may quote a post of their topic; sticky and locked
// are a moderator's, solved the author's too; a locked topic or board takes
// posts only from moderators; the board counts its topics and posts.
func TestForums(t *testing.T) {
	s := newStack(t)
	s.ok(ana, "channel.create", "help", map[string]any{"name": "help", "style": "forum", "tags": []any{"homework", "exams", " "}})
	s.ok(bo, "channel.join", "help", nil)
	if c := s.get(ana, nexus.EntityChannel, "help"); str(c, "tags") != "[homework exams]" {
		t.Fatalf("the forum's tags: %s", c)
	}

	s.refused(bo, "board.create", "b0", map[string]any{"channel": "help", "name": "Mine"}, "make boards")
	s.ok(ana, "board.create", "hw", map[string]any{"channel": "help", "name": "Homework help", "description": "One question a topic"})
	s.ok(ana, "board.create", "hw-bio", map[string]any{"channel": "help", "name": "Biology", "parent": "hw"})
	s.ok(ana, "board.create", "news", map[string]any{"channel": "help", "name": "News"})
	s.ok(ana, "board.update", "news", map[string]any{"locked": true})
	s.refused(ana, "board.create", "x", map[string]any{"channel": "help", "name": "Lost", "parent": "nope"}, "parent board")

	s.refused(bo, "message.post", "t0", map[string]any{"channel": "help", "subject": "No board"}, "choose a board")
	s.refused(bo, "message.post", "t0", map[string]any{"channel": "help", "board": "hw", "text": "no subject"}, "needs a subject")
	s.refused(bo, "message.post", "t0", map[string]any{"channel": "help", "board": "news", "subject": "Hello"}, "board is locked")
	s.ok(bo, "message.post", "t1", map[string]any{"channel": "help", "board": "hw", "subject": "Mitosis vs meiosis?", "tags": []any{"homework", "gossip"}})
	if m := s.get(ana, nexus.EntityMessage, "t1"); str(m, "board") != "hw" || str(m, "tags") != "[homework]" || str(m, "text") != "Mitosis vs meiosis?" {
		t.Fatalf("t1: %s", m)
	}

	until(t, "t1 starts with no replies", func() bool { return str(s.get(ana, nexus.EntityMessage, "t1"), "replies") == "0" })
	s.ok(ana, "message.post", "r1", map[string]any{"channel": "help", "parent": "t1", "text": "Meiosis halves the chromosomes."})
	until(t, "r1 numbered", func() bool { return str(s.get(ana, nexus.EntityMessage, "r1"), "number") == "1" })
	s.ok(bo, "message.post", "r2", map[string]any{"channel": "help", "parent": "t1", "text": "Thanks!", "quote": "r1"})
	s.refused(bo, "message.post", "r3", map[string]any{"channel": "help", "parent": "t1", "text": "x", "quote": "elsewhere"}, "quotes only a post")
	until(t, "replies numbered", func() bool {
		return str(s.get(ana, nexus.EntityMessage, "r1"), "number") == "1" && str(s.get(ana, nexus.EntityMessage, "r2"), "number") == "2"
	})
	if q := s.get(ana, nexus.EntityMessage, "r2"); str(q, "quote") != "map[author:7 authorName: id:r1 number:1 text:Meiosis halves the chromosomes.]" {
		t.Fatalf("r2's quote: %s", q)
	}
	until(t, "the board counts", func() bool {
		b := s.get(ana, nexus.EntityBoard, "hw")
		return str(b, "topics") == "1" && str(b, "posts") == "3" && str(b, "lastTopic") == "t1"
	})

	// Flags: sticky and locked are a moderator's; solved the author's too
	s.refused(bo, "topic.setFlags", "t1", map[string]any{"sticky": true}, "only moderators")
	s.refused(bo, "topic.setFlags", "t1", map[string]any{"answer": "t1"}, "must be a reply")
	s.ok(bo, "topic.setFlags", "t1", map[string]any{"answer": "r1"})
	until(t, "t1 solved", func() bool {
		m := s.get(ana, nexus.EntityMessage, "t1")
		return str(m, "solved") == "true" && str(m, "answer") == "r1"
	})
	s.ok(ana, "topic.setFlags", "t1", map[string]any{"sticky": true, "locked": true})
	until(t, "t1 locked", func() bool { return str(s.get(ana, nexus.EntityMessage, "t1"), "locked") == "true" })
	s.refused(bo, "message.post", "r4", map[string]any{"channel": "help", "parent": "t1", "text": "One more"}, "topic is locked")
	s.ok(ana, "message.post", "r5", map[string]any{"channel": "help", "parent": "t1", "text": "Closing this one."})
	s.ok(ana, "message.post", "n1", map[string]any{"channel": "help", "board": "news", "subject": "Exams moved"})
}
