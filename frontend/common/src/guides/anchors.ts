// Anchors (forge 170k-1, 96a's first half): one address space naming the
// places a guide points at, so a guide survives restyling and can be
// checked without a person. This module is the grammar alone (pure, tested
// by yarn test); resolve.ts finds an anchor on the page.
//
//   [layout:<id>/]tab:<kind>[#<object id>]  an open tab of a kind (its button)
//   [layout:<id>/]tabset:<ref>              a tabset: active, its id, or the kind of its selected tab
//   [layout:<id>/]dock:<ref>:<side>         a drop zone of a tabset: left, right, top, bottom, center
//   [layout:<id>/]splitter:<ref>:<side>     the splitter on a side of a tabset
//   [layout:<id>/]maximize:<ref>            a tabset's maximize button
//   [layout:<id>/]border:<side|tab id>      a border, or a border tab's button
//   graph:<graph>/node:<id>[/pin:<in|out>:<pin>] | graph:<graph>/edge:<from>-><to>
//     (<graph> * is any open graph, <id> ~<node type> its newest node of
//     that type: what a learner makes has new ids, 170k-8)
//   anything else                            an element marked data-guide="<anchor>":
//     editors:<command>, sideview:<view>, section:<id>, sidebar:<item>,
//     composer, composer-send, composer-mode, account-menu, workspace-menu,
//     notifications, ui:<name>
//     (a server-driven node's guide name), forge:<editor>/<action>

export type Side = 'left' | 'right' | 'top' | 'bottom'
export type DockSide = Side | 'center'

export type Anchor =
  | { kind: 'tab'; layout: string; tab: string; object?: string }
  | { kind: 'tabset'; layout: string; tabset: string }
  | { kind: 'dock'; layout: string; tabset: string; side: DockSide }
  | { kind: 'splitter'; layout: string; tabset: string; side: Side }
  | { kind: 'maximize'; layout: string; tabset: string }
  | { kind: 'border'; layout: string; border: string }
  | { kind: 'node'; graph: string; node: string; pin?: { dir: 'in' | 'out'; id: string } }
  | { kind: 'edge'; graph: string; from: string; to: string }
  | { kind: 'mark'; name: string }

export const MAIN_LAYOUT = 'main'

const sides: Side[] = ['left', 'right', 'top', 'bottom']
const dockSides: DockSide[] = [...sides, 'center']
const layoutKinds = ['tab', 'tabset', 'dock', 'splitter', 'maximize', 'border']

// splitLast splits "a:b:c" into ["a:b", "c"]
function splitLast(s: string): [string, string] {
  const i = s.lastIndexOf(':')
  return i < 0 ? [s, ''] : [s.slice(0, i), s.slice(i + 1)]
}

// parseAnchor reads an anchor; a malformed layout or graph anchor is an
// error (its message names what is wrong), and anything else is a mark.
export function parseAnchor(raw: string): Anchor {
  const s = raw.trim()
  if (!s) throw new Error('an anchor is not empty')
  if (s.startsWith('graph:')) return parseGraph(s)
  let layout = MAIN_LAYOUT
  let rest = s
  if (s.startsWith('layout:')) {
    const slash = s.indexOf('/')
    if (slash < 0) throw new Error(`${s}: a layout anchor goes on, e.g. layout:${s.slice(7)}/tab:chat`)
    layout = s.slice(7, slash)
    rest = s.slice(slash + 1)
    if (!layout) throw new Error(`${s}: the layout has no id`)
  }
  const colon = rest.indexOf(':')
  const head = colon < 0 ? rest : rest.slice(0, colon)
  const body = colon < 0 ? '' : rest.slice(colon + 1)
  if (!layoutKinds.includes(head)) {
    if (layout !== MAIN_LAYOUT || s.startsWith('layout:')) throw new Error(`${s}: a layout anchor is a tab, tabset, dock, splitter, maximize or border`)
    return { kind: 'mark', name: s }
  }
  if (!body) throw new Error(`${s}: ${head} names what it is`)
  switch (head) {
    case 'tab': {
      const hash = body.lastIndexOf('#')
      return hash < 0 ? { kind: 'tab', layout, tab: body } : { kind: 'tab', layout, tab: body.slice(0, hash), object: body.slice(hash + 1) }
    }
    case 'tabset':
    case 'maximize':
      return head === 'tabset' ? { kind: 'tabset', layout, tabset: body } : { kind: 'maximize', layout, tabset: body }
    case 'border':
      return { kind: 'border', layout, border: body }
    case 'dock': {
      const [tabset, side] = splitLast(body)
      if (!tabset || !dockSides.includes(side as DockSide)) throw new Error(`${s}: a dock is dock:<tabset>:<left|right|top|bottom|center>`)
      return { kind: 'dock', layout, tabset, side: side as DockSide }
    }
    default: {
      const [tabset, side] = splitLast(body)
      if (!tabset || !sides.includes(side as Side)) throw new Error(`${s}: a splitter is splitter:<tabset>:<left|right|top|bottom>`)
      return { kind: 'splitter', layout, tabset, side: side as Side }
    }
  }
}

