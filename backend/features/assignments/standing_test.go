package assignments_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/assignments"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/connections"
	"github.com/SgtFlame/foundation/backend/features/jobs"
	"github.com/SgtFlame/foundation/backend/features/nexus"
	"github.com/SgtFlame/foundation/backend/features/records/entities"
)

// startWakes runs the wakes' follower and consumer for tenant 1, with the
// connections a test names.
func (f *fixture) startWakes(conns map[string]connections.Connection) {
	f.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	f.t.Cleanup(cancel)
	err := assignments.StartWakes(ctx, func() assignments.WakeDeps {
		return assignments.WakeDeps{Projections: f.p, Data: *f.data, Bus: f.bus,
			Connection: func(_ context.Context, _ uint64, id string) (connections.Connection, bool, error) {
				c, ok := conns[id]
				return c, ok, nil
			}}
	}, func() ([]uint64, error) { return []uint64{features.LocalTenantID}, nil }, time.Hour)
	if err != nil {
		f.t.Fatal(err)
	}
}

// standing gives Ana's standing assignment to a new agent with wakes.
func (f *fixture) standing(wakes []map[string]any, extra map[string]any) (string, string) {
	f.t.Helper()
	agent := f.agent("Watcher", "")
	args := map[string]any{"standing": true, "wakes": wakes}
	for k, v := range extra {
		args[k] = v
	}
	return f.give(agent, args), agent
}

// Forge 49f-1: a standing assignment has no deadline and a budget a day;
// after a turn it sleeps until its schedule is next due, and wakes then on
// its own, its turn told it woke on its schedule.
func TestStandingSchedule(t *testing.T) {
	f := setup(t)
	f.chat.hold(false)
	f.chat.push(say("Checked the lists."), say("Checked again."))
	at := time.Now().UTC().Add(-5*time.Minute + 4*time.Second).Truncate(time.Second)
	id, _ := f.standing([]map[string]any{{"kind": "schedule", "minutes": 5, "at": at.Format(time.RFC3339)}}, nil)
	a := f.status(id, "waiting", 1)
	due := at.Add(5 * time.Minute).Format(time.RFC3339)
	if a["standing"] != true || a["until"] != nil || fmt.Sprint(a["budgetUsd"]) != "1" || fmt.Sprint(a["budgetTurns"]) != "50" ||
		a["waitKind"] != "wakes" || a["waitUntil"] != due || fmt.Sprint(a["periodSpentTurns"]) != "1" {
		t.Fatalf("after turn 1: %v", a)
	}
	if p := f.prompt(0); !strings.Contains(p, "Standing: it wakes on a schedule every 5 minutes. Today: $0.00 of $1.00, 0 of 50 turns.") {
		t.Fatalf("turn 1's prompt: %s", p)
	}
	if s := f.chat.systems[0]; !strings.Contains(s, "This assignment is standing") {
		t.Fatalf("turn 1's rules: %s", s)
	}
	// its schedule wakes it; the next is five minutes on
	a = f.status(id, "waiting", 2)
	if a["waitUntil"] != at.Add(10*time.Minute).Format(time.RFC3339) || fmt.Sprint(a["periodSpentTurns"]) != "2" || fmt.Sprint(a["spentTurns"]) != "2" {
		t.Fatalf("after turn 2: %v", a)
	}
	if p := f.prompt(1); !strings.Contains(p, "You woke on its schedule") {
		t.Fatalf("turn 2's prompt: %s", p)
	}
	if c, _ := f.card(user(ana), id); !strings.Contains(fmt.Sprint(c["status"]), "Standing: asleep until something wakes it, next due") {
		t.Fatalf("its status: %v", c["status"])
	}
	// wakes are checked
	f.refused(user(ana), "assignments.create", "bad1", map[string]any{"goal": "x", "agentEntity": "bot", "agent": f.agent("B", ""), "standing": true,
		"wakes": []map[string]any{{"kind": "schedule", "minutes": 1}}}, "at most every 5 minutes")
	f.refused(user(ana), "assignments.create", "bad2", map[string]any{"goal": "x", "agentEntity": "bot", "agent": f.agent("C", ""), "standing": true,
		"wakes": []map[string]any{{"kind": "record", "entity": "asgAssignment"}}}, "not woken by assignments' own records")
	f.refused(user(ana), "assignments.create", "bad3", map[string]any{"goal": "x", "agentEntity": "bot", "agent": f.agent("D", ""),
		"wakes": []map[string]any{{"kind": "schedule", "minutes": 60}}}, "only a standing assignment has wakes")
	// nobody but the app wakes it
	f.refused(user(ana), "assignments.wake", id, map[string]any{"source": "record", "what": "x"}, "only the app wakes")
}

