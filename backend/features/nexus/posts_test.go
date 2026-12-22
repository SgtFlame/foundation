package nexus_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/nexus"
	"github.com/SgtFlame/foundation/backend/features/notifications"
)

func doc(text string) map[string]any {
	return map[string]any{"type": "doc", "content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": text}}}}}
}

// Forge 26k-2: posts. A post needs a subject and a reply none; a reply moves
// its post up the list (activityAt); editing keeps the post as it was; the
// post's author hears of a reply.
func TestPosts(t *testing.T) {
	s := newStack(t)
	s.ok(ana, "channel.create", "news", map[string]any{"name": "news", "style": "posts"})
	s.ok(bo, "channel.join", "news", nil)

	s.refused(ana, "message.post", "p0", map[string]any{"channel": "news", "text": "no subject"}, "needs a subject")
	s.ok(ana, "message.post", "p1", map[string]any{"channel": "news", "subject": "Spring catalogue", "body": doc("The cover shots are in.")})
	s.ok(bo, "message.post", "p2", map[string]any{"channel": "news", "subject": "Printer deadline", "body": doc("Thursday.")})
	p1 := s.get(ana, nexus.EntityMessage, "p1")
	if str(p1, "subject") != "Spring catalogue" || str(p1, "text") != "Spring catalogue" || str(p1, "bodyText") != "The cover shots are in." {
		t.Fatalf("p1: %s", p1)
	}
	until(t, "both posts have an activity time", func() bool {
		return str(s.get(ana, nexus.EntityMessage, "p1"), "activityAt") != "<nil>" && str(s.get(ana, nexus.EntityMessage, "p2"), "activityAt") != "<nil>"
	})
	order := func() []string {
		var ids []string
		for _, m := range s.find(ana, nexus.EntityMessage, map[string]any{"channel": "news", "parent": ""}) {
			ids = append(ids, str(m, "_id")+"@"+str(m, "activityAt"))
		}
		return ids
	}
	top := func() string {
		best, at := "", ""
		for _, m := range s.find(ana, nexus.EntityMessage, map[string]any{"channel": "news", "parent": ""}) {
			if a := str(m, "activityAt"); a > at {
				best, at = str(m, "_id"), a
			}
		}
		return best
	}
	if top() != "p2" {
		t.Fatalf("the newer post is not on top: %v", order())
	}

	// A reply needs no subject, and moves its post to the top
	s.ok(bo, "message.post", "r1", map[string]any{"channel": "news", "parent": "p1", "text": "**Lovely**, `thanks` [1]"})
	until(t, "p1 back on top", func() bool { return top() == "p1" })
	if r := s.get(ana, nexus.EntityMessage, "r1"); str(r, "subject") != "<nil>" && str(r, "subject") != "" {
		t.Fatalf("a reply got a subject: %s", r)
	}

	// Ana, the post's author, hears of Bo's reply
	until(t, "Ana told of the reply", func() bool {
		raw, _ := json.Marshal(map[string]any{})
		v, _, _ := s.subs.Once(user(ana), notifications.MineQuery, raw)
		b, _ := json.Marshal(v)
		return strings.Contains(string(b), "New reply to Spring catalogue") && strings.Contains(string(b), `"body":"Lovely, thanks"`)
	})

	// Editing a post keeps it as it was
	s.ok(ana, "message.edit", "p1", map[string]any{"subject": "Spring catalogue, final", "body": doc("All shots are in.")})
	if m := s.get(ana, nexus.EntityMessage, "p1"); str(m, "subject") != "Spring catalogue, final" || str(m, "versions") != "1" || str(m, "bodyText") != "All shots are in." {
		t.Fatalf("edited p1: %s", m)
	}
	if v := s.get(bo, nexus.EntityPostVersion, "p1-v1"); str(v, "subject") != "Spring catalogue" || str(v, "version") != "1" {
		t.Fatalf("p1's first version: %s", v)
	}
	s.refused(ana, "message.edit", "p1", map[string]any{"subject": " "}, "needs a subject")
	s.refused(bo, "message.edit", "p1", map[string]any{"subject": "Mine now"}, "only its author")
}

// Forge 26k-2: in an announcements channel only its admins and the space's
// owners and moderators start posts; everyone may reply.
func TestAnnouncements(t *testing.T) {
	s := newStack(t)
	s.ok(ana, "space.create", "cls", map[string]any{"name": "Biology 101", "template": "class"})
	s.ok(bo, "space.join", "cls", nil)
	until(t, "Bo in announcements", func() bool { return s.get(bo, nexus.EntityMember, "cls-announcements-8") != nil })
	s.refused(bo, "message.post", "b1", map[string]any{"channel": "cls-announcements", "subject": "Hi all"}, "start posts here")
	s.ok(ana, "message.post", "a1", map[string]any{"channel": "cls-announcements", "subject": "Lab on Friday", "body": doc("Bring goggles.")})
	s.ok(bo, "message.post", "b2", map[string]any{"channel": "cls-announcements", "parent": "a1", "text": "Will do"})
}
