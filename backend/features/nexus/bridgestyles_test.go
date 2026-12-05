package nexus_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/messaging"
	"github.com/SgtFlame/foundation/backend/features/messaging/msgtest"
	"github.com/SgtFlame/foundation/backend/features/nexus"
	"github.com/SgtFlame/foundation/backend/features/records/data"
)

// outsideIn is an outside channel's messages as the test server holds them.
func (s *stack) outsideIn(conn, channel string) []messaging.Message {
	s.t.Helper()
	st := s.mustChat(conn, msgtest.ControlRef, "state", map[string]any{})
	raw, _ := json.Marshal(st["channels"])
	var chans []struct {
		ID       string              `json:"id"`
		Messages []messaging.Message `json:"messages"`
	}
	_ = json.Unmarshal(raw, &chans)
	for _, c := range chans {
		if c.ID == channel {
			return c.Messages
		}
	}
	return nil
}

// Forge 26k-4a: a forum channel bridged to a forum outside (Discord's)
// keeps topics' subjects and tags both ways. A topic started outside lands
// on the forum's first board with the tags the forum has, its replies in
// its thread; a topic started here goes out with its subject and tags and
// is not taken back in; a subject changed here is changed outside.
func TestBridgeForum(t *testing.T) {
	s := newStack(t)
	conn := s.serveChat()
	out := fmt.Sprint(s.mustChat(conn, msgtest.ControlRef, "addChannel", map[string]any{"name": "questions", "style": "forum", "tags": []string{"biology", "maths", "art"}})["id"])

	s.ok(features.LocalUserID, "channel.create", "help", map[string]any{"name": "help", "style": "forum", "tags": []any{"biology", "maths"}})
	s.ok(features.LocalUserID, "board.create", "hw", map[string]any{"channel": "help", "name": "Homework help"})
	s.ok(features.LocalUserID, "board.create", "news", map[string]any{"channel": "help", "name": "News"})
	if res := s.raw(features.LocalUserID, "record.update", "help", map[string]any{"entity": nexus.EntityChannel,
		"set": map[string]any{"bridgeConnection": conn, "bridgeChannel": out}}); res.Common.Code >= 300 {
		t.Fatalf("bridging: %s %+v", res.Common.Message, res.Problems)
	}
	s.ok(ana, "channel.join", "help", nil)
	byOutside := func(id string) data.Record {
		for _, r := range s.find(ana, nexus.EntityMessage, map[string]any{"channel": "help"}) {
			if str(r, "outsideId") == id {
				return r
			}
		}
		return nil
	}

	// Dana starts a topic outside with a tag the forum lacks
	topic := fmt.Sprint(s.mustChat(conn, msgtest.ControlRef, "post", map[string]any{"channel": out, "user": "u-dana", "text": "How do I add 1/2 and 1/3?", "subject": "Fractions", "tags": []string{"maths", "art"}})["id"])
	until(t, "Dana's topic here", func() bool { return byOutside(topic) != nil })
	m := byOutside(topic)
	if str(m, "subject") != "Fractions" || str(m, "tags") != "[maths]" || str(m, "board") != "hw" || !blank(str(m, "parent")) {
		t.Fatalf("Dana's topic here: %v", m)
	}
	reply := fmt.Sprint(s.mustChat(conn, msgtest.ControlRef, "post", map[string]any{"channel": out, "user": "u-lee", "text": "Find a common denominator", "thread": topic})["id"])
	until(t, "Lee's reply here", func() bool { return byOutside(reply) != nil })
	if r := byOutside(reply); str(r, "parent") != str(m, "_id") || !blank(str(r, "subject")) {
		t.Fatalf("Lee's reply here: %v", r)
	}

	// Ana starts a topic here: it goes out with its subject and tags, once
	s.ok(ana, "message.post", "t-ana", map[string]any{"channel": "help", "board": "hw", "subject": "Cells", "text": "What do mitochondria do?", "tags": []any{"biology"}})
	until(t, "Ana's topic outside", func() bool {
		return str(s.get(ana, nexus.EntityMessage, "t-ana"), "outsideId") != "" && str(s.get(ana, nexus.EntityMessage, "t-ana"), "outsideId") != "<nil>"
	})
	var sent *messaging.Message
	for _, o := range s.outsideIn(conn, out) {
		if o.Key == "t-ana" {
			o := o
			sent = &o
		}
	}
	if sent == nil || sent.Subject != "Cells" || strings.Join(sent.Tags, ",") != "biology" || sent.Thread != "" {
		t.Fatalf("Ana's topic outside: %+v", sent)
	}

	// Ana renames it: the subject changes outside
	s.ok(ana, "message.edit", "t-ana", map[string]any{"subject": "Cells and energy"})
	until(t, "the new subject outside", func() bool {
		for _, o := range s.outsideIn(conn, out) {
			if o.ID == sent.ID {
				return o.Subject == "Cells and energy"
			}
		}
		return false
	})

	// nothing echoed: two topics and one reply here
	n := 0
	for _, r := range s.find(ana, nexus.EntityMessage, map[string]any{"channel": "help"}) {
		if !strings.Contains(str(r, "deleted"), "true") {
			n++
		}
	}
	if n != 3 {
		t.Fatalf("%d messages here, not 3", n)
	}
}

// Forge 26k-4a: a posts channel bridged to a posts channel outside (Teams')
// keeps posts' subjects; an outside post without one takes its first line.
func TestBridgePosts(t *testing.T) {
	s := newStack(t)
	conn := s.serveChat()
	out := fmt.Sprint(s.mustChat(conn, msgtest.ControlRef, "addChannel", map[string]any{"name": "news", "style": "posts"})["id"])
	s.ok(features.LocalUserID, "channel.create", "news", map[string]any{"name": "news", "style": "posts"})
	if res := s.raw(features.LocalUserID, "record.update", "news", map[string]any{"entity": nexus.EntityChannel,
		"set": map[string]any{"bridgeConnection": conn, "bridgeChannel": out}}); res.Common.Code >= 300 {
		t.Fatalf("bridging: %s %+v", res.Common.Message, res.Problems)
	}
	s.ok(ana, "channel.join", "news", nil)
	byOutside := func(id string) data.Record {
		for _, r := range s.find(ana, nexus.EntityMessage, map[string]any{"channel": "news"}) {
			if str(r, "outsideId") == id {
				return r
			}
		}
		return nil
	}
	titled := fmt.Sprint(s.mustChat(conn, msgtest.ControlRef, "post", map[string]any{"channel": out, "user": "u-dana", "text": "Bring a lunch.", "subject": "Field trip"})["id"])
	bare := fmt.Sprint(s.mustChat(conn, msgtest.ControlRef, "post", map[string]any{"channel": out, "user": "u-lee", "text": "Library closed Monday\nIt reopens Tuesday."})["id"])
	until(t, "both posts here", func() bool { return byOutside(titled) != nil && byOutside(bare) != nil })
	if a, b := str(byOutside(titled), "subject"), str(byOutside(bare), "subject"); a != "Field trip" || b != "Library closed Monday" {
		t.Fatalf("the posts' subjects here: %q and %q", a, b)
	}
	s.ok(ana, "message.post", "p-ana", map[string]any{"channel": "news", "subject": "Concert", "text": "Friday at 7."})
	until(t, "Ana's post outside", func() bool {
		for _, o := range s.outsideIn(conn, out) {
			if o.Key == "p-ana" {
				return o.Subject == "Concert"
			}
		}
		return false
	})
}

func blank(s string) bool { return s == "" || s == "<nil>" }
