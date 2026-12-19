package nexus_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/nexus"
	"gorm.io/gorm"
)

// lessonOrder is a lessons query's lessons as section:lesson, in order.
func lessonOrder(v map[string]any) string {
	var out []string
	secs, _ := v["sections"].([]any)
	for _, s := range secs {
		sec := s.(map[string]any)
		ls, _ := sec["lessons"].([]any)
		for _, l := range ls {
			out = append(out, fmt.Sprint(sec["id"], ":", l.(map[string]any)["id"]))
		}
	}
	return strings.Join(out, " ")
}

// lessonIn finds one lesson in a lessons query's answer.
func lessonIn(v map[string]any, id string) map[string]any {
	secs, _ := v["sections"].([]any)
	for _, s := range secs {
		ls, _ := s.(map[string]any)["lessons"].([]any)
		for _, l := range ls {
			if m := l.(map[string]any); m["id"] == id {
				return m
			}
		}
	}
	return nil
}

// Forge 170j-2: a lessons channel. Its space's owner and moderators add
// sections and lessons (posts, drafts until published), move and edit
// them; readers, a viewer and a guest among them, read only published
// lessons, reply in their threads, and mark them done for themselves
// alone; leads see how many finished a lesson, never who.
func TestLessons(t *testing.T) {
	const gil = uint64(31) // a guest of tenant 1
	authz.SetGuests(func(_ context.Context, _ *gorm.DB, tenant, user uint64) (bool, error) {
		return tenant == 1 && user == gil, nil
	})
	t.Cleanup(func() { authz.SetGuests(nil) })
	s := newStack(t)
	s.ok(ana, "space.create", "learn", map[string]any{"name": "Learn Axiom"})
	s.ok(ana, "space.addMember", "learn", map[string]any{"user": fmt.Sprint(bo), "role": "writer"})
	s.ok(ana, "space.addMember", "learn", map[string]any{"user": fmt.Sprint(cy), "role": "viewer"})
	s.ok(ana, "space.addMember", "learn", map[string]any{"user": fmt.Sprint(gil), "role": "writer"})
	s.ok(ana, "channel.create", "les", map[string]any{"name": "lessons", "style": "lessons", "space": "learn"})
	s.ok(ana, "channel.create", "talk", map[string]any{"name": "talk", "space": "learn"})
	s.ok(bo, "channel.join", "les", nil)

	// Sections: only leads, only in a lessons channel
	s.refused(bo, "lessonSection.add", "s1", map[string]any{"channel": "les", "title": "Start"}, "only the channel's owner")
	s.refused(ana, "lessonSection.add", "s1", map[string]any{"channel": "talk", "title": "Start"}, "not a lessons channel")
	s.ok(ana, "lessonSection.add", "s1", map[string]any{"channel": "les", "title": "Getting started"})
	s.ok(ana, "lessonSection.add", "s2", map[string]any{"channel": "les", "title": "Spaces"})
	s.ok(ana, "lessonSection.update", "s2", map[string]any{"title": "Spaces and channels"})

	// Lessons are drafts until published
	s.refused(bo, "lesson.add", "l1", map[string]any{"channel": "les", "section": "s1", "title": "Mine"}, "only the channel's owner")
	s.refused(ana, "lesson.add", "l1", map[string]any{"channel": "les", "section": "s1", "title": "x", "kind": "video"}, "text or guided")
	s.ok(ana, "lesson.add", "l1", map[string]any{"channel": "les", "section": "s1", "title": "Create a lesson", "body": doc("Press New lesson."), "minutes": 5})
	s.refused(ana, "lesson.add", "l2", map[string]any{"channel": "les", "section": "s1", "title": "Publish a lesson", "kind": "guided"}, "names its guide")
	s.refused(ana, "lesson.add", "l2", map[string]any{"channel": "les", "section": "s1", "title": "Publish a lesson", "kind": "guided", "guide": "a b"}, "letters, digits")
	s.ok(ana, "lesson.add", "l2", map[string]any{"channel": "les", "section": "s1", "title": "Publish a lesson", "kind": "guided", "guide": "publish-a-lesson"})
	s.ok(ana, "lesson.add", "l3", map[string]any{"channel": "les", "section": "s2", "title": "Make a space"})
	if v := s.query(ana, "lessons", map[string]any{"channel": "les"}); v["lead"] != true || lessonOrder(v) != "s1:l1 s1:l2 s2:l3" || v["total"] != float64(0) {
		t.Fatalf("ana's lessons: %v", v)
	}
	if l := s.get(ana, nexus.EntityMessage, "l1"); str(l, "draft") != "true" || str(l, "lessonKind") != "text" || str(l, "lessonSpace") != "learn" || str(l, "bodyText") != "Press New lesson." {
		t.Fatalf("l1: %v", l)
	}
	if s.get(bo, nexus.EntityMessage, "l1") != nil {
		t.Fatal("Bo reads a draft")
	}
	if v := s.query(bo, "lessons", map[string]any{"channel": "les"}); v["lead"] != false || lessonOrder(v) != "" {
		t.Fatalf("Bo's lessons before publishing: %v", v)
	}
	s.refused(bo, "lesson.done", "l1", nil, "there is no lesson")
	s.refused(bo, "lesson.publish", "l1", nil, "only the channel's owner")
	s.ok(ana, "lesson.publish", "l1", nil)
	s.ok(ana, "lesson.publish", "l2", nil)
	v := s.query(bo, "lessons", map[string]any{"channel": "les"})
	if lessonOrder(v) != "s1:l1 s1:l2" || v["total"] != float64(2) || v["next"] != "l1" || lessonIn(v, "l1")["doneCount"] != nil || lessonIn(v, "l2")["guide"] != "publish-a-lesson" {
		t.Fatalf("Bo's lessons: %v", v)
	}

	// A lesson's thread; no other top-level messages
	s.refused(bo, "message.post", "m1", map[string]any{"channel": "les", "subject": "Hi", "text": "Hi"}, "takes lessons only through nexus.lesson.add")
	s.ok(bo, "message.post", "r1", map[string]any{"channel": "les", "parent": "l1", "text": "Where is New lesson?"})

	// Done marks are each reader's own; leads see the count
	s.ok(bo, "lesson.done", "l1", nil)
	s.ok(cy, "lesson.done", "l1", nil)
	s.ok(cy, "lesson.done", "l1", nil) // again: still one mark
	if s.get(bo, nexus.EntityLessonDone, fmt.Sprintf("l1-%d", cy)) != nil {
		t.Fatal("Bo reads Cy's mark")
	}
	if v := s.query(bo, "lessons", map[string]any{"channel": "les"}); v["done"] != float64(1) || v["next"] != "l2" || lessonIn(v, "l1")["done"] != true {
		t.Fatalf("Bo's progress: %v", v)
	}
	until(t, "two done", func() bool {
		l := lessonIn(s.query(ana, "lessons", map[string]any{"channel": "les"}), "l1")
		return l != nil && l["doneCount"] == float64(2) && l["done"] == false
	})
	s.ok(cy, "lesson.done", "l1", map[string]any{"done": false})
	until(t, "one done", func() bool {
		return lessonIn(s.query(ana, "lessons", map[string]any{"channel": "les"}), "l1")["doneCount"] == float64(1)
	})

	// Leads move lessons, within and between sections, and sections
	s.refused(bo, "lesson.move", "l2", map[string]any{"before": "l1"}, "only the channel's owner")
	s.refused(ana, "lesson.move", "l2", map[string]any{"before": "l3"}, "no lesson l3 in that section")
	s.ok(ana, "lesson.move", "l2", map[string]any{"before": "l1"})
	s.ok(ana, "lesson.move", "l3", map[string]any{"section": "s1"})
	if v := s.query(ana, "lessons", map[string]any{"channel": "les"}); lessonOrder(v) != "s1:l2 s1:l1 s1:l3" {
		t.Fatalf("after the moves: %v", lessonOrder(v))
	}
	s.ok(ana, "lessonSection.move", "s2", map[string]any{"before": "s1"})
	s.ok(ana, "lesson.move", "l3", map[string]any{"section": "s2"})
	if v := s.query(ana, "lessons", map[string]any{"channel": "les"}); lessonOrder(v) != "s2:l3 s1:l2 s1:l1" {
		t.Fatalf("after moving s2 up: %v", lessonOrder(v))
	}
	s.refused(ana, "lessonSection.remove", "s1", nil, "move or remove its 2 lessons first")
	s.ok(ana, "lessonSection.add", "s3", map[string]any{"channel": "les", "title": "Later"})
	s.ok(ana, "lesson.add", "l4", map[string]any{"channel": "les", "section": "s3", "title": "Soon"})
	s.refused(bo, "lesson.remove", "l4", nil, "only the channel's owner")
	s.ok(ana, "lesson.remove", "l4", nil)
	s.ok(ana, "lessonSection.remove", "s3", nil)

	// A space moderator edits a lesson someone else wrote, keeping its version
	s.refused(bo, "lesson.update", "l1", map[string]any{"title": "Mine"}, "its author")
	s.ok(ana, "space.setRole", "learn", map[string]any{"user": fmt.Sprint(bo), "role": "moderator"})
	until(t, "Bo moderates", func() bool { return authz.HasRole(t.Context(), user(bo).Principal, "spaceModerator", "learn") })
	s.ok(bo, "lesson.update", "l1", map[string]any{"title": "Create your first lesson", "minutes": 7})
	if l := s.get(cy, nexus.EntityMessage, "l1"); str(l, "subject") != "Create your first lesson" || str(l, "lessonMinutes") != "7" || str(l, "versions") != "1" {
		t.Fatalf("l1 after Bo's edit: %v", l)
	}
	if pv := s.get(ana, nexus.EntityPostVersion, "l1-v1"); str(pv, "subject") != "Create a lesson" {
		t.Fatalf("l1's first version: %v", pv)
	}
	if v := s.query(bo, "lessons", map[string]any{"channel": "les"}); v["lead"] != true || lessonOrder(v) != "s2:l3 s1:l2 s1:l1" {
		t.Fatalf("Bo as a moderator: %v", v)
	}

	// A guest reads published lessons and marks them done
	guest := user(gil).Principal
	guest.Guest = true
	until(t, "Gil's channel role", func() bool { return authz.HasRole(t.Context(), guest, "channelGuest", "les") })
	asGuest := func(command, target string) bus.Result {
		return s.bus.Execute(bus.Request{ServiceArgs: features.ServiceArgs{Ctx: context.Background(), Principal: guest},
			ID: fmt.Sprintf("c%d", s.n.Add(1)), Type: "nexus." + command, Target: target, Args: json.RawMessage(`{}`)})
	}
	if res := asGuest("lesson.done", "l2"); res.Common.Code >= 300 {
		t.Fatalf("Gil marking l2 done: %s %+v", res.Common.Message, res.Problems)
	}
	// and keeps a lessons channel read (forge 170j-3: the guest client's unread count)
	if res := s.bus.Execute(bus.Request{ServiceArgs: features.ServiceArgs{Ctx: context.Background(), Principal: guest},
		ID: fmt.Sprintf("c%d", s.n.Add(1)), Type: "nexus.channel.markRead", Target: "les", Args: json.RawMessage(`{"count": 2}`)}); res.Common.Code >= 300 {
		t.Fatalf("Gil marking the channel read: %s %+v", res.Common.Message, res.Problems)
	}
	if res := asGuest("lesson.publish", "l3"); res.Common.Code < 300 {
		t.Fatal("Gil published a lesson")
	}
	raw, _ := json.Marshal(map[string]any{"channel": "les"})
	gv, _, fail := s.subs.Once(features.ServiceArgs{Ctx: context.Background(), Principal: guest}, "nexus.lessons", raw)
	if fail != nil {
		t.Fatalf("Gil's lessons: %s", fail.Message)
	}
	b, _ := json.Marshal(gv)
	var g map[string]any
	_ = json.Unmarshal(b, &g)
	if lessonOrder(g) != "s1:l2 s1:l1" || g["done"] != float64(1) || g["next"] != "l1" {
		t.Fatalf("Gil's lessons: %v", g)
	}
}
