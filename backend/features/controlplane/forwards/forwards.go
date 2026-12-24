// Package forwards is how a person has a host's TCP port go to a container
// on it (forge 23g-2, documentation/ControlPlane.md): infraForward records
// of the root tenant, changed only through the forward.* tools of an
// infrastructure administrator, resolved into the host's desired state and
// applied there at once (controlplane.Resolve, hostd.Forwards); and whether
// the internet reaches the port, which the host pool's inboundPorts decide.
package forwards

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/controlplane"
	"github.com/SgtFlame/foundation/backend/features/controlplane/ctl"
	"github.com/SgtFlame/foundation/backend/features/controlplane/forward"
	"github.com/SgtFlame/foundation/backend/features/controlplane/hostd"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/infra"
	"github.com/SgtFlame/foundation/backend/features/live"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/logging"
	"github.com/SgtFlame/foundation/backend/features/records/data"
)

var log = logging.In("controlplane").Tags("forwards")

const source = "forwards"

// Whether the internet reaches a forward's port.
const (
	Open    = "open"
	Closed  = "closed"
	Unknown = "unknown" // the host's pool names no ports, or it is in none
)

// taken are the ports of a host that are never forwarded, by what has them.
var taken = map[int]string{22: "SSH", 53: "the containers' DNS", 80: "the web server", 443: "the web server"}

// Deps are what the forwards need at run time.
type Deps struct {
	Records data.Deps
	// Infra changes and plans the configuration, for opening a port.
	Infra infra.Deps
	Reg   *extensions.Registry
	// Facts is what a host's daemon reported last (ctl.Control.Facts), for
	// how many connections each forward has; nil when not known here.
	Facts func(ctx context.Context, host string) (json.RawMessage, bool, error)
}

// ControlFacts is Deps.Facts from the control account.
func ControlFacts(c *ctl.Control) func(ctx context.Context, host string) (json.RawMessage, bool, error) {
	return func(ctx context.Context, host string) (json.RawMessage, bool, error) {
		return c.Facts(ctx, ctl.Target{Kind: ctl.KindHost, ID: host})
	}
}

// Forward is an infraForward record.
type Forward struct {
	ID             string   `json:"id"`
	Name           string   `json:"name,omitempty"`
	Host           string   `json:"host"`
	HostName       string   `json:"hostName,omitempty"`
	Port           int      `json:"port"`
	Mode           string   `json:"mode"`
	ServerName     string   `json:"serverName,omitempty"`
	Instance       string   `json:"instance"`
	InstanceName   string   `json:"instanceName,omitempty"`
	TargetPort     int      `json:"targetPort"`
	ClientAddress  bool     `json:"clientAddress"`
	AllowFrom      []string `json:"allowFrom"`
	MaxConnections int      `json:"maxConnections"`
	MaxPerAddress  int      `json:"maxPerAddress"`
	Enabled        bool     `json:"enabled"`
	State          string   `json:"state"`
	Message        string   `json:"message,omitempty"`
	// Connections are those open now, as its host said last.
	Connections int `json:"connections"`
	// Internet says whether the host's provider lets the port in.
	Internet string `json:"internet"`

	seq uint64
}

// Change are a forward's fields to set; nil leaves one as it is.
type Change struct {
	Name           *string   `json:"name"`
	Port           *int      `json:"port"`
	ServerName     *string   `json:"serverName"`
	Instance       *string   `json:"instance"`
	TargetPort     *int      `json:"targetPort"`
	ClientAddress  *bool     `json:"clientAddress"`
	AllowFrom      *[]string `json:"allowFrom"`
	MaxConnections *int      `json:"maxConnections"`
	MaxPerAddress  *int      `json:"maxPerAddress"`
	Enabled        *bool     `json:"enabled"`
}

func refuse(code, format string, a ...any) error { return log.Code(code).Errorf(format, a...) }

// may says whether the caller holds an infra action, which only the root
// tenant's roles give.
func may(args features.ServiceArgs, action string) error {
	res := authz.Tenant(args.Principal)
	if err := authz.Check(args.Context(), args.Principal, action, res).Err(action, res); err != nil {
		return err
	}
	if args.Principal.TenantID != features.RootTenantID {
		return refuse("not_root_tenant", "infrastructure lives only in the Infrastructure tenant: switch to it first")
	}
	return nil
}

// root is the root tenant's service principal, which the records are read
// and written as once the caller was checked.
func root(args features.ServiceArgs) features.ServiceArgs { return controlplane.RootArgs(args) }

// machine is a host or an instance.
type machine struct {
	ID     string `json:"_id"`
	Name   string `json:"name"`
	Host   string `json:"host"`
	Status string `json:"status"`
}

