package controlplane

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/SgtFlame/foundation/backend/features/controlplane/ctl"
	"github.com/SgtFlame/foundation/backend/features/controlplane/hostd"
	"github.com/SgtFlame/foundation/backend/features/records/data"
)

// The states of a forward's record beside those its host reports
// (forward.Listening, forward.Failed).
const (
	ForwardWaiting = "waiting" // its host has not said yet
	ForwardOff     = "off"
)

// forwardsOf are the forwards a host's daemon gets: those of its ports
// that are on, in the order they were made.
func forwardsOf(host string, all map[string]map[string]json.RawMessage) []map[string]json.RawMessage {
	out := []map[string]json.RawMessage{}
	for _, r := range all {
		if str(r, "host") != host || !isTrue(r, "enabled") {
			continue
		}
		f := map[string]json.RawMessage{"id": r[data.MetaID]}
		for _, k := range []string{"port", "mode", "serverName", "instance", "targetPort", "allowFrom", "maxConnections", "maxPerAddress"} {
			if v, ok := r[k]; ok && string(v) != "null" {
				f[k] = v
			}
		}
		if isTrue(r, "clientAddress") {
			f["proxyHeader"] = r["clientAddress"]
		}
		out = append(out, f)
	}
	sortByID(out)
	return out
}

// knownForwards gives each forward that waits what its host said last: one
// turned off and on between two reports is reported no differently.
func knownForwards(ctx context.Context, d Deps, all map[string]map[string]json.RawMessage) error {
	hosts := map[string]bool{}
	var errs []error
	for _, r := range all {
		host := str(r, "host")
		if str(r, "state") != ForwardWaiting || hosts[host] {
			continue
		}
		hosts[host] = true
		raw, ok, err := d.Control.Facts(ctx, ctl.Target{Kind: ctl.KindHost, ID: host})
		if err == nil && ok {
			err = foldForwards(ctx, d, raw)
		}
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// foldForwards writes what a host's facts say of its forwards on their
// records. How many connections each has stays in the facts, which are not
// kept: it changes all the time.
func foldForwards(ctx context.Context, d Deps, facts json.RawMessage) error {
	var f struct {
		Forwards map[string]hostd.ForwardState `json:"forwards"`
	}
	if err := json.Unmarshal(facts, &f); err != nil {
		return log.Wrap(err)
	}
	var errs []error
	for id, s := range f.Forwards {
		errs = append(errs, amend(ctx, d, EntityForward, id, "ctl-forward-"+id, func(r map[string]json.RawMessage) map[string]any {
			if !isTrue(r, "enabled") || s.State == "" {
				return nil // a report from before it was turned off
			}
			set := map[string]any{"state": s.State}
			if s.Message != str(r, "message") {
				set["message"] = s.Message
			}
			return set
		}))
	}
	return errors.Join(errs...)
}
