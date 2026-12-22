package nexus_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/nexus"
	"github.com/SgtFlame/foundation/backend/features/notifications"
)

// Forge 68l-1: what Nexus hands on to people's browsers. A message pushes
// to the channel's other people as kind message (their level decides:
// only All lets it through), a direct message as dm, a mention as the
// notification (kind mention, not again as a message), each scoped to the
// space so a person's level for it applies.
func TestPushes(t *testing.T) {
	var mu sync.Mutex
	var got []notifications.Push
	notifications.SetPusher(func(_ context.Context, p notifications.Push) error {
		mu.Lock()
		got = append(got, p)
		mu.Unlock()
		return nil
	})
	t.Cleanup(func() { notifications.SetPusher(nil) })
	s := newStack(t)
	find := func(kind, key string) *notifications.Push {
		mu.Lock()
		defer mu.Unlock()
		for i := range got {
			if got[i].Kind == kind && got[i].Key == key {
				return &got[i]
			}
		}
		return nil
	}
	users := func(p *notifications.Push) map[string]string {
		out := map[string]string{}
		for _, t := range p.To {
			out[t.User] = t.Record
		}
		return out
	}

	s.ok(ana, "space.create", "beta", map[string]any{"name": "Beta"})
	s.ok(ana, "channel.create", "beta-talk", map[string]any{"name": "talk", "space": "beta"})
	s.ok(bo, "space.join", "beta", nil)
	s.ok(cy, "space.join", "beta", nil)
	until(t, "Bo and Cy in #talk", func() bool {
		return s.get(bo, "nexusMember", "beta-talk-8") != nil && s.get(cy, "nexusMember", "beta-talk-9") != nil
	})

	s.ok(bo, "message.post", "p1", map[string]any{"channel": "beta-talk", "text": "hi @ana, the **build** is [out](https://example.com)", "mentions": []string{"7"}})
	var msg, men *notifications.Push
	until(t, "the message's pushes", func() bool {
		msg, men = find("message", "nexus:p1:push"), find("mention", "nexus:p1:mention")
		return msg != nil && men != nil
	})
	// the title names the author by their name (the stack names people "User <id>")
	if msg.Scope != "nexusSpace:beta" || msg.Title != "User 8 in #talk" || msg.Tenant != 1 {
		t.Fatalf("the message's push: %+v", *msg)
	}
	// Markdown is not drawn in a push or the bell (forge 68w-1)
	if msg.Body != "hi @ana, the build is out" || men.Body != msg.Body {
		t.Fatalf("the pushes' text: %q and %q", msg.Body, men.Body)
	}
	if to := users(msg); len(to) != 1 || to["9"] != "" {
		t.Fatalf("the message pushes to Cy alone (Bo wrote it, Ana gets the mention): %v", to)
	}
	if to := users(men); men.Scope != "nexusSpace:beta" || len(to) != 1 || to["7"] == "" {
		t.Fatalf("the mention's push, with Ana's notification: %+v", *men)
	}

	// a direct message
	s.ok(ana, "dm.open", "dm-7-8", map[string]any{"user": "8"})
	until(t, "Bo's direct conversation", func() bool { return s.get(bo, nexus.EntityChannel, "dm-7-8") != nil })
	s.ok(ana, "message.post", "d1", map[string]any{"channel": "dm-7-8", "text": "a **word** in [private](https://example.com) [1]"})
	var dm *notifications.Push
	for i := 0; i < 100 && dm == nil; i++ {
		time.Sleep(100 * time.Millisecond)
		dm = find("dm", "nexus:d1:push")
	}
	if dm == nil {
		mu.Lock()
		t.Fatalf("no direct message push among %+v; d1 is %v", got, s.get(ana, nexus.EntityMessage, "d1"))
	}
	if to := users(dm); len(to) != 1 || to["8"] != "" || dm.Body != "a word in private" {
		t.Fatalf("the direct message's push: %+v", *dm)
	}
	if dm.Scope != "nexusChannel:dm-7-8" {
		t.Fatalf("a direct message outside a space is scoped to itself: %q", dm.Scope)
	}
}
