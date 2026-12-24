package domains

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/dns"
	"github.com/SgtFlame/foundation/backend/features/jobs"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/records/data"
)

// CheckGraph is the job that checks a domain: On call {domain}, its
// record's id.
const CheckGraph = "domains-check"

// How often a domain is checked: every few minutes while its name servers
// are waited for (an hour apart after two days), daily once live, and
// hourly while something is wrong.
const (
	whileWaiting = 5 * time.Minute
	eagerFor     = 48 * time.Hour
	whileWrong   = time.Hour
	whileLive    = 24 * time.Hour
)

// slot is the next time after now a domain is checked at, one a period and
// each domain at its own moment of it. It depends on nothing else, so
// checks started side by side ask for the same next one.
func slot(id string, now time.Time, period time.Duration) time.Time {
	h := fnv.New64a()
	_, _ = h.Write([]byte(id))
	off := time.Duration(h.Sum64()%uint64(period/time.Second)) * time.Second
	return now.Add(-off).Truncate(period).Add(period + off).UTC()
}

// enqueue asks for a domain's check at a time (now when zero); one with
// the same id is asked for once.
func (d Deps) enqueue(args features.ServiceArgs, id, job string, at time.Time) error {
	raw, _ := json.Marshal(jobs.Request{ID: job, Graph: CheckGraph, Key: "domain-" + id, RunAt: at, As: args.Principal.Ref(),
		Inputs: json.RawMessage(`{"domain":` + strconv.Quote(id) + `}`)})
	if res := d.Records.Bus.Execute(bus.Request{ServiceArgs: args, ID: "enqueue-" + job, Type: "job.enqueue", Target: job, Args: raw, Actor: source}); res.Common.Code >= 300 {
		return refuse("check_refused", "the domain cannot be checked: %s", said(res))
	}
	return nil
}

func (d Deps) ask(args features.ServiceArgs, id string) error {
	return d.enqueue(args, id, fmt.Sprintf("domain-check-%s-now-%d", id, features.NewTSID()), time.Time{})
}

func (d Deps) next(args features.ServiceArgs, id string, at time.Time) error {
	return d.enqueue(args, id, fmt.Sprintf("domain-check-%s-%d", id, at.Unix()), at)
}

// Check brings a domain's zone in step with what is needed of it, looks
// whether the world uses the zone, writes down what it found and asks for
// the next check. What goes wrong at the provider is written down, not
// returned: the next check tries again. Run twice it changes nothing.
func Check(args features.ServiceArgs, d Deps, id string) (Domain, error) {
	if args.Principal.Kind != features.PrincipalService || args.Principal.TenantID != features.RootTenantID {
		return Domain{}, refuse("forbidden", "domains are checked only by the job of the Infrastructure tenant")
	}
	cur, ok, err := read(args, d, id)
	if err != nil || !ok {
		return cur, err // no longer looked after: the checks end here
	}
	now := d.now()
	set, period := map[string]any{"checkedAt": now}, whileWrong
	got, gerr := d.sync(args, cur)
	if gerr != nil {
		log.Warn(args.Context(), "checking %s failed: %v", cur.Name, gerr)
		set["state"], set["note"] = Problem, plain(gerr)
	} else {
		if len(got.zone.NameServers) > 0 {
			set["nameServers"] = got.zone.NameServers
		}
		seen, state, note := d.delegated(args.Context(), cur, got.zone)
		set["state"], set["note"], set["seenServers"] = state, note, seen
		switch {
		case state == Live && got.attention > 0:
			period = whileWrong
		case state == Live:
			period = whileLive
		case now.Sub(cur.CreatedAt) < eagerFor:
			period = whileWaiting
		}
		if state == Live && cur.LiveAt == nil {
			set["liveAt"] = now
		}
		set["records"], set["others"], set["attention"] = got.records, got.others, got.attention
	}
	at := slot(id, now, period)
	set["nextAt"] = at
	out, err := d.change(args, id, func(c Domain) (map[string]any, error) {
		s := map[string]any{}
		for k, v := range set {
			s[k] = v
		}
		if gerr == nil {
			// What was asked for meanwhile stays asked for
			s["gone"] = slices.DeleteFunc(slices.Clone(c.Gone), func(m dns.Removal) bool {
				return slices.ContainsFunc(cur.Gone, func(x dns.Removal) bool { return sameRemoval(x, m) })
			})
			wants := slices.Clone(c.Wants)
			for i, w := range wants {
				if w.Take && slices.ContainsFunc(cur.Wants, w.same) {
					wants[i].Take = false
				}
			}
			s["wants"] = wants
		}
		return s, nil
	})
	if err != nil {
		return out, err
	}
	return out, d.next(args, id, at)
}

