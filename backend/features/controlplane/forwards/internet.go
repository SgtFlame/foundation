package forwards

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/controlplane/forward"
	"github.com/SgtFlame/foundation/backend/features/infra"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
)

// Reach is what was done for the internet to reach a port, or not to.
type Reach struct {
	Forward Forward `json:"forward"`
	// Plan is the plan being applied, "" when nothing had to change; follow
	// it with infra.applyOf.
	Plan string `json:"plan,omitempty"`
	// Steps say what it changes.
	Steps []string `json:"steps"`
}

func letsIn(ports string, port int) bool {
	return slices.Contains(strings.Split(ports, ","), strconv.Itoa(port)+"/tcp")
}

// pools are the host pools of a configuration by the record id of each of
// their hosts.
func pools(doc infra.Document) map[string]infra.HostPool {
	out := map[string]infra.HostPool{}
	for _, p := range doc.Normalized().HostPools {
		for i := 1; i <= p.Count; i++ {
			out[infra.RecordID(infra.HostID(p.Site, p.ID, i))] = p
		}
	}
	return out
}

// config is the configuration's state; ok is false while there is none.
func (d Deps) config(args features.ServiceArgs) (infra.Config, bool) {
	if d.Infra.Store == nil {
		return infra.Config{}, false
	}
	v, ok, err := d.Infra.Store.Get(args.Context(), features.RootTenantID, infra.ConfigProjector, infra.ConfigType+"."+infra.DefaultConfig)
	var c infra.Config
	if err != nil || !ok || json.Unmarshal(v.Value, &c) != nil {
		return infra.Config{}, false
	}
	return c, true
}

// poolPorts are the ports each host's provider lets in, by the committed
// configuration.
func (d Deps) poolPorts(args features.ServiceArgs) map[string]string {
	out := map[string]string{}
	c, ok := d.config(args)
	if !ok || c.Head == 0 {
		return out
	}
	doc, err := infra.LoadDocument(args, d.Infra, infra.DefaultConfig, c.Head)
	if err != nil {
		return out
	}
	for host, p := range pools(doc) {
		out[host], _ = infra.NormalizePorts(p.InboundPorts)
	}
	return out
}