// A standing assignment's day: once its turns for the day are spent it
// sleeps until the next UTC day, and a steer waits for it; its turns are
// told in a digest enqueued for the day's end, not one by one.
func TestStandingDayBudget(t *testing.T) {
	f := setup(t)
	f.chat.hold(false)
	f.setting(`{"standingTurnsPerDay": 2}`)
	f.chat.push(toolCall("assignments.wait", `{"for":"time","minutes":0.02}`), say("Again shortly."), say("Second look."))
	id, _ := f.standing(nil, nil)
	a := f.status(id, "waiting", 2)
	day := time.Now().UTC().Format("2006-01-02")
	midnight := time.Now().UTC().Truncate(24 * time.Hour).Add(24 * time.Hour).Format(time.RFC3339)
	if a["waitKind"] != "period" || a["waitUntil"] != midnight || fmt.Sprint(a["periodSpentTurns"]) != "2" || a["periodStart"] != day+"T00:00:00Z" {
		t.Fatalf("its day spent: %v", a)
	}
	f.okOn(ana, "assignments.steer", assignments.EntityAssignment, id, map[string]any{"text": "Look at Rust too"})
	time.Sleep(2 * time.Second)
	if a := f.get(assignments.EntityAssignment, id); fmt.Sprint(a["turn"]) != "2" || fmt.Sprint(a["pendingSteers"]) != "1" {
		t.Fatalf("a steer ran it past its day: %v", a)
	}
	if j := f.job("asg-" + id + "-t3-w"); j.RunAt.UTC().Format(time.RFC3339) != midnight {
		t.Fatalf("its next turn: %+v", j)
	}
	if j := f.job("asg-" + id + "-digest-" + day); j.Graph != "" {
		t.Fatalf("a digest with no home thread: %+v", j)
	}
}

