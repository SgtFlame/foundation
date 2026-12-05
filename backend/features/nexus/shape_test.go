package nexus_test

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/nexus"
)

// Forge 26d-4: what the message list draws without reading other rows. A
// channel's first message starts its day; Ana's second one, a moment later,
// continues hers, and Bo's does not; a reply counts on its parent; reactions
// are counted on the message; a message is pinned and unpinned, and a pin in
// a private channel is seen only by its members.
func TestMessageShape(t *testing.T) {
	s := newStack(t)
	s.ok(ana, "channel.create", "c1", map[string]any{"name": "design"})
	s.ok(bo, "channel.join", "c1", nil)
	s.ok(ana, "message.post", "m1", map[string]any{"channel": "c1", "text": "first"})
	until(t, "m1 marked", func() bool { return str(s.get(ana, nexus.EntityMessage, "m1"), "startsDay") == "true" })
	s.ok(ana, "message.post", "m2", map[string]any{"channel": "c1", "text": "second"})
	s.ok(bo, "message.post", "m3", map[string]any{"channel": "c1", "text": "third"})
	until(t, "m2 and m3 marked", func() bool {
		return str(s.get(ana, nexus.EntityMessage, "m2"), "startsDay") != "<nil>" && str(s.get(ana, nexus.EntityMessage, "m3"), "startsDay") != "<nil>"
	})
	if m := s.get(ana, nexus.EntityMessage, "m2"); str(m, "continues") != "true" || str(m, "startsDay") != "false" {
		t.Fatalf("m2: %s", m)
	}
	if m := s.get(ana, nexus.EntityMessage, "m3"); str(m, "continues") != "false" {
		t.Fatalf("m3: %s", m)
	}

	// A reply counts on its parent, and starts its thread's day
	s.ok(bo, "message.post", "r1", map[string]any{"channel": "c1", "text": "in the thread", "parent": "m1"})
	until(t, "m1's replies", func() bool { return str(s.get(ana, nexus.EntityMessage, "m1"), "replies") == "1" })
	if m := s.get(ana, nexus.EntityMessage, "m1"); str(m, "lastReplyAt") == "<nil>" {
		t.Fatalf("m1: %s", m)
	}

	// Reactions are counted with who made them
	s.ok(ana, "reaction.toggle", "m1", map[string]any{"emoji": "👍"})
	s.ok(bo, "reaction.toggle", "m1", map[string]any{"emoji": "👍"})
	s.ok(bo, "reaction.toggle", "m1", map[string]any{"emoji": "🎉"})
	type count struct {
		Emoji string
		Count int
		Users []string
	}
	counts := func() map[string]count {
		var cs []count
		_ = json.Unmarshal(s.get(ana, nexus.EntityMessage, "m1")["reactions"], &cs)
		out := map[string]count{}
		for _, c := range cs {
			out[c.Emoji] = c
		}
		return out
	}
	until(t, "the reaction counts", func() bool { c := counts(); return c["👍"].Count == 2 && c["🎉"].Count == 1 })
	s.ok(ana, "reaction.toggle", "m1", map[string]any{"emoji": "👍"})
	until(t, "a reaction taken back", func() bool {
		c := counts()
		return c["👍"].Count == 1 && len(c["👍"].Users) == 1 && c["👍"].Users[0] == fmt.Sprint(bo)
	})

	// Pins
	s.ok(bo, "message.pin", "m2", map[string]any{})
	pin := s.get(ana, nexus.EntityPin, "pin-m2")
	if str(pin, "channel") != "c1" || str(pin, "text") != "second" || str(pin, "by") != fmt.Sprint(bo) {
		t.Fatalf("pin: %s", pin)
	}
	if str(pin, "sentAt") == "" || str(pin, "sentAt") != str(s.get(ana, nexus.EntityMessage, "m2"), "createdAt") {
		t.Errorf("a pin keeps when its message was sent (forge 26l-1): %v", pin["sentAt"])
	}
	s.ok(ana, "message.pin", "m2", map[string]any{"pinned": false})
	if s.get(ana, nexus.EntityPin, "pin-m2") != nil {
		t.Fatal("still pinned")
	}
	s.ok(ana, "channel.create", "p1", map[string]any{"name": "secret", "private": true})
	s.ok(ana, "channel.addMember", "p1", map[string]any{"user": fmt.Sprint(bo)})
	until(t, "Bo's access", func() bool { return s.get(bo, nexus.EntityChannel, "p1") != nil })
	s.ok(bo, "message.post", "pm", map[string]any{"channel": "p1", "text": "hush"})
	s.ok(bo, "message.pin", "pm", map[string]any{})
	if len(s.find(cy, nexus.EntityPin, map[string]any{"channel": "p1"})) != 0 {
		t.Fatal("Cy sees a private channel's pin")
	}
	if len(s.find(bo, nexus.EntityPin, map[string]any{"channel": "p1"})) != 1 {
		t.Fatal("Bo does not see his private channel's pin")
	}
}
