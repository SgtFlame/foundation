// Package domains is how Axiom looks after an internet domain (forge
// 23k-2, documentation/Domains.md): an infraDomain record of the root
// tenant holds the records a domain needs, by who needs them, and a keyed
// job brings the domain's zone at its DNS provider in step through
// dns.zone@1, looks whether the world uses that zone, and writes down what
// it found. A super administrator changes it through the domain.* tools;
// a feature that needs records (mail) says so with Need.
package domains

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/connections"
	"github.com/SgtFlame/foundation/backend/features/dns"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/live"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/logging"
	"github.com/SgtFlame/foundation/backend/features/records/data"
)

var log = logging.In("domains")

const (
	source = "domains"
	// Entity is the domains' record type, of the infrastructure app.
	Entity = "infraDomain"
	// Action is what every change needs, on app.
	Action = "domain.manage"
	// Person is who needs a record somebody asked for by hand.
	Person = "person"
)

// The states of a domain.
const (
	New     = "new"
	Waiting = "waiting"
	Live    = "live"
	Problem = "problem"
)

// The states of a needed record.
const (
	Right   = "right"
	Blocked = "blocked"
	Missing = "missing"
)

// Resolver looks up the name servers the world sees of a domain.
type Resolver interface {
	LookupNS(ctx context.Context, name string) ([]*net.NS, error)
}

// Zones reaches the DNS providers through the root tenant's connections.
type Zones interface {
	// List is the connections of a type implementing the contract.
	List(args features.ServiceArgs) ([]connections.View, error)
	// Call runs one of the contract's operations on one.
	Call(args features.ServiceArgs, connection, op string, in json.RawMessage) (json.RawMessage, error)
}

// Bus is Zones over the connector bus, for dns.zone@1 unless it names
// another contract.
type Bus struct {
	connections.Deps
	Contract string
}

func (b Bus) contract() string { return or(b.Contract, dns.ContractRef) }

// List is the root tenant's connections for the contract.
func (b Bus) List(args features.ServiceArgs) ([]connections.View, error) {
	return connections.List(args, b.Deps, "", b.contract())
}

// Call runs an operation on a connection. One the provider refused
// before is tried again first: a new account can take minutes to be known,
// and nobody should have to say that it is.
func (b Bus) Call(args features.ServiceArgs, connection, op string, in json.RawMessage) (json.RawMessage, error) {
	if b.Dispatcher == nil {
		return nil, connectors.Errorf(connectors.CodeUnavailable, "there is no connector bus here")
	}
	if c, ok, err := connections.Get(args.Context(), b.Projections, args.Principal.TenantID, connection); err == nil && ok && c.Status == connections.StatusError {
		switch r, err := connections.Test(args, b.Deps, connection); {
		case err != nil:
			return nil, err
		case r.Error != nil:
			return nil, r.Error
		}
	}
	out, e := b.Dispatcher.Call(args, connectors.Call{Contract: b.contract(), Operation: op, Connection: connection, Args: in})
	if e != nil {
		return nil, e
	}
	return out, nil
}

// Deps are what looking after domains needs.
type Deps struct {
	Records  data.Deps
	Zones    Zones
	Resolver Resolver
	// Now is the clock (time.Now when nil).
	Now func() time.Time
}

func (d Deps) now() time.Time {
	if d.Now != nil {
		return d.Now().UTC()
	}
	return time.Now().UTC()
}

// Need is a record a domain needs, by who needs it.
type Need struct {
	Name   string   `json:"name"`
	Type   string   `json:"type"`
	TTL    int      `json:"ttl,omitempty"`
	Values []string `json:"values"`
	By     string   `json:"by"`
	// Take replaces one made by hand at the next check, once.
	Take bool `json:"take,omitempty"`
}

func (n Need) key() string { return n.Name + " " + n.Type }

func (n Need) same(o Need) bool {
	return n.key() == o.key() && n.By == o.By && n.TTL == o.TTL && n.Take == o.Take && slices.Equal(n.Values, o.Values)
}

// Found is what the last check found of a needed record, or of another
// record of the zone.
type Found struct {
	Key    string   `json:"key"`
	Name   string   `json:"name"`
	Type   string   `json:"type"`
	TTL    int      `json:"ttl,omitempty"`
	Values []string `json:"values"`
	By     string   `json:"by,omitempty"`
	State  string   `json:"state,omitempty"`
	Found  []string `json:"found,omitempty"`
	Why    string   `json:"why,omitempty"`
}

