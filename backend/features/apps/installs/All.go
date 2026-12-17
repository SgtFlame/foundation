package installs

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/SgtFlame/foundation/backend/features/apps"
	"github.com/SgtFlame/foundation/backend/features/live"
)

// All is every app's install in a tenant, those uninstalled too, by app
// (forge 88a: the catalog reads them for a tenant the caller administers).
func All(ctx context.Context, store live.Store, tenant uint64) (map[string]apps.Install, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel() // ends the watch once the current values are in
	entries, err := store.Watch(ctx, tenant, Projector, TargetType+".*")
	if err != nil {
		return nil, err
	}
	out := map[string]apps.Install{}
	for e := range entries {
		if e == nil {
			return out, nil
		}
		var in apps.Install
		if !e.Deleted && json.Unmarshal(e.Value.Value, &in) == nil {
			out[strings.TrimPrefix(e.Key, TargetType+".")] = in
		}
	}
	return out, ctx.Err()
}

// Dependents are the running apps of installed that require app, by id.
func Dependents(installed map[string]apps.Install, app string) []string {
	var out []string
	for id, in := range installed {
		if id == app || !in.Installed() {
			continue
		}
		for _, r := range in.Version.Manifest.Requires.Apps {
			if r == app {
				out = append(out, id)
			}
		}
	}
	return out
}
