// Package docstest holds the docs tests' shared fixtures (forge 62m-1a).
package docstest

import (
	"context"
	"encoding/json"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/live/bus"
	"github.com/SgtFlame/foundation/backend/features/live/natsd"
	"github.com/SgtFlame/foundation/backend/features/live/project"
	"github.com/SgtFlame/foundation/backend/features/records/data"
	"github.com/SgtFlame/foundation/backend/features/records/entities"
)

// Local is the local principal's arguments.
func Local() features.ServiceArgs {
	return features.ServiceArgs{Ctx: context.Background(), Principal: features.LocalPrincipal()}
}

// Campaigns is a records stack with an Owner type and a Campaign type
// (title, an enum status, a money budget, a relation to its owner) and
// four campaigns.
func Campaigns(t *testing.T) data.Deps {
	reg := extensions.NewRegistry()
	var entityDeps entities.Deps
	var deps data.Deps
	entities.Contribute(reg, func() entities.Deps { return entityDeps })
	data.Contribute(reg, func() data.Deps { return deps })
	srv := natsd.StartTest(t)
	p := project.New(srv.JS(), reg)
	t.Cleanup(p.Close)
	b := bus.New(p)
	deps = data.Deps{Projections: p, Bus: b}
	entityDeps = entities.Deps{Projections: p, OnPublish: func(a features.ServiceArgs) error { return data.Follow(a, deps) }}
	var n atomic.Int64
	ok := func(typ, target string, a any) bus.Result {
		t.Helper()
		raw, _ := json.Marshal(a)
		res := b.Execute(bus.Request{ServiceArgs: Local(), ID: fmt.Sprintf("c%d", n.Add(1)), Type: typ, Target: target, Args: raw})
		if res.Common.Code >= 300 {
			t.Fatalf("%s: %s %+v", typ, res.Common.Message, res.Problems)
		}
		return res
	}
	publish := func(id string) {
		t.Helper()
		res := ok("entity.publish", id, map[string]any{"rev": 1})
		if _, err := p.WaitFor(context.Background(), features.LocalTenantID, entities.PublishedProjector, "entity."+id, res.Seq, 3*time.Second); err != nil {
			t.Fatal(err)
		}
	}
	ok("entity.create", "owner", map[string]any{"name": "Owner", "titleField": "name", "fields": []any{
		map[string]any{"name": "name", "type": "text"},
	}})
	publish("owner")
	ok("entity.create", "campaign", map[string]any{"name": "Campaign", "titleField": "title", "fields": []any{
		map[string]any{"name": "title", "type": "text"},
		map[string]any{"name": "status", "type": "enum", "options": []any{
			map[string]any{"id": "planned", "name": "Planned"}, map[string]any{"id": "live", "name": "Live"}}},
		map[string]any{"name": "budget", "type": "money", "currency": "USD"},
		map[string]any{"name": "owner", "type": "relation", "relation": map[string]any{"entity": "owner"}},
		map[string]any{"name": "rank", "type": "number"},
	}})
	publish("campaign")
	ana := ok("record.create", "", map[string]any{"entity": "owner", "values": map[string]any{"name": "Ana"}}).Target
	for i, c := range []struct{ title, status, budget string }{
		{"Launch week", "live", "1200.00"}, {"Webinar", "planned", "300.00"}, {"Newsletter", "live", "50.00"}, {"Podcast tour", "planned", "800.00"},
	} {
		ok("record.create", "", map[string]any{"entity": "campaign", "values": map[string]any{"title": c.title, "status": c.status, "budget": c.budget, "owner": ana, "rank": i}})
	}
	if err := p.Settle(context.Background(), features.LocalTenantID, data.Projector); err != nil {
		t.Fatal(err)
	}
	return deps
}
