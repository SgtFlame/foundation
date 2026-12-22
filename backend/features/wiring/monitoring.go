package wiring

import (
	"context"
	"encoding/json"
	"strconv"
	"sync"
	"time"

	foundation "github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/identity"
	"github.com/SgtFlame/foundation/backend/features/monitoring/figures"
	"github.com/SgtFlame/foundation/backend/features/monitoring/natsmon"
	recordsdata "github.com/SgtFlame/foundation/backend/features/records/data"
)

// Monitoring (forge 72b-1, 72c-1): the monitoring.* queries. serve starts
// the reading of NATS itself, with the control plane's connections.
func init() {
	Register(Feature{
		Name: "monitoring",
		Contribute: func(reg *extensions.Registry, env *Env) error {
			natsmon.Contribute(reg, func() natsmon.QueryDeps {
				if env == nil {
					return natsmon.QueryDeps{}
				}
				return natsmon.QueryDeps{Control: env.Control, Tenants: env.tenantNames}
			})
			var known namesRead
			figures.Contribute(reg, func() figures.Deps {
				if env == nil {
					return figures.Deps{}
				}
				return figures.Deps{Store: env.Figures, Names: func(ctx context.Context) figures.Names { return known.read(ctx, env) }, Runs: env.infraRuns}
			})
			return nil
		},
	})
}

func (e *Env) tenantNames(ctx context.Context) (map[uint64]string, error) {
	if e.Identity == nil {
		return nil, nil
	}
	var ts []identity.Tenant
	if err := e.Identity.DB.WithContext(ctx).Find(&ts).Error; err != nil {
		return nil, err
	}
	out := map[uint64]string{}
	for _, t := range ts {
		out[t.ID] = t.Name
	}
	return out, nil
}

// infraRecords are records of the root tenant's infrastructure app, none
// where it is not installed. What the pages show of them is their names
// and when they ran, to whoever holds infra.read.
func (e *Env) infraRecords(ctx context.Context, q recordsdata.Query) []recordsdata.Record {
	d := e.RecordDeps()
	if d.Projections == nil {
		return nil
	}
	args := foundation.ServiceArgs{Ctx: ctx, Principal: foundation.ServicePrincipal(foundation.RootTenantID)}
	r, err := recordsdata.Find(args, d, q)
	if err != nil {
		return nil
	}
	return r.Records
}

func into(r recordsdata.Record, v any) bool {
	raw, err := json.Marshal(r)
	return err == nil && json.Unmarshal(raw, v) == nil
}

// namesRead keeps the names for a minute: every chart asks for them.
type namesRead struct {
	mu    sync.Mutex
	at    time.Time
	names figures.Names
}

func (n *namesRead) read(ctx context.Context, e *Env) figures.Names {
	n.mu.Lock()
	defer n.mu.Unlock()
	if time.Since(n.at) < time.Minute {
		return n.names
	}
	out := figures.Names{Machines: map[string]string{}, Tenants: map[string]string{}}
	for _, entity := range []string{"infraHost", "infraInstance"} {
		for _, raw := range e.infraRecords(ctx, recordsdata.Query{Entity: entity, Fields: []string{"name"}, Limit: 1000}) {
			var r struct {
				ID   string `json:"_id"`
				Name string `json:"name"`
			}
			if into(raw, &r) && r.Name != "" {
				out.Machines[r.ID] = r.Name
			}
		}
	}
	tenants, _ := e.tenantNames(ctx)
	for id, name := range tenants {
		out.Tenants[strconv.FormatUint(id, 10)] = name
	}
	n.at, n.names = time.Now(), out
	return out
}

// infraRuns are the infrastructure runs that began in a window, dry ones
// left out: they change nothing.
func (e *Env) infraRuns(ctx context.Context, from, to time.Time) []figures.Mark {
	text := func(t time.Time) json.RawMessage {
		raw, _ := json.Marshal(t.UTC().Format(time.RFC3339))
		return raw
	}
	var out []figures.Mark
	for _, raw := range e.infraRecords(ctx, recordsdata.Query{Entity: "infraRun", Fields: []string{"title", "startedAt", "dryRun"}, Limit: 50,
		Sort:   []recordsdata.Sort{{Field: "startedAt", Desc: true}},
		Filter: &recordsdata.Filter{And: []recordsdata.Filter{{Field: "startedAt", Op: "gte", Value: text(from)}, {Field: "startedAt", Op: "lte", Value: text(to)}}}}) {
		var r struct {
			ID        string    `json:"_id"`
			Title     string    `json:"title"`
			StartedAt time.Time `json:"startedAt"`
			DryRun    bool      `json:"dryRun"`
		}
		if into(raw, &r) && !r.DryRun {
			out = append(out, figures.Mark{At: r.StartedAt.Unix(), Kind: "run", Label: r.Title, Link: "workbench:infraRun/" + r.ID})
		}
	}
	return out
}
