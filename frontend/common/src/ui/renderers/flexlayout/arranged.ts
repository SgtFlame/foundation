// A layout.flex's tabs as the model takes them (forge 099-067). A person's
// own arrangement says where the tabs are; what each tab is (its name,
// whether it closes) is always what the server says now, since the kept
// copy has lost it or may be old.

import type { IJsonRowNode } from 'flexlayout-react'

type LayoutNode = { type?: string; id?: string; closable?: boolean; children?: LayoutNode[] } & Record<string, unknown>

// arranged is the row to show: the server's, or the kept one holding the
// same tabs with each tab's own properties from the server's.
export function arranged(server: IJsonRowNode, kept?: IJsonRowNode): IJsonRowNode {
  const tabs = new Map<string, LayoutNode>()
  const collect = (n: LayoutNode) => {
    if (n.type === 'tab' && n.id) tabs.set(n.id, n)
    n.children?.forEach(collect)
  }
  collect(server as unknown as LayoutNode)
  const walk = (n: LayoutNode): LayoutNode => {
    if (n.type === 'tab') {
      const tab = { ...n, ...tabs.get(n.id ?? '') }
      return { ...tab, component: 'ui', enableClose: tab.closable === true }
    }
    return Array.isArray(n.children) ? { ...n, children: n.children.map(walk) } : n
  }
  return walk((kept ?? server) as unknown as LayoutNode) as unknown as IJsonRowNode
}
