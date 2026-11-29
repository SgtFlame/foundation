package uicomponents

// mui.tree (forge 35a-4): a tree of items given flat, each naming its
// parent. The browser holds nothing: expanded and selected come from the
// page, toggle asks the page to open or close an item (and load its
// children), and a drag sends move with the siblings the item lands
// between, ready for a command such as docs.page.move.
func init() {
	specs = append(specs, spec{id: "mui.tree", title: "Tree", category: "Collection", tags: []string{"tree", "outline", "hierarchy", "pages", "navigation"},
		description: "A tree of items given flat, each under its parent and drawn while the parent is open: a chevron to open and close, an icon (a name, or an emoji), the title, and an actions menu (… and right click). Items may be dragged to move them before, after or into another; a drop into an item's own subtree is refused. It holds no state: bind expanded and selected to the page's state, open an item on toggle (loading its children), and send a command on move.",
		props:       `"items":{"type":"array","description":"The items, each under its parent; siblings keep the list's order","items":{"type":"object","properties":{"id":{"type":"string"},"parent":{"type":"string","description":"The parent item's id; empty or missing from the list for the top level"},"title":{"type":"string"},"icon":{"type":"string","description":"An icon name or an emoji"},"childCount":{"type":"integer","description":"How many children it has, so it can be opened before they are loaded"}},"required":["id"]}},"expanded":{"type":"array","items":{"type":"string"},"description":"The ids of the open items"},"selected":{"type":"string","description":"The selected item's id"},"actions":{"type":"array","description":"The actions menu of every item","items":{"type":"object","properties":{"id":{"type":"string"},"label":{"type":"string"},"icon":{"type":"string"}}}},"draggable":{"type":"boolean","description":"Items may be dragged (when move is handled)"},"empty":{"type":"string","description":"What it shows when there are no items"},"width":{"type":"number","description":"Pixels, such as a side bar's; fills its container when left out"}`,
		required:    `"items"`,
		events: ev("toggle", "An item's chevron was clicked: payload {id, open}, open being whether it should now be open",
			"select", "An item was clicked: payload {id}",
			"move", "An item was dropped: payload {id, parent, after, before} (parent empty for the top level; after and before the siblings it lands between, empty for none)",
			"action", "An actions menu item was chosen: payload {id, action}"),
		example: `{"type":"mui.tree","key":"pages","props":{"items":[{"id":"1","title":"Handbook","icon":"📘","childCount":1},{"id":"2","parent":"1","title":"Onboarding"}],"expanded":["1"],"draggable":true,"actions":[{"id":"trash","label":"Move to trash","icon":"delete"}]},"bind":{"selected":"state.page"},"on":{"select":{"handler":"onOpen","payload":{"id":"event.id"}}}}`,
	})
}
