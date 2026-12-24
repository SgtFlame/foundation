package domains_test

import (
	"context"
	"encoding/json"
	"github.com/SgtFlame/foundation/backend/features/domains/domainstest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/domains"
	"github.com/SgtFlame/foundation/backend/features/jobs"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
)

type fixture struct {
	*domainstest.Fixture
	d domains.Deps
}

func newFixture(t *testing.T) *fixture {
	f := domainstest.New(t)
	return &fixture{f, f.Domains}
}

func root() features.ServiceArgs  { return domainstest.Root() }
func super() features.ServiceArgs { return domainstest.Super() }

func (f *fixture) control(op string, a map[string]any) { f.Helper(); f.Control(op, a) }
func (f *fixture) zone() map[string][]string           { f.Helper(); return f.Zone("example.test") }

func (f *fixture) check() domains.Domain {
	f.Helper()
	dom, err := domains.Check(root(), f.d, "example_test")
	if err != nil {
		f.Fatal(err)
	}
	return dom
}

// asked are the ids of the domain's checks asked for.
func (f *fixture) asked() []string {
	f.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p := f.d.Records.Projections
	if s, ok := any(p).(interface {
		Settle(context.Context, uint64, string) error
	}); ok {
		_ = s.Settle(ctx, features.RootTenantID, jobs.Projector)
	}
	entries, err := p.Watch(ctx, features.RootTenantID, jobs.Projector, ">")
	if err != nil {
		f.Fatal(err)
	}
	var out []string
	for e := range entries {
		if e == nil {
			break
		}
		var j jobs.Job
		if json.Unmarshal(e.Value.Value, &j) == nil {
			if j.Graph != domains.CheckGraph || j.As.Kind != features.PrincipalService || j.Request.Key != "domain-example_test" {
				f.Fatalf("%+v", j)
			}
			out = append(out, j.ID)
		}
	}
	return out
}

func (f *fixture) must(d domains.Domain, err error) domains.Domain {
	f.Helper()
	if err != nil {
		f.Fatal(err)
	}
	return d
}

func refused(t *testing.T, err error, words string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), words) {
		t.Fatalf("want a refusal saying %q, got %v", words, err)
	}
}

func TestDomain(t *testing.T) {
	f := newFixture(t)
	f.must(domains.Add(super(), f.d, "Example.test.", ""))
	f.must(domains.Add(super(), f.d, "example.test", "")) // twice is once
	if n := len(f.asked()); n != 1 {
		t.Fatalf("%d checks asked for", n)
	}

	dom := f.check()
	if dom.State != domains.Waiting || len(dom.NameServers) != 2 || dom.Note == "" {
		t.Fatalf("%+v", dom)
	}
	if d := dom.NextAt.Sub(f.At); d <= 0 || d > 5*time.Minute {
		t.Fatalf("a waiting domain is checked in %s", d)
	}
	before := len(f.asked())
	if f.check(); len(f.asked()) != before {
		t.Fatal("two checks at one time asked for two next ones")
	}
	f.At = f.At.Add(72 * time.Hour)
	if dom = f.check(); dom.NextAt.Sub(f.At) > time.Hour {
		t.Fatal(dom.NextAt.Sub(f.At))
	}

	f.control("delegate", map[string]any{"zone": "example.test", "nameServers": []string{"ns1.dns.test", "ns.old.test"}})
	if dom = f.check(); dom.State != domains.Waiting || !strings.Contains(dom.Note, "beside") {
		t.Fatalf("%+v", dom)
	}
	f.control("delegate", map[string]any{"zone": "example.test"})
	if dom = f.check(); dom.State != domains.Live || dom.LiveAt == nil || dom.Note != "" {
		t.Fatalf("%+v", dom)
	}

	// The provider refusing is written down, and put right by itself
	f.control("fail", map[string]any{"operation": "records.apply", "kind": connectors.CodeAuth})
	if dom = f.check(); dom.State != domains.Problem || !strings.Contains(dom.Note, "refused") || dom.LiveAt == nil {
		t.Fatalf("%+v", dom)
	}
	if dom = f.check(); dom.State != domains.Live {
		t.Fatalf("%+v", dom)
	}
}

