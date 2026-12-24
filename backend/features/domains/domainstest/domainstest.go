// Package domainstest is the fixture for testing what looks after domains
// and what is built on it (forge 23k-2, 23k-3): the infrastructure app
// installed in the root tenant over in-process NATS and the DNS test
// server. Its clock is the test's, and its jobs are only asked for, never
// run.
package domainstest

import (
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/apps"
	"github.com/SgtFlame/foundation/backend/features/apps/branches"
	"github.com/SgtFlame/foundation/backend/features/apps/installs"
	"github.com/SgtFlame/foundation/backend/features/apps/manifests"
	appimpl "github.com/SgtFlame/foundation/backend/features/apps/services/appservice/impl"
	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/cognition/drafts"
	"github.com/SgtFlame/foundation/backend/features/cognition/engine"
	cognitionnodes "github.com/SgtFlame/foundation/backend/features/cognition/nodes"
	"github.com/SgtFlame/foundation/backend/features/cognition/traces"
	"github.com/SgtFlame/foundation/backend/features/connectors/adapter"
	"github.com/SgtFlame/foundation/backend/features/connectors/connections"
	"github.com/SgtFlame/foundation/backend/features/controlplane"
	"github.com/SgtFlame/foundation/backend/features/db"
	"github.com/SgtFlame/foundation/backend/features/dns"
	"github.com/SgtFlame/foundation/backend/features/dns/dnstest"
	"github.com/SgtFlame/foundation/backend/features/domains"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/jobs"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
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
)

// zones reaches a DNS test server directly.
type zones struct{ s adapter.Session }

func (zones) List(features.ServiceArgs) ([]connections.View, error) {
	return []connections.View{{ID: "dns"}}, nil
}

func (z zones) Call(_ features.ServiceArgs, _, op string, in json.RawMessage) (json.RawMessage, error) {
	return z.s.Call(adapter.Context{Context: context.Background(), Contract: dns.ContractRef, Operation: op}, op, in)
}

type nobody struct{}

func (nobody) LookupNS(_ context.Context, name string) ([]*net.NS, error) {
	return nil, &net.DNSError{Name: name, IsNotFound: true}
}

// Fixture is one deployment.
type Fixture struct {
	*testing.T
	Domains domains.Deps
	// DNS is a session of the DNS test server.
	DNS adapter.Session
	// At is what the clock says.
	At time.Time
	// Server is the NATS server.
	Server *natsd.Server
}

// New makes a fixture; more are its other contributions.
func New(t *testing.T, more ...func(reg *extensions.Registry)) *Fixture {
	t.Helper()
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
		jobDeps    jobs.Deps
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
	jobs.Contribute(reg, func() jobs.Deps { return jobDeps })
	for _, c := range more {
		c(reg)
	}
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
	b := bus.New(p)
	subs := subscribe.New(p, reg)
	nodeDeps = livenodes.Deps{Engine: eng, Bus: b, Subscriptions: subs, Store: p}
	draftDeps = drafts.Deps{Engine: eng, Projections: p}
	dataDeps = data.Deps{Projections: p, Bus: b}
	jobDeps = jobs.Deps{Projections: p, Bus: b}
	entityDeps = entities.Deps{Projections: p, DB: gdb, OnPublish: func(args features.ServiceArgs) error { return data.Follow(args, dataDeps) }}
	prefabDeps = prefabs.Deps{Projections: p, DB: gdb}
	appDeps = manifests.Deps{Projections: p, DB: gdb}
	installDep = installs.Deps{Projections: p, DB: gdb, Nodes: nodeDeps}
	branchDeps = branches.Deps{Projections: p}
	b.Resolve = installs.CommandFor(func() installs.Deps { return installDep }, livenodes.CommandFor(func() livenodes.Deps { return nodeDeps }))
	subs.Resolve = installs.QueryFor(func() installs.Deps { return installDep }, livenodes.QueryFor(func() livenodes.Deps { return nodeDeps }))
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	svc := appimpl.New(appimpl.WithDeps(func() appimpl.Deps {
		return appimpl.Deps{Projections: p, DB: gdb, Bus: b, Subscriptions: subs, Registry: reg}
	}))
	if err := controlplane.SeedApp(features.ServiceArgs{Ctx: ctx}, p, svc, b); err != nil {
		t.Fatal(err)
	}
	server := dnstest.New()
	sess, err := server.Impl().Open(adapter.Context{Context: ctx}, adapter.Connection{ID: "dns", Type: dnstest.TypeID})
	if err != nil {
		t.Fatal(err)
	}
	f := &Fixture{T: t, DNS: sess, At: time.Now(), Server: srv}
	f.Domains = domains.Deps{Records: dataDeps, Zones: zones{sess}, Resolver: server.Resolver(nobody{}), Now: func() time.Time { return f.At }}
	return f
}

// Control drives the DNS test server.
func (f *Fixture) Control(op string, a map[string]any) {
	f.Helper()
	raw, _ := json.Marshal(a)
	if _, err := f.DNS.Call(adapter.Context{Context: context.Background(), Contract: dnstest.ControlRef}, op, raw); err != nil {
		f.Fatal(err)
	}
}

// Zone is a domain's records, by name and type.
func (f *Fixture) Zone(domain string) map[string][]string {
	f.Helper()
	raw, err := f.DNS.Call(adapter.Context{Context: context.Background(), Contract: dns.ContractRef}, "records.list", json.RawMessage(`{"zone":"`+domain+`"}`))
	if err != nil {
		f.Fatal(err)
	}
	var got struct{ Records []dns.Record }
	_ = json.Unmarshal(raw, &got)
	out := map[string][]string{}
	for _, r := range got.Records {
		out[r.Name+" "+r.Type] = r.Values
	}
	return out
}

// Root is the root tenant's service.
func Root() features.ServiceArgs {
	return controlplane.RootArgs(features.ServiceArgs{Ctx: context.Background()})
}

// Super is a super administrator: until a policy is installed every user
// may do everything but what a type's own rules refuse.
func Super() features.ServiceArgs {
	return features.ServiceArgs{Ctx: context.Background(), Principal: features.Principal{Kind: features.PrincipalUser, UserID: 7, TenantID: features.RootTenantID}}
}
