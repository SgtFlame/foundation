package installs

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/SgtFlame/foundation/backend/features/apps"
	"github.com/SgtFlame/foundation/backend/features/extensions"
	"github.com/SgtFlame/foundation/backend/features/live"
)

// PanelsQuery lists the installed apps' panels for a host (forge 40f).
const PanelsQuery = "app.panels"

// PanelRef is one panel a host shows: the page the browser opens for it.
type PanelRef struct {
	App   string `json:"app"`
	ID    string `json:"id"`
	Page  string `json:"page"` // <appId>/panel:<id>
	Title string `json:"title,omitempty"`
}

// panelsFor are the panels of the installed apps in installed for host that
// the principal of args may reach, by app then id.
func panelsFor(installed map[string]apps.Install, host string, may func(app string) bool) []PanelRef {
	out := []PanelRef{}
	for app, in := range installed {
		if !in.Installed() {
			continue
		}
		for _, p := range in.Version.Manifest.Panels {
			if p.Host == host && may(app) {
				out = append(out, PanelRef{App: app, ID: p.ID, Page: app + "/" + apps.PanelPage + p.ID, Title: p.Title})
			}
		}
	}
	slices.SortStableFunc(out, func(a, b PanelRef) int {
		if c := strings.Compare(a.App, b.App); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

func contributePanels(reg *extensions.Registry, deps func() Deps) {
	live.Queries.Register(reg, live.Query{
		Descriptor: extensions.Descriptor{ID: PanelsQuery, Source: "apps"}, Title: "Panels for a host",
		Description: "The panels installed apps place in a host (forge 40f), such as mail:thread: [{app, id, page, title}], page being the UI page <appId>/panel:<id> to open with the host's params. Only the apps the reader may use (read one of their own entity types' records) are listed; replaced whole when an app is installed, upgraded or uninstalled.",
		Params:      json.RawMessage(`{"type":"object","properties":{"host":{"type":"string","description":"The host slot, <app>:<place>, such as mail:thread"}},"required":["host"]}`),
		Examples:    []json.RawMessage{json.RawMessage(`{"host":"mail:thread"}`)},
		Action:      "ui.read",
		Run: func(f live.Feed) error {
			var a struct{ Host string }
			_ = json.Unmarshal(f.Params(), &a)
			d := deps()
			args := f.Args()
			entries, err := f.Store().Watch(f.Context(), args.Principal.TenantID, Projector, TargetType+".*")
			if err != nil {
				return err
			}
			installed := map[string]apps.Install{}
			sent, started := false, false
			send := func() {
				value := panelsFor(installed, a.Host, func(app string) bool { return reaches(args, d, app) == nil })
				if !sent {
					sent = true
					f.Snapshot(value, live.Position{})
					return
				}
				raw, _ := json.Marshal(value)
				f.Change(live.Delta{Op: "replace", Value: raw}, live.Position{})
			}
			for {
				select {
				case <-f.Context().Done():
					return nil
				case e, ok := <-entries:
					if !ok {
						return nil
					}
					if e == nil {
						started = true
						send()
						continue
					}
					var in apps.Install
					if !e.Deleted && json.Unmarshal(e.Value.Value, &in) == nil {
						installed[e.Key[len(TargetType)+1:]] = in
					} else {
						delete(installed, e.Key[len(TargetType)+1:])
					}
					if started {
						send()
					}
				}
			}
		},
	})
}
