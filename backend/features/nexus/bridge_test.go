package nexus_test

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/config"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/connectors/connections"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/messaging"
	"github.com/SgtFlame/foundation/backend/features/messaging/msgtest"
	"github.com/SgtFlame/foundation/backend/features/nexus"
)

func init() {
	connectors.LeaseTTL = 1500 * time.Millisecond
}

// memSecrets keeps connections' secrets in memory.
type memSecrets struct{}

var secretValues sync.Map

func (memSecrets) Put(_ context.Context, ref config.SecretRef, value string) (map[string]any, error) {
	secretValues.Store(ref.Name(), value)
	return map[string]any{"$mem": ref.Name()}, nil
}
func (memSecrets) Get(_ context.Context, ref config.SecretRef, _ map[string]any) (string, error) {
	if v, ok := secretValues.Load(ref.Name()); ok {
		return v.(string), nil
	}
	return "", fmt.Errorf("no secret %s", ref.Name())
}
func (memSecrets) Delete(context.Context, config.SecretRef) error { return nil }
func (memSecrets) Hints() bool                                    { return false }

// serveChat serves the Messaging test server in this process, with
// Foundation's answers to adapters and the event sources, and makes a
// tenant connection to workspace acme as the member u-axiom.
func (s *stack) serveChat() string {
	s.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	s.t.Cleanup(cancel)
	if err := connections.Serve(ctx, s.srv.Conn(), s.connDeps); err != nil {
		s.t.Fatal(err)
	}
	go func() { _ = adapter.Serve(ctx, s.srv.Conn(), msgtest.New().Options("msgtest")) }()
	go connections.Start(ctx, s.connDeps, func() ([]uint64, error) { return []uint64{features.LocalTenantID}, nil })
	res := s.raw(features.LocalUserID, "connection.create", "", map[string]any{"type": msgtest.TypeID, "name": "Acme chat", "owner": "tenant",
		"settings": map[string]any{"workspace": "acme", "user": "u-axiom", "name": "Axiom"}})
	if res.Common.Code >= 300 {
		s.t.Fatalf("connection.create: %s %+v", res.Common.Message, res.Problems)
	}
	until(s.t, "the test server online", func() bool {
		_, e := s.chat(res.Target, msgtest.ControlRef, "state", map[string]any{})
		return e == nil
	})
	return res.Target
}

// raw sends any command as a user.
func (s *stack) raw(as uint64, command, target string, args any) bus.Result {
	b, _ := json.Marshal(args)
	return s.bus.Execute(bus.Request{ServiceArgs: user(as), ID: fmt.Sprintf("r%d", s.n.Add(1)), Type: command, Target: target, Args: b})
}

// chat calls the test server as the tenant's owner.
func (s *stack) chat(conn, contract, op string, args any) (map[string]any, *connectors.Error) {
	b, _ := json.Marshal(args)
	out, e := s.dispatcher.Call(user(features.LocalUserID), connectors.Call{Contract: contract, Operation: op, Connection: conn, Args: b})
	if e != nil {
		return nil, e
	}
	var m map[string]any
	_ = json.Unmarshal(out, &m)
	return m, nil
}

func (s *stack) mustChat(conn, contract, op string, args any) map[string]any {
	s.t.Helper()
	m, e := s.chat(conn, contract, op, args)
	if e != nil {
		s.t.Fatalf("%s %s: %s %s", contract, op, e.Code, e.Message)
	}
	return m
}

// outside is #general as the test server holds it.
func (s *stack) outside(conn string) []messaging.Message {
	s.t.Helper()
	st := s.mustChat(conn, msgtest.ControlRef, "state", map[string]any{})
	raw, _ := json.Marshal(st["channels"])
	var chans []struct {
		ID       string              `json:"id"`
		Messages []messaging.Message `json:"messages"`
	}
	_ = json.Unmarshal(raw, &chans)
	for _, c := range chans {
		if c.ID == "general" {
			return c.Messages
		}
	}
	return nil
}