// Reachable opens a forward's port to the internet at the host's provider,
// or closes it: the host pool's inboundPorts changed, committed, planned
// and applied as the caller, and only when the plan is that change alone.
func Reachable(args features.ServiceArgs, d Deps, ref string, open bool) (Reach, error) {
	if err := may(args, infra.ActionAdmin); err != nil {
		return Reach{}, err
	}
	all, _, err := d.read(root(args))
	if err != nil {
		return Reach{}, err
	}
	f, err := one(all, ref)
	if err != nil {
		return Reach{}, err
	}
	if open && len(f.AllowFrom) > 0 && !slices.ContainsFunc(f.AllowFrom, public) {
		return Reach{}, refuse("private_forward", "port %d lets in only private networks (%s): change its allowed networks first", f.Port, strings.Join(f.AllowFrom, ", "))
	}
	out := Reach{Forward: f, Steps: []string{}}
	cfg, ok := d.config(args)
	if !ok || cfg.Head == 0 {
		return out, refuse("no_configuration", "there is no infrastructure configuration here, so nothing says which ports the provider lets in")
	}
	doc, err := infra.LoadDocument(args, d.Infra, infra.DefaultConfig, cfg.Head)
	if err != nil {
		return out, log.Wrap(err)
	}
	pool, ok := pools(doc)[f.Host]
	if !ok {
		return out, refuse("no_pool", "%s is in no host pool of the configuration, so its provider's ports are not Axiom's to change", f.HostName)
	}
	ports, _ := infra.NormalizePorts(pool.InboundPorts)
	if ports == "" {
		return out, refuse("no_ports", "the host pool %s does not say which ports it lets in: set its inboundPorts to those open today first (forge infra-put --kind hostPools --id %s --set inboundPorts=80/tcp,443/tcp,51820/udp)", pool.ID, pool.ID)
	}
	if letsIn(ports, f.Port) == open {
		return out, nil
	}
	// By what it says: a draft changed and put back has another revision
	if cfg.Dirty() && len(infra.Diff(doc, cfg.Draft)) > 0 {
		return out, refuse("draft_dirty", "the infrastructure configuration has changes nobody committed: commit or undo them first")
	}
	want := strings.Split(ports, ",")
	port := strconv.Itoa(f.Port) + "/tcp"
	if open {
		want = append(want, port)
	} else {
		if other := slices.IndexFunc(all, func(o Forward) bool { return o.ID != f.ID && o.Host == f.Host && o.Port == f.Port && o.Enabled }); other >= 0 {
			return out, refuse("port_shared", "port %d is also the port of forward %s (%s), which would be closed too: remove or turn that one off first", f.Port, all[other].ID, all[other].ServerName)
		}
		if want = slices.DeleteFunc(want, func(p string) bool { return p == port }); len(want) == 0 {
			return out, refuse("last_port", "port %d is the last one the host pool %s lets in", f.Port, pool.ID)
		}
	}
	put := func(ports string, plan bool) (infra.ChangeResult, error) {
		p := pool
		p.InboundPorts = ports
		item, _ := json.Marshal(p)
		return infra.ChangeDraft(args, d.Reg, d.Infra, infra.DefaultConfig, []infra.ChangeOp{{Op: "put", Kind: "hostPools", Item: item}}, "", source, plan)
	}
	verb := map[bool]string{true: "Open", false: "Close"}[open]
	// What does not end committed goes back, so the next change is not
	// refused for a draft nobody made
	back := func(err error) (Reach, error) {
		if _, undo := put(pool.InboundPorts, false); undo != nil {
			log.Error(args.Context(), undo, "forwards: the draft keeps a port change that was not committed")
		}
		return out, err
	}
	changed, err := put(strings.Join(want, ","), true)
	if err != nil {
		return back(log.Wrap(err))
	}
	if err := alone(changed.Plan, pool); err != nil {
		return back(err)
	}
	cur, _ := d.config(args)
	res := d.send(args, "infra.config.commit", infra.DefaultConfig, map[string]any{"message": fmt.Sprintf("%s port %d (%s)", verb, f.Port, f.InstanceName), "expect": cur.Rev})
	if res.Common.Code >= 300 {
		return back(refuse("not_committed", "the change was not committed: %s", said(res)))
	}
	version := 0
	for range 50 {
		if c, ok := d.config(args); ok && c.Head > cfg.Head {
			version = c.Head
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if version == 0 {
		return out, refuse("not_applied", "the change was committed, but its version is not there yet: apply it in Infrastructure")
	}
	plan, err := infra.MakePlan(args, d.Reg, d.Infra, infra.DefaultConfig, version)
	if err != nil {
		return out, refuse("not_applied", "version %d was committed, but cannot be planned: %v", version, err)
	}
	if err := alone(&plan, pool); err != nil {
		return out, refuse("not_applied", "version %d was committed, but not applied: %v", version, err)
	}
	for _, s := range plan.Steps {
		out.Steps = append(out.Steps, s.Summary)
	}
	if len(plan.Steps) > 0 {
		if res := d.send(args, "infra.apply", plan.ID, map[string]any{"plan": plan.ID}); res.Common.Code >= 300 {
			return out, refuse("not_applied", "version %d was committed, but not applied: %s", version, said(res))
		}
		out.Plan = plan.ID
	}
	out.Forward.Internet = map[bool]string{true: Open, false: Closed}[open]
	return out, nil
}

// alone refuses a plan that does more than change the pool's hosts.
func alone(p *infra.PlanRecord, pool infra.HostPool) error {
	if p == nil {
		return refuse("no_plan", "the change could not be planned")
	}
	if len(p.Refusals) > 0 {
		return refuse("plan_refused", "the plan is refused: %s", p.Refusals[0].Reason)
	}
	for _, s := range p.Steps {
		if s.Op != infra.OpChange || s.Kind != infra.KindHost || !strings.HasPrefix(s.ID, "host:"+pool.Site+"/"+pool.ID+"/") {
			return refuse("plan_does_more", "applying the configuration would do more than change this port (%s): look at the plan in Infrastructure first", s.Summary)
		}
	}
	return nil
}

// public says whether a network holds addresses of the internet.
func public(network string) bool {
	p, err := forward.Network(network)
	if err != nil {
		return false
	}
	a := p.Addr()
	return !(a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast()) || p.Bits() < 7
}

func (d Deps) send(args features.ServiceArgs, typ, target string, a map[string]any) bus.Result {
	raw, _ := json.Marshal(a)
	return d.Infra.Bus.Execute(bus.Request{ServiceArgs: args, ID: "forward-" + strconv.FormatUint(features.NewTSID(), 10), Type: typ, Target: target, Args: raw, Actor: source})
}