func sameRemoval(a, b dns.Removal) bool {
	return a.Name == b.Name && a.Type == b.Type && a.Take == b.Take && slices.Equal(a.Values, b.Values)
}

// plain says a provider's error to a person.
func plain(err error) string {
	switch dns.Code(err) {
	case connectors.CodeAuth:
		return "Axiom's account at the DNS provider was refused: " + err.Error()
	case connectors.CodeUnavailable, connectors.CodeRateLimited:
		return "The DNS provider did not answer; Axiom tries again by itself: " + err.Error()
	}
	return err.Error()
}

type synced struct {
	zone            dns.Zone
	records, others []Found
	attention       int
}

func (d Deps) sync(args features.ServiceArgs, cur Domain) (synced, error) {
	out := synced{records: []Found{}, others: []Found{}}
	var z struct {
		Zone dns.Zone `json:"zone"`
	}
	if err := d.call(args, cur.Connection, "zone.ensure", map[string]any{"name": cur.Name}, &z); err != nil {
		return out, err
	}
	out.zone = z.Zone
	a := dns.ApplyArgs{Zone: cur.Name, Remove: cur.Gone}
	for _, w := range cur.Wants {
		owner := w.By
		if owner == Person {
			owner = source
		}
		a.Set = append(a.Set, dns.Want{Record: dns.Record{Name: w.Name, Type: w.Type, TTL: w.TTL, Values: w.Values, Owner: owner}, Take: w.Take})
	}
	var got dns.Applied
	if err := d.call(args, cur.Connection, "records.apply", a, &got); err != nil {
		return out, err
	}
	if len(got.Outcomes) != len(a.Remove)+len(a.Set) {
		return out, connectors.Errorf(connectors.CodeUnavailable, "the DNS provider's reply does not say what became of each record")
	}
	for i, w := range cur.Wants {
		o := got.Outcomes[len(a.Remove)+i]
		f := Found{Key: w.By + " " + w.key(), Name: w.Name, Type: w.Type, TTL: w.TTL, Values: w.Values, By: w.By, State: Right}
		if o.Outcome == dns.Kept {
			f.State, f.Found, f.Why = Blocked, o.Found, o.Why
		} else if !has(got.Records, w) {
			f.State, f.Why = Missing, "it is not in the zone after it was written: another needed record may stand in its way"
		}
		if f.State != Right {
			out.attention++
		}
		out.records = append(out.records, f)
	}
	// One in the way is shown beside what it blocks, not again
	shown := func(r dns.Record, v string) bool {
		return slices.ContainsFunc(out.records, func(f Found) bool {
			return f.State == Blocked && f.Name == r.Name && slices.Contains(f.Found, v)
		})
	}
	for _, r := range got.Records {
		if (r.Type == "NS" || r.Type == "SOA") && r.Name == dns.Apex {
			continue
		}
		values := []string{}
		for _, v := range r.Values {
			if !needed(cur.Wants, r, v) && !shown(r, v) {
				values = append(values, v)
			}
		}
		if len(values) > 0 {
			out.others = append(out.others, Found{Key: r.Name + " " + r.Type, Name: r.Name, Type: r.Type, TTL: r.TTL, Values: values, By: r.Owner})
		}
	}
	return out, nil
}

