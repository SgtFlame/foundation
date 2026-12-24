package mailservice

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/connectors"
	"github.com/SgtFlame/foundation/backend/features/connectors/connections"
	"github.com/SgtFlame/foundation/backend/features/dns"
	"github.com/SgtFlame/foundation/backend/features/domains"
	"github.com/SgtFlame/foundation/backend/features/jobs"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/mailhosting"
)

// CheckGraph is the job that prepares a domain's mail: On call {service},
// its record's id.
const CheckGraph = "mail-service-check"

// How often a service is checked: soon while something is awaited, less
// often after the first two days, daily once it is ready.
const (
	soon       = time.Minute
	whileWaits = 5 * time.Minute
	whileWrong = time.Hour
	whileReady = 24 * time.Hour
	eagerFor   = 48 * time.Hour
	late       = 10 * time.Minute
)

func codeOf(err error) string { return dns.Code(err) }

// connection is the root tenant's one connection that prepares sending.
func (d Deps) connection(args features.ServiceArgs) (string, error) {
	if d.Hosting == nil {
		return "", refuse("no_mail_hosting", "there is no connector bus here")
	}
	all, err := d.Hosting.List(root(args))
	if err != nil {
		return "", log.Wrap(err)
	}
	if i := slices.IndexFunc(all, func(c connections.View) bool { return c.Status != connections.StatusDisabled }); i >= 0 {
		return all[i].ID, nil
	}
	return "", refuse("no_mail_hosting", "the Infrastructure tenant has no connection that sends for domains yet: run scripts/mail-setup.sh, or add one of the type Azure mail")
}

// hosting runs a mail.hosting operation for a service's domain; out gets
// the domain an operation gives.
func (d Deps) hosting(args features.ServiceArgs, s Service, op string, more map[string]any) (mailhosting.Domain, error) {
	a := map[string]any{"domain": s.Domain}
	for k, v := range more {
		a[k] = v
	}
	raw, _ := json.Marshal(a)
	got, err := d.Hosting.Call(root(args), s.Connection, op, raw)
	if err != nil {
		return mailhosting.Domain{}, err
	}
	var out struct{ Domain mailhosting.Domain }
	return out.Domain, json.Unmarshal(got, &out)
}

// enqueue asks for a check at a time (now when zero). Checks share one key
// so that they run one after another: the sending service's list of domains
// can only be written whole.
func (d Deps) enqueue(args features.ServiceArgs, id, job string, when time.Time) error {
	r := root(args)
	raw, _ := json.Marshal(jobs.Request{ID: job, Graph: CheckGraph, Key: "mail-service", RunAt: when, As: r.Principal.Ref(),
		Inputs: json.RawMessage(`{"service":` + strconv.Quote(id) + `}`)})
	if res := d.Records.Bus.Execute(bus.Request{ServiceArgs: r, ID: "enqueue-" + job, Type: "job.enqueue", Target: job, Args: raw, Actor: source}); res.Common.Code >= 300 {
		return refuse("check_refused", "the mail service cannot be checked: %s", said(res))
	}
	return nil
}

func (d Deps) ask(args features.ServiceArgs, id string) error {
	return d.enqueue(args, id, fmt.Sprintf("mail-service-%s-now-%d", id, features.NewTSID()), time.Time{})
}

// found is what a check found of a service.
type found struct {
	state, note string
	after       time.Duration
	checks      []mailhosting.Check
	registered  []string
	refused     map[string]string
}

