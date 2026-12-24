package changes_test

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/apps"
	"github.com/SgtFlame/foundation/backend/features/apps/branches"
	"github.com/SgtFlame/foundation/backend/features/apps/installs"
	"github.com/SgtFlame/foundation/backend/features/apps/manifests"
	"github.com/SgtFlame/foundation/backend/features/apps/ops"
	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/cognition/drafts"
	"github.com/SgtFlame/foundation/backend/features/cognition/engine"
	cognitionnodes "github.com/SgtFlame/foundation/backend/features/cognition/nodes"
	"github.com/SgtFlame/foundation/backend/features/cognition/traces"
	connectorsnodes "github.com/SgtFlame/foundation/backend/features/connectors/nodes"
	"github.com/SgtFlame/foundation/backend/features/db"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/live"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/live/changes"
	"github.com/SgtFlame/foundation/backend/features/live/natsd"
	livenodes "github.com/SgtFlame/foundation/backend/features/live/nodes"
	"github.com/SgtFlame/foundation/backend/features/live/project"
	"github.com/SgtFlame/foundation/backend/features/live/subscribe"
	"github.com/SgtFlame/foundation/backend/features/records"
	"github.com/SgtFlame/foundation/backend/features/records/data"
	"github.com/SgtFlame/foundation/backend/features/records/entities"
	recordsnodes "github.com/SgtFlame/foundation/backend/features/records/nodes"
	"github.com/SgtFlame/foundation/backend/features/ui"
	uicomponents "github.com/SgtFlame/foundation/backend/features/ui/components"
	uinodes "github.com/SgtFlame/foundation/backend/features/ui/nodes"
	"github.com/SgtFlame/foundation/backend/features/ui/prefabs"
	"github.com/nats-io/nats.go/jetstream"
)

// fixture is a tenant with the Notes app: its note type (with a hidden
// read rule for private notes), a note.finish command, and a trigger that
// mails when a note is made.
type fixture struct {
	t    *testing.T
	srv  *natsd.Server
	reg  *extensions.Registry
	bus  *bus.Bus
	p    *project.Projections
	deps changes.Deps
	n    atomic.Int64
}

func setup(t *testing.T) *fixture {
	reg := extensions.NewRegistry()
	cognitionnodes.Contribute(reg)
	uinodes.Contribute(reg)
	if err := uicomponents.Contribute(reg); err != nil {
		t.Fatal(err)
	}
	var (
		nodeDeps   livenodes.Deps
		draftDeps  drafts.Deps
		entityDeps entities.Deps
		dataDeps   data.Deps
		prefabDeps prefabs.Deps
		appDeps    manifests.Deps
		installDep installs.Deps
		branchDeps branches.Deps
	)
	livenodes.Contribute(reg, func() livenodes.Deps { return nodeDeps })
	drafts.Contribute(reg, func() drafts.Deps { return draftDeps })
	entities.Contribute(reg, func() entities.Deps { return entityDeps })
	data.Contribute(reg, func() data.Deps { return dataDeps })
	recordsnodes.Contribute(reg, func() data.Deps { return dataDeps })
	prefabs.Contribute(reg, func() prefabs.Deps { return prefabDeps })
	manifests.Contribute(reg, func() manifests.Deps { return appDeps })
	installs.Contribute(reg, func() installs.Deps { return installDep })
	branches.Contribute(reg, func() branches.Deps { return branchDeps })
	ops.Contribute(reg)
	contributeTest(reg)
	gdb, err := db.Open(db.WithPath(filepath.Join(t.TempDir(), "test.db")))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(gdb, slices.Concat(cognition.Models(), records.Models(), ui.Models(), apps.Models())...); err != nil {
		t.Fatal(err)
	}
	srv := natsd.StartTest(t)
	p := project.New(srv.JS(), reg)
	t.Cleanup(p.Close)
	eng := engine.New(traces.In(gdb), reg, nil)
	eng.SetSource(drafts.Source{Store: p})
	f := &fixture{t: t, srv: srv, reg: reg, bus: bus.New(p), p: p}
	nodeDeps = livenodes.Deps{Engine: eng, Bus: f.bus, Subscriptions: subscribe.New(p, reg), Store: p}
	draftDeps = drafts.Deps{Engine: eng, Projections: p}
	dataDeps = data.Deps{Projections: p, Bus: f.bus}
	entityDeps = entities.Deps{Projections: p, DB: gdb, OnPublish: func(args features.ServiceArgs) error { return data.Follow(args, dataDeps) }}
	prefabDeps = prefabs.Deps{Projections: p, DB: gdb}
	appDeps = manifests.Deps{Projections: p, DB: gdb}
	installDep = installs.Deps{Projections: p, DB: gdb, Nodes: nodeDeps}
	branchDeps = branches.Deps{Projections: p}
	f.bus.Resolve = installs.CommandFor(func() installs.Deps { return installDep }, livenodes.CommandFor(func() livenodes.Deps { return nodeDeps }))
	f.deps = f.on(p, f.bus)
	f.notes()
	return f
}