// Forge 26f-2: a Nexus channel bridged to #general of the Messaging test
// server is one conversation on both sides. A message posted outside
// appears here once, as its outside author; one posted here goes out once
// and is not taken back in; a redelivered event changes nothing; a reply
// keeps its thread; edits and deletes follow both ways.
func TestBridge(t *testing.T) {
	s := newStack(t)
	conn := s.serveChat()

	// The tenant's owner makes #design and bridges it to #general; Ana joins
	chanID := "c-design"
	s.ok(features.LocalUserID, "channel.create", chanID, map[string]any{"name": "design"})
	if res := s.raw(features.LocalUserID, "record.update", chanID, map[string]any{"entity": nexus.EntityChannel,
		"set": map[string]any{"bridgeConnection": conn, "bridgeChannel": "general"}}); res.Common.Code >= 300 {
		t.Fatalf("bridging: %s %+v", res.Common.Message, res.Problems)
	}
	s.ok(ana, "channel.join", chanID, nil)
	inChannel := func() []map[string]any {
		var out []map[string]any
		for _, r := range s.find(ana, nexus.EntityMessage, map[string]any{"channel": chanID}) {
			b, _ := json.Marshal(r)
			var m map[string]any
			_ = json.Unmarshal(b, &m)
			out = append(out, m)
		}
		return out
	}
	byOutside := func(id string) map[string]any {
		for _, m := range inChannel() {
			if fmt.Sprint(m["outsideId"]) == id {
				return m
			}
		}
		return nil
	}

	// Dana posts outside: it appears here once, as Dana
	dana := fmt.Sprint(s.mustChat(conn, msgtest.ControlRef, "post", map[string]any{"user": "u-dana", "text": "Standup moved to 10:30"})["id"])
	until(t, "Dana's message here", func() bool { return byOutside(dana) != nil })
	m := byOutside(dana)
	if m["authorName"] != "Dana" || m["outsideAuthor"] != "u-dana" || m["text"] != "Standup moved to 10:30" || m["author"] != nil {
		t.Fatalf("Dana's message: %v", m)
	}
	danaHere := fmt.Sprint(m["_id"])

	// Ana posts here: it goes out once, keyed by its id, and is not taken back
	s.ok(ana, "message.post", "m-ana-1", map[string]any{"channel": chanID, "text": "On my way"})
	until(t, "Ana's message outside", func() bool {
		r := s.get(ana, nexus.EntityMessage, "m-ana-1")
		o := str(r, "outsideId")
		return r != nil && o != "" && o != "<nil>"
	})
	anaOut := str(s.get(ana, nexus.EntityMessage, "m-ana-1"), "outsideId")
	keyed := 0
	for _, o := range s.outside(conn) {
		if o.Key == "m-ana-1" {
			keyed++
			if o.ID != anaOut || o.Text != "On my way" || o.Author.ID != "u-axiom" {
				t.Fatalf("Ana's message outside: %+v, here %q", o, anaOut)
			}
		}
	}
	if keyed != 1 {
		t.Fatalf("Ana's message went out %d times", keyed)
	}

	// Lee replies in Dana's thread outside: it is in her thread here
	lee := fmt.Sprint(s.mustChat(conn, msgtest.ControlRef, "post", map[string]any{"user": "u-lee", "text": "Works for me", "thread": dana})["id"])
	until(t, "Lee's reply here", func() bool { return byOutside(lee) != nil })
	if r := byOutside(lee); r["parent"] != danaHere {
		t.Fatalf("Lee's reply is not in Dana's thread: %v", r)
	}

	// A redelivered event (a new notice of a message already here) changes nothing
	var again messaging.Message
	for _, o := range s.outside(conn) {
		if o.ID == dana {
			again = o
		}
	}
	payload, _ := json.Marshal(map[string]any{"id": "again-1", "channel": "general", "message": again})
	if err := connectors.PublishEvent(context.Background(), s.srv.JS(), features.LocalTenantID, conn, messaging.ContractRef, "messagePosted", "again-1", payload, time.Now()); err != nil {
		t.Fatal(err)
	}

	// Edits follow both ways
	s.mustChat(conn, msgtest.ControlRef, "edit", map[string]any{"id": dana, "text": "Standup moved to 10:45"})
	until(t, "Dana's edit here", func() bool {
		r := byOutside(dana)
		return r != nil && r["text"] == "Standup moved to 10:45" && r["edited"] == true
	})
	s.ok(ana, "message.edit", "m-ana-1", map[string]any{"text": "On my way, five minutes"})
	until(t, "Ana's edit outside", func() bool {
		for _, o := range s.outside(conn) {
			if o.ID == anaOut {
				return o.Text == "On my way, five minutes"
			}
		}
		return false
	})

	// Deletes follow both ways
	s.mustChat(conn, msgtest.ControlRef, "delete", map[string]any{"id": lee})
	until(t, "Lee's delete here", func() bool { r := byOutside(lee); return r != nil && r["deleted"] == true && r["text"] == "" })
	s.ok(ana, "message.delete", "m-ana-1", nil)
	until(t, "Ana's delete outside", func() bool {
		for _, o := range s.outside(conn) {
			if o.ID == anaOut {
				return false
			}
		}
		return true
	})

	// Nothing echoed: three messages here, Dana's and Ana's outside
	time.Sleep(time.Second)
	if n := len(inChannel()); n != 3 {
		t.Fatalf("%d messages here, not 3: %v", n, inChannel())
	}
	if out := s.outside(conn); len(out) != 1 || out[0].ID != dana {
		t.Fatalf("outside: %+v", out)
	}
}
