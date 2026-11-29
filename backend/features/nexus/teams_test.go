package nexus_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/connectors/connections"
	"github.com/SgtFlame/foundation/backend/features/connectors/hooks"
	"github.com/SgtFlame/foundation/backend/features/messaging"
	"github.com/SgtFlame/foundation/backend/features/messaging/teams"
	"github.com/SgtFlame/foundation/backend/features/messaging/teams/teamssim"
	"github.com/SgtFlame/foundation/backend/features/nexus"
)

// Forge 26i: the bridge of 26f-2 with chat.teams in place of the test
// server. A Nexus channel bridged to General of a pretend Teams team
// hears Graph's change notifications through the connection's hook, whose
// subscriptions the type's Registrar makes once Reconcile asks, Graph's
// check of the URL answered by the hook: a message posted at Teams appears
// here once, named; a reply keeps its thread; one posted here goes out
// once, keyed in its HTML, and is not taken back in; edits and deletes
// follow both ways.
func TestBridgeTeams(t *testing.T) {
	s := newStack(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	sim := teamssim.New(teamssim.Options{Token: "graph-axiom"})
	api := httptest.NewServer(sim)
	t.Cleanup(api.Close)
	sim.SetBase(api.URL)
	hookSrv := httptest.NewServer(&hooks.Server{NC: s.srv.Conn(), JS: s.srv.JS()})
	t.Cleanup(hookSrv.Close)
	// Graph reaches this deployment at the hook server
	deps := func() connections.Deps { d := s.connDeps(); d.PublicBase = hookSrv.URL; return d }

	if err := connections.Serve(ctx, s.srv.Conn(), deps); err != nil {
		t.Fatal(err)
	}
	go func() {
		_ = adapter.Serve(ctx, s.srv.Conn(), adapter.Options{Name: "teams", Types: []connectors.Type{teams.Type()}, Contracts: []connectors.Contract{messaging.Contract()},
			Impls: []adapter.Impl{teams.Impl(teams.Options{Base: api.URL + "/v1.0"})}})
	}()
	go connections.Start(ctx, deps, func() ([]uint64, error) { return []uint64{features.LocalTenantID}, nil })

	// The tenant's owner makes the Teams connection for the team, and the
	// Microsoft sign-in keeps its delegated token
	var conn string
	until(t, "the Teams type announced", func() bool {
		res := s.raw(features.LocalUserID, "connection.create", "", map[string]any{"type": teams.TypeID, "name": "Acme Teams", "owner": "tenant",
			"settings": map[string]any{"team": teamssim.Team}})
		conn = res.Target
		return res.Common.Code < 300
	})
	tokens, _ := json.Marshal(connections.Tokens{AccessToken: "graph-axiom", ExpiresAt: time.Now().Add(24 * time.Hour), Provider: "microsoft"})
	until(t, "the sign-in kept", func() bool {
		res := s.raw(features.LocalUserID, "connection.setTokens", conn, map[string]any{"secrets": map[string]any{connections.OAuthSecret: string(tokens)}})
		return res.Common.Code < 300
	})
	var last *connectors.Error
	until(t, "Teams reachable", func() bool {
		_, last = s.chat(conn, messaging.ContractRef, "check", map[string]any{})
		if last != nil {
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
		"set": map[string]any{"bridgeConnection": conn, "bridgeChannel": teamssim.General}}); res.Common.Code >= 300 {
		t.Fatalf("bridging: %s %+v", res.Common.Message, res.Problems)
	}
	s.ok(ana, "channel.join", chanID, nil)
	until(t, "Graph's subscriptions on the hook", func() bool {
		for _, x := range sim.Subscriptions() {
			if strings.HasPrefix(x.URL, hookSrv.URL+"/hooks/cx/") && strings.HasSuffix(x.Resource, teamssim.General+"/messages") {
				return true
			}
		}
		return false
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

	// Dana posts at Teams: it appears here once, as Dana
	dana := sim.Post(teamssim.Dana, teamssim.General, "Standup moved to <b>10:30</b>", "")
	until(t, "Dana's message here", func() bool { return byOutside(dana) != nil })
	m := byOutside(dana)
	if m["authorName"] != "Dana" || m["outsideAuthor"] != teamssim.Dana || m["text"] != "Standup moved to 10:30" {
		t.Fatalf("Dana's message: %v", m)
	}
	danaHere := fmt.Sprint(m["_id"])

	// Lee replies in Dana's thread: it is in her thread here
	leeGraph := sim.Post(teamssim.Lee, teamssim.General, "Works for me", dana)
	lee := dana + "_" + leeGraph
	until(t, "Lee's reply here", func() bool { return byOutside(lee) != nil })
	if r := byOutside(lee); r["parent"] != danaHere {
		t.Fatalf("Lee's reply is not in Dana's thread: %v", r)
	}

	// Ana posts here: it goes out once, keyed, and comes back known
	s.ok(ana, "message.post", "m-ana-1", map[string]any{"channel": chanID, "text": "On my way"})
	until(t, "Ana's message at Teams", func() bool {
		o := str(s.get(ana, nexus.EntityMessage, "m-ana-1"), "outsideId")
		return o != "" && o != "<nil>"
	})
	anaOut := str(s.get(ana, nexus.EntityMessage, "m-ana-1"), "outsideId")
	keyed := 0
	for _, o := range sim.Messages(teamssim.General) {
		if strings.Contains(o.Content, `data-axiom-key="m-ana-1"`) {
			keyed++
			if o.ID != anaOut || !strings.HasPrefix(o.Content, "On my way<") || o.From != teamssim.Me {
				t.Fatalf("Ana's message at Teams: %+v, here %q", o, anaOut)
			}
		}
	}
	if keyed != 1 {
		t.Fatalf("Ana's message went out %d times", keyed)
	}

	// Edits follow both ways
	sim.Edit(teamssim.General, dana, "Standup moved to 10:45")
	until(t, "Dana's edit here", func() bool {
		r := byOutside(dana)
		return r != nil && r["text"] == "Standup moved to 10:45" && r["edited"] == true
	})
	s.ok(ana, "message.edit", "m-ana-1", map[string]any{"text": "On my way, five minutes"})
	until(t, "Ana's edit at Teams", func() bool {
		for _, o := range sim.Messages(teamssim.General) {
			if o.ID == anaOut {
				return strings.HasPrefix(o.Content, "On my way, five minutes<")
			}
		}
		return false
	})

	// Deletes follow both ways
	sim.Delete(teamssim.General, leeGraph)
	until(t, "Lee's delete here", func() bool { r := byOutside(lee); return r != nil && r["deleted"] == true })
	s.ok(ana, "message.delete", "m-ana-1", nil)
	until(t, "Ana's delete at Teams", func() bool {
		for _, o := range sim.Messages(teamssim.General) {
			if o.ID == anaOut {
				return !o.Deleted.IsZero()
			}
		}
		return false
	})

	// Nothing echoed: three messages here
	time.Sleep(time.Second)
	if n := len(s.find(ana, nexus.EntityMessage, map[string]any{"channel": chanID})); n != 3 {
		t.Fatalf("%d messages here, not 3", n)
	}
}