// Check prepares a service's domain for sending as far as it can now:
// adds it to the sending service, has the domain hold the records that
// prove it, has them checked, turns sending on and registers the
// mailboxes' addresses. It writes down how far it is and asks for the next
// check; what goes wrong is written down, not returned. Run twice it
// changes nothing.
func Check(args features.ServiceArgs, d Deps, id string) (Service, error) {
	if args.Principal.Kind != features.PrincipalService || args.Principal.TenantID != features.RootTenantID {
		return Service{}, refuse("forbidden", "mail services are checked only by the job of the Infrastructure tenant")
	}
	cur, ok, err := d.read(args, id)
	if err != nil || !ok {
		return cur, err // removed: the checks end here
	}
	f, err := d.prepare(args, cur)
	if err != nil {
		f.state, f.after = Problem, whileWrong
		switch codeOf(err) {
		case connectors.CodeAuth:
			f.note = "Axiom's account at the sending service was refused: " + err.Error()
		case connectors.CodeUnavailable, connectors.CodeRateLimited:
			f.after = whileWaits
			f.note = "The sending service did not answer; Axiom tries again by itself: " + err.Error()
		default:
			f.note = err.Error()
		}
		log.Warn(args.Context(), "preparing the mail of %s failed: %v", cur.Domain, err)
	}
	now := d.now()
	if f.state == Preparing && now.Sub(cur.CreatedAt) > eagerFor {
		f.after = max(f.after, whileWrong)
	}
	next := now.Add(f.after).Truncate(time.Second)
	today := now.Format(time.DateOnly)
	set := map[string]any{"state": f.state, "note": f.note, "checkedAt": now, "nextAt": next, "registered": f.registered, "refused": f.refused, "countedOn": today}
	if f.checks != nil {
		set["checks"] = f.checks
	}
	moved, count := false, 0
	out, err := d.change(args, id, func(c Service) (map[string]any, error) {
		s := map[string]any{}
		for k, v := range set {
			s[k] = v
		}
		// What was changed meanwhile has asked for a check of its own
		if moved = c.NextAt != nil && cur.NextAt != nil && !c.NextAt.Equal(*cur.NextAt); moved {
			delete(s, "nextAt")
		}
		count = 0
		if c.CountedOn != today {
			for _, m := range c.Mailboxes {
				if m.On {
					count++
				}
			}
		}
		return s, nil
	})
	if err != nil || out.ID == "" {
		return out, err
	}
	if count > 0 && d.Count != nil {
		if t, err := strconv.ParseUint(out.Tenant, 10, 64); err == nil {
			d.Count(features.ServiceArgs{Ctx: args.Context(), Principal: features.ServicePrincipal(t)}, "mailboxes", int64(count))
		}
	}
	if moved {
		return out, nil
	}
	return out, d.enqueue(args, id, fmt.Sprintf("mail-service-%s-%d", id, next.Unix()), next)
}

// needs are the records mail needs of a domain. One DMARC record is
// needed; another's, whatever it says, will do.
func needs(dom domains.Domain, h mailhosting.Domain) []domains.Need {
	out := []domains.Need{}
	for _, r := range h.Records {
		i := slices.IndexFunc(out, func(n domains.Need) bool { return n.Name == r.Name && n.Type == r.Type })
		if i >= 0 && r.Type == "TXT" {
			out[i].Values = append(out[i].Values, r.Values...)
			continue
		}
		out = append(out, domains.Need{Name: r.Name, Type: r.Type, Values: slices.Clone(r.Values)})
	}
	dmarc := func(v string) bool { return strings.HasPrefix(strings.ToLower(v), "v=dmarc1") }
	theirs := slices.ContainsFunc(append(slices.Clone(dom.Others), dom.Records...), func(f domains.Found) bool {
		return f.Name == "_dmarc" && f.Type == "TXT" && (f.By != By && slices.ContainsFunc(f.Values, dmarc) || f.State == domains.Blocked && slices.ContainsFunc(f.Found, dmarc))
	})
	if !theirs {
		out = append(out, domains.Need{Name: "_dmarc", Type: "TXT", Values: []string{"v=DMARC1; p=none"}})
	}
	return out
}

// prepare does what sending and receiving need, each whether or not the
// other gets anywhere.
func (d Deps) prepare(args features.ServiceArgs, cur Service) (found, error) {
	f := found{state: Off, note: "Turned off.", after: whileReady, registered: slices.Clone(cur.Registered), refused: map[string]string{}}
	if f.registered == nil {
		f.registered = []string{}
	}
	var err error
	if cur.Sending {
		f.state, f.note, f.after = Preparing, "", soon
		f, err = d.prepareSending(args, cur, f)
	}
	in, inErr := d.prepareReceiving(args, cur)
	if err != nil {
		return f, err
	}
	if inErr != nil || !cur.Receiving {
		return f, inErr
	}
	// The worse of the two is what is said
	rank := map[string]int{Off: 0, Ready: 1, Preparing: 2, Problem: 3}
	f.after = min(f.after, in.after)
	if rank[in.state] > rank[f.state] {
		f.state, f.note = in.state, in.note
	}
	return f, nil
}

