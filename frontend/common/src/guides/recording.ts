// Record steps (forge 170k-6, 96e's "record a guide by doing it"): what an
// author did in the workbench, observed by recorder.ts, turned into guide
// steps with their anchors and untils filled in, for the author to write
// the words for. Pure, with only type imports, so yarn test runs it on
// recorded sequences.

import type { Until } from './until.ts'

export type Observation =
  // a click on an element marked with an anchor
  | { kind: 'click'; anchor: string; label?: string; at: number }
  // what a field marked with an anchor holds after typing in it
  | { kind: 'field'; anchor: string; value: string; label?: string; at: number }
  // an accepted command, sent by the browser or a page's handler
  | { kind: 'command'; command: string; args?: Record<string, unknown>; at: number }
  // a tab of a kind opened
  | { kind: 'tabOpened'; tab: string; at: number }
  // a tab docked beside (or into, center) the tabset another tab holds
  | { kind: 'docked'; tab: string; tabset: string; side: 'left' | 'right' | 'top' | 'bottom' | 'center'; at: number }
  // a tabset was maximized
  | { kind: 'maximized'; tabset: string; at: number }

export interface RecordedStep {
  do: string
  anchor?: string
  to?: string
  text?: string
  until?: Until
  // a first callout, from what the recorder saw: the author rewrites it
  say?: string
}

// bold is a label as Markdown strong text, its own stars and brackets dropped
const bold = (label: string) => `**${label.replace(/[*_`[\]\\]/g, '').trim()}**`

// FOLLOWS is how long after a click what it caused still counts as its until
export const FOLLOWS = 3000

// The args a command's until keeps: short scalars only, none that differ
// each time (ids made new)
function untilArgs(args?: Record<string, unknown>): Record<string, unknown> | undefined {
  if (!args) return undefined
  const out: Record<string, unknown> = {}
  for (const [k, v] of Object.entries(args)) {
    if (k === 'id' || k === 'rev' || k === 'expect' || k === 'request') continue
    if ((typeof v === 'string' && v.length <= 40 && !/^\d{12,}$/.test(v)) || typeof v === 'boolean') out[k] = v
  }
  return Object.keys(out).length ? out : undefined
}

// stepsFrom turns what was observed, in order, into steps. A click takes
// as its until the first thing it caused within FOLLOWS (a tab opening, a
// command accepted), else Next; a run of typing in one field is one type
// step; a dock and a maximize are their own steps.
export function stepsFrom(obs: readonly Observation[]): RecordedStep[] {
  const out: RecordedStep[] = []
  let open: { step: RecordedStep; at: number } | undefined
  const close = () => {
    if (open && !open.step.until) open.step.until = { kind: 'next' }
    open = undefined
  }
  for (const o of obs) {
    const pending = open && !open.step.until && o.at - open.at <= FOLLOWS ? open : undefined
    switch (o.kind) {
      case 'click': {
        close()
        const step: RecordedStep = { do: 'click', anchor: o.anchor, say: o.label ? `Click ${bold(o.label)}` : 'Click here' }
        out.push(step)
        open = { step, at: o.at }
        break
      }
      case 'tabOpened':
        if (pending) {
          pending.step.until = { kind: 'tabOpen', tab: o.tab }
          close()
        }
        break
      case 'command':
        if (pending) {
          pending.step.until = { kind: 'command', command: o.command, args: untilArgs(o.args) }
          if (!pending.step.until.args) delete pending.step.until.args
          close()
          break
        }
        // a field's typing that a command saved
        {
          const last = out[out.length - 1]
          if (last?.do === 'type' && last.until?.kind === 'field') last.until = { kind: 'command', command: o.command, args: untilArgs(o.args) }
          if (last?.until?.kind === 'command' && !last.until.args) delete last.until.args
        }
        break
      case 'field': {
        const last = out[out.length - 1]
        if (last?.do === 'type' && last.anchor === o.anchor) {
          last.text = o.value
          last.say = typeSay(o.value, o.label)
          if (last.until?.kind === 'field') last.until = { kind: 'field', anchor: o.anchor, value: o.value }
          break
        }
        // typing into what was just clicked: the click was only to focus it
        if (open && open.step.do === 'click' && open.step.anchor === o.anchor && !open.step.until) out.pop()
        close()
        out.push({ do: 'type', anchor: o.anchor, text: o.value, say: typeSay(o.value, o.label), until: { kind: 'field', anchor: o.anchor, value: o.value } })
        break
      }
      case 'docked': {
        close()
        out.push({ do: 'dock', anchor: `tab:${o.tab}`, to: `dock:${o.tabset}:${o.side}`, say: o.side === 'center' ? 'Drag this tab in beside the others' : `Drag this tab to the ${o.side} edge`, until: { kind: 'tabDocked', tab: o.tab, tabset: o.tabset, side: o.side } })
        break
      }
      case 'maximized': {
        close()
        out.push({ do: 'maximize', anchor: `maximize:${o.tabset}`, say: 'Maximize these tabs', until: { kind: 'maximized', tabset: o.tabset } })
        break
      }
    }
  }
  close()
  return out
}

function typeSay(value: string, label?: string): string {
  const what = value.length > 0 && value.length <= 40 && !value.includes('\n') ? `“${value}”` : 'it'
  return label ? `Type ${what} in ${bold(label)}` : `Type ${what} here`
}

// A tab as the recorder sees the layout: its kind, its tabset's id and rect
export interface TabPlace {
  kind: string
  tabset: string
  rect: { x: number; y: number; width: number; height: number }
}

// dockOf tells where a tab went between two looks at the layout: into
// another tabset (center, named by a tab kind already there) or into a
// new tabset beside one (the side its rect lies on). undefined when it did
// not move.
export function dockOf(kind: string, before: readonly TabPlace[], after: readonly TabPlace[]): { tabset: string; side: 'left' | 'right' | 'top' | 'bottom' | 'center' } | undefined {
  const was = before.find((t) => t.kind === kind)
  const now = after.find((t) => t.kind === kind)
  if (!was || !now || was.tabset === now.tabset) return undefined
  const neighbours = after.filter((t) => t.kind !== kind)
  const sameSet = neighbours.find((t) => t.tabset === now.tabset)
  if (sameSet) return { tabset: sameSet.kind, side: 'center' }
  // beside: the nearest tabset that shares an edge with it
  const a = now.rect
  let best: { tabset: string; side: 'left' | 'right' | 'top' | 'bottom'; gap: number } | undefined
  for (const t of neighbours) {
    const b = t.rect
    const overlapsY = a.y < b.y + b.height && b.y < a.y + a.height
    const overlapsX = a.x < b.x + b.width && b.x < a.x + a.width
    const cands: [('left' | 'right' | 'top' | 'bottom'), number][] = []
    if (overlapsY) cands.push(['right', Math.abs(a.x - (b.x + b.width))], ['left', Math.abs(a.x + a.width - b.x)])
    if (overlapsX) cands.push(['bottom', Math.abs(a.y - (b.y + b.height))], ['top', Math.abs(a.y + a.height - b.y)])
    for (const [side, gap] of cands) if (gap <= 12 && (!best || gap < best.gap)) best = { tabset: t.kind, side, gap }
  }
  return best ? { tabset: best.tabset, side: best.side } : undefined
}
