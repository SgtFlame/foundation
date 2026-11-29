// mui.tree's pure logic: the rows a flat list of items draws (each under
// its parent, while the parent is open), and what a drop on a row means
// (before it, after it, or into it), refusing a drop into the dragged
// item's own subtree. Tested by treeRows.test.ts (yarn test).

export interface TreeItem {
  id: string
  parent?: string | null
  title?: string
  icon?: string
  childCount?: number
}

export interface TreeRow {
  item: TreeItem
  depth: number
  open: boolean
  // Whether the item may have children: a childCount above 0, or children
  // already in the list
  branch: boolean
}

const parentOf = (i: TreeItem) => (i.parent === undefined || i.parent === null ? '' : String(i.parent))

// rows walks the items from the top level (those whose parent is not in
// the list) down into each open item, keeping the list's order among
// siblings.
export function rows(items: TreeItem[], expanded: string[]): TreeRow[] {
  const ids = new Set(items.map((i) => i.id))
  const open = new Set(expanded)
  const kids = new Map<string, TreeItem[]>()
  const top: TreeItem[] = []
  for (const i of items) {
    const p = parentOf(i)
    if (p && ids.has(p)) {
      const list = kids.get(p) ?? []
      list.push(i)
      kids.set(p, list)
    } else top.push(i)
  }
  const out: TreeRow[] = []
  const seen = new Set<string>()
  const walk = (list: TreeItem[], depth: number) => {
    for (const i of list) {
      if (seen.has(i.id)) continue // a cycle in bad data draws each item once
      seen.add(i.id)
      const children = kids.get(i.id) ?? []
      const isOpen = open.has(i.id)
      out.push({ item: i, depth, open: isOpen, branch: (i.childCount ?? 0) > 0 || children.length > 0 })
      if (isOpen) walk(children, depth + 1)
    }
  }
  walk(top, 0)
  return out
}

export type Zone = 'before' | 'into' | 'after'

// zoneOf is where a drop falls on a row: its top quarter is before it, its
// bottom quarter after it, the rest into it.
export function zoneOf(y: number, top: number, height: number): Zone {
  const f = height > 0 ? (y - top) / height : 0.5
  return f < 0.25 ? 'before' : f > 0.75 ? 'after' : 'into'
}

export interface Move {
  id: string
  parent: string // '' for the top level
  after: string // the sibling it goes after, '' for none
  before: string // the sibling it goes before, '' for none
}

// within tells whether id is target or one of its ancestors' descendants:
// whether target lies in id's subtree.
export function within(items: TreeItem[], id: string, target: string): boolean {
  const byId = new Map(items.map((i) => [i.id, i]))
  let cur: string = target
  for (let n = 0; cur && n <= items.length; n++) {
    if (cur === id) return true
    const i = byId.get(cur)
    if (!i) return false
    cur = parentOf(i)
  }
  return false
}

// moveFor is the move a drop of id on target's zone asks for, or null when
// it would move nothing or put the item into its own subtree. Siblings are
// read from the items in their order.
export function moveFor(items: TreeItem[], id: string, target: string, zone: Zone): Move | null {
  if (id === target) return null
  const byId = new Map(items.map((i) => [i.id, i]))
  const t = byId.get(target)
  if (!t || !byId.has(id)) return null
  if (zone === 'into') {
    if (within(items, id, target)) return null
    const siblings = items.filter((i) => parentOf(i) === target && i.id !== id)
    const last = siblings[siblings.length - 1]
    return { id, parent: target, after: last?.id ?? '', before: '' }
  }
  const parent = parentOf(t)
  if (parent && within(items, id, parent)) return null
  const siblings = items.filter((i) => parentOf(i) === parent && i.id !== id)
  const at = siblings.findIndex((i) => i.id === target)
  if (at < 0) return null
  const after = zone === 'before' ? siblings[at - 1]?.id ?? '' : target
  const before = zone === 'before' ? target : siblings[at + 1]?.id ?? ''
  const me = byId.get(id)!
  if (parentOf(me) === parent) {
    // Dropped where it already is: nothing moves.
    const all = items.filter((i) => parentOf(i) === parent)
    const idx = all.findIndex((i) => i.id === id)
    if ((all[idx - 1]?.id ?? '') === after && (all[idx + 1]?.id ?? '') === before) return null
  }
  return { id, parent, after, before }
}
