package nexus_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features/messaging/msgtest"
	"github.com/SgtFlame/foundation/backend/features/nexus"
)

// Forge 66c-4: a record card in a bridged channel goes out as what its app
// wrote for outside, with its buttons, and later edits of nothing else
// leave it be. A press by an account nobody linked is told once how to link
// it; a linked person's becomes one nexusCardPress, whose reply the bot
// posts in the thread. Only an app writes either record.
func TestCardsOutside(t *testing.T) {
	s := newStack(t)
	conn := s.serveChat()
	s.ok(ana, "channel.create", "c-appr", map[string]any{"name": "approvals"})
	if res := s.raw(ana, "record.update", "c-appr", map[string]any{"entity": nexus.EntityChannel,
		"set": map[string]any{"bridgeConnection": conn, "bridgeChannel": "general"}}); res.Common.Code >= 300 {
		t.Fatalf("bridging: %s %+v", res.Common.Message, res.Problems)
	}
	approve := "card:approvals:approve:r1"
	out := map[string]any{"entity": nexus.EntityCardOut, "values": map[string]any{"text": "**Approval asked**\n\n> Beans", "count": 1,
		"actions": []map[string]any{{"id": approve, "label": "Approve", "style": "primary"}}}}
	if res := s.raw(ana, "record.create", "m-card", out); res.Common.Code < 300 {
		t.Fatal("a person wrote what a card says outside")
	}
	if res := s.asService("record.create", "m-card", out); res.Common.Code >= 300 {
		t.Fatalf("the card outside: %s %+v", res.Common.Message, res.Problems)
	}
	until(t, "the card outside kept", func() bool { return s.get(ana, nexus.EntityCardOut, "m-card") != nil })
	s.ok(ana, "message.post", "m-card", map[string]any{"channel": "c-appr", "text": "Approval asked: Beans", "card": map[string]any{"entity": "apprRequest", "id": "r1", "view": "approvals.card"}})
	s.ok(ana, "message.post", "m-plain", map[string]any{"channel": "c-appr", "text": "Morning"})
	var id string
	until(t, "both outside", func() bool {
		n := 0
		for _, m := range s.outside(conn) {
			switch m.Key {
			case "m-card":
				id, n = m.ID, n+1
				if m.Text != "**Approval asked**\n\n> Beans" || len(m.Actions) != 1 || m.Actions[0].ID != approve {
					t.Fatalf("the card outside: %+v", m)
				}
			case "m-plain":
				n++
				if m.Text != "Morning" || len(m.Actions) != 0 {
					t.Fatalf("a plain message outside: %+v", m)
				}
			}
		}
		return n == 2
	})
	if m := s.get(ana, nexus.EntityMessage, "m-card"); str(m, "text") != "Approval asked: Beans" {
		t.Errorf("the card's message here: %v", m)
	}

	press := func(user string) {
		s.mustChat(conn, msgtest.ControlRef, "press", map[string]any{"id": id, "action": approve, "user": user})
	}
	press("u-lee")
	press("u-lee")
	if got := s.waitBot(conn, id, 1, "the link hint"); !strings.Contains(got[0].Text, "link me") {
		t.Fatalf("hint: %q", got[0].Text)
	}
	time.Sleep(time.Second)
	if got := s.botSays(conn, id); len(got) != 1 {
		t.Errorf("told %d times to link", len(got))
	}
	if got := s.find(ana, nexus.EntityCardPress, nil); len(got) != 0 {
		t.Fatalf("an unlinked press was handed over: %v", got)
	}
	if res := s.asService("record.create", conn+"-u-dana", map[string]any{"entity": nexus.EntityIdentity, "values": map[string]any{
		"connection": conn, "outsideId": "u-dana", "nickname": "Dana", "user": fmt.Sprint(ana), "verifiedBy": "link"}}); res.Common.Code >= 300 {
		t.Fatalf("identity: %s %+v", res.Common.Message, res.Problems)
	}
	until(t, "Dana linked", func() bool { return s.get(ana, nexus.EntityIdentity, conn+"-u-dana") != nil })
	press("u-dana")
	until(t, "Dana's press", func() bool { return len(s.find(ana, nexus.EntityCardPress, nil)) == 1 })
	p := s.find(ana, nexus.EntityCardPress, nil)[0]
	if str(p, "user") != fmt.Sprint(ana) || str(p, "action") != approve || str(p, "status") != "pending" || str(p, "thread") != id {
		t.Fatalf("the press: %v", p)
	}
	if res := s.asService("record.update", str(p, "_id"), map[string]any{"entity": nexus.EntityCardPress, "set": map[string]any{"status": "done", "reply": "Dana approved it."}}); res.Common.Code >= 300 {
		t.Fatalf("the reply: %s %+v", res.Common.Message, res.Problems)
	}
	if got := s.waitBot(conn, id, 2, "the reply"); got[1].Text != "Dana approved it." {
		t.Fatalf("reply: %q", got[1].Text)
	}
}