func (f *fixture) on(p *project.Projections, b *bus.Bus) changes.Deps {
	return changes.Deps{Bus: b, Reg: f.reg, Records: data.Deps{Projections: p, Bus: b},
		JetStream: func(ctx context.Context, tenant uint64) (jetstream.JetStream, error) {
			return p.JetStreamFor(ctx, tenant)
		},
		TenantName: func(context.Context, uint64) string { return "Home" }}
}

// second is another process over the same JetStream.
func (f *fixture) second() changes.Deps {
	p := project.New(f.srv.JS(), f.reg)
	f.t.Cleanup(p.Close)
	b := bus.New(p)
	b.Resolve = f.bus.Resolve
	return f.on(p, b)
}

// contributeTest registers a stand-in for Call connector, which runs
// nothing here, and three commands: test.secret (it carries a secret),
// test.inner (the server's) and test.token (random each time).
func contributeTest(reg *extensions.Registry) {
	cognition.Nodes.Register(reg, cognition.NodeType{
		Descriptor: extensions.Descriptor{ID: connectorsnodes.Call, Source: "test"}, Title: "Call connector", Category: "Connectors", Effects: true, External: true,
		Description: "Sends a mail, for tests", Example: "Call mail.outbound's send",
		Examples: cognition.ConfigExample(connectorsnodes.Call, `{"contract":"mail.outbound@1","operation":"send","title":"Send","effect":"send"}`),
		Config:   json.RawMessage(`{"type":"object"}`),
		Pins:     cognition.Pins{In: []cognition.Pin{cognition.ExecPin(cognition.Then, "")}, Out: []cognition.Pin{cognition.ExecPin(cognition.Then, "")}},
		Run: func(*cognition.Exec, cognition.Values) (cognition.Values, string, error) {
			return nil, cognition.Then, nil
		},
	})
	schema := json.RawMessage(`{"type":"object"}`)
	command := func(id string, decide func(d live.Decision) ([]live.NewEvent, []live.Problem), more func(c *live.Command)) {
		c := live.Command{Descriptor: extensions.Descriptor{ID: id, Source: "test"}, Title: id, Description: id, Args: schema, Area: "app_test", TargetType: "thing", Projection: "test.thing", Action: "record.update", Events: []string{"set"}, Decide: decide}
		if more != nil {
			more(&c)
		}
		live.Commands.Register(reg, c)
	}
	set := func(v func() any) func(d live.Decision) ([]live.NewEvent, []live.Problem) {
		return func(live.Decision) ([]live.NewEvent, []live.Problem) {
			return []live.NewEvent{{Type: "set", Data: map[string]any{"value": v()}}}, nil
		}
	}
	command("test.set", set(func() any { return "x" }), nil)
	command("test.secret", set(func() any { return "x" }), func(c *live.Command) {
		c.Seal = func(live.Sealing) (json.RawMessage, *live.Problem) { panic("a preview must not seal") }
	})
	command("test.inner", set(func() any { return "x" }), func(c *live.Command) { c.Internal = true })
	var n atomic.Int64
	command("test.token", set(func() any { return fmt.Sprintf("tok-%d", n.Add(1)) }), nil)
	command("test.count", set(func() any { return n.Add(1) }), nil)
	command("test.stamp", set(func() any { return []any{time.Now().UTC(), fmt.Sprint(features.NewTSID())} }), nil)
	live.Projectors.Register(reg, live.Projector{Descriptor: extensions.Descriptor{ID: "test.thing", Source: "test"}, Title: "Things", Description: "Things", Area: "app_test", Types: []string{"thing"},
		Fold: func(x live.Fold) (json.RawMessage, error) { return x.Event.Data, nil }})
}

