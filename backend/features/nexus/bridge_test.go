package nexus_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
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
	"github.com/SgtFlame/foundation/backend/features/notifications"
	"github.com/SgtFlame/foundation/backend/features/records/data"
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
	// with her picture from the service (forge 26f-2: outside avatars)
	if a, _ := m["authorAvatar"].(string); !strings.HasPrefix(a, "data:image/svg+xml;base64,") {
		t.Errorf("Dana's avatar: %q", a)
	}
	danaHere := fmt.Sprint(m["_id"])
	// It keeps the time it was sent outside (forge 26l-1)
	if at, _ := m["outsideAt"].(string); at == "" {
		t.Errorf("Dana's message has no outsideAt: %v", m)
	} else if _, err := time.Parse(time.RFC3339, at); err != nil {
		t.Errorf("Dana's outsideAt %q: %v", at, err)
	}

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
	if at, _ := byOutside(dana)["editedAt"].(string); at == "" {
		t.Errorf("Dana's edit has no editedAt")
	}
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

// Forge 26f-2: reactions cross a bridge both ways. A reaction made here goes
// out as the connection's account, by emoji name, once however many people
// here hold it, and is taken back when no one here does; one made outside is
// counted in the message's chips with the outside member; the bridge's own
// reactions coming back are not counted again.
func TestBridgeReactions(t *testing.T) {
	s := newStack(t)
	conn := s.serveChat()
	chanID := "c-design"
	s.ok(features.LocalUserID, "channel.create", chanID, map[string]any{"name": "design"})
	if res := s.raw(features.LocalUserID, "record.update", chanID, map[string]any{"entity": nexus.EntityChannel,
		"set": map[string]any{"bridgeConnection": conn, "bridgeChannel": "general"}}); res.Common.Code >= 300 {
		t.Fatalf("bridging: %s %+v", res.Common.Message, res.Problems)
	}
	s.ok(ana, "channel.join", chanID, nil)

	// Ana posts here; it goes out and teaches the channel the bridge's account
	s.ok(ana, "message.post", "m-ana-1", map[string]any{"channel": chanID, "text": "Ship it?"})
	until(t, "Ana's message outside", func() bool {
		o := str(s.get(ana, nexus.EntityMessage, "m-ana-1"), "outsideId")
		return o != "" && o != "<nil>"
	})
	out := str(s.get(ana, nexus.EntityMessage, "m-ana-1"), "outsideId")
	until(t, "the bridge's account", func() bool {
		return str(s.get(features.LocalUserID, nexus.EntityChannel, chanID), "bridgeAccount") == "u-axiom"
	})
	outsideReactions := func() map[string][]string {
		got := map[string][]string{}
		for _, o := range s.outside(conn) {
			if o.ID == out {
				for _, r := range o.Reactions {
					got[r.Emoji] = r.Users
				}
			}
		}
		return got
	}
	chips := func() map[string]int {
		r := s.get(ana, nexus.EntityMessage, "m-ana-1")
		b, _ := json.Marshal(r["reactions"])
		var rs []struct {
			Emoji string `json:"emoji"`
			Count int    `json:"count"`
		}
		_ = json.Unmarshal(b, &rs)
		got := map[string]int{}
		for _, x := range rs {
			got[x.Emoji] = x.Count
		}
		return got
	}

	// Ana reacts 👍 here: the bridge reacts thumbsup outside, once
	s.ok(ana, "reaction.toggle", "m-ana-1", map[string]any{"emoji": "👍"})
	until(t, "thumbsup outside", func() bool { u := outsideReactions()["thumbsup"]; return len(u) == 1 && u[0] == "u-axiom" })

	// Lee reacts tada and thumbsup outside: both counted here, the bridge's own not
	s.mustChat(conn, msgtest.ControlRef, "react", map[string]any{"id": out, "emoji": "tada"})
	s.mustChat(conn, msgtest.ControlRef, "react", map[string]any{"id": out, "emoji": "thumbsup"})
	until(t, "Lee's reactions here", func() bool { c := chips(); return c["🎉"] == 1 && c["👍"] == 2 })

	// Ana takes 👍 back: the bridge takes thumbsup back, Lee's stays
	s.ok(ana, "reaction.toggle", "m-ana-1", map[string]any{"emoji": "👍"})
	until(t, "thumbsup taken back outside", func() bool { u := outsideReactions()["thumbsup"]; return len(u) == 1 && u[0] == "u-lee" })
	until(t, "the chips after", func() bool { c := chips(); return c["🎉"] == 1 && c["👍"] == 1 })

	// Lee takes tada back outside: gone here
	s.mustChat(conn, msgtest.ControlRef, "react", map[string]any{"id": out, "emoji": "tada", "removed": true})
	until(t, "tada gone here", func() bool { _, ok := chips()["🎉"]; return !ok })
	time.Sleep(time.Second)
	if c := chips(); len(c) != 1 || c["👍"] != 1 {
		t.Fatalf("chips: %v", c)
	}
}