// A burst of record changes it watches is one turn that reads them all;
// changes it cannot read, that do not match, and its own are not wakes.
func TestStandingRecordWakes(t *testing.T) {
	f := setup(t)
	f.chat.hold(false)
	f.setting(`{"wakeSeconds": 1}`)
	res := f.doAs(user(owner), "entity.create", "lead", map[string]any{"name": "Lead", "titleField": "name", "fields": []map[string]any{
		{"name": "name", "type": "text"}, {"name": "stage", "type": "text"}}})
	if res.Common.Code >= 300 {
		t.Fatalf("the type: %s", res.Common.Message)
	}
	res = f.doAs(user(owner), "entity.publish", "lead", map[string]any{"rev": 1})
	if _, err := f.p.WaitFor(context.Background(), features.LocalTenantID, entities.PublishedProjector, "entity.lead", res.Seq, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	f.chat.push(say("Watching leads."))
	id, agent := f.standing([]map[string]any{{"kind": "record", "entity": "lead", "where": map[string]any{"stage": "hot"}}}, nil)
	f.status(id, "waiting", 1)
	f.startWakes(nil)
	// before its agent may read leads, a change is no wake
	mk := func(name, stage string) string {
		r := f.doAs(user(bo), "record.create", "", map[string]any{"entity": "lead", "values": map[string]any{"name": name, "stage": stage}})
		if r.Common.Code >= 300 {
			t.Fatalf("lead %s: %s", name, r.Common.Message)
		}
		return r.Target
	}
	mk("Unseen", "hot")
	time.Sleep(1500 * time.Millisecond)
	if a := f.get(assignments.EntityAssignment, id); fmt.Sprint(a["pendingSteers"]) != "0" {
		t.Fatalf("woken on a record its agent cannot read: %v", a)
	}
	aid, _ := strconv.ParseUint(agent, 10, 64)
	if _, err := f.pol.Grant(context.Background(), nil, authz.GrantArgs{AgentID: aid, RoleID: authz.RoleViewer, Resource: "tenant:1", By: owner}); err != nil {
		t.Fatal(err)
	}
	f.chat.push(say("Three hot leads came in."))
	ids := []string{mk("Acme", "hot"), mk("Globex", "hot"), mk("Initech", "cold"), mk("Umbrella", "hot")}
	f.status(id, "waiting", 2)
	p := f.prompt(1)
	if !strings.Contains(p, "## What woke you (3 since your last turn") || !strings.Contains(p, "record: lead "+ids[0]+" was created") ||
		strings.Contains(p, ids[2]) || strings.Contains(p, "Standing: it wakes on created or updated lead records") == false {
		t.Fatalf("turn 2's prompt: %s", p)
	}
	time.Sleep(1500 * time.Millisecond)
	if a := f.get(assignments.EntityAssignment, id); fmt.Sprint(a["turn"]) != "2" {
		t.Fatalf("the burst took more than one turn: %v", a)
	}
	if w := byKind(f.journal(id), "wake"); len(w) != 3 || w[0]["source"] != "record" || !strings.HasPrefix(fmt.Sprint(w[0]["ref"]), "lead/") {
		t.Fatalf("its wake entries: %v", w)
	}
}

// A connector event on a connection its asker may use wakes it; one on a
// connection that is someone else's own does not.
func TestStandingConnectorWakes(t *testing.T) {
	f := setup(t)
	f.chat.hold(false)
	f.setting(`{"wakeSeconds": 1}`)
	f.chat.push(say("Watching the feed."))
	wake := func(conn string) map[string]any {
		return map[string]any{"kind": "connector", "connection": conn, "contract": "feed.items", "event": "itemPublished"}
	}
	id, _ := f.standing([]map[string]any{wake("feed1"), wake("bos")}, nil)
	f.status(id, "waiting", 1)
	f.startWakes(map[string]connections.Connection{
		"feed1": {ID: "feed1", Type: "feed.rss", Owner: "tenant", Status: "ok"},
		"bos":   {ID: "bos", Type: "feed.rss", Owner: "user:" + sid(bo), Status: "ok"},
	})
	js, err := f.p.JetStreamFor(context.Background(), features.LocalTenantID)
	if err != nil {
		t.Fatal(err)
	}
	publish := func(conn, item string) {
		payload, _ := json.Marshal(map[string]any{"id": item, "title": "Launch HN: " + item})
		if err := connectors.PublishEvent(context.Background(), js, features.LocalTenantID, conn, "feed.items@1", "itemPublished", item, payload, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	f.chat.push(say("Read the new item."))
	publish("bos", "secret")
	publish("feed1", "widgets")
	f.status(id, "waiting", 2)
	if p := f.prompt(1); !strings.Contains(p, "## What woke you (1 since your last turn") || !strings.Contains(p, "itemPublished on connection feed1") ||
		!strings.Contains(p, "Launch HN: widgets") || strings.Contains(p, "secret") {
		t.Fatalf("turn 2's prompt: %s", p)
	}
}

// Every compactTurns turns the journal is compacted into the summary by
// the model, which later turns read.
func TestCompaction(t *testing.T) {
	f := setup(t)
	f.chat.hold(false)
	f.setting(`{"compactTurns": 2}`)
	f.chat.route("## Its journal since", say("Found three podcasts; pitches next."))
	f.chat.push(say("Found Go Time."), say("Found two more."))
	id := f.give(f.agent("Scout", ""), nil)
	f.eventually("the summary", func() bool {
		a := f.get(assignments.EntityAssignment, id)
		if a["summary"] == "Found three podcasts; pitches next." && fmt.Sprint(a["compactedTurn"]) == "2" {
			return true
		}
		return false
	})
	if j := byKind(f.journal(id), "system"); !strings.Contains(fmt.Sprint(j), "Compacted its journal up to turn 2") {
		t.Fatalf("its journal: %v", j)
	}
	f.refused(user(ana), "assignments.turn.summary", id, map[string]any{"summary": "x", "upTo": 1}, "only its agent")
}

// A standing assignment homed in a Nexus thread tells its day in a digest
// there, not each turn; the digest posts once and only when it took turns.
func TestStandingDigest(t *testing.T) {
	f := setup(t)
	f.chat.hold(false)
	agent := f.nexusHome()
	f.nx(ana, "message.post", "watch", map[string]any{"channel": "work", "text": "Keep an eye on new podcasts"})
	f.chat.push(say("Nothing new yet."))
	id := f.give(agent, map[string]any{"agentEntity": nexus.EntityAgent, "standing": true,
		"home": map[string]any{"kind": "nexusThread", "channel": "work", "id": "watch", "link": "workbench:nexusMessage/watch"}})
	f.status(id, "waiting", 1)
	day := time.Now().UTC().Format("2006-01-02")
	j := f.job("asg-" + id + "-digest-" + day)
	if j.Graph != "assignments-digest" || !j.RunAt.Equal(time.Now().UTC().Truncate(24*time.Hour).Add(24*time.Hour)) {
		t.Fatalf("its digest job: %+v", j)
	}
	if byID(f.thread("watch"), id+"-p1") != nil {
		t.Fatalf("a standing turn reported in its thread: %v", f.thread("watch"))
	}
	// the digest now, as its agent
	aid, _ := strconv.ParseUint(agent, 10, 64)
	ap, err := authz.AsAgent(context.Background(), user(ana).Principal, aid)
	if err != nil {
		t.Fatal(err)
	}
	as := features.ServiceArgs{Ctx: context.Background(), Principal: ap}
	app := features.ServiceArgs{Ctx: context.Background(), Principal: features.AppPrincipal(features.LocalTenantID, assignments.AppID)}
	if _, err := f.runner.Enqueue(app, jobs.Request{ID: "digest-now", Graph: "assignments-digest", App: assignments.AppID, As: as.Principal.Ref(),
		Inputs: json.RawMessage(fmt.Sprintf(`{"assignment":%q,"day":%q}`, id, day))}); err != nil {
		t.Fatal(err)
	}
	var post map[string]any
	f.eventually("the digest", func() bool { post = byID(f.thread("watch"), id+"-d"+day); return post != nil })
	if txt := fmt.Sprint(post["text"]); !strings.Contains(txt, "Daily digest, "+day+"**: 1 turn, 0 wakes") || !strings.Contains(txt, "**Turn 1**: Nothing new yet.") {
		t.Fatalf("the digest: %s", txt)
	}
}