func person(id uint64) features.ServiceArgs {
	p := features.LocalPrincipal()
	p.UserID = id
	return features.ServiceArgs{Ctx: context.Background(), Principal: p}
}

func args() features.ServiceArgs { return person(features.LocalUserID) }

func (f *fixture) ok(typ, target string, a any) bus.Result {
	f.t.Helper()
	raw, _ := json.Marshal(a)
	res := f.bus.Execute(bus.Request{ServiceArgs: args(), ID: fmt.Sprintf("c%d", f.n.Add(1)), Type: typ, Target: target, Args: raw})
	if res.Common.Code >= 300 {
		f.t.Fatalf("%s: %s %+v", typ, res.Common.Message, res.Problems)
	}
	return res
}

func (f *fixture) wait(projector, key string, seq uint64) live.Projected {
	f.t.Helper()
	v, err := f.p.WaitFor(context.Background(), features.LocalTenantID, projector, key, seq, 3*time.Second)
	if err != nil || v.Seq < seq {
		f.t.Fatalf("%s %s did not reach %d: %v", projector, key, seq, err)
	}
	return v
}

func node(id, typ string, config map[string]any) map[string]any {
	n := map[string]any{"id": id, "type": typ, "position": map[string]any{"x": 0, "y": 0}}
	if config != nil {
		n["config"] = config
	}
	return n
}

func edges(specs ...string) []map[string]any {
	var out []map[string]any
	for _, s := range specs {
		from, to, _ := strings.Cut(s, " -> ")
		fn, fp, _ := strings.Cut(from, ".")
		tn, tp, _ := strings.Cut(to, ".")
		out = append(out, map[string]any{"from": map[string]any{"node": fn, "pin": fp}, "to": map[string]any{"node": tn, "pin": tp}})
	}
	return out
}

func (f *fixture) publishGraph(id string, g map[string]any) {
	f.t.Helper()
	res := f.ok("bp.import", id, map[string]any{"graph": g})
	var d drafts.Draft
	_ = json.Unmarshal(f.wait(drafts.DraftProjector, "graph."+id, res.Seq).Value, &d)
	res = f.ok("bp.publish", id, map[string]any{"rev": d.Rev})
	f.wait(drafts.PublishedProjector, "graph."+id, res.Seq)
}

