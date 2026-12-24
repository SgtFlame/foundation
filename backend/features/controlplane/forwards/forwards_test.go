package forwards_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/controlplane"
	"github.com/SgtFlame/foundation/backend/features/controlplane/forwards"
	"github.com/SgtFlame/foundation/backend/features/domains/domainstest"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/infra"
	infraapply "github.com/SgtFlame/foundation/backend/features/infra/apply"
	"github.com/SgtFlame/foundation/backend/features/infra/infratest"
	infranodes "github.com/SgtFlame/foundation/backend/features/infra/nodes"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/records/data"
)

type fixture struct {
	*testing.T
	d     forwards.Deps
	apply infraapply.Deps
	sess  adapter.Session
	n     int
}

func newFixture(t *testing.T) *fixture {
	f := &fixture{T: t}
	df := domainstest.New(t, func(reg *extensions.Registry) {
		f.d.Reg = reg
		infra.Contribute(reg, func() infra.Deps { return f.d.Infra })
		infranodes.Contribute(reg, func() infranodes.Deps { return f.apply.Nodes })
		infraapply.Contribute(reg, func() infraapply.Deps { return f.apply })
	})
	rec := df.Domains.Records
	var err error
	if f.sess, err = infratest.New().Impl().Open(adapter.Context{Context: context.Background(), Args: domainstest.Root()}, adapter.Connection{ID: "c1", Type: infratest.TypeID, Tenant: features.RootTenantID}); err != nil {
		t.Fatal(err)
	}
	nodes := infranodes.Deps{Bus: rec.Bus, Data: rec, Compute: infratest.Compute{Session: f.sess}}
	f.d.Records = rec
	f.d.Infra = infra.Deps{Bus: rec.Bus, Store: rec.Projections, Compute: nodes.Compute, Actual: infraapply.RecordsActual(f.d.Reg, func() infranodes.Deps { return nodes })}
	f.apply = infraapply.Deps{Infra: f.d.Infra, Nodes: nodes}
	return f
}

func (f *fixture) do(typ, target string, a any) bus.Result {
	f.Helper()
	f.n++
	raw, _ := json.Marshal(a)
	res := f.d.Records.Bus.Execute(bus.Request{ServiceArgs: domainstest.Root(), ID: fmt.Sprintf("t%d", f.n), Type: typ, Target: target, Args: raw})
	if res.Common.Code >= 300 {
		f.Fatalf("%s: %s %+v", typ, res.Common.Message, res.Problems)
	}
	return res
}

func (f *fixture) record(entity, id string, values map[string]any) {
	f.Helper()
	f.do("record.create", id, map[string]any{"entity": entity, "values": values})
}

// refused fails unless err says what.
func refused(t *testing.T, err error, what string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), what) {
		t.Fatalf("got %v, wanted a refusal saying %q", err, what)
	}
}

func ptr[T any](v T) *T { return &v }

func change(port int, instance string) forwards.Change {
	return forwards.Change{Port: &port, Instance: &instance}
}

