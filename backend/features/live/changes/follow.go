package changes

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/apps"
	"github.com/SgtFlame/foundation/backend/features/apps/installs"
	"github.com/SgtFlame/foundation/backend/features/cognition"
	"github.com/SgtFlame/foundation/backend/features/cognition/drafts"
	connectorsnodes "github.com/SgtFlame/foundation/backend/features/connectors/nodes"
	"github.com/SgtFlame/foundation/backend/features/live"
	livenodes "github.com/SgtFlame/foundation/backend/features/live/nodes"
	toolsnodes "github.com/SgtFlame/foundation/backend/features/tools/nodes"
)

// Follow is work that starts by itself once a preview is applied: an
// app's trigger on one of its events, or a job one of its commands starts.
type Follow struct {
	App   string `json:"app,omitempty"` // the app, by name
	Title string `json:"title"`         // the trigger's, or the blueprint's
	Times int    `json:"times"`         // how many of the events start it
	// Outside are the steps of its blueprints that can send something out
	// of Axiom, whether or not this time they do.
	Outside []string `json:"mayReachOutside,omitempty"`
	// Asks are the lookups they can make at services outside, which hand over
	// what is looked up (a contact's address) and may cost money.
	Asks []string `json:"mayLookUpOutside,omitempty"`
	// Notifies is set when it can notify people in Axiom, AI when it can
	// ask a model.
	Notifies bool `json:"mayNotifyPeople,omitempty"`
	AI       bool `json:"mayAskAI,omitempty"`
}

// follows finds what the events would start: every installed app's
// triggers on them, as the job runner decides it, and the jobs they carry.
// What that work starts in turn is not followed.
func (d *describer) follows() []Follow {
	ctx, tenant, store := d.args.Context(), d.args.Principal.TenantID, d.deps.Records.Projections
	catalog := cognition.CatalogOf(d.deps.Reg)
	var out []Follow
	for _, in := range d.installed() {
		as := features.ServiceArgs{Ctx: ctx, Principal: features.AppPrincipal(tenant, in.App)}
		for _, tr := range in.Version.Manifest.Triggers {
			_, g, ok := in.Version.Trigger(tr.ID)
			if !ok || slices.ContainsFunc(in.Version.TriggerNeeds(tr.ID), func(need string) bool {
				_, ok := installs.Running(ctx, store, tenant, need)
				return !ok
			}) {
				continue
			}
			node, config, ok := eventNode(catalog, g)
			if !ok {
				continue
			}
			te, ok := livenodes.TriggerEventOf(d.deps.Reg, node)
			if !ok || te.Stream != nil {
				continue
			}
			area, subjects, err := te.Subjects(as, in.App, config)
			if err != nil || area != d.plan.Area {
				continue // it does not run, or watches something else
			}
			times := 0
			for _, e := range d.plan.Events {
				subject := e.Target.Subject(tenant, e.Type)
				if !slices.ContainsFunc(subjects, func(s string) bool { return matches(s, subject) }) {
					continue
				}
				if te.Accept != nil && !te.Accept(as, config, live.Event{Type: e.Type, Target: e.Target, Data: e.Data, Command: e.Command, UserID: d.args.Principal.UserID, TenantID: tenant}) {
					continue
				}
				times++
			}
			if times > 0 {
				f := Follow{App: d.app("app:" + in.App), Title: oneLine(cmp.Or(tr.Title, g.Name, tr.ID), 80), Times: times}
				d.reach(&f, in.Version, g)
				out = append(out, f)
			}
		}
	}
	for _, e := range d.plan.Events {
		for _, j := range e.Jobs {
			f := Follow{Title: j.Graph, Times: 1}
			var version apps.Version
			if in, ok := installs.Running(ctx, store, tenant, j.App); ok && j.App != "" {
				f.App, version = d.app("app:"+j.App), in.Version
			}
			if g, ok := d.graph(version, j.Graph); ok {
				f.Title = oneLine(cmp.Or(g.Name, j.Graph), 80)
				d.reach(&f, version, g)
			}
			if i := slices.IndexFunc(out, func(o Follow) bool { return o.App == f.App && o.Title == f.Title }); i >= 0 {
				out[i].Times++
				continue
			}
			out = append(out, f)
		}
	}
	return out
}