func TestRecords(t *testing.T) {
	f := newFixture(t)
	f.must(domains.Add(super(), f.d, "example.test", ""))
	f.check()
	f.control("put", map[string]any{"zone": "example.test", "name": "www", "type": "A", "values": []string{"192.0.2.1"}})
	f.control("put", map[string]any{"zone": "example.test", "name": "@", "type": "TXT", "values": []string{"v=spf1 include:old.test ~all", "proof=1"}})

	// A record made by hand stands until a person replaces what they saw
	f.must(domains.SetRecord(super(), f.d, "example.test", domains.Need{Name: "www", Type: "a", Values: []string{"192.0.2.9"}}, nil))
	dom := f.check()
	if dom.Attention != 1 || len(dom.Records) != 1 || dom.Records[0].State != domains.Blocked || !slices.Equal(dom.Records[0].Found, []string{"192.0.2.1"}) {
		t.Fatalf("%+v", dom)
	}
	_, err := domains.TakeOver(super(), f.d, "example.test", "www", "A", []string{"192.0.2.77"})
	refused(t, err, "changed since you looked")
	f.must(domains.TakeOver(super(), f.d, "example.test", "www", "A", []string{"192.0.2.1"}))
	if dom = f.check(); dom.Attention != 0 || dom.Wants[0].Take || !slices.Equal(f.zone()["www A"], []string{"192.0.2.9"}) {
		t.Fatalf("%+v %v", dom, f.zone())
	}

	// What mail needs joins the domain's one SPF record, and leaves it
	f.must(domains.SetNeeds(root(), f.d, "example.test", "mail", []domains.Need{
		{Name: "@", Type: "TXT", Values: []string{"v=spf1 include:mail.test -all"}},
		{Name: "sel._domainkey", Type: "CNAME", Values: []string{"sel.mail.test"}}}))
	dom = f.check()
	if spf := f.zone()["@ TXT"]; len(spf) != 2 || !strings.Contains(spf[0]+spf[1], "include:mail.test") || !strings.Contains(spf[0]+spf[1], "include:old.test") || dom.Attention != 0 {
		t.Fatalf("%v %+v", spf, dom)
	}
	if len(dom.Others) != 1 || !slices.Equal(dom.Others[0].Values, []string{"proof=1"}) {
		t.Fatalf("%+v", dom.Others)
	}
	_, err = domains.SetRecord(super(), f.d, "example.test", domains.Need{Name: "sel._domainkey", Type: "CNAME", Values: []string{"evil.test"}}, nil)
	refused(t, err, "kept for mail")
	_, err = domains.RemoveRecord(super(), f.d, "example.test", "sel._domainkey", "CNAME", false, nil)
	refused(t, err, "needed by mail")
	refused(t, domains.Remove(super(), f.d, "example.test"), "used by mail")
	f.must(domains.SetNeeds(root(), f.d, "example.test", "mail", nil))
	dom = f.check()
	if z := f.zone(); z["sel._domainkey CNAME"] != nil || strings.Contains(strings.Join(z["@ TXT"], ""), "mail.test") || !strings.Contains(strings.Join(z["@ TXT"], ""), "include:old.test") || len(dom.Gone) != 0 {
		t.Fatalf("%v %+v", z, dom.Gone)
	}

	// One made by hand is removed only when that is said
	_, err = domains.RemoveRecord(super(), f.d, "example.test", "@", "TXT", false, nil)
	refused(t, err, "not made by Axiom")
	f.must(domains.RemoveRecord(super(), f.d, "example.test", "www", "A", false, nil))
	if f.check(); f.zone()["www A"] != nil {
		t.Fatal(f.zone())
	}

	// Stopping leaves the zone, and the checks end
	f.must(domains.SetRecord(super(), f.d, "example.test", domains.Need{Name: "app", Type: "A", Values: []string{"192.0.2.3"}}, nil))
	f.check()
	if err := domains.Remove(super(), f.d, "example.test"); err != nil {
		t.Fatal(err)
	}
	n := len(f.asked())
	if dom := f.check(); dom.Name != "" || len(f.asked()) != n || f.zone()["app A"] == nil {
		t.Fatalf("%+v %v", dom, f.zone())
	}
}

func TestWhoMay(t *testing.T) {
	f := newFixture(t)
	nobody := features.ServiceArgs{Ctx: context.Background(), Principal: features.AnonymousPrincipal()}
	if _, err := domains.Add(nobody, f.d, "example.test", ""); err == nil {
		t.Fatal("a visitor added a domain")
	}
	f.must(domains.Add(super(), f.d, "example.test", ""))
	if _, err := domains.Check(super(), f.d, "example_test"); err == nil {
		t.Fatal("a person ran the job's check")
	}
	// Nobody writes the record by hand, whatever their role
	raw := json.RawMessage(`{"entity":"infraDomain","set":{"wants":[]}}`)
	if res := f.d.Records.Bus.Execute(bus.Request{ServiceArgs: super(), ID: "by-hand", Type: "record.update", Target: "example_test", Args: raw}); res.Common.Code < 300 {
		t.Fatal("a person wrote the record by hand")
	}
}

func TestSweep(t *testing.T) {
	f := newFixture(t)
	f.must(domains.Add(super(), f.d, "example.test", ""))
	f.check()
	n := len(f.asked())
	if err := domains.Sweep(context.Background(), f.d); err != nil || len(f.asked()) != n {
		t.Fatal("a check not yet due was asked for again", err)
	}
	f.At = f.At.Add(3 * time.Hour)
	for range 2 { // two processes
		if err := domains.Sweep(context.Background(), f.d); err != nil {
			t.Fatal(err)
		}
	}
	if len(f.asked()) != n+1 {
		t.Fatalf("%d checks, had %d", len(f.asked()), n)
	}
}