function parseGraph(s: string): Anchor {
  const parts = s.split('/')
  const graph = parts[0].slice(6)
  if (!graph || parts.length < 2) throw new Error(`${s}: a graph anchor is graph:<graph>/node:<id> or graph:<graph>/edge:<from>-><to>`)
  if (parts[1].startsWith('edge:')) {
    const [from, to] = parts[1].slice(5).split('->')
    if (!from || !to || parts.length > 2) throw new Error(`${s}: an edge is edge:<from node>-><to node>`)
    return { kind: 'edge', graph, from, to }
  }
  if (!parts[1].startsWith('node:') || parts[1].length === 5) throw new Error(`${s}: a graph anchor names a node or an edge`)
  const node = parts[1].slice(5)
  if (parts.length === 2) return { kind: 'node', graph, node }
  const m = /^pin:(in|out):(.+)$/.exec(parts.slice(2).join('/'))
  if (!m) throw new Error(`${s}: a pin is pin:<in|out>:<pin id>`)
  return { kind: 'node', graph, node, pin: { dir: m[1] as 'in' | 'out', id: m[2] } }
}

// formatAnchor writes an anchor back; parseAnchor(formatAnchor(a)) is a.
export function formatAnchor(a: Anchor): string {
  const at = (layout: string, s: string) => (layout === MAIN_LAYOUT ? s : `layout:${layout}/${s}`)
  switch (a.kind) {
    case 'tab':
      return at(a.layout, `tab:${a.tab}${a.object ? `#${a.object}` : ''}`)
    case 'tabset':
      return at(a.layout, `tabset:${a.tabset}`)
    case 'dock':
      return at(a.layout, `dock:${a.tabset}:${a.side}`)
    case 'splitter':
      return at(a.layout, `splitter:${a.tabset}:${a.side}`)
    case 'maximize':
      return at(a.layout, `maximize:${a.tabset}`)
    case 'border':
      return at(a.layout, `border:${a.border}`)
    case 'node':
      return `graph:${a.graph}/node:${a.node}${a.pin ? `/pin:${a.pin.dir}:${a.pin.id}` : ''}`
    case 'edge':
      return `graph:${a.graph}/edge:${a.from}->${a.to}`
    case 'mark':
      return a.name
  }
}

// guideName is a server-driven node's guide name as an anchor (ui:<name>).
export const uiAnchor = (name: string) => `ui:${name}`

// zoneRect is a dock zone's rectangle in a tabset's: the outer quarter on a
// side (flexlayout's drop zones), or the middle half for center.
export function zoneRect(r: { x: number; y: number; width: number; height: number }, side: DockSide) {
  const w = r.width / 4
  const h = r.height / 4
  switch (side) {
    case 'left':
      return { x: r.x, y: r.y, width: w, height: r.height }
    case 'right':
      return { x: r.x + r.width - w, y: r.y, width: w, height: r.height }
    case 'top':
      return { x: r.x, y: r.y, width: r.width, height: h }
    case 'bottom':
      return { x: r.x, y: r.y + r.height - h, width: r.width, height: h }
    case 'center':
      return { x: r.x + w, y: r.y + h, width: r.width / 2, height: r.height / 2 }
  }
}