func find[T any](args features.ServiceArgs, d Deps, entity string) ([]T, error) {
	if d.Records.Projections == nil {
		return nil, refuse("no_infrastructure", "there are no records here to keep forwards in")
	}
	if _, ps := data.Entity(args, d.Records.Projections, entity); ps != nil {
		return nil, refuse("no_infrastructure", "forwards are kept in the Infrastructure tenant, which this server does not have (serve --control-plane)")
	}
	res, err := data.Find(args, d.Records, data.Query{Entity: entity})
	if err != nil {
		return nil, log.Wrap(err)
	}
	out := make([]T, 0, len(res.Records))
	for _, r := range res.Records {
		raw, err := json.Marshal(r)
		if err != nil {
			return nil, log.Wrap(err)
		}
		var v T
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, log.Wrap(err)
		}
		out = append(out, v)
	}
	return out, nil
}

// List is every forward, by host and port.
func List(args features.ServiceArgs, d Deps) ([]Forward, error) {
	if err := may(args, infra.ActionRead); err != nil {
		return nil, err
	}
	return list(root(args), d)
}

func list(args features.ServiceArgs, d Deps) ([]Forward, error) {
	type row struct {
		Forward
		RecordID string `json:"_id"`
		Seq      uint64 `json:"_seq"`
	}
	rows, err := find[row](args, d, controlplane.EntityForward)
	if err != nil {
		return nil, err
	}
	hosts, err := find[machine](args, d, controlplane.EntityHost)
	if err != nil {
		return nil, err
	}
	instances, err := find[machine](args, d, controlplane.EntityInstance)
	if err != nil {
		return nil, err
	}
	names := map[string]string{}
	for _, m := range append(hosts, instances...) {
		names[m.ID] = m.Name
	}
	ports := d.poolPorts(args)
	said := map[string]map[string]hostd.ForwardState{}
	out := make([]Forward, 0, len(rows))
	for _, r := range rows {
		f := r.Forward
		f.ID, f.seq = r.RecordID, r.Seq
		f.HostName, f.InstanceName = names[f.Host], names[f.Instance]
		if f.AllowFrom == nil {
			f.AllowFrom = []string{}
		}
		if _, ok := said[f.Host]; !ok {
			said[f.Host] = d.reported(args.Context(), f.Host)
		}
		if f.Enabled {
			f.Connections = said[f.Host][f.ID].Connections
		}
		f.Internet = Unknown
		if p, ok := ports[f.Host]; ok && p != "" {
			f.Internet = Closed
			if letsIn(p, f.Port) {
				f.Internet = Open
			}
		}
		out = append(out, f)
	}
	slices.SortFunc(out, func(a, b Forward) int {
		return cmp.Or(cmp.Compare(a.HostName, b.HostName), cmp.Compare(a.Port, b.Port), cmp.Compare(a.ServerName, b.ServerName), cmp.Compare(a.ID, b.ID))
	})
	return out, nil
}

func (d Deps) reported(ctx context.Context, host string) map[string]hostd.ForwardState {
	if d.Facts == nil {
		return nil
	}
	raw, ok, err := d.Facts(ctx, host)
	if err != nil || !ok {
		return nil
	}
	var f struct {
		Forwards map[string]hostd.ForwardState `json:"forwards"`
	}
	_ = json.Unmarshal(raw, &f)
	return f.Forwards
}

// one is the forward a person named: by its id, or by its port when only
// one has it.
func one(all []Forward, ref string) (Forward, error) {
	ref = strings.TrimSpace(ref)
	var found []Forward
	for _, f := range all {
		if f.ID == ref {
			return f, nil
		}
		if strconv.Itoa(f.Port) == ref {
			found = append(found, f)
		}
	}
	switch len(found) {
	case 0:
		return Forward{}, refuse("forward_not_found", "there is no forward %s: name one by its port or its id", ref)
	case 1:
		return found[0], nil
	}
	ids := []string{}
	for _, f := range found {
		ids = append(ids, fmt.Sprintf("%s (%s)", f.ID, cmp.Or(f.ServerName, f.HostName)))
	}
	return Forward{}, refuse("which_forward", "several forwards have port %s: say which by its id: %s", ref, strings.Join(ids, ", "))
}

// instance is the container a person named, by its record's id or its name.
func instance(all []machine, ref string) (machine, error) {
	ref = strings.TrimSpace(ref)
	var found []machine
	names := []string{}
	for _, m := range all {
		if m.Status == "absent" {
			continue
		}
		if m.ID == ref {
			return m, nil
		}
		if strings.EqualFold(m.Name, ref) {
			found = append(found, m)
		}
		names = append(names, m.Name)
	}
	slices.Sort(names)
	switch len(found) {
	case 0:
		return machine{}, refuse("instance_not_found", "there is no container %q: there are %s", ref, cmp.Or(strings.Join(names, ", "), "none"))
	case 1:
		return found[0], nil
	}
	return machine{}, refuse("which_instance", "several containers are named %s: say which by its record's id", ref)
}

