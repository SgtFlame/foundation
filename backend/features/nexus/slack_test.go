package nexus_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/connectors/connections"
	"github.com/SgtFlame/foundation/backend/features/connectors/hooks"
	"github.com/SgtFlame/foundation/backend/features/messaging"
	"github.com/SgtFlame/foundation/backend/features/messaging/slack"
	"github.com/SgtFlame/foundation/backend/features/messaging/slack/slacksim"
	"github.com/SgtFlame/foundation/backend/features/nexus"
)

// Forge 26g: the bridge of 26f-2 with chat.slack in place of the test
// server. A Nexus channel bridged to #general of a pretend Slack
// workspace hears Slack's Events API through the connection's hook,
// signed with the app's signing secret: a message posted at Slack appears
// here once, named; a reply keeps its thread; one posted here goes out
// once, keyed in its metadata, and is not taken back in; edits and
// deletes follow both ways.
func TestBridgeSlack(t *testing.T) {
	s := newStack(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	sim := slacksim.New(slacksim.Options{Token: "xoxb-axiom", SigningSecret: "sign"})
	api := httptest.NewServer(sim)
	t.Cleanup(api.Close)
	sim.SetBase(api.URL)
	hookSrv := httptest.NewServer(&hooks.Server{NC: s.srv.Conn(), JS: s.srv.JS()})
	t.Cleanup(hookSrv.Close)

	if err := connections.Serve(ctx, s.srv.Conn(), s.connDeps); err != nil {
		t.Fatal(err)
	}
	go func() {
		_ = adapter.Serve(ctx, s.srv.Conn(), adapter.Options{Name: "slack", Types: []connectors.Type{slack.Type()}, Contracts: []connectors.Contract{messaging.Contract()},
			Impls: []adapter.Impl{slack.Impl(slack.Options{Base: api.URL + "/api"})}})
	}()
	go connections.Start(ctx, s.connDeps, func() ([]uint64, error) { return []uint64{features.LocalTenantID}, nil })

	// The tenant's owner makes the Slack connection with the app's signing
	// secret, and the sign-in keeps its bot token
	var conn string
	until(t, "the Slack type announced", func() bool {
		res := s.raw(features.LocalUserID, "connection.create", "", map[string]any{"type": slack.TypeID, "name": "Acme Slack", "owner": "tenant",
			"secrets": map[string]any{"signingSecret": "sign"}})
		conn = res.Target
		return res.Common.Code < 300
	})
	tokens, _ := json.Marshal(connections.Tokens{AccessToken: "xoxb-axiom", ExpiresAt: time.Now().Add(24 * time.Hour), Provider: "slack"})
	until(t, "the sign-in kept", func() bool { // once the connection is projected
		res := s.raw(features.LocalUserID, "connection.setTokens", conn, map[string]any{"secrets": map[string]any{connections.OAuthSecret: string(tokens)}})
		return res.Common.Code < 300
	})
	var last *connectors.Error
	until(t, "Slack reachable", func() bool {
		_, last = s.chat(conn, messaging.ContractRef, "check", map[string]any{})
		if last != nil { // a call before the sign-in was projected marks it failed: sign in again
			t.Logf("check: %s %s", last.Code, last.Message)
			s.raw(features.LocalUserID, "connection.setTokens", conn, map[string]any{"secrets": map[string]any{connections.OAuthSecret: string(tokens)}})
		}
		return last == nil
	})

	// #design bridged to #general; the bridge's triggers make the hook,
	// whose URL is pasted into the Slack app
	chanID := "c-design"
	s.ok(features.LocalUserID, "channel.create", chanID, map[string]any{"name": "design"})
	if res := s.raw(features.LocalUserID, "record.update", chanID, map[string]any{"entity": nexus.EntityChannel,
		"set": map[string]any{"bridgeConnection": conn, "bridgeChannel": slacksim.General}}); res.Common.Code >= 300 {
		t.Fatalf("bridging: %s %+v", res.Common.Message, res.Problems)
	}
	s.ok(ana, "channel.join", chanID, nil)
	until(t, "the connection's hook", func() bool {
		h, ok, _ := hooks.Of(ctx, s.srv.JS(), features.LocalTenantID, conn)
		if ok {
			sim.SetHook(h.URL(hookSrv.URL))
		}
		return ok
	})

	byOutside := func(id string) map[string]any {
		for _, r := range s.find(ana, nexus.EntityMessage, map[string]any{"channel": chanID}) {
			b, _ := json.Marshal(r)
			var m map[string]any
			_ = json.Unmarshal(b, &m)
			if fmt.Sprint(m["outsideId"]) == id {
				return m
			}
		}
		return nil
	}

	// Dana posts at Slack: it appears here once, as Dana
	dana := sim.Post(slacksim.Dana, slacksim.General, "Standup moved to <!here> 10:30", "")
	until(t, "Dana's message here", func() bool { return byOutside(dana) != nil })
	m := byOutside(dana)
	if m["authorName"] != "Dana" || m["outsideAuthor"] != slacksim.Dana || m["text"] != "Standup moved to @here 10:30" {
		t.Fatalf("Dana's message: %v", m)
	}
	danaHere := fmt.Sprint(m["_id"])

	// Lee replies in Dana's thread: it is in her thread here
	lee := sim.Post(slacksim.Lee, slacksim.General, "Works for me", dana)
	until(t, "Lee's reply here", func() bool { return byOutside(lee) != nil })
	if r := byOutside(lee); r["parent"] != danaHere {
		t.Fatalf("Lee's reply is not in Dana's thread: %v", r)
	}

	// Ana posts here: it goes out once, keyed, and comes back known
	s.ok(ana, "message.post", "m-ana-1", map[string]any{"channel": chanID, "text": "On my way"})
	until(t, "Ana's message at Slack", func() bool {
		o := str(s.get(ana, nexus.EntityMessage, "m-ana-1"), "outsideId")
		return o != "" && o != "<nil>"
	})
	anaOut := str(s.get(ana, nexus.EntityMessage, "m-ana-1"), "outsideId")
	keyed := 0
	for _, o := range sim.Messages(slacksim.General) {
		if o.Metadata != nil && o.Metadata.EventPayload["key"] == "m-ana-1" {
			keyed++
			if o.TS != anaOut || o.Text != "On my way" || o.User != slacksim.Bot {
				t.Fatalf("Ana's message at Slack: %+v, here %q", o, anaOut)
			}
		}
	}
	if keyed != 1 {
		t.Fatalf("Ana's message went out %d times", keyed)
	}

	// Edits follow both ways
	sim.Edit(slacksim.General, dana, "Standup moved to 10:45")
	until(t, "Dana's edit here", func() bool {
		r := byOutside(dana)
		return r != nil && r["text"] == "Standup moved to 10:45" && r["edited"] == true
	})
	s.ok(ana, "message.edit", "m-ana-1", map[string]any{"text": "On my way, five minutes"})
	until(t, "Ana's edit at Slack", func() bool {
		for _, o := range sim.Messages(slacksim.General) {
			if o.TS == anaOut {
				return o.Text == "On my way, five minutes"
			}
		}
		return false
	})

	// Deletes follow both ways
	sim.Delete(slacksim.General, lee)
	until(t, "Lee's delete here", func() bool { r := byOutside(lee); return r != nil && r["deleted"] == true })
	s.ok(ana, "message.delete", "m-ana-1", nil)
	until(t, "Ana's delete at Slack", func() bool {
		for _, o := range sim.Messages(slacksim.General) {
			if o.TS == anaOut {
				return false
			}
		}
		return true
	})

	// Nothing echoed: three messages here
	time.Sleep(time.Second)
	if n := len(s.find(ana, nexus.EntityMessage, map[string]any{"channel": chanID})); n != 3 {
		t.Fatalf("%d messages here, not 3", n)
	}
}