// Domain is an infraDomain record.
type Domain struct {
	ID          string        `json:"_id"`
	Seq         uint64        `json:"-"`
	CreatedAt   time.Time     `json:"_createdAt"`
	Name        string        `json:"name"`
	Connection  string        `json:"connection"`
	State       string        `json:"state"`
	Note        string        `json:"note"`
	NameServers []string      `json:"nameServers"`
	SeenServers []string      `json:"seenServers"`
	Wants       []Need        `json:"wants"`
	Gone        []dns.Removal `json:"gone"`
	Records     []Found       `json:"records"`
	Others      []Found       `json:"others"`
	Attention   int           `json:"attention"`
	CheckedAt   *time.Time    `json:"checkedAt"`
	NextAt      *time.Time    `json:"nextAt"`
	LiveAt      *time.Time    `json:"liveAt"`
}

// IDOf is a domain's record id: a domain has no underscore, so two
// domains never share one.
func IDOf(name string) string { return strings.ReplaceAll(name, ".", "_") }

// ContributeAccess declares the domain resource type.
func ContributeAccess(reg *extensions.Registry) {
	authz.ResourceTypes.Register(reg, authz.ResourceType{
		Descriptor: extensions.Descriptor{ID: "domain", Source: source, Order: 96}, Title: "Domains", Parent: "app",
		Actions: []authz.Action{
			{Name: "manage", Title: "Add domains whose DNS Axiom keeps, and change their records", Class: authz.ClassAdmin, On: authz.OnApp},
		},
	})
}

// May says whether the caller may look after domains.
func May(args features.ServiceArgs) error {
	return authz.Check(args.Context(), args.Principal, Action, "app").Err(Action, "app")
}

// root is the root tenant's service principal, which every record and
// provider call here is made as once the caller was checked.
func root(args features.ServiceArgs) features.ServiceArgs {
	return features.ServiceArgs{Ctx: args.Context(), Principal: features.ServicePrincipal(features.RootTenantID), Meta: args.Meta}
}

func refuse(code, format string, a ...any) error { return log.Code(code).Errorf(format, a...) }

// Get reads a domain by its name.
func Get(args features.ServiceArgs, d Deps, name string) (Domain, error) {
	name, err := dns.ZoneName(name)
	if err != nil {
		return Domain{}, err
	}
	out, ok, err := read(root(args), d, IDOf(name))
	if err != nil {
		return Domain{}, err
	}
	if !ok {
		return Domain{}, refuse("domain_not_found", "Axiom does not look after %s: add it first", name)
	}
	return out, nil
}

func read(args features.ServiceArgs, d Deps, id string) (Domain, bool, error) {
	if d.Records.Projections == nil {
		return Domain{}, false, refuse("no_domains", "there are no records here to keep domains in")
	}
	if _, ps := data.Entity(args, d.Records.Projections, Entity); ps != nil {
		return Domain{}, false, refuse("no_domains", "domains are kept in the Infrastructure tenant, which this server does not have (serve --control-plane)")
	}
	r, _, err := data.Get(args, d.Records, Entity, id)
	if err != nil {
		return Domain{}, false, log.Wrap(err)
	}
	if r == nil {
		return Domain{}, false, nil
	}
	return of(r)
}

func of(r data.Record) (Domain, bool, error) {
	raw, err := json.Marshal(r)
	if err != nil {
		return Domain{}, false, log.Wrap(err)
	}
	var out Domain
	if err := json.Unmarshal(raw, &out); err != nil {
		return Domain{}, false, log.Wrap(err)
	}
	out.Seq = r.Seq()
	return out, true, nil
}

// command sends a record command as the root tenant's service.
func (d Deps) command(args features.ServiceArgs, typ, id string, a map[string]any) bus.Result {
	a["entity"] = Entity
	raw, _ := json.Marshal(a)
	return d.Records.Bus.Execute(bus.Request{ServiceArgs: args, ID: "domain-" + strconv.FormatUint(features.NewTSID(), 10), Type: typ, Target: id, Args: raw, Actor: source})
}

func problemOf(res bus.Result, code string) bool {
	return res.Common.ErrorCode == code || slices.ContainsFunc(res.Problems, func(p live.Problem) bool { return p.Code == code })
}

