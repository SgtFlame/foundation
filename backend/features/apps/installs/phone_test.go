package installs_test

import (
	"testing"

	"github.com/SgtFlame/foundation/backend/features/ui"
)

// A phone opens the app on its phone home, draws the pages the phone
// section overrides by their phone prefab or variant, and the rest by
// their own; a browser narrowed to a phone follows at once (forge 87a-1).
func TestAppOnAPhone(t *testing.T) {
	f := setup(t)
	f.tasks(false)
	own := "app:tasks"
	f.publishPrefab("myTasks", f.ok("prefab.insertNode", "myTasks", map[string]any{"node": map[string]any{"type": "mui.heading", "key": "h", "props": map[string]any{"text": "Mine on a desk"}}}).Seq)
	// Task detail has a compact variant, which its text reads
	f.ok("prefab.setInterface", "taskDetail", map[string]any{"props": map[string]any{"id": map[string]any{"type": "string", "required": true}, "dense": map[string]any{"type": "bool"}}})
	f.ok("prefab.setVariants", "taskDetail", map[string]any{"variants": map[string]any{"compact": map[string]any{"props": map[string]any{"dense": true}}}})
	f.publishPrefab("taskDetail", f.ok("prefab.insertNode", "taskDetail", map[string]any{"node": map[string]any{"type": "mui.text", "key": "id",
		"bind": map[string]any{"text": `=(props.dense == true ? "Dense " : "Task ") + props.id + " on a " + client.formFactor`}}}).Seq)
	f.ok("prefab.create", "myTasksPhone", map[string]any{"name": "My tasks on a phone", "owner": own})
	f.publishPrefab("myTasksPhone", f.ok("prefab.insertNode", "myTasksPhone", map[string]any{"node": map[string]any{"type": "mui.heading", "key": "h", "props": map[string]any{"text": "Mine in a pocket"}}}).Seq)
	f.publishRest()

	// The check: at most five tabs, routes the app has, a variant its prefab has
	six := []any{}
	for range 6 {
		six = append(six, map[string]any{"title": "Mine", "route": "/mine"})
	}
	f.refused("app.setPhone", "tasks", map[string]any{"phone": map[string]any{"nav": six}}, "manifest.phone.nav", "at most 5")
	f.refused("app.setPhone", "tasks", map[string]any{"phone": map[string]any{"pages": []any{map[string]any{"route": "/nope", "prefab": "myTasksPhone"}}}}, "manifest.phone.pages[/nope].route", "no page at /nope")
	f.refused("app.setPhone", "tasks", map[string]any{"phone": map[string]any{"pages": []any{map[string]any{"route": "/task/:id", "variant": "loud"}}}}, "manifest.phone.pages[/task/:id].variant", "no variant")

	f.ok("app.setPhone", "tasks", map[string]any{"phone": map[string]any{"nav": []any{map[string]any{"title": "Mine", "route": "/mine"}}, "home": "/mine",
		"pages": []any{map[string]any{"route": "/mine", "prefab": "myTasksPhone"}, map[string]any{"route": "/task/:id", "variant": "compact"}}}})
	f.publish(f.ok("app.setInfo", "tasks", map[string]any{"description": "on phones too"}).Seq)
	f.lifecycle("app.install", "tasks", map[string]any{})
	src := ui.AppSources.All(f.reg)[0]
	eventually(t, "the app listed", func() bool { a, _ := src.Apps(args()); return len(a) > 0 })

	phone := f.openOn("tasks/main", nil, ui.Client{FormFactor: ui.FormPhone})
	phone.until("showing the phone's My tasks", func(p *page) bool { return p.shows("Mine in a pocket") })
	phone.s.Event(args(), "app.navigate", nil, map[string]any{"route": "/task/t1"})
	phone.until("the task in its compact variant", func(p *page) bool { return p.shows("Dense t1 on a phone") })

	desk := f.openOn("tasks/main", nil, ui.Client{FormFactor: ui.FormDesktop})
	desk.until("showing the desk's My tasks", func(p *page) bool { return p.shows("Mine on a desk") })
	// Narrowed to a phone: the same session draws the phone's page
	desk.s.SetClient(ui.Client{FormFactor: ui.FormPhone})
	desk.until("following the phone", func(p *page) bool { return p.shows("Mine in a pocket") && !p.shows("Mine on a desk") })
	desk.s.SetClient(ui.Client{FormFactor: ui.FormDesktop})
	desk.until("back on the desk", func(p *page) bool { return p.shows("Mine on a desk") })
	desk.s.Event(args(), "app.navigate", nil, map[string]any{"route": "/task/t1"})
	desk.until("the task in full", func(p *page) bool { return p.shows("Task t1 on a desktop") })

	// No form factor sent: a desktop
	plain := f.open("tasks/main", nil)
	plain.until("showing the desk's My tasks", func(p *page) bool { return p.shows("Mine on a desk") })
}