func TestForwardsAreChanged(t *testing.T) {
	f, me := newFixture(t), domainstest.Super()
	f.record(controlplane.EntityHost, "vm1", map[string]any{"name": "vm1"})
	f.record(controlplane.EntityHost, "vm2", map[string]any{"name": "vm2"})
	f.record(controlplane.EntityInstance, "mail1", map[string]any{"name": "Mail", "host": "vm1"})
	f.record(controlplane.EntityInstance, "mail2", map[string]any{"name": "Mail two", "host": "vm1"})
	f.record(controlplane.EntityInstance, "far", map[string]any{"name": "Far", "host": "vm2"})
	f.d.Facts = func(_ context.Context, host string) (json.RawMessage, bool, error) {
		all, _ := forwards.List(domainstest.Super(), forwards.Deps{Records: f.d.Records})
		if host != "vm1" || len(all) == 0 {
			return nil, false, nil
		}
		return json.RawMessage(`{"forwards":{"` + all[0].ID + `":{"state":"listening","connections":7}}}`), true, nil
	}

	_, err := forwards.Add(me, f.d, change(993, "Nobody"))
	refused(t, err, "there are Far, Mail, Mail two")
	_, err = forwards.Add(me, f.d, change(443, "mail"))
	refused(t, err, "belongs to the web server")
	bad := change(993, "mail")
	bad.AllowFrom = &[]string{"home"}
	_, err = forwards.Add(me, f.d, bad)
	refused(t, err, `"home" is not a network`)

	a, err := forwards.Add(me, f.d, change(993, "mail"))
	if err != nil {
		t.Fatal(err)
	}
	if a.Host != "vm1" || a.Instance != "mail1" || a.TargetPort != 993 || a.Mode != "tcp" || !a.Enabled || a.State != "waiting" || a.Internet != forwards.Unknown || a.Connections != 7 {
		t.Fatalf("added %+v", a)
	}
	_, err = forwards.Add(me, f.d, change(993, "mail two"))
	refused(t, err, "already goes to Mail")
	named := change(993, "mail two")
	named.ServerName = ptr("Mail.Two.example.")
	_, err = forwards.Add(me, f.d, named)
	refused(t, err, "only forwards by TLS name share a port")
	if _, err = forwards.Add(me, f.d, change(993, "far")); err != nil {
		t.Fatalf("the same port of another host: %v", err)
	}

	// By name, two share it
	if a, err = forwards.Edit(me, f.d, a.ID, forwards.Change{ServerName: ptr("mail.example")}); err != nil || a.Mode != "tlsName" {
		t.Fatalf("%+v %v", a, err)
	}
	b, err := forwards.Add(me, f.d, named)
	if err != nil || b.ServerName != "mail.two.example" {
		t.Fatalf("%+v %v", b, err)
	}
	_, err = forwards.Edit(me, f.d, b.ID, forwards.Change{ServerName: ptr("MAIL.example")})
	refused(t, err, "mail.example on port 993 already goes to Mail")
	_, err = forwards.Edit(me, f.d, "993", forwards.Change{Enabled: ptr(false)})
	refused(t, err, "say which by its id")
	_, err = forwards.Edit(me, f.d, b.ID, forwards.Change{Instance: ptr("far")})
	refused(t, err, "runs on another machine")

	if b, err = forwards.Edit(me, f.d, b.ID, forwards.Change{Port: ptr(995), Enabled: ptr(false)}); err != nil || b.State != "off" || b.Port != 995 {
		t.Fatalf("%+v %v", b, err)
	}
	if b, err = forwards.Edit(me, f.d, "995", forwards.Change{Enabled: ptr(true)}); err != nil || b.State != "waiting" {
		t.Fatalf("%+v %v", b, err)
	}
	if _, err = forwards.Remove(me, f.d, "995"); err != nil {
		t.Fatal(err)
	}
	if all, err := forwards.List(me, f.d); err != nil || len(all) != 2 || all[0].HostName != "vm1" || all[1].HostName != "vm2" {
		t.Fatalf("%+v %v", all, err)
	}

	// Another tenant's people have no part in it, and records are not
	// written past the tools
	other := me
	other.Principal.TenantID = 1
	_, err = forwards.List(other, f.d)
	refused(t, err, "Infrastructure tenant")
	raw, _ := json.Marshal(map[string]any{"entity": controlplane.EntityForward, "values": map[string]any{"host": "vm1", "port": 22, "instance": "mail1", "targetPort": 22}})
	if res := f.d.Records.Bus.Execute(bus.Request{ServiceArgs: me, ID: "past", Type: "record.create", Args: raw}); res.Common.Code < 300 {
		t.Fatal("a person wrote a forward's record")
	}
}