// change writes what set makes of a domain as it is now, again while
// somebody else changes it meanwhile. A domain that is gone is left so.
func (d Deps) change(args features.ServiceArgs, id string, set func(Domain) (map[string]any, error)) (Domain, error) {
	for range 6 {
		cur, ok, err := read(args, d, id)
		if err != nil || !ok {
			return cur, err
		}
		s, err := set(cur)
		if err != nil || len(s) == 0 {
			return cur, err
		}
		res := d.command(args, "record.update", id, map[string]any{"expect": cur.Seq, "set": s})
		if res.Common.Code < 300 {
			_, _ = d.Records.Projections.WaitFor(args.Context(), features.RootTenantID, "records.record", Entity+"."+id, res.Seq, 5*time.Second)
			out, _, err := read(args, d, id)
			return out, err
		}
		if !problemOf(res, "record_changed") && res.Common.Code != http.StatusConflict {
			return cur, refuse("domain_refused", "cannot change %s: %s", cur.Name, said(res))
		}
		_ = d.Records.Projections.Settle(args.Context(), features.RootTenantID, "records.record")
	}
	return Domain{}, refuse("domain_busy", "the domain kept changing: try again")
}

func said(res bus.Result) string {
	if len(res.Problems) > 0 {
		return res.Problems[0].Message
	}
	return res.Common.Message
}

// connection is the DNS connection to use: the one given, or the only one
// there is.
func (d Deps) connection(args features.ServiceArgs, id string) (string, error) {
	all, err := d.Zones.List(args)
	if err != nil {
		return "", log.Wrap(err)
	}
	if id != "" {
		if !slices.ContainsFunc(all, func(c connections.View) bool { return c.ID == id }) {
			return "", refuse("no_dns_connection", "the Infrastructure tenant has no DNS connection %s", id)
		}
		return id, nil
	}
	switch len(all) {
	case 0:
		return "", refuse("no_dns_connection", "the Infrastructure tenant has no DNS connection yet: run scripts/mail-setup.sh, or add one of the type Azure DNS")
	case 1:
		return all[0].ID, nil
	}
	names := []string{}
	for _, c := range all {
		names = append(names, fmt.Sprintf("%s (%s)", c.Name, c.ID))
	}
	return "", refuse("which_dns_connection", "say which DNS connection keeps it: %s", strings.Join(names, ", "))
}

// Add starts looking after a domain: its zone is made at its first check,
// which is asked for at once. One already looked after is given back.
func Add(args features.ServiceArgs, d Deps, name, connection string) (Domain, error) {
	if err := May(args); err != nil {
		return Domain{}, err
	}
	name, err := dns.ZoneName(name)
	if err != nil {
		return Domain{}, err
	}
	r, id := root(args), IDOf(name)
	cur, ok, err := read(r, d, id)
	if err != nil || ok {
		return cur, err
	}
	if connection, err = d.connection(r, connection); err != nil {
		return Domain{}, err
	}
	res := d.command(r, "record.create", id, map[string]any{"values": map[string]any{
		"name": name, "connection": connection, "state": New, "attention": 0, "nextAt": d.now()}})
	if res.Common.Code >= 300 {
		// Somebody else may have added it at the same moment
		_ = d.Records.Projections.Settle(args.Context(), features.RootTenantID, "records.record")
		if cur, ok, err := read(r, d, id); err == nil && ok {
			return cur, nil
		}
		return Domain{}, refuse("domain_refused", "cannot add %s: %s", name, said(res))
	}
	_, _ = d.Records.Projections.WaitFor(args.Context(), features.RootTenantID, "records.record", Entity+"."+id, res.Seq, 5*time.Second)
	log.Info(args.Context(), "%s is looked after from now on", name)
	if err := d.ask(r, id); err != nil {
		return Domain{}, err
	}
	cur, _, err = read(r, d, id)
	return cur, err
}

// Remove stops looking after a domain. Its zone and every record in it
// stay as they are, so nothing that uses the domain breaks.
func Remove(args features.ServiceArgs, d Deps, name string) error {
	if err := May(args); err != nil {
		return err
	}
	cur, err := Get(args, d, name)
	if err != nil {
		return err
	}
	for _, w := range cur.Wants {
		if w.By != Person {
			return refuse("domain_in_use", "%s is used by %s: turn that off first", cur.Name, w.By)
		}
	}
	res := d.command(root(args), "record.delete", cur.ID, map[string]any{"expect": cur.Seq})
	if res.Common.Code >= 300 && !problemOf(res, "record_not_found") {
		return refuse("domain_refused", "cannot stop looking after %s: %s", cur.Name, said(res))
	}
	log.Info(args.Context(), "%s is no longer looked after; its zone stays", cur.Name)
	return nil
}