// installed are the tenant's installed apps, by id.
func (d *describer) installed() []apps.Install {
	var out []apps.Install
	ctx, cancel := context.WithCancel(d.args.Context())
	defer cancel()
	entries, err := d.deps.Records.Projections.Watch(ctx, d.args.Principal.TenantID, installs.Projector, installs.TargetType+".*")
	if err != nil {
		return nil
	}
	for e := range entries {
		if e == nil {
			break
		}
		if in, err := live.Decode[apps.Install](e.Value); err == nil && !e.Deleted && in.Installed() {
			out = append(out, in)
		}
	}
	slices.SortFunc(out, func(a, b apps.Install) int { return cmp.Compare(a.App, b.App) })
	return out
}

func eventNode(catalog cognition.Catalog, g cognition.Graph) (string, json.RawMessage, bool) {
	for _, n := range g.Nodes {
		if t, ok := catalog.Type(n.Type); ok && t.Event {
			return n.Type, n.Config, true
		}
	}
	return "", nil, false
}

// graph is a graph as it would run: the app version's copy, the tenant's
// published one, else the built-in.
func (d *describer) graph(v apps.Version, id string) (cognition.Graph, bool) {
	if g, ok := v.Graphs[id]; ok {
		return g, true
	}
	if p, ok, err := d.deps.Records.Projections.Get(d.args.Context(), d.args.Principal.TenantID, drafts.PublishedProjector, drafts.TargetType+"."+id); err == nil && ok {
		if pub, err := live.Decode[drafts.Publication](p); err == nil && len(pub.Graph.Nodes) > 0 {
			return pub.Graph, true
		}
	}
	for _, b := range cognition.Graphs.All(d.deps.Reg) {
		if b.ID == id {
			return b.Graph, true
		}
	}
	return cognition.Graph{}, false
}

// reach walks a graph and those it names for the nodes that leave Axiom,
// notify people or ask a model.
func (d *describer) reach(f *Follow, v apps.Version, g cognition.Graph) {
	catalog := cognition.CatalogOf(d.deps.Reg)
	seen := map[string]bool{g.ID: true}
	for queue := []cognition.Graph{g}; len(queue) > 0; queue = queue[1:] {
		for _, n := range queue[0].Nodes {
			t, ok := catalog.Type(n.Type)
			if !ok {
				continue
			}
			switch {
			case n.Type == connectorsnodes.Call:
				var c connectorsnodes.CallConfig
				_ = json.Unmarshal(n.Config, &c)
				call := fmt.Sprintf("%s (%s %s)", cmp.Or(c.Title, t.Title), c.Contract, c.Operation)
				if c.Effect != "read" {
					f.add(call)
				} else if !slices.Contains(f.Asks, call) {
					f.Asks = append(f.Asks, call)
				}
			case n.Type == toolsnodes.AgentID:
				f.AI = true
				f.add("an AI agent, with the tools it is given")
			case strings.HasPrefix(n.Type, "notify."):
				f.Notifies = true
			case t.Model || t.Category == "LLM":
				f.AI = true
			case t.External && (t.Category == "Git" || t.Category == "Messaging"):
				f.add(t.Title)
			}
		}
		for _, ref := range apps.GraphsNamed(queue[0]) {
			if sub, ok := d.graph(v, ref); ok && !seen[ref] {
				seen[ref] = true
				queue = append(queue, sub)
			}
		}
	}
}

func (f *Follow) add(what string) {
	if !slices.Contains(f.Outside, what) {
		f.Outside = append(f.Outside, what)
	}
}

// matches reports whether a subject is one a filter takes.
func matches(filter, subject string) bool {
	a, b := strings.Split(filter, "."), strings.Split(subject, ".")
	for i, t := range a {
		if t == ">" {
			return len(b) > i
		}
		if i >= len(b) || (t != "*" && t != b[i]) {
			return false
		}
	}
	return len(a) == len(b)
}