func isSPF(v string) bool { return strings.HasPrefix(strings.ToLower(v), "v=spf1") }

// has says whether the zone holds a needed record; a wanted SPF is in the
// one record of the domain, beside what others need.
func has(zone []dns.Record, w Need) bool {
	i := slices.IndexFunc(zone, func(r dns.Record) bool { return r.Name == w.Name && r.Type == w.Type })
	if i < 0 {
		return false
	}
	for _, v := range w.Values {
		if !slices.Contains(zone[i].Values, v) && !(isSPF(v) && slices.ContainsFunc(zone[i].Values, isSPF)) {
			return false
		}
	}
	return true
}

func needed(wants []Need, r dns.Record, v string) bool {
	return slices.ContainsFunc(wants, func(w Need) bool {
		return w.Name == r.Name && w.Type == r.Type && (slices.Contains(w.Values, v) || isSPF(v) && slices.ContainsFunc(w.Values, isSPF))
	})
}

// delegated says which name servers the world sees for a domain, and
// whether they are its zone's.
func (d Deps) delegated(ctx context.Context, cur Domain, z dns.Zone) (seen []string, state, note string) {
	seen = []string{}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	ns, err := d.Resolver.LookupNS(ctx, cur.Name)
	var de *net.DNSError
	if err != nil && !(errors.As(err, &de) && de.IsNotFound) {
		// Not knowing is no reason to say a live domain is not
		if cur.State == Live {
			return cur.SeenServers, Live, "The name servers could not be looked up just now."
		}
		return cur.SeenServers, Waiting, "The name servers could not be looked up just now."
	}
	for _, n := range ns {
		seen = append(seen, host(n.Host))
	}
	slices.Sort(seen)
	ours, theirs := 0, 0
	for _, s := range seen {
		if slices.ContainsFunc(z.NameServers, func(h string) bool { return host(h) == s }) {
			ours++
		} else {
			theirs++
		}
	}
	switch {
	case ours > 0 && theirs == 0:
		return seen, Live, ""
	case ours > 0:
		return seen, Waiting, "The registrar names other name servers beside the zone's: remove them, or some of the world sees old records."
	case len(seen) == 0:
		return seen, Waiting, "Nobody answers for this domain yet: set its name servers where it was bought."
	}
	return seen, Waiting, "The domain still uses " + strings.Join(seen, ", ") + ": set its name servers where it was bought. A change can take a day to be seen."
}

func host(s string) string { return strings.TrimSuffix(strings.ToLower(s), ".") }

// late is how long after its time a check is missed.
const late = 10 * time.Minute

// Sweep asks again for the checks that are overdue: those a stopped server
// or a lost job left undone. Every process may sweep.
func Sweep(ctx context.Context, d Deps) error {
	args := features.ServiceArgs{Ctx: ctx, Principal: features.ServicePrincipal(features.RootTenantID)}
	if d.Records.Projections == nil {
		return nil
	}
	if _, ps := data.Entity(args, d.Records.Projections, Entity); ps != nil {
		return nil // no control plane here
	}
	res, err := data.Find(args, d.Records, data.Query{Entity: Entity, Limit: 500})
	if err != nil {
		return log.Wrap(err)
	}
	now := d.now()
	for _, r := range res.Records {
		dom, _, err := of(r)
		if err != nil {
			return err
		}
		if dom.NextAt != nil && now.Sub(*dom.NextAt) < late {
			continue
		}
		if err := d.enqueue(args, dom.ID, fmt.Sprintf("domain-check-%s-late-%d", dom.ID, now.Truncate(whileWrong).Unix()), time.Time{}); err != nil {
			return err
		}
	}
	return nil
}