// normal is a need as the zone writes it.
func normal(n Need) (Need, error) {
	r, err := dns.Normalize(dns.Record{Name: n.Name, Type: n.Type, TTL: n.TTL, Values: n.Values})
	if err != nil {
		return n, err
	}
	n.Name, n.Type, n.TTL, n.Values = r.Name, r.Type, r.TTL, r.Values
	return n, nil
}

// withNeeds is what a domain holds once who needs exactly these records
// among those pick chooses: what was needed before and is not any more is
// to be removed, unless somebody else needs it too.
func withNeeds(cur Domain, who string, needs []Need, pick func(Need) bool) (map[string]any, error) {
	kept, dropped := []Need{}, []Need{}
	for _, w := range cur.Wants {
		if w.By != who || !pick(w) {
			kept = append(kept, w)
			continue
		}
		if !slices.ContainsFunc(needs, w.same) {
			dropped = append(dropped, w)
		}
	}
	for _, n := range needs {
		for _, w := range kept {
			clash := w.Name == n.Name && (w.Type == n.Type && n.Type != "TXT" || w.Type != n.Type && (w.Type == "CNAME" || n.Type == "CNAME"))
			if clash && !(w.Type == n.Type && slices.Equal(w.Values, n.Values)) {
				return nil, refuse("record_needed", "%s %s of %s is kept for %s already", w.Type, w.Name, cur.Name, w.By)
			}
		}
	}
	wants := append(slices.Clone(kept), needs...)
	gone := slices.Clone(cur.Gone)
	for _, w := range dropped {
		values := w.Values
		if w.Type == "TXT" {
			values = slices.DeleteFunc(slices.Clone(w.Values), func(v string) bool {
				return slices.ContainsFunc(wants, func(n Need) bool { return n.key() == w.key() && slices.Contains(n.Values, v) })
			})
			if len(values) == 0 {
				continue
			}
		} else if slices.ContainsFunc(wants, func(n Need) bool { return n.key() == w.key() }) {
			continue // written over
		}
		gone = append(gone, dns.Removal{Name: w.Name, Type: w.Type, Values: values})
	}
	// What is needed again is not removed
	gone = slices.DeleteFunc(gone, func(m dns.Removal) bool {
		return slices.ContainsFunc(needs, func(n Need) bool {
			return n.Name == m.Name && n.Type == m.Type && (n.Type != "TXT" || slices.Equal(n.Values, m.Values))
		})
	})
	if len(dropped) == 0 && len(wants) == len(cur.Wants) {
		return nil, nil
	}
	return map[string]any{"wants": wants, "gone": gone}, nil
}

// SetNeeds says every record who (a feature, such as mail) needs of a
// domain, in place of what it said before; none removes them all. The
// caller has made its own checks.
func SetNeeds(args features.ServiceArgs, d Deps, name, who string, needs []Need) (Domain, error) {
	for i := range needs {
		n, err := normal(needs[i])
		if err != nil {
			return Domain{}, err
		}
		n.By = who
		needs[i] = n
	}
	return edit(args, d, name, func(cur Domain) (map[string]any, error) {
		return withNeeds(cur, who, needs, func(Need) bool { return true })
	})
}

// edit changes a domain and asks for a check at once.
func edit(args features.ServiceArgs, d Deps, name string, set func(Domain) (map[string]any, error)) (Domain, error) {
	cur, err := Get(args, d, name)
	if err != nil {
		return cur, err
	}
	r := root(args)
	changed := false
	out, err := d.change(r, cur.ID, func(cur Domain) (map[string]any, error) {
		s, err := set(cur)
		if changed = err == nil && len(s) > 0; changed {
			s["nextAt"] = d.now()
		}
		return s, err
	})
	if err != nil || !changed {
		return out, err
	}
	return out, d.ask(r, cur.ID)
}

// SetRecord has a domain keep a record a person asks for, in place of the
// one they asked for before under its name and type. With take, one made
// by hand is replaced, if it still is what they saw.
func SetRecord(args features.ServiceArgs, d Deps, name string, n Need, seen []string) (Domain, error) {
	if err := May(args); err != nil {
		return Domain{}, err
	}
	n, err := normal(n)
	if err != nil {
		return Domain{}, err
	}
	n.By = Person
	return edit(args, d, name, func(cur Domain) (map[string]any, error) {
		if n.Take {
			if err := cur.stillSeen(n.Name, n.Type, seen); err != nil {
				return nil, err
			}
		}
		return withNeeds(cur, Person, []Need{n}, func(w Need) bool { return w.key() == n.key() })
	})
}