func (f *fixture) notes() {
	f.t.Helper()
	own := "app:notes"
	f.ok("entity.create", "note", map[string]any{"name": "Note", "owner": own, "titleField": "title", "fields": []map[string]any{
		{"name": "title", "type": "text"}, {"name": "State", "type": "enum", "options": []any{map[string]any{"id": "open", "name": "Open"}, map[string]any{"id": "done", "name": "Finished"}}},
		{"name": "about", "type": "relation", "relation": map[string]any{"entity": "note"}},
		{"name": "secret", "type": "bool"}, {"name": "loud", "type": "formula", "formula": "upper(title ?? '')"}}})
	f.ok("entity.setAccess", "note", map[string]any{"access": map[string]any{"read": "record.secret != true"}})
	res := f.ok("entity.publish", "note", map[string]any{"rev": 2})
	f.wait(entities.PublishedProjector, "entity.note", res.Seq)
	f.publishGraph("cmd-notes-note-finish", map[string]any{"name": "Finish a note", "kind": "command", "owner": own,
		"nodes": []any{
			node("event", livenodes.OnCommand, nil),
			node("set", "data.expression", map[string]any{"expr": `{state: "done"}`, "type": "json"}),
			node("up", "records.update", map[string]any{"entity": "note"}),
		},
		"edges": edges("event.then -> up.then", "event.target -> up.id", "set.value -> up.set"),
		"spec": livenodes.CommandSpec{Command: "note.finish", Title: "Finish", Description: "Finishes a note",
			Args: json.RawMessage(`{"type":"object"}`), Area: "rec", TargetType: "note", Projection: data.Projector, Action: "record.update", Events: []string{"updated"}},
	})
	f.publishGraph("notes-mail", map[string]any{"name": "Mail it", "kind": livenodes.KindAction, "owner": own,
		"nodes": []any{node("event", cognition.EventCall, nil), node("send", connectorsnodes.Call, map[string]any{"contract": "mail.outbound@1", "operation": "send", "title": "Send mail", "effect": "send"})},
		"edges": edges("event.then -> send.then")})
	f.publishGraph("notes-onNote", map[string]any{"name": "On a note", "kind": livenodes.KindTrigger, "owner": own,
		"nodes": []any{node("event", "records.onChanged", map[string]any{"entity": "note", "events": []string{"created"}}), node("call", "flow.callGraph", map[string]any{"graph": "notes-mail"})},
		"edges": edges("event.then -> call.then")})
	f.ok("app.create", "", map[string]any{"name": "Notes"})
	f.ok("app.addEntity", "notes", map[string]any{"entity": "note"})
	f.ok("app.addRole", "notes", map[string]any{"id": "member", "actions": []string{"entity:note.*"}})
	f.ok("app.addCommand", "notes", map[string]any{"type": "note.finish", "graph": "cmd-notes-note-finish", "action": "entity:note.update"})
	seq := f.ok("app.addTrigger", "notes", map[string]any{"id": "onNote", "graph": "notes-onNote", "title": "Tell the team"}).Seq
	var d manifests.Draft
	_ = json.Unmarshal(f.wait(manifests.DraftProjector, "app.notes", seq).Value, &d)
	res = f.ok("app.publish", "notes", map[string]any{"rev": d.Rev})
	f.wait(manifests.VersionProjector, "appVersion."+apps.VersionID("notes", 1), res.Seq)
	res = f.ok("app.install", "notes", map[string]any{})
	f.wait(installs.Projector, "appInstall.notes", res.Seq)
}

func (f *fixture) note(id string, values map[string]any) {
	f.t.Helper()
	f.ok("record.create", id, map[string]any{"entity": "note", "values": values})
	if f.stored(id) == nil { // its number's event may be the commit's last
		f.t.Fatalf("note %s was not kept", id)
	}
}

// stored is a note as it is kept, whatever the read rule says.
func (f *fixture) stored(id string) map[string]any {
	f.t.Helper()
	if err := f.p.Settle(context.Background(), features.LocalTenantID, data.Projector); err != nil {
		f.t.Fatal(err)
	}
	v, _, _ := f.p.Get(context.Background(), features.LocalTenantID, data.Projector, "note."+id)
	var r map[string]any
	_ = json.Unmarshal(v.Value, &r)
	return r
}

// messages counts every message in every stream but the previews'.
func (f *fixture) messages() map[string]uint64 {
	f.t.Helper()
	out := map[string]uint64{}
	list := f.srv.JS().ListStreams(context.Background())
	for s := range list.Info() {
		if !strings.HasPrefix(s.Config.Name, "KV_") {
			out[s.Config.Name] = s.State.Msgs
		}
	}
	return out
}

func cmd(command, target string, a any) changes.Command {
	raw, _ := json.Marshal(a)
	return changes.Command{Command: command, Target: target, Args: raw}
}

func (f *fixture) show(cmds ...changes.Command) changes.Preview {
	f.t.Helper()
	p, fail := changes.Show(args(), f.deps, changes.PreviewArgs{Title: "A change", Commands: cmds, Actor: "claude-code"})
	if fail != nil {
		f.t.Fatalf("preview: %d %s", fail.Code, fail.Message)
	}
	return p
}

func (f *fixture) ready(cmds ...changes.Command) changes.Preview {
	f.t.Helper()
	p := f.show(cmds...)
	if p.Status != "ready" {
		f.t.Fatalf("not ready: %+v", p)
	}
	return p
}

func (f *fixture) apply(p changes.Preview) changes.Applied {
	f.t.Helper()
	a, fail := changes.Apply(args(), f.deps, changes.ApplyArgs{Preview: p.ID, Summary: p.Summary})
	if fail != nil {
		f.t.Fatalf("apply: %d %s %s", fail.Code, fail.ErrorCode, fail.Message)
	}
	return a
}