// Forge 26f-2: files cross a bridge. A message posted here with a file
// goes out with the file uploaded to the service; one posted outside with
// files names them here (their content stays outside).
func TestBridgeFiles(t *testing.T) {
	s := newStack(t)
	conn := s.serveChat()
	chanID := "c-design"
	s.ok(features.LocalUserID, "channel.create", chanID, map[string]any{"name": "design"})
	if res := s.raw(features.LocalUserID, "record.update", chanID, map[string]any{"entity": nexus.EntityChannel,
		"set": map[string]any{"bridgeConnection": conn, "bridgeChannel": "general"}}); res.Common.Code >= 300 {
		t.Fatalf("bridging: %s %+v", res.Common.Message, res.Problems)
	}
	s.ok(ana, "channel.join", chanID, nil)

	// Ana posts a file with no text: it goes out, uploaded and attached
	ref, err := data.Upload(user(ana), s.data, nexus.EntityMessage, "notes.txt", "text/plain", strings.NewReader("hello"))
	if err != nil {
		t.Fatal(err)
	}
	s.ok(ana, "message.post", "m-ana-1", map[string]any{"channel": chanID, "text": "", "files": []any{ref}})
	until(t, "Ana's file outside", func() bool {
		o := str(s.get(ana, nexus.EntityMessage, "m-ana-1"), "outsideId")
		return o != "" && o != "<nil>"
	})
	out := str(s.get(ana, nexus.EntityMessage, "m-ana-1"), "outsideId")
	var sent messaging.Message
	for _, o := range s.outside(conn) {
		if o.ID == out {
			sent = o
		}
	}
	if len(sent.Files) != 1 || sent.Files[0].Name != "notes.txt" || sent.Files[0].Size != 5 {
		t.Fatalf("the file outside: %+v", sent)
	}

	// Dana posts outside with two files: named here
	dana := fmt.Sprint(s.mustChat(conn, msgtest.ControlRef, "post", map[string]any{"user": "u-dana", "text": "The plans", "files": []string{"plan.pdf", "budget.xlsx"}})["id"])
	var here map[string]any
	until(t, "Dana's files here", func() bool {
		for _, r := range s.find(ana, nexus.EntityMessage, map[string]any{"channel": chanID}) {
			b, _ := json.Marshal(r)
			var m map[string]any
			_ = json.Unmarshal(b, &m)
			if fmt.Sprint(m["outsideId"]) == dana {
				here = m
				return true
			}
		}
		return false
	})
	b, _ := json.Marshal(here["outsideFiles"])
	var files []struct{ Name string }
	_ = json.Unmarshal(b, &files)
	if len(files) != 2 || files[0].Name != "plan.pdf" || files[1].Name != "budget.xlsx" {
		t.Fatalf("Dana's files here: %s", b)
	}
	if fs, _ := here["files"].([]any); len(fs) != 0 {
		t.Fatalf("Dana's message holds files here: %v", here["files"])
	}
}