func (c Domain) at(list []Found, name, typ string) (Found, bool) {
	i := slices.IndexFunc(list, func(f Found) bool { return f.Name == name && f.Type == typ })
	if i < 0 {
		return Found{}, false
	}
	return list[i], true
}

// stillSeen refuses to replace a record that is no longer what the person
// who says so was shown.
func (c Domain) stillSeen(name, typ string, seen []string) error {
	if seen == nil {
		return nil
	}
	f, ok := c.at(c.Records, name, typ)
	now := f.Found
	if !ok || len(now) == 0 {
		if o, there := c.at(c.Others, name, typ); there {
			now = o.Values
		}
	}
	if !slices.Equal(now, seen) {
		return refuse("record_moved", "%s %s of %s changed since you looked: it is now %s", typ, name, c.Name, or(strings.Join(now, ", "), "gone"))
	}
	return nil
}

func or(s, other string) string {
	if s == "" {
		return other
	}
	return s
}

// TakeOver replaces the record made by hand that stands where a needed one
// goes, once, if it still is what the person saw.
func TakeOver(args features.ServiceArgs, d Deps, name, record, typ string, seen []string) (Domain, error) {
	if err := May(args); err != nil {
		return Domain{}, err
	}
	typ = strings.ToUpper(strings.TrimSpace(typ))
	record = nameIn(record)
	return edit(args, d, name, func(cur Domain) (map[string]any, error) {
		if err := cur.stillSeen(record, typ, seen); err != nil {
			return nil, err
		}
		wants, found := slices.Clone(cur.Wants), false
		for i, w := range wants {
			if w.Name == record && w.Type == typ {
				wants[i].Take, found = true, true
			}
		}
		if !found {
			return nil, refuse("record_not_needed", "%s needs no %s %s", cur.Name, typ, record)
		}
		return map[string]any{"wants": wants}, nil
	})
}

func nameIn(s string) string {
	if s = strings.ToLower(strings.TrimSpace(s)); s == "" {
		return dns.Apex
	}
	return s
}

// RemoveRecord has a domain keep a person's record no more, and removes it
// from the zone; with take, one made by hand that nobody asked for.
func RemoveRecord(args features.ServiceArgs, d Deps, name, record, typ string, take bool, seen []string) (Domain, error) {
	if err := May(args); err != nil {
		return Domain{}, err
	}
	typ = strings.ToUpper(strings.TrimSpace(typ))
	record = nameIn(record)
	if !slices.Contains(dns.Types, typ) || (record == dns.Apex && typ == "NS") {
		return Domain{}, refuse("bad_record", "%s %s cannot be removed", typ, record)
	}
	return edit(args, d, name, func(cur Domain) (map[string]any, error) {
		mine := false
		for _, w := range cur.Wants {
			if w.Name != record || w.Type != typ {
				continue
			}
			if w.By != Person && !take {
				return nil, refuse("record_needed", "%s %s of %s is needed by %s: turn that off instead", typ, record, cur.Name, w.By)
			}
			mine = mine || w.By == Person
		}
		if mine {
			return withNeeds(cur, Person, nil, func(w Need) bool { return w.Name == record && w.Type == typ })
		}
		o, ok := cur.at(cur.Others, record, typ)
		if !ok {
			return nil, refuse("record_not_found", "the last check found no %s %s in %s", typ, record, cur.Name)
		}
		if !take {
			return nil, refuse("made_by_hand", "%s %s of %s was not made by Axiom: say that it is to be removed all the same", typ, record, cur.Name)
		}
		if err := cur.stillSeen(record, typ, seen); err != nil {
			return nil, err
		}
		return map[string]any{"gone": append(slices.Clone(cur.Gone), dns.Removal{Name: record, Type: typ, Values: o.Values, Take: true})}, nil
	})
}

// CheckSoon asks for a check now.
func CheckSoon(args features.ServiceArgs, d Deps, name string) (Domain, error) {
	if err := May(args); err != nil {
		return Domain{}, err
	}
	cur, err := Get(args, d, name)
	if err != nil {
		return cur, err
	}
	return cur, d.ask(root(args), cur.ID)
}

// call runs a dns.zone operation as the root tenant's service.
func (d Deps) call(args features.ServiceArgs, conn, op string, a, out any) error {
	raw, _ := json.Marshal(a)
	got, err := d.Zones.Call(args, conn, op, raw)
	if err != nil {
		return err
	}
	return json.Unmarshal(got, out)
}
