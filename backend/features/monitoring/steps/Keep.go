package steps

import (
	"encoding/json"
	"strconv"
	"time"

	"github.com/SgtFlame/foundation/backend/features/logging"
	"github.com/SgtFlame/foundation/backend/features/metrics"
	"github.com/nats-io/nats.go"
)

var log = logging.In("monitoring")

// TellSubject is where a process says to keep a trace: the others may hold
// a part of it.
const TellSubject = "steps.keep"

// Keeper stores what is kept in v, telling the other processes on nc over
// core NATS. Set says what is worth it, and Off stops.
type Keeper struct {
	k   *metrics.Keeper
	v   *logging.Victoria
	sub *nats.Subscription
}

// New makes the process's keeper, which keeps nothing until Set.
func New(v *logging.Victoria, nc *nats.Conn) (*Keeper, error) {
	k := &Keeper{v: v, k: &metrics.Keeper{
		Store: func(p metrics.Part) {
			for _, line := range Lines(p, v.App(), v.Instance()) {
				v.Enqueue(line)
			}
		},
		Watched: func(user string) bool {
			_, ok := v.UserLevel(user)
			return ok
		},
	}}
	if nc == nil {
		return k, nil
	}
	k.k.Tell = func(trace string) { _ = nc.Publish(TellSubject, []byte(trace)) }
	sub, err := nc.Subscribe(TellSubject, func(m *nats.Msg) {
		if len(m.Data) <= 64 {
			k.k.Heard(string(m.Data))
		}
	})
	if err != nil {
		return nil, log.Wrap(err)
	}
	k.sub = sub
	return k, nil
}

// Set follows the settings, and whether there is anywhere to store.
func (k *Keeper) Set(s Settings) {
	if !s.Enabled || !k.v.Target().Configured() {
		metrics.UseKeeper(nil)
		return
	}
	k.k.Set(s.Keeping())
	metrics.UseKeeper(k.k)
}

// Close stops keeping.
func (k *Keeper) Close() {
	metrics.UseKeeper(nil)
	if k.sub != nil {
		_ = k.sub.Unsubscribe()
	}
}

// Lines are a part's steps as log records, each at the time it began, of
// the lowest level: they are looked at by their trace, not read as news.
func Lines(p metrics.Part, app, instance string) [][]byte {
	out := make([][]byte, 0, len(p.Steps))
	for i, s := range p.Steps {
		r := map[string]any{
			"_time": s.Start.UTC().Format(time.RFC3339Nano), "_msg": s.Kind + " " + s.Name, "level": "debug",
			"app": app, "instance": instance, "source": "server", "domain": "step", "trace": p.Trace,
			"step.id": s.ID, "step.kind": s.Kind, "step.name": s.Name, "step.outcome": s.Outcome,
			"durationMs": millis(s.Took),
		}
		put := func(name, value string) {
			if value != "" {
				r[name] = value
			}
		}
		put("step.parent", s.Parent)
		put("tenant.id", p.Tenant)
		put("user.id", p.User)
		if s.Count > 1 {
			r["step.count"] = s.Count
			r["step.spanMs"] = millis(s.Last.Sub(s.Start))
		}
		if i == len(p.Steps)-1 {
			r["step.whole"] = "true"
			if p.Left > 0 {
				r["step.left"] = p.Left
			}
		}
		line, _ := json.Marshal(r)
		out = append(out, line)
	}
	return out
}

func millis(d time.Duration) json.Number {
	return json.Number(strconv.FormatFloat(float64(d.Microseconds())/1000, 'f', -1, 64))
}
