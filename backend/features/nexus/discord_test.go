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
	"github.com/SgtFlame/foundation/backend/features/messaging"
	"github.com/SgtFlame/foundation/backend/features/messaging/discord"
	"github.com/SgtFlame/foundation/backend/features/messaging/discord/discordsim"
	"github.com/SgtFlame/foundation/backend/features/nexus"
)

// Forge 26h: the bridge of 26f-2 with chat.discord in place of the test
// server, served by two adapter instances as two processes would. The
// event source's lease gives the Gateway to one of them at a time: a
// message posted at Discord appears here once, named; a reply keeps its
// thread; one posted here goes out once with its key as the nonce and is
// not taken back in; a dropped Gateway resumes without losing the edit
// made while it was down; deletes follow both ways.
func TestBridgeDiscord(t *testing.T) {
	s := newStack(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	sim := discordsim.New(discordsim.Options{Token: "bot-axiom", Heartbeat: 200 * time.Millisecond})
	api := httptest.NewServer(sim)
	t.Cleanup(api.Close)
	sim.SetBase(api.URL)

	if err := connections.Serve(ctx, s.srv.Conn(), s.connDeps); err != nil {
		t.Fatal(err)
	}
	o := discord.Options{Base: api.URL + "/api/v10", Gateway: strings.Replace(api.URL, "http", "ws", 1) + "/gateway"}
	for _, name := range []string{"discord-a", "discord-b"} {
		go func() {
			_ = adapter.Serve(ctx, s.srv.Conn(), adapter.Options{Name: name, Types: []connectors.Type{discord.Type()}, Contracts: []connectors.Contract{messaging.Contract()},
				Impls: []adapter.Impl{discord.Impl(o)}})
		}()
	}
	go connections.Start(ctx, s.connDeps, func() ([]uint64, error) { return []uint64{features.LocalTenantID}, nil })

	var conn string
	until(t, "the Discord type announced", func() bool {
		res := s.raw(features.LocalUserID, "connection.create", "", map[string]any{"type": discord.TypeID, "name": "Acme Discord", "owner": "tenant",
			"settings": map[string]any{"guild": discordsim.Guild}, "secrets": map[string]any{"botToken": "bot-axiom"}})
		conn = res.Target
		return res.Common.Code < 300
	})
	until(t, "Discord reachable", func() bool {
		_, e := s.chat(conn, messaging.ContractRef, "check", map[string]any{})
		return e == nil
	})

	chanID := "c-design"
	s.ok(features.LocalUserID, "channel.create", chanID, map[string]any{"name": "design"})
	if res := s.raw(features.LocalUserID, "record.update", chanID, map[string]any{"entity": nexus.EntityChannel,
		"set": map[string]any{"bridgeConnection": conn, "bridgeChannel": discordsim.General}}); res.Common.Code >= 300 {
		t.Fatalf("bridging: %s %+v", res.Common.Message, res.Problems)
	}
	s.ok(ana, "channel.join", chanID, nil)
	until(t, "the Gateway held", func() bool { return sim.Open() == 1 })
	time.Sleep(300 * time.Millisecond) // READY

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

	// Dana posts at Discord: it appears here once, as Dana
	dana := sim.Post(discordsim.Dana, discordsim.General, "Standup moved to 10:30", "")
	until(t, "Dana's message here", func() bool { return byOutside(dana) != nil })
	m := byOutside(dana)
	if m["authorName"] != "Dana" || m["outsideAuthor"] != discordsim.Dana || m["text"] != "Standup moved to 10:30" {
		t.Fatalf("Dana's message: %v", m)
	}
	danaHere := fmt.Sprint(m["_id"])

	// Lee replies in a thread from Dana's message: it is in her thread here
	lee := sim.Post(discordsim.Lee, discordsim.General, "Works for me", dana)
	until(t, "Lee's reply here", func() bool { return byOutside(lee) != nil })
	if r := byOutside(lee); r["parent"] != danaHere {
		t.Fatalf("Lee's reply is not in Dana's thread: %v", r)
	}

	// Ana posts here: it goes out once, its key the nonce
	s.ok(ana, "message.post", "m-ana-1", map[string]any{"channel": chanID, "text": "On my way"})
	until(t, "Ana's message at Discord", func() bool {
		o := str(s.get(ana, nexus.EntityMessage, "m-ana-1"), "outsideId")
		return o != "" && o != "<nil>"
	})
	anaOut := str(s.get(ana, nexus.EntityMessage, "m-ana-1"), "outsideId")
	keyed := 0
	for _, o := range sim.Messages(discordsim.General) {
		if o.Nonce == "m-ana-1" {
			keyed++
			if o.ID != anaOut || o.Content != "On my way" || o.Author.ID != discordsim.Bot {
				t.Fatalf("Ana's message at Discord: %+v, here %q", o, anaOut)
			}
		}
	}
	if keyed != 1 {
		t.Fatalf("Ana's message went out %d times", keyed)
	}

	// The Gateway drops; Dana's edit while it is down still arrives
	sim.Drop()
	sim.Edit(discordsim.General, dana, "Standup moved to 10:45")
	until(t, "Dana's edit here", func() bool {
		r := byOutside(dana)
		return r != nil && r["text"] == "Standup moved to 10:45" && r["edited"] == true
	})
	s.ok(ana, "message.edit", "m-ana-1", map[string]any{"text": "On my way, five minutes"})
	until(t, "Ana's edit at Discord", func() bool {
		for _, o := range sim.Messages(discordsim.General) {
			if o.ID == anaOut {
				return o.Content == "On my way, five minutes"
			}
		}
		return false
	})

	// Deletes follow both ways
	sim.Delete(dana, lee) // in the thread's channel
	until(t, "Lee's delete here", func() bool { r := byOutside(lee); return r != nil && r["deleted"] == true })
	s.ok(ana, "message.delete", "m-ana-1", nil)
	until(t, "Ana's delete at Discord", func() bool {
		for _, o := range sim.Messages(discordsim.General) {
			if o.ID == anaOut {
				return false
			}
		}
		return true
	})

	// Nothing echoed, and one Gateway connection at a time across both
	time.Sleep(time.Second)
	if n := len(s.find(ana, nexus.EntityMessage, map[string]any{"channel": chanID})); n != 3 {
		t.Fatalf("%d messages here, not 3", n)
	}
	if max, _, resumes := sim.Stats(); max != 1 || resumes < 1 {
		t.Fatalf("%d Gateway connections at once, %d resumes", max, resumes)
	}

	// Forge 26k-4a: a forum bridged to a Discord forum. A topic started here
	// becomes a thread named by its subject with its tags, and its keyless
	// echo waits for our outside id rather than posting a second topic; a
	// topic started at Discord lands here with its subject and tags.
	s.ok(features.LocalUserID, "channel.create", "help", map[string]any{"name": "help", "style": "forum", "tags": []any{"biology", "maths"}})
	s.ok(features.LocalUserID, "board.create", "hw", map[string]any{"channel": "help", "name": "Homework help"})
	if res := s.raw(features.LocalUserID, "record.update", "help", map[string]any{"entity": nexus.EntityChannel,
		"set": map[string]any{"bridgeConnection": conn, "bridgeChannel": discordsim.Forum}}); res.Common.Code >= 300 {
		t.Fatalf("bridging the forum: %s %+v", res.Common.Message, res.Problems)
	}
	s.ok(ana, "channel.join", "help", nil)
	s.ok(ana, "message.post", "t-ana", map[string]any{"channel": "help", "board": "hw", "subject": "Cells", "text": "What do mitochondria do?", "tags": []any{"biology"}})
	var thread string
	until(t, "Ana's topic at Discord", func() bool {
		thread = str(s.get(ana, nexus.EntityMessage, "t-ana"), "outsideId")
		return !blank(thread)
	})
	if th := sim.Thread(thread); th.Name != "Cells" || len(th.AppliedTags) != 1 || th.AppliedTags[0] != discordsim.TagBiology {
		t.Fatalf("the thread at Discord: %+v", th)
	}
	topic := sim.PostTopic(discordsim.Dana, discordsim.Forum, "Fractions", "How do I add 1/2 and 1/3?", "maths")
	until(t, "Dana's topic here", func() bool {
		for _, r := range s.find(ana, nexus.EntityMessage, map[string]any{"channel": "help"}) {
			if str(r, "outsideId") == topic {
				return str(r, "subject") == "Fractions" && str(r, "tags") == "[maths]" && str(r, "board") == "hw"
			}
		}
		return false
	})
	time.Sleep(1500 * time.Millisecond)
	if n := len(s.find(ana, nexus.EntityMessage, map[string]any{"channel": "help"})); n != 2 {
		t.Fatalf("%d topics here, not 2 (an echo came back?)", n)
	}
}
