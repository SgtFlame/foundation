// Package contracttest is the suite every dns.zone@1 type passes (forge
// 23k-2): Azure DNS against its simulator and the DNS test server here.
package contracttest

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/dns"
)

// Caller calls one dns.zone operation of the type under test.
type Caller func(op string, args any) (json.RawMessage, error)

// Options say what the suite may change.
type Options struct {
	// Domain is a domain the account has no zone of; the suite makes it.
	Domain string
	// ByHand writes a record into the zone as somebody would by hand, in
	// the service's own pages.
	ByHand func(zone string, r dns.Record)
}

// Run runs the suite: check signs in; a zone is made once and found; each
// record type is written and read back the same, long texts too; applying
// again changes nothing; a dry run writes nothing; records made by hand
// are shown without an owner, kept, and taken only when asked; the
// domain's one SPF record keeps what others need; ours are removed and
// theirs are not.
func Run(t *testing.T, call Caller, o Options) {
	t.Helper()
	get := func(op string, args, into any) {
		t.Helper()
		raw, err := call(op, args)
		if err != nil {
			t.Fatalf("%s %v: %v", op, args, err)
		}
		if err := json.Unmarshal(raw, into); err != nil {
			t.Fatalf("%s: the result does not read: %v (%s)", op, err, raw)
		}
	}
	var ok struct{ OK bool }
	if get("check", map[string]any{}, &ok); !ok.OK {
		t.Fatal("check: not ok")
	}
	if _, err := call("zone.get", map[string]any{"name": o.Domain}); dns.Code(err) != connectors.CodeNotFound {
		t.Fatalf("zone.get of no zone: %v", err)
	}
	if _, err := call("zone.ensure", map[string]any{"name": "not a domain"}); dns.Code(err) != connectors.CodeInvalid {
		t.Fatalf("zone.ensure of no domain: %v", err)
	}
	for _, made := range []bool{true, false} {
		var z struct {
			Zone dns.Zone
			Made bool
		}
		if get("zone.ensure", map[string]any{"name": o.Domain}, &z); z.Made != made || z.Zone.Name != o.Domain || len(z.Zone.NameServers) == 0 {
			t.Fatalf("zone.ensure: %+v, made should be %v", z, made)
		}
	}
	var zs struct{ Zones []dns.Zone }
	if get("zone.list", map[string]any{}, &zs); !slices.ContainsFunc(zs.Zones, func(z dns.Zone) bool { return z.Name == o.Domain }) {
		t.Fatalf("zone.list: %+v", zs)
	}

	apply := func(a dns.ApplyArgs) dns.Applied {
		t.Helper()
		a.Zone = o.Domain
		var out dns.Applied
		get("records.apply", a, &out)
		return out
	}
	outcomes := func(a dns.Applied) (out []string) {
		for _, x := range a.Outcomes {
			out = append(out, x.Outcome)
		}
		return out
	}
	find := func(rs []dns.Record, name, typ string) *dns.Record {
		for i := range rs {
			if rs[i].Name == name && rs[i].Type == typ {
				return &rs[i]
			}
		}
		return nil
	}
	want := func(name, typ string, values ...string) dns.Want {
		return dns.Want{Record: dns.Record{Name: name, Type: typ, Values: values, Owner: "mail"}}
	}
	long := "k=" + string(slices.Repeat([]byte("0123456789"), 40))
	set := []dns.Want{
		want("@", "A", "192.0.2.1", "192.0.2.2"), want("@", "AAAA", "2001:db8::1"), want("@", "MX", "10 mail."+o.Domain, "20 mail2."+o.Domain),
		want("www", "CNAME", "web.example.net"), want("_sip._tcp", "SRV", "10 5 5060 sip.example.net"), want("@", "CAA", "0 issue letsencrypt.org"),
		want("sub", "NS", "ns1.example.net", "ns2.example.net"), want("key._domainkey", "TXT", long),
	}
	if dry := apply(dns.ApplyArgs{Set: set, Dry: true}); find(dry.Records, "www", "CNAME") != nil || dry.Outcomes[3].Outcome != dns.Made {
		t.Fatalf("a dry run: %+v", dry)
	}
	first := apply(dns.ApplyArgs{Set: set})
	for i, w := range set {
		r := find(first.Records, w.Name, w.Type)
		if first.Outcomes[i].Outcome != dns.Made || r == nil || r.Owner != "mail" || r.TTL != dns.DefaultTTL || len(r.Values) != len(w.Values) || !slices.Contains(r.Values, w.Values[0]) {
			t.Fatalf("%s %s: %+v %+v", w.Name, w.Type, first.Outcomes[i], r)
		}
	}
	if again := apply(dns.ApplyArgs{Set: set}); slices.ContainsFunc(outcomes(again), func(x string) bool { return x != dns.Same }) {
		t.Fatalf("applied again: %+v", again.Outcomes)
	}
	if ch := apply(dns.ApplyArgs{Set: []dns.Want{want("@", "A", "192.0.2.3")}}); ch.Outcomes[0].Outcome != dns.Changed || !slices.Equal(find(ch.Records, "@", "A").Values, []string{"192.0.2.3"}) {
		t.Fatalf("a changed set: %+v", ch)
	}

	o.ByHand(o.Domain, dns.Record{Name: "blog", Type: "CNAME", TTL: 600, Values: []string{"old.example.net"}})
	o.ByHand(o.Domain, dns.Record{Name: "@", Type: "TXT", TTL: 600, Values: []string{"proof=1", "v=spf1 include:_spf.example.net ~all"}})
	kept := apply(dns.ApplyArgs{Set: []dns.Want{want("blog", "CNAME", "new.example.net")}, Remove: []dns.Removal{{Name: "blog", Type: "CNAME"}}})
	if r := find(kept.Records, "blog", "CNAME"); !slices.Equal(outcomes(kept), []string{dns.Kept, dns.Kept}) || r == nil || r.Owner != "" || r.Values[0] != "old.example.net" {
		t.Fatalf("one made by hand: %+v %+v", kept.Outcomes, r)
	}
	taken := want("blog", "CNAME", "new.example.net")
	taken.Take = true
	if got := apply(dns.ApplyArgs{Set: []dns.Want{taken}}); find(got.Records, "blog", "CNAME").Owner != "mail" || find(got.Records, "blog", "CNAME").Values[0] != "new.example.net" {
		t.Fatalf("one taken over: %+v", got)
	}
	spf := "v=spf1 include:spf.example.org -all"
	shared := apply(dns.ApplyArgs{Set: []dns.Want{want("@", "TXT", spf)}})
	if r := find(shared.Records, "@", "TXT"); !slices.Contains(r.Values, "v=spf1 include:spf.example.org include:_spf.example.net ~all") || !slices.Contains(r.Values, "proof=1") || r.Owner != "" || len(r.Values) != 2 {
		t.Fatalf("the shared texts: %+v", r)
	}
	gone := apply(dns.ApplyArgs{Remove: []dns.Removal{{Name: "@", Type: "TXT", Values: []string{spf}}, {Name: "@", Type: "MX"}}})
	if r := find(gone.Records, "@", "TXT"); !slices.Contains(r.Values, "v=spf1 include:_spf.example.net ~all") || !slices.Contains(r.Values, "proof=1") || find(gone.Records, "@", "MX") != nil {
		t.Fatalf("after removing ours: %+v", gone.Records)
	}
	var list struct{ Records []dns.Record }
	if get("records.list", map[string]any{"zone": o.Domain}, &list); len(list.Records) != len(gone.Records) {
		t.Fatalf("records.list: %+v", list.Records)
	}
}
