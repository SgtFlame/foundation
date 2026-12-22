// What a phone shows of a layout.flex (forge 87a-2, 68w-2): its panes as
// tabs in reading order, the one in front, and whether a tab strip is
// drawn, which only two tabs or more need.

export interface StackedTab {
  id: string
  name: string
}

// tabsOf are a layout's tabs in reading order, with their names.
export function tabsOf(row: unknown): StackedTab[] {
  const out: StackedTab[] = []
  const walk = (n: { type?: string; id?: string; name?: string; children?: unknown[] }) => {
    if (n.type === 'tab' && n.id) out.push({ id: n.id, name: n.name ?? n.id })
    for (const c of n.children ?? []) walk(c as never)
  }
  walk(row as never)
  return out
}

// stackOf is what is drawn, given the tab last chosen here or by the
// server: one that is gone gives way to the first.
export function stackOf(row: unknown, chosen: string | undefined): { tabs: StackedTab[]; shown?: string; strip: boolean } {
  const tabs = tabsOf(row)
  return { tabs, shown: tabs.some((t) => t.id === chosen) ? chosen : tabs[0]?.id, strip: tabs.length > 1 }
}