// check says what is wrong with a forward beside the others there are.
func check(f Forward, all []Forward) error {
	x := forward.Forward{ID: "this", Port: f.Port, Mode: f.Mode, ServerName: f.ServerName, AllowFrom: f.AllowFrom, MaxConnections: f.MaxConnections, MaxPerAddress: f.MaxPerAddress}
	if err := (forward.Table{Forwards: []forward.Forward{x}}).Check(); err != nil {
		first, _, _ := strings.Cut(err.Error(), "\n")
		return refuse("bad_forward", "%s", strings.TrimPrefix(first, "forward this: "))
	}
	if f.TargetPort < 1 || f.TargetPort > 65535 {
		return refuse("bad_forward", "%d is not a port of the container", f.TargetPort)
	}
	if by := taken[f.Port]; by != "" {
		return refuse("port_taken", "port %d of the host belongs to %s", f.Port, by)
	}
	for _, o := range all {
		if o.ID == f.ID || o.Host != f.Host || o.Port != f.Port {
			continue
		}
		if o.Mode != forward.TLSName || f.Mode != forward.TLSName {
			return refuse("port_taken", "port %d already goes to %s (forward %s); only forwards by TLS name share a port", f.Port, cmp.Or(o.InstanceName, o.Instance), o.ID)
		}
		if forward.Name(o.ServerName) == forward.Name(f.ServerName) {
			return refuse("port_taken", "%s on port %d already goes to %s (forward %s)", o.ServerName, f.Port, cmp.Or(o.InstanceName, o.Instance), o.ID)
		}
	}
	return nil
}

// with is f with a change's fields, and the record fields that differ.
func with(f Forward, c Change, instances []machine) (Forward, map[string]any, error) {
	was, set := f, map[string]any{}
	if c.Instance != nil {
		m, err := instance(instances, *c.Instance)
		if err != nil {
			return f, nil, err
		}
		if was.Host != "" && m.Host != was.Host {
			return f, nil, refuse("other_host", "%s runs on another machine: a port goes only to a container beside it", m.Name)
		}
		if m.Host == "" {
			return f, nil, refuse("no_host", "%s is on no host yet", m.Name)
		}
		f.Instance, f.InstanceName, f.Host = m.ID, m.Name, m.Host
	}
	take(&f.Name, c.Name)
	take(&f.Port, c.Port)
	take(&f.ServerName, c.ServerName)
	take(&f.TargetPort, c.TargetPort)
	take(&f.ClientAddress, c.ClientAddress)
	take(&f.AllowFrom, c.AllowFrom)
	take(&f.MaxConnections, c.MaxConnections)
	take(&f.MaxPerAddress, c.MaxPerAddress)
	take(&f.Enabled, c.Enabled)
	f.Name, f.ServerName = strings.TrimSpace(f.Name), forward.Name(f.ServerName)
	if f.TargetPort == 0 {
		f.TargetPort = f.Port
	}
	f.Mode = forward.TCP
	if f.ServerName != "" {
		f.Mode = forward.TLSName
	}
	put := func(field string, same bool, v any) {
		if !same {
			set[field] = v
		}
	}
	put("host", f.Host == was.Host, f.Host)
	put("instance", f.Instance == was.Instance, f.Instance)
	put("name", f.Name == was.Name, f.Name)
	put("port", f.Port == was.Port, f.Port)
	put("mode", f.Mode == was.Mode, f.Mode)
	put("serverName", f.ServerName == was.ServerName, f.ServerName)
	put("targetPort", f.TargetPort == was.TargetPort, f.TargetPort)
	put("clientAddress", f.ClientAddress == was.ClientAddress, f.ClientAddress)
	put("allowFrom", slices.Equal(f.AllowFrom, was.AllowFrom), f.AllowFrom)
	put("maxConnections", f.MaxConnections == was.MaxConnections, f.MaxConnections)
	put("maxPerAddress", f.MaxPerAddress == was.MaxPerAddress, f.MaxPerAddress)
	if f.Enabled != was.Enabled {
		set["enabled"], set["message"] = f.Enabled, ""
		set["state"] = controlplane.ForwardOff
		if f.Enabled {
			set["state"] = controlplane.ForwardWaiting
		}
	}
	return f, set, nil
}

func take[T any](to *T, v *T) {
	if v != nil {
		*to = *v
	}
}