func (d Deps) prepareSending(args features.ServiceArgs, cur Service, f found) (found, error) {
	h, err := d.hosting(args, cur, "domain.ensure", nil)
	if err != nil {
		return f, err
	}
	f.checks = h.Checks
	if len(h.Records) == 0 {
		f.note = "The sending service is adding the domain."
		return f, nil
	}
	dom, err := domains.Get(root(args), d.Domains, cur.Domain)
	if err != nil {
		return f, err
	}
	want := needs(dom, h)
	if dom, err = domains.SetNeeds(root(args), d.Domains, cur.Domain, By, want); err != nil {
		return f, err
	}
	// What the domain's own check says of these records
	blocked, unseen := []string{}, false
	for _, w := range dom.Wants {
		if w.By != By {
			continue
		}
		i := slices.IndexFunc(dom.Records, func(r domains.Found) bool {
			return r.By == By && r.Name == w.Name && r.Type == w.Type && slices.Equal(r.Values, w.Values)
		})
		switch {
		case i < 0:
			unseen = true
		case dom.Records[i].State != domains.Right && w.Name != "_dmarc":
			blocked = append(blocked, w.Type+" "+w.Name)
		}
	}
	if !h.Proven() || !h.Sends {
		switch {
		case len(blocked) > 0:
			f.state, f.after = Problem, whileWaits
			f.note = strings.Join(blocked, ", ") + " of " + cur.Domain + " is held by a record made by hand: look at it on the domain's page."
			return f, nil
		case dom.State != domains.Live:
			f.after = whileWaits
			f.note = or(dom.Note, "The domain's name servers are being looked up.")
			return f, nil
		case unseen:
			f.note = "The records are being written."
			return f, nil
		}
	}
	if !h.Proven() {
		wrong := []string{}
		for _, c := range h.Checks {
			if c.State == mailhosting.Failed {
				wrong = append(wrong, strings.TrimSpace(c.ID+" "+c.Why))
			}
		}
		if h, err = d.hosting(args, cur, "domain.verify", nil); err != nil {
			return f, err
		}
		f.checks = h.Checks
		if f.note = "The sending service is checking the domain's records; this takes some minutes."; len(wrong) > 0 {
			f.after, f.note = whileWaits, "The sending service did not accept yet: "+strings.Join(wrong, ", ")+". It is asked again; records can take a while to be seen."
		}
		if !h.Proven() {
			return f, nil
		}
	}
	if !h.Sends {
		if _, err := d.hosting(args, cur, "domain.send", nil); err != nil {
			return f, err
		}
	}
	return d.register(args, cur, f), nil
}

// register brings the addresses the sending service knows in step with the
// mailboxes'. One it refuses is written down and tried again.
func (d Deps) register(args features.ServiceArgs, cur Service, f found) found {
	f.state, f.note, f.after = Ready, "", whileReady
	want := map[string]string{}
	order := []string{}
	for _, m := range cur.Mailboxes {
		for _, a := range append([]string{m.Address}, m.Aliases...) {
			l := strings.TrimSuffix(a, "@"+cur.Domain)
			want[l], order = m.Name, append(order, l)
		}
	}
	for _, l := range slices.Clone(f.registered) {
		if _, ok := want[l]; ok {
			continue
		}
		if _, err := d.hosting(args, cur, "sender.remove", map[string]any{"name": l}); err != nil {
			log.Warn(args.Context(), "%s@%s is still registered: %v", l, cur.Domain, err)
			f.after = whileWrong
			continue
		}
		f.registered = slices.DeleteFunc(f.registered, func(r string) bool { return r == l })
	}
	for _, l := range order {
		if slices.Contains(f.registered, l) {
			continue
		}
		if _, err := d.hosting(args, cur, "sender.ensure", map[string]any{"name": l, "title": want[l]}); err != nil {
			f.refused[l], f.after = err.Error(), whileWrong
			if c := codeOf(err); c == connectors.CodeUnavailable || c == connectors.CodeRateLimited {
				f.after = whileWaits
			}
			continue
		}
		f.registered = append(f.registered, l)
	}
	return f
}

// Sweep asks again for the checks that are overdue; every process may.
func Sweep(ctx context.Context, d Deps) error {
	args := features.ServiceArgs{Ctx: ctx, Principal: features.ServicePrincipal(features.RootTenantID)}
	all, err := Of(args, d, 0)
	if err != nil {
		return err
	}
	now := d.now()
	for _, s := range all {
		if s.NextAt != nil && now.Sub(*s.NextAt) < late {
			continue
		}
		if err := d.enqueue(args, s.ID, fmt.Sprintf("mail-service-%s-late-%d", s.ID, now.Truncate(whileWrong).Unix()), time.Time{}); err != nil {
			return err
		}
	}
	return nil
}

// Start asks for overdue checks now and every hour, and has removed mail
// cleared once a day, until ctx ends.
func Start(ctx context.Context, deps func() Deps) {
	go func() {
		t := time.NewTicker(whileWrong)
		defer t.Stop()
		for {
			if err := Sweep(ctx, deps()); err != nil && ctx.Err() == nil {
				log.Error(ctx, err, "overdue mail service checks were not asked for")
			}
			if err := ClearDaily(ctx, deps()); err != nil && ctx.Err() == nil {
				log.Error(ctx, err, "removed mail was not cleared")
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
}
