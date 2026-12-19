// A guide step's until (forge 170k-2): what must hold for the step to end,
// checked on what the browser already sees (the layout model, the live
// connection's command frames, the page). The player (170k-3) watches it;
// forge guide walk polls holds() through window.axiomGuides.

import { TabSetNode, type Node } from 'flexlayout-react'
import { liveFrames } from '../live/frames.ts'
import { layoutModel } from './layouts.ts'
import { findTab, findTabset, resolve } from './resolve.ts'

export interface Until {
  kind: 'next' | 'tabOpen' | 'tabDocked' | 'maximized' | 'command' | 'field' | 'shown'
  tab?: string
  tabset?: string
  side?: 'left' | 'right' | 'top' | 'bottom' | 'center'
  command?: string
  args?: Record<string, unknown>
  anchor?: string
  value?: string
}

// mark is where the live frames are now: holds() looks at commands sent
// after it.
export function mark(): number {
  const all = liveFrames.snapshot()
  return all.length ? all[all.length - 1].seq : 0
}

// subset tells whether every value of want is in got (objects compared by key)
function subset(want: unknown, got: unknown): boolean {
  if (want && typeof want === 'object' && !Array.isArray(want)) {
    if (!got || typeof got !== 'object') return false
    return Object.entries(want).every(([k, v]) => subset(v, (got as Record<string, unknown>)[k]))
  }
  return JSON.stringify(want) === JSON.stringify(got)
}

// sent tells whether the command went out since: sent by this browser, or
// by a server-driven page's handler for it (a ui.sent frame, whose args are
// left out when long, so only the command is matched then).
function sent(command: string, args: Record<string, unknown> | undefined, since: number): boolean {
  return liveFrames.snapshot().some((f) => {
    if (f.seq <= since || !f.text) return false
    if (f.direction === 'in' && f.type === 'ui.sent') {
      try {
        const frame = JSON.parse(f.text) as { command?: string; args?: unknown }
        return frame.command === command && (!args || frame.args === undefined || subset(args, frame.args))
      } catch {
        return false
      }
    }
    if (f.direction !== 'out' || f.type !== 'command') return false
    try {
      const frame = JSON.parse(f.text) as { command?: string; args?: unknown }
      return frame.command === command && (!args || subset(args, frame.args))
    } catch {
      return false
    }
  })
}

function tabsetOf(n: Node | undefined): TabSetNode | undefined {
  const p = n?.getParent()
  return p instanceof TabSetNode ? p : undefined
}

function fieldValue(el: Element): string {
  const input = el.matches('input, textarea, select') ? el : el.querySelector('input, textarea, select, [contenteditable="true"]')
  if (!input) return (el.textContent ?? '').trim()
  if (input instanceof HTMLInputElement || input instanceof HTMLTextAreaElement || input instanceof HTMLSelectElement) return input.value
  return (input.textContent ?? '').trim()
}

// holds tells whether a step's until holds now; since is mark() taken when
// the step began. next never holds by itself: the learner presses Next.
export function holds(u: Until, since = 0): boolean {
  const model = layoutModel()
  switch (u.kind) {
    case 'next':
      return false
    case 'tabOpen':
      return !!model && !!u.tab && !!findTab(model, u.tab)
    case 'tabDocked': {
      if (!model || !u.tab || !u.tabset) return false
      const ts = tabsetOf(findTab(model, u.tab))
      if (!ts) return false
      // the tabset it docks beside, found among the others
      const target = findTabset(model, u.tabset)
      if (!u.side || u.side === 'center') return target === ts
      if (!target || target === ts) return false
      const a = ts.getRect()
      const b = target.getRect()
      switch (u.side) {
        case 'left':
          return a.x + a.width <= b.x + 2
        case 'right':
          return a.x >= b.x + b.width - 2
        case 'top':
          return a.y + a.height <= b.y + 2
        case 'bottom':
          return a.y >= b.y + b.height - 2
      }
      return false
    }
    case 'maximized': {
      if (!model || !u.tabset) return false
      const ts = findTabset(model, u.tabset)
      return !!ts && model.getMaximizedTabset() === ts
    }
    case 'command':
      return !!u.command && sent(u.command, u.args, since)
    case 'field': {
      const r = u.anchor ? resolve(u.anchor) : undefined
      if (!r?.element) return false
      const v = fieldValue(r.element)
      return u.value === undefined ? v.trim() !== '' : v === u.value
    }
    case 'shown': {
      const r = u.anchor ? resolve(u.anchor) : undefined
      return !!r?.found && r.visible
    }
  }
  return false
}
