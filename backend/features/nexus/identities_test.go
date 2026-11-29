package nexus_test

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/messaging"
	"github.com/SgtFlame/foundation/backend/features/messaging/msgtest"
	"github.com/SgtFlame/foundation/backend/features/nexus"
)

// Forge 26j-3a: chat identities. Dana asks the bot "link me" in the
// Messaging test server and gets one direct message with a one-time link,
// however often the event comes; Ana, signed in, claims it and Dana's
// outside account is hers. A link is claimed once, a made-up one links
// nothing, nobody else sees Ana's identity, and she may remove it.
func TestChatIdentities(t *testing.T) {
	s := newStack(t)
	conn := s.serveChat()
	// The app hears a connection only once one of its records holds it: a
	// bridged channel here (a bot binding from 26j-3b)
	s.ok(features.LocalUserID, "channel.create", "c-design", map[string]any{"name": "design"})
	if res := s.raw(features.LocalUserID, "record.update", "c-design", map[string]any{"entity": nexus.EntityChannel,
		"set": map[string]any{"bridgeConnection": conn, "bridgeChannel": "general"}}); res.Common.Code >= 300 {
		t.Fatalf("bridging: %s %+v", res.Common.Message, res.Problems)
	}

	// A message that does not mention the bot, and one from the bot's
	// own account, send nothing
	s.mustChat(conn, msgtest.ControlRef, "post", map[string]any{"user": "u-lee", "text": "link me"})
	ask := fmt.Sprint(s.mustChat(conn, msgtest.ControlRef, "post", map[string]any{"user": "u-dana", "text": "@u-axiom link me please"})["id"])
	dms := func() []messaging.Message {
		st := s.mustChat(conn, msgtest.ControlRef, "state", map[string]any{})
		var out []messaging.Message
		for _, c := range st["channels"].([]any) {
			ch := c.(map[string]any)
			if ch["id"] != "d-u-axiom-u-dana" && ch["id"] != "d-u-axiom-u-lee" {
				continue
			}
			for _, m := range ch["messages"].([]any) {
				mm := m.(map[string]any)
				out = append(out, messaging.Message{ID: fmt.Sprint(mm["id"]), Channel: fmt.Sprint(ch["id"]), Text: fmt.Sprint(mm["text"])})
			}
		}
		return out
	}
	deadline := time.Now().Add(8 * time.Second)
	for len(dms()) == 0 {
		if time.Now().After(deadline) {
			v, _, _ := s.subs.Once(user(1), "jobs.list", []byte(`{}`))
			var lines []string
			all, _ := json.Marshal(v)
			var jobsByKey map[string]json.RawMessage
			_ = json.Unmarshal(all, &jobsByKey)
			for k, b := range jobsByKey {
				var jj struct {
					Status string
					Error  string
					Runs   []map[string]any
				}
				_ = json.Unmarshal(b, &jj)
				lines = append(lines, fmt.Sprint(k, " ", jj.Status, " ", jj.Error, " ", jj.Runs))
			}
			t.Fatalf("no link sent; jobs:\n%s", strings.Join(lines, "\n"))
		}
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(300 * time.Millisecond)
	got := dms()
	if len(got) != 1 || got[0].Channel != "d-u-axiom-u-dana" {
		t.Fatalf("direct messages: %+v", got)
	}
	m := regexp.MustCompile(`/workbench\?app=messaging&route=/link/([A-Za-z0-9_-]{43}) `).FindStringSubmatch(got[0].Text)
	if m == nil {
		t.Fatalf("no link in %q", got[0].Text)
	}
	token := m[1]
	_ = ask

	// Ana claims it: Dana's outside account is hers
	s.ok(ana, "identity.link", token, nil)
	until(t, "the claim settled", func() bool { return str(s.get(ana, nexus.EntityLinkClaim, token), "status") != "pending" })
	if c := s.get(ana, nexus.EntityLinkClaim, token); str(c, "status") != "linked" || str(c, "nickname") != "Dana" {
		t.Fatalf("claim: %s", c)
	}
	idID := conn + "-u-dana"
	id := s.get(ana, nexus.EntityIdentity, idID)
	if str(id, "user") != fmt.Sprint(ana) || str(id, "outsideId") != "u-dana" || str(id, "verifiedBy") != "link" {
		t.Fatalf("identity: %s", id)
	}
	if len(s.find(bo, nexus.EntityIdentity, nil)) != 0 || s.get(bo, nexus.EntityLinkClaim, token) != nil {
		t.Fatal("Bo sees Ana's identity or claim")
	}

	// A link is claimed once; a made-up one links nothing
	s.refused(bo, "identity.link", token, nil, "already used")
	fake := strings.Repeat("x", 43)
	s.ok(bo, "identity.link", fake, nil)
	until(t, "the made-up claim settled", func() bool { return str(s.get(bo, nexus.EntityLinkClaim, fake), "status") != "pending" })
	if c := s.get(bo, nexus.EntityLinkClaim, fake); str(c, "status") != "refused" || !strings.Contains(str(c, "reason"), "not a link the bot sent") {
		t.Fatalf("made-up claim: %s", c)
	}

	// Ana removes her identity; Bo cannot remove anyone's
	if res := s.raw(bo, "record.delete", idID, map[string]any{"entity": nexus.EntityIdentity}); res.Common.Code < 300 {
		t.Fatal("Bo removed Ana's identity")
	}
	if res := s.raw(ana, "record.delete", idID, map[string]any{"entity": nexus.EntityIdentity}); res.Common.Code >= 300 {
		t.Fatalf("Ana could not remove her identity: %s", res.Common.Message)
	}
}