// Add has a port go to a container.
func Add(args features.ServiceArgs, d Deps, c Change) (Forward, error) {
	if err := may(args, infra.ActionAdmin); err != nil {
		return Forward{}, err
	}
	if c.Instance == nil || c.Port == nil {
		return Forward{}, refuse("bad_forward", "say the port and the container it goes to")
	}
	r := root(args)
	all, instances, err := d.read(r)
	if err != nil {
		return Forward{}, err
	}
	on := true
	if c.Enabled == nil {
		c.Enabled = &on
	}
	f, set, err := with(Forward{}, c, instances)
	if err != nil {
		return Forward{}, err
	}
	if err := check(f, all); err != nil {
		return Forward{}, err
	}
	f.ID = strconv.FormatUint(features.NewTSID(), 10)
	if !f.Enabled {
		set["enabled"], set["state"] = false, controlplane.ForwardOff
	}
	res := d.command(args, "record.create", f.ID, map[string]any{"values": set})
	if res.Common.Code >= 300 {
		return Forward{}, refuse("forward_refused", "cannot add the forward: %s", said(res))
	}
	return d.after(r, f.ID, res.Seq)
}

// Edit changes a forward. New connections follow at once; those open stay
// where they are, unless it is turned off or they may no longer connect.
func Edit(args features.ServiceArgs, d Deps, ref string, c Change) (Forward, error) {
	if err := may(args, infra.ActionAdmin); err != nil {
		return Forward{}, err
	}
	r := root(args)
	for range 6 {
		all, instances, err := d.read(r)
		if err != nil {
			return Forward{}, err
		}
		cur, err := one(all, ref)
		if err != nil {
			return Forward{}, err
		}
		f, set, err := with(cur, c, instances)
		if err != nil {
			return Forward{}, err
		}
		if err := check(f, all); err != nil {
			return Forward{}, err
		}
		if len(set) == 0 {
			return cur, nil
		}
		ref = cur.ID // its port may be what changes
		res := d.command(args, "record.update", f.ID, map[string]any{"expect": cur.seq, "set": set})
		if res.Common.Code < 300 {
			return d.after(r, f.ID, res.Seq)
		}
		if res.Common.Code != http.StatusConflict && res.Common.ErrorCode != "record_changed" && !slices.ContainsFunc(res.Problems, func(p live.Problem) bool { return p.Code == "record_changed" }) {
			return Forward{}, refuse("forward_refused", "cannot change the forward: %s", said(res))
		}
	}
	return Forward{}, refuse("forward_busy", "the forward kept changing: try again")
}

// Remove ends a forward, and its connections with it.
func Remove(args features.ServiceArgs, d Deps, ref string) (Forward, error) {
	if err := may(args, infra.ActionAdmin); err != nil {
		return Forward{}, err
	}
	all, _, err := d.read(root(args))
	if err != nil {
		return Forward{}, err
	}
	f, err := one(all, ref)
	if err != nil {
		return Forward{}, err
	}
	res := d.command(args, "record.delete", f.ID, map[string]any{})
	if res.Common.Code >= 300 {
		return Forward{}, refuse("forward_refused", "cannot remove the forward: %s", said(res))
	}
	return f, nil
}

func (d Deps) read(args features.ServiceArgs) ([]Forward, []machine, error) {
	if d.Records.Projections != nil {
		_ = d.Records.Projections.Settle(args.Context(), features.RootTenantID, data.Projector)
	}
	all, err := list(args, d)
	if err != nil {
		return nil, nil, err
	}
	instances, err := find[machine](args, d, controlplane.EntityInstance)
	return all, instances, err
}

func (d Deps) after(args features.ServiceArgs, id string, seq uint64) (Forward, error) {
	_, _ = d.Records.Projections.WaitFor(args.Context(), features.RootTenantID, data.Projector, controlplane.EntityForward+"."+id, seq, 5*time.Second)
	all, err := list(args, d)
	if err != nil {
		return Forward{}, err
	}
	return one(all, id)
}

// command sends a record command as the root tenant's service, for the
// person who asked.
func (d Deps) command(args features.ServiceArgs, typ, id string, a map[string]any) bus.Result {
	a["entity"] = controlplane.EntityForward
	raw, _ := json.Marshal(a)
	log.With("forward", id).With("by", args.Principal.String()).Info(args.Context(), "forwards: %s", typ)
	return d.Records.Bus.Execute(bus.Request{ServiceArgs: root(args), ID: "forward-" + strconv.FormatUint(features.NewTSID(), 10), Type: typ, Target: id, Args: raw, Actor: source})
}

func said(res bus.Result) string {
	if len(res.Problems) > 0 {
		return res.Problems[0].Message
	}
	return res.Common.Message
}