// Forge 26f-2: an outside delete taken before its post (each event has its
// own trigger) keeps the message as deleted, and the post that follows adds
// nothing.
func TestBridgeDeleteBeforePost(t *testing.T) {
	s := newStack(t)
	conn := s.serveChat()
	chanID := "c-design"
	s.ok(features.LocalUserID, "channel.create", chanID, map[string]any{"name": "design"})
	if res := s.raw(features.LocalUserID, "record.update", chanID, map[string]any{"entity": nexus.EntityChannel,
		"set": map[string]any{"bridgeConnection": conn, "bridgeChannel": "general"}}); res.Common.Code >= 300 {
		t.Fatalf("bridging: %s %+v", res.Common.Message, res.Problems)
	}
	publish := func(event, id string, payload map[string]any) {
		b, _ := json.Marshal(payload)
		if err := connectors.PublishEvent(context.Background(), s.srv.JS(), features.LocalTenantID, conn, messaging.ContractRef, event, id, b, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	inChannel := func() []map[string]any {
		var out []map[string]any
		for _, r := range s.find(features.LocalUserID, nexus.EntityMessage, map[string]any{"channel": chanID}) {
			b, _ := json.Marshal(r)
			var m map[string]any
			_ = json.Unmarshal(b, &m)
			out = append(out, m)
		}
		return out
	}
	publish("messageDeleted", "late-1", map[string]any{"id": "late-1", "channel": "general", "message": "m-late"})
	until(t, "the deleted message kept", func() bool { ms := inChannel(); return len(ms) == 1 && ms[0]["deleted"] == true })
	publish("messagePosted", "late-2", map[string]any{"id": "late-2", "channel": "general",
		"message": messaging.Message{ID: "m-late", Channel: "general", Author: messaging.Author{ID: "u-dana", Name: "Dana"}, Text: "Oops, wrong channel", Posted: time.Now().UTC().Format(time.RFC3339)}})
	time.Sleep(2 * time.Second)
	ms := inChannel()
	if len(ms) != 1 || ms[0]["deleted"] != true || ms[0]["text"] != "" {
		t.Fatalf("after the late post: %v", ms)
	}
}

// Forge 26f-2: mentions of people cross a bridge when their outside account
// is linked: @<member id> outside is @<their name> here, a mention that
// notifies them, and a mention here goes out as @<member id>.
func TestBridgeMentions(t *testing.T) {
	s := newStack(t)
	conn := s.serveChat()
	chanID := "c-design"
	s.ok(features.LocalUserID, "channel.create", chanID, map[string]any{"name": "design"})
	if res := s.raw(features.LocalUserID, "record.update", chanID, map[string]any{"entity": nexus.EntityChannel,
		"set": map[string]any{"bridgeConnection": conn, "bridgeChannel": "general"}}); res.Common.Code >= 300 {
		t.Fatalf("bridging: %s %+v", res.Common.Message, res.Problems)
	}
	s.ok(ana, "channel.join", chanID, nil)
	s.ok(bo, "channel.join", chanID, nil)
	// Lee's outside account is Bo's
	if res := s.asService("record.create", conn+"-u-lee", map[string]any{"entity": nexus.EntityIdentity, "values": map[string]any{
		"connection": conn, "outsideId": "u-lee", "nickname": "Lee", "user": fmt.Sprint(bo), "verifiedBy": "link"}}); res.Common.Code >= 300 {
		t.Fatalf("identity: %s %+v", res.Common.Message, res.Problems)
	}

	// Dana mentions Lee outside: here it mentions Bo, who is notified
	dana := fmt.Sprint(s.mustChat(conn, msgtest.ControlRef, "post", map[string]any{"user": "u-dana", "text": "@u-lee can you review?"})["id"])
	var here map[string]any
	until(t, "Dana's message here", func() bool {
		for _, r := range s.find(ana, nexus.EntityMessage, map[string]any{"channel": chanID}) {
			b, _ := json.Marshal(r)
			var m map[string]any
			_ = json.Unmarshal(b, &m)
			if fmt.Sprint(m["outsideId"]) == dana {
				here = m
				return true
			}
		}
		return false
	})
	if here["text"] != "@User8 can you review?" || fmt.Sprint(here["mentions"]) != "[8]" {
		t.Fatalf("Dana's message here: %v %v", here["text"], here["mentions"])
	}
	until(t, "Bo's mention", func() bool {
		raw, _ := json.Marshal(map[string]any{})
		v, _, fail := s.subs.Once(user(bo), notifications.MineQuery, raw)
		if fail != nil {
			t.Fatal(fail.Message)
		}
		b, _ := json.Marshal(v)
		return strings.Contains(string(b), "You were mentioned in #design")
	})

	// Ana mentions Bo here: it goes out as @u-lee
	s.ok(ana, "message.post", "m-ana-1", map[string]any{"channel": chanID, "text": "@User8 thanks", "mentions": []string{fmt.Sprint(bo)}})
	until(t, "Ana's mention outside", func() bool {
		o := str(s.get(ana, nexus.EntityMessage, "m-ana-1"), "outsideId")
		for _, m := range s.outside(conn) {
			if m.ID == o {
				return m.Text == "@u-lee thanks"
			}
		}
		return false
	})
	// and nothing is edited after
	time.Sleep(time.Second)
	if r := s.get(ana, nexus.EntityMessage, "m-ana-1"); str(r, "text") != "@User8 thanks" || str(r, "edited") == "true" {
		t.Fatalf("Ana's message here: %v", r)
	}
	if r := s.get(ana, nexus.EntityMessage, fmt.Sprint(here["_id"])); str(r, "edited") == "true" {
		t.Fatalf("Dana's message was edited: %v", r)
	}
}

// Forge 26f-2: an agent's proposed reply in a bridged channel stays inside
// until a member approves it, and then goes out.
func TestBridgeApprovedProposal(t *testing.T) {
	s := newStack(t)
	conn := s.serveChat()
	chanID := "c-help"
	s.ok(ana, "channel.create", chanID, map[string]any{"name": "help"})
	if res := s.raw(ana, "record.update", chanID, map[string]any{"entity": nexus.EntityChannel,
		"set": map[string]any{"bridgeConnection": conn, "bridgeChannel": "general"}}); res.Common.Code >= 300 {
		t.Fatalf("bridging: %s %+v", res.Common.Message, res.Problems)
	}
	res := s.record(ana, "record.create", "", map[string]any{"entity": nexus.EntityAgent, "values": map[string]any{
		"name": "Helper", "instructions": "Answer briefly.", "level": "fast", "autonomy": "propose", "tools": []string{}}})
	if res.Common.Code >= 300 {
		t.Fatalf("making the agent: %s %+v", res.Common.Message, res.Problems)
	}
	agentID := res.Target
	s.ok(ana, "channel.addAgent", chanID, map[string]any{"agent": agentID})
	var agent uint64
	fmt.Sscan(agentID, &agent)
	until(t, "the agent's role", func() bool { return s.agentReads(agent, chanID) })

	s.model.say("The standup is at 10:30.")
	s.ok(ana, "message.post", "q1", map[string]any{"channel": chanID, "text": "@Helper when is standup?", "mentions": []string{agentID}})
	var id string
	until(t, "the proposed reply", func() bool {
		if rs := s.replies(ana, "q1"); len(rs) > 0 && str(rs[0], "proposed") == "true" {
			id = strings.Trim(str(rs[0], "_id"), `"`)
		}
		return id != ""
	})
	outsideHas := func(text string) bool {
		for _, m := range s.outside(conn) {
			if m.Text == text {
				return true
			}
		}
		return false
	}
	time.Sleep(time.Second)
	if outsideHas("The standup is at 10:30.") {
		t.Fatal("the proposal went out before it was approved")
	}
	s.ok(ana, "message.approve", id, map[string]any{"approve": true})
	until(t, "the approved reply outside", func() bool { return outsideHas("The standup is at 10:30.") })
}