func TestOpenToTheInternet(t *testing.T) {
	f, me := newFixture(t), domainstest.Super()
	settle := func(projector string) {
		if err := f.d.Records.Projections.Settle(context.Background(), features.RootTenantID, projector); err != nil {
			t.Fatal(err)
		}
	}
	put := func(kind string, item map[string]any) {
		f.Helper()
		f.do("infra.config.put", infra.DefaultConfig, map[string]any{"kind": kind, "item": item})
	}
	config := func() infra.Config {
		settle(infra.ConfigProjector)
		v, _, _ := f.d.Records.Projections.Get(context.Background(), features.RootTenantID, infra.ConfigProjector, infra.ConfigType+"."+infra.DefaultConfig)
		var c infra.Config
		_ = json.Unmarshal(v.Value, &c)
		return c
	}
	commit := func() int {
		f.do("infra.config.commit", infra.DefaultConfig, map[string]any{"message": "test", "expect": config().Rev})
		return config().Head
	}
	drive := func(plan string) {
		f.Helper()
		for range 20 {
			settle(infraapply.ApplyProjector)
			v, _, _ := f.d.Records.Projections.Get(context.Background(), features.RootTenantID, infraapply.ApplyProjector, infraapply.ApplyType+"."+plan)
			var a infraapply.Apply
			_ = json.Unmarshal(v.Value, &a)
			if a.Status == infraapply.ApplyDone {
				return
			}
			for _, s := range a.Steps {
				if s.Status == infraapply.StepReady {
					if _, err := infraapply.RunStep(domainstest.Root(), f.apply, plan, s.ID); err != nil {
						f.Fatal(err)
					}
				}
			}
		}
		f.Fatal("the apply does not end")
	}
	ports := func() string {
		raw, err := infratest.Compute{Session: f.sess}.Call(domainstest.Root(), infra.Account{}, "host.list", map[string]any{})
		if err != nil {
			t.Fatal(err)
		}
		var l struct{ Hosts []infra.ProviderHost }
		_ = json.Unmarshal(raw, &l)
		return l.Hosts[0].InboundPorts
	}
	put("accounts", map[string]any{"id": "test", "name": "Test", "provider": "infratest", "connection": "c1"})
	put("sites", map[string]any{"id": "west", "name": "West", "account": "test", "region": "r1"})
	pool := map[string]any{"id": "main", "site": "west", "size": "m", "count": 1}
	put("hostPools", pool)
	put("profiles", map[string]any{"id": "mail", "name": "Mail", "kind": "container"})
	put("placements", map[string]any{"id": "mail", "profile": "mail", "sites": []map[string]any{{"site": "west", "count": 1}}})
	apply := func() {
		t.Helper()
		p, err := infra.MakePlan(domainstest.Root(), f.d.Reg, f.d.Infra, infra.DefaultConfig, commit())
		if err != nil || len(p.Refusals) > 0 {
			t.Fatal(err, p.Refusals)
		}
		f.do("infra.apply", p.ID, map[string]any{"plan": p.ID})
		drive(p.ID)
		settle(data.Projector)
	}
	apply()
	host := infra.RecordID(infra.HostID("west", "main", 1))
	found, err := data.Find(domainstest.Root(), f.d.Records, data.Query{Entity: controlplane.EntityInstance})
	if err != nil || len(found.Records) != 1 {
		t.Fatalf("instances %+v %v", found.Records, err)
	}
	var inst string
	_ = json.Unmarshal(found.Records[0]["_id"], &inst)
	_, err = forwards.Add(me, f.d, change(993, inst))
	refused(t, err, "is on no host yet")
	f.do("record.update", inst, map[string]any{"entity": controlplane.EntityInstance, "set": map[string]any{"host": host}}) // as its cluster does
	settle(data.Projector)
	added, err := forwards.Add(me, f.d, change(993, inst))
	if err != nil || added.Host != host {
		t.Fatalf("%+v %v", added, err)
	}
	_, err = forwards.Reachable(me, f.d, "993", true)
	refused(t, err, "does not say which ports it lets in")
	pool["inboundPorts"] = "80/tcp,443/tcp,51820/udp"
	put("hostPools", pool)
	_, err = forwards.Reachable(me, f.d, "993", true)
	refused(t, err, "does not say which ports it lets in") // the draft does, no version
	apply()
	put("sites", map[string]any{"id": "east", "name": "East", "account": "test", "region": "r2"})
	_, err = forwards.Reachable(me, f.d, "993", true)
	refused(t, err, "changes nobody committed")
	apply()

	// Opened, opened again, and closed
	r, err := forwards.Reachable(me, f.d, "993", true)
	if err != nil || r.Plan == "" || len(r.Steps) != 1 || r.Forward.Internet != forwards.Open {
		t.Fatalf("opened %+v %v", r, err)
	}
	drive(r.Plan)
	if p := ports(); p != "80/tcp,443/tcp,51820/udp,993/tcp" {
		t.Fatalf("the provider lets in %s", p)
	}
	if all, _ := forwards.List(me, f.d); len(all) != 1 || all[0].Internet != forwards.Open {
		t.Fatalf("%+v", all)
	}
	if r, err = forwards.Reachable(me, f.d, "993", true); err != nil || r.Plan != "" || len(r.Steps) != 0 {
		t.Fatalf("opened again %+v %v", r, err)
	}
	if r, err = forwards.Reachable(me, f.d, "993", false); err != nil {
		t.Fatal(err)
	}
	drive(r.Plan)
	if p := ports(); p != "80/tcp,443/tcp,51820/udp" {
		t.Fatalf("the provider lets in %s", p)
	}

	// Only private networks: opening it would let nobody in
	if _, err = forwards.Edit(me, f.d, "993", forwards.Change{AllowFrom: &[]string{"10.0.0.0/8"}}); err != nil {
		t.Fatal(err)
	}
	_, err = forwards.Reachable(me, f.d, "993", true)
	refused(t, err, "only private networks")
	if _, err = forwards.Edit(me, f.d, "993", forwards.Change{AllowFrom: &[]string{}}); err != nil {
		t.Fatal(err)
	}

	// A container the configuration does not name would be removed by the
	// plan: more than was asked, and the draft goes back to what it was
	f.record(controlplane.EntityInstance, "byhand", map[string]any{"name": "By hand", "host": host, "status": "running"})
	before := config()
	for range 2 { // the second is refused for the same reason, not for a draft the first left
		_, err = forwards.Reachable(me, f.d, "993", true)
		refused(t, err, "would do more")
	}
	if c := config(); c.Head != before.Head || len(infra.Diff(before.Draft, c.Draft)) > 0 {
		t.Fatalf("a refused change left the draft changed: head %d (was %d)", c.Head, before.Head)
	}
}
