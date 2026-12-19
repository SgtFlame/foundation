# Guides

Guided lessons play in the learner's own Axiom, pointing at what to click, type or drag (forge 170k). This document holds what is built. The rest is planned in forge's `plans/170k-GuidedLessons.md`.

## Built in forge 170k-1: anchors

An **anchor** names a place on the page in a way that survives restyling. Its grammar is `frontend/common/src/guides/anchors.ts` (`parseAnchor`, `formatAnchor`, `zoneRect`, tested by `yarn test`).

**Layout anchors** are read from the flexlayout model, never from how the page looks. They are in the workbench's layout `main`, or in `layout:<id>/…` for a nested layout registered with `registerLayout(id, () => model)`:

- `tab:<kind>[#<object id>]` is an open tab's button. `kind` is the editor kind, such as `chat` or `app:messaging:main`.
- `tabset:<ref>` is a tabset. `ref` is `active`, the tabset's id, or the kind of its selected tab, else of any tab in it.
- `dock:<ref>:<left|right|top|bottom|center>` is a drop zone of a tabset. It is the outer quarter on that side, or the middle half for `center`.
- `splitter:<ref>:<side>` is the splitter on that side of a tabset.
- `maximize:<ref>` is a tabset's maximize button. flexlayout draws one only when there are two tabsets or more.
- `border:<left|right|top|bottom>` is a border, and `border:<tab id>` is a border tab's button (`border:devtools`).

**Graph anchors** are found inside the canvas marked `data-guide="graph:<graph id>"`, through React Flow's node and handle ids:

- `graph:<graph>/node:<id>` is a node.
- `graph:<graph>/node:<id>/pin:<in|out>:<pin>` is one of its pins (`data-guide-pin`, else the handle).
- `graph:<graph>/edge:<from>-><to>` is an edge (`data-guide-edge`, else an edge whose id is `<from>.<pin>><to>.<pin>`).

Every other anchor is an element marked `data-guide="<anchor>"`:

| Anchor | Where |
|---|---|
| `editors:<command id>` | A main menu entry for a command (`editors:open-chat`) |
| `sideview:<view id>` | A main menu entry for a side view |
| `section:<id>` | A main menu section's header |
| `sidebar:<item id>` | One of the `workbench.sideBarItem`s at the foot of the menu |
| `account-menu`, `workspace-menu`, `notifications` | The buttons at the foot of the menu |
| `composer`, `composer-send` | The chat's message box and its Send button |
| `ui:<name>` | A server-driven node with a guide name (below) |
| `palette:<type>`, `inspector:<field>`, `forge:<editor>/<action>` | Forge's editors |

**Guide names on server-driven nodes**: `ui.Node.Guide` (`guide` in JSON; `Node.G(name)` in Go) names a node for guides. It must be letters, digits, `.`, `-` and `_`, start with a letter, and be at most 64 characters (`ui.GuideName`; `ui.CheckPrefab` refuses others at `<path>.guide`). The evaluator keeps it on what the node draws: a repeat's rows, a `when`'s branch, an instance's root. `prefab.updateNode {guide}` sets it, and `null` clears it (an op with its inverse). The browser draws such a node inside `<div data-guide="ui:<name>" style="display: contents">`, as design pages do with `data-src`. This stands in for app-node key paths until forge 91a gives app sessions `Node.Src`.

**Resolving** (`src/guides/resolve.ts`):

- `resolve(anchor)` gives `{found, element, rect, visible, reason}`. When several elements match, it takes the first visible one. A `display: contents` wrapper's rectangle is the union of its children's. A missing anchor says why, for example "no chat tab is open".
- `reveal(anchor)` scrolls the element into view, or sends `guides:reveal` (`REVEAL`, detail `{anchor, node}`) to the canvas holding a graph anchor, which pans to it.
- `list()` names every anchor on the page now.

`window.axiomGuides` gives walks and Forge's tools the same three functions. A node's path names its content (`…/t<n>`) and its button is `…/tb<n>`. Paths repeat in nested layouts, so an element is taken only from its own layout's root.

Not built yet: anchors inside an editor's nested layout (each editor registers its own), app-node key paths (91a), and `guide.check`'s catalog (170k-2).
