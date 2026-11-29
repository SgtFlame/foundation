package installs

import (
	"testing"

	"github.com/SgtFlame/foundation/backend/features/apps"
)

// A host lists the installed apps' panels for it, by app then id, and
// only those of apps its viewer may use (forge 40f).
func TestPanelsFor(t *testing.T) {
	inst := func(app string, status string, panels ...apps.Panel) apps.Install {
		return apps.Install{App: app, Status: status, Version: apps.Version{Manifest: apps.Manifest{ID: app, Panels: panels}}}
	}
	installed := map[string]apps.Install{
		"sales": inst("sales", apps.InstallInstalled, apps.Panel{ID: "deal", Host: "mail:thread", Prefab: "d"}, apps.Panel{ID: "contact", Host: "mail:thread", Prefab: "c", Title: "CRM"}, apps.Panel{ID: "other", Host: "tasks:task", Prefab: "o"}),
		"help":  inst("help", apps.InstallInstalled, apps.Panel{ID: "ticket", Host: "mail:thread", Prefab: "t"}),
		"gone":  inst("gone", apps.InstallUninstalled, apps.Panel{ID: "x", Host: "mail:thread", Prefab: "x"}),
		"hid":   inst("hid", apps.InstallInstalled, apps.Panel{ID: "y", Host: "mail:thread", Prefab: "y"}),
	}
	got := panelsFor(installed, "mail:thread", func(in apps.Install, _ apps.Panel) bool { return in.App != "hid" })
	want := []PanelRef{
		{App: "help", ID: "ticket", Page: "help/panel:ticket"},
		{App: "sales", ID: "contact", Page: "sales/panel:contact", Title: "CRM"},
		{App: "sales", ID: "deal", Page: "sales/panel:deal"},
	}
	if len(got) != len(want) {
		t.Fatalf("panels: %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("panel %d: %+v, want %+v", i, got[i], want[i])
		}
	}
	if got := panelsFor(installed, "none:here", func(apps.Install, apps.Panel) bool { return true }); len(got) != 0 {
		t.Fatalf("panels for an unknown host: %+v", got)
	}
}
