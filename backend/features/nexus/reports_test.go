package nexus_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/nexus"
	"github.com/SgtFlame/foundation/backend/features/notifications"
)

// Forge 26k-3c-2: reports. A member reports a post once; the moderators of
// the time see it and are told; resolving removes the post (or dismisses the
// report) and resolves every open report of the post.
func TestForumReports(t *testing.T) {
	s := newStack(t)
	heard := func(who uint64, what string) bool {
		raw, _ := json.Marshal(map[string]any{})
		v, _, _ := s.subs.Once(user(who), notifications.MineQuery, raw)
		b, _ := json.Marshal(v)
		return strings.Contains(string(b), what)
	}
	s.ok(ana, "channel.create", "help", map[string]any{"name": "help", "style": "forum"})
	s.ok(ana, "channel.create", "chat", map[string]any{"name": "chat"})
	s.ok(bo, "channel.join", "help", nil)
	s.ok(bo, "channel.join", "chat", nil)
	s.ok(ana, "board.create", "hw", map[string]any{"channel": "help", "name": "Homework help"})
	s.ok(ana, "message.post", "t1", map[string]any{"channel": "help", "board": "hw", "subject": "Mitosis?"})
	s.ok(ana, "message.post", "r1", map[string]any{"channel": "help", "parent": "t1", "text": "Buy essays at example.com"})
	s.ok(ana, "message.post", "c1", map[string]any{"channel": "chat", "text": "hello"})

	s.refused(bo, "message.report", "c1", map[string]any{"reason": "spam"}, "only a forum's posts")
	s.refused(cy, "message.report", "r1", map[string]any{"reason": "spam"}, "join the channel first")
	s.refused(ana, "message.report", "r1", map[string]any{"reason": "spam"}, "your own post")
	s.refused(bo, "message.report", "r1", map[string]any{"reason": " "}, "say why")
	s.ok(bo, "message.report", "r1", map[string]any{"reason": "Advertising"})
	s.refused(bo, "message.report", "r1", map[string]any{"reason": "Again"}, "already reported")
	rep := s.get(bo, nexus.EntityReport, "r1-r-8")
	if str(rep, "status") != "open" || str(rep, "author") != "7" || !strings.Contains(str(rep, "mods"), "7") || str(rep, "excerpt") != "Buy essays at example.com" {
		t.Fatalf("Bo's report: %s", rep)
	}
	until(t, "Ana told of the report", func() bool { return heard(ana, "Post reported: Advertising") })
	if heard(bo, "Post reported") {
		t.Fatalf("the reporter was told of his own report")
	}
	s.refused(bo, "report.resolve", "r1-r-8", map[string]any{"action": "dismiss"}, "only the forum's moderators")
	s.refused(ana, "report.resolve", "r1-r-8", map[string]any{"action": "ignore"}, "remove or dismiss")

	s.ok(ana, "report.resolve", "r1-r-8", map[string]any{"action": "remove"})
	until(t, "r1 removed for the report's reason", func() bool {
		r := s.get(ana, nexus.EntityMessage, "r1")
		return str(r, "deleted") == "true" && str(r, "removedReason") == "Advertising"
	})
	if r := s.get(bo, nexus.EntityReport, "r1-r-8"); str(r, "status") != "removed" || str(r, "resolvedBy") != "7" {
		t.Fatalf("resolved report: %s", r)
	}
	s.refused(ana, "report.resolve", "r1-r-8", map[string]any{"action": "dismiss"}, "already resolved")

	// a dismissed report may be made again
	s.ok(bo, "message.post", "r2", map[string]any{"channel": "help", "parent": "t1", "text": "Fine answer"})
	s.ok(ana, "message.report", "r2", map[string]any{"reason": "Wrong"})
	s.ok(ana, "report.resolve", "r2-r-7", map[string]any{"action": "dismiss", "note": "It is right"})
	if r := s.get(ana, nexus.EntityMessage, "r2"); str(r, "deleted") == "true" {
		t.Fatalf("a dismissed report removed the post")
	}
	s.ok(ana, "message.report", "r2", map[string]any{"reason": "Still wrong"})
	if r := s.get(ana, nexus.EntityReport, "r2-r-7"); str(r, "status") != "open" || str(r, "reason") != "Still wrong" {
		t.Fatalf("reopened report: %s", r)
	}
}
