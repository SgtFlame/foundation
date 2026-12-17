package appcataloghandlers

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"

	"github.com/SgtFlame/foundation/backend/features"
	"github.com/SgtFlame/foundation/backend/features/apps/installs"
	"github.com/SgtFlame/foundation/backend/features/apps/rest/appcatalogdto"
	"github.com/SgtFlame/foundation/backend/features/apps/services/appcatalogservice"
	"github.com/SgtFlame/foundation/backend/features/authz"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/live"
)

// tenantOf is the tenant a query names, the caller's own by default.
func tenantOf(p features.Principal, params json.RawMessage) uint64 {
	var a struct {
		Tenant string `json:"tenant"`
	}
	_ = json.Unmarshal(params, &a)
	if id, err := strconv.ParseUint(a.Tenant, 10, 64); err == nil {
		return id
	}
	return p.TenantID
}

// ContributeLive registers the catalog's queries: the lists, sent again
// whenever an offer or one of the tenant's installs changes. changes
// signals a change to offers in any process until ctx ends.
func ContributeLive(reg *extensions.Registry, service func() appcatalogservice.Service, changes func(ctx context.Context) (<-chan struct{}, error)) {
	live.Queries.Register(reg, live.Query{
		Descriptor: extensions.Descriptor{ID: "apps.tenant", Source: "apps"}, Title: "A tenant's applications",
		Description: "The applications of a tenant you administer, installed or not, by name: {apps: [{app, name, description, icon, kind (app, demo, bundle, library or tenant), state (installed, available, notOffered), offered, offeredAll, offeredWith (the bundle offered that holds it), contains (a bundle's apps), included (comes with the server or other apps), installs (what installing it would install too), neededBy (installed apps that need it), update, version, grants}]}.",
		Params:      json.RawMessage(`{"type":"object","properties":{"tenant":{"type":"string","description":"The tenant's id; your own when left out"}}}`),
		Examples:    []json.RawMessage{json.RawMessage(`{"tenant":"1"}`)},
		Action:      "app.install",
		Resource: func(p features.Principal, params json.RawMessage) string {
			return authz.Resource("tenant", tenantOf(p, params))
		},
		Run: func(f live.Feed) error {
			tenant := tenantOf(f.Args().Principal, f.Params())
			moved, err := f.Store().Watch(f.Context(), tenant, installs.Projector, installs.TargetType+".*")
			if err != nil {
				return err
			}
			return again(f, changes, moved, func() (any, features.ServiceResponse) {
				resp := service().List(appcatalogservice.ListArgs{ServiceArgs: f.Args(), TenantID: tenant})
				return map[string]any{"apps": appcatalogdto.ItemsFrom(resp.Apps)}, resp.Common
			})
		},
	})
	live.Queries.Register(reg, live.Query{
		Descriptor: extensions.Descriptor{ID: "apps.offers", Source: "apps"}, Title: "Application offers",
		Description: "Every application of the deployment and the tenants it is offered to, for a Super Administrator: {apps: [{app, name, description, icon, kind, audience (none, all or selected), tenants (ids, when selected)}]}.",
		Params:      json.RawMessage(`{"type":"object","properties":{}}`),
		Action:      "appCatalog.offer",
		Resource:    func(features.Principal, json.RawMessage) string { return authz.OnApp },
		Run: func(f live.Feed) error {
			return again(f, changes, nil, func() (any, features.ServiceResponse) {
				resp := service().Offers(appcatalogservice.OffersArgs{ServiceArgs: f.Args()})
				return map[string]any{"apps": appcatalogdto.OffersFrom(resp.Apps)}, resp.Common
			})
		},
	})
}

// again sends read's result, then again after every change.
func again(f live.Feed, changes func(ctx context.Context) (<-chan struct{}, error), installs <-chan *live.Entry, read func() (any, features.ServiceResponse)) error {
	var offers <-chan struct{}
	if changes != nil {
		ch, err := changes(f.Context())
		if err != nil {
			return err
		}
		offers = ch
	}
	// the installs as they are come first, up to the nil
	for installs != nil {
		if e, ok := <-installs; !ok || e == nil {
			break
		}
	}
	pos := live.Position{}
	for {
		data, common := read()
		if common.Code >= 300 {
			return errors.New(common.Message)
		}
		f.Snapshot(data, pos)
		select {
		case <-f.Context().Done():
			return nil
		case _, ok := <-offers:
			if !ok {
				return nil
			}
		case e, ok := <-installs:
			if !ok {
				return nil
			}
			if e != nil {
				pos = live.Position{e.Value.Stream: e.Value.Seq}
			}
		}
	}
}
