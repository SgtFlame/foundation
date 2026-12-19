package prefabs_test

import (
	"testing"

	"github.com/SgtFlame/foundation/backend/features/ui"
)

// Guide names (forge 170k-1): a node named for guides keeps its name on
// what it draws, a repeat's rows and an instance's root included; a bad
// name is refused; null clears it.
func TestGuideNames(t *testing.T) {
	st := newRender(t)
	st.do("prefab.create", "chip", map[string]any{"name": "Chip"})
	st.insert("chip", "", map[string]any{"type": "mui.chip", "key": "c", "props": map[string]any{"label": "x"}})
	st.publish("chip")
	st.do("prefab.create", "list", map[string]any{"name": "List"})
	st.do("prefab.setInterface", "list", map[string]any{"props": map[string]any{"items": map[string]any{"type": "json", "default": []any{map[string]any{"id": "a"}, map[string]any{"id": "b"}}}}})
	st.insert("list", "", map[string]any{"type": "mui.stack", "key": "root"})
	st.insert("list", "root", map[string]any{"type": "mui.button", "key": "add", "guide": "lessons.new", "props": map[string]any{"label": "New"}})
	st.insert("list", "root", map[string]any{"type": "repeat", "key": "rows", "props": map[string]any{"each": "=props.items", "as": "it", "key": "it.id"}})
	st.insert("list", "root/rows", map[string]any{"type": "prefab.chip", "key": "row", "guide": "lessons.row"})
	res := st.try("prefab.updateNode", "list", map[string]any{"path": "root/add", "guide": "9 lives"})
	if res.Common.Code != 422 || !hasProblem(res.Problems, "prefab.template.root/add.guide", "not a guide name") {
		t.Fatalf("a bad guide name was not refused: %d %+v", res.Common.Code, res.Problems)
	}
	st.do("prefab.updateNode", "list", map[string]any{"path": "root", "guide": "lessons"})
	st.publish("list")

	p := ui.PrefabPage("list", "", nil)
	p.ID, p.App, p.Title = "test/list", "test", "List"
	tree := st.open(p).tree()
	if tree.Guide != "lessons" || tree.Child("add") == nil || tree.Child("add").Guide != "lessons.new" {
		t.Fatalf("guide names were not kept: %s", text(tree))
	}
	rows := 0
	var walk func(n *ui.Node)
	walk = func(n *ui.Node) {
		if n.Guide == "lessons.row" {
			rows++
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(tree)
	if rows != 2 {
		t.Fatalf("%d rows carry their guide name, not 2: %s", rows, text(tree))
	}

	st.do("prefab.updateNode", "list", map[string]any{"path": "root/add", "guide": nil})
	st.publish("list")
	if n := st.open(p).tree().Child("add"); n == nil || n.Guide != "" {
		t.Fatalf("null did not clear the guide name: %s", text(n))
	}
}
