// Record steps in the browser (forge 170k-6): watches what the author does
// in the workbench (clicks and typing on anchored elements, commands the
// live frames show accepted, tabs opened, docked and maximized in the
// main layout) and gives the steps recording.ts makes of it, as they come.
// Elements inside [data-guide-recorder="ignore"] (the Lesson editor, its
// recording bar) are not recorded.

import { TabNode, TabSetNode, type Model } from 'flexlayout-react'
import { liveFrames } from '../live/frames.ts'
import { madeSince } from './frames.ts'
import { layoutModel } from './layouts.ts'
import { anchorAt } from './pick.ts'
import { stepsFrom, dockOf, type Observation, type RecordedStep, type TabPlace } from './recording.ts'
import { mark } from './until.ts'

export interface Recording {
  // the steps so far
  steps(): RecordedStep[]
  stop(): RecordedStep[]
}

const POLL = 250

function anchorOf(target: EventTarget | null): string | undefined {
  const el = target instanceof Element ? target : undefined
  if (!el || el.closest('[data-guide-recorder="ignore"]')) return undefined
  return anchorAt(el)?.anchor
}

function places(model: Model | undefined): TabPlace[] {
  const out: TabPlace[] = []
  model?.visitNodes((n) => {
    if (!(n instanceof TabNode)) return
    const ts = n.getParent()
    if (!(ts instanceof TabSetNode)) return
    const r = ts.getRect()
    out.push({ kind: n.getComponent() ?? n.getId(), tabset: ts.getId(), rect: { x: r.x, y: r.y, width: r.width, height: r.height } })
  })
  return out
}

function fieldValue(el: Element): string {
  if (el instanceof HTMLInputElement || el instanceof HTMLTextAreaElement || el instanceof HTMLSelectElement) return el.value
  return (el.textContent ?? '').trim()
}

// labelOf is what a person reads on an element: its accessible name, else
// its own text, else its title or placeholder; short, or none
export function labelOf(el: Element): string | undefined {
  const named = el.getAttribute('aria-label')
  const labelled = el.id ? document.querySelector(`label[for="${CSS.escape(el.id)}"]`)?.textContent : undefined
  const own = el instanceof HTMLInputElement || el instanceof HTMLTextAreaElement ? undefined : el.textContent
  const text = [labelled, named, own, el.getAttribute('title'), el.getAttribute('placeholder')].map((t) => (t ?? '').replace(/\s+/g, ' ').trim()).find((t) => t.length > 0)
  return text && text.length <= 40 ? text : undefined
}

// startRecording records until stop(); onChange is told each time the
// steps change.
export function startRecording(onChange: (steps: RecordedStep[]) => void): Recording {
  const obs: Observation[] = []
  let since = mark()
  let layout = places(layoutModel())
  let maximized = layoutModel()?.getMaximizedTabset()?.getId()
  let steps: RecordedStep[] = []
  const changed = () => {
    obs.sort((a, b) => a.at - b.at)
    steps = stepsFrom(obs)
    onChange(steps)
  }

  const onClick = (e: MouseEvent) => {
    const anchor = anchorOf(e.target)
    if (!anchor) return
    const el = e.target instanceof Element ? e.target.closest('[data-guide]') ?? e.target : undefined
    obs.push({ kind: 'click', anchor, label: el ? labelOf(el) : undefined, at: Date.now() })
    changed()
  }
  const onInput = (e: Event) => {
    const anchor = anchorOf(e.target)
    if (!anchor || !(e.target instanceof Element)) return
    obs.push({ kind: 'field', anchor, value: fieldValue(e.target), label: labelOf(e.target), at: Date.now() })
    changed()
  }
  document.addEventListener('click', onClick, true)
  document.addEventListener('input', onInput, true)

  const tick = setInterval(() => {
    let any = false
    const now = Date.now()
    const frames = liveFrames.snapshot()
    for (const m of madeSince(frames, since)) {
      // the Lesson editor's own commands are not what the author shows
      if (m.command.startsWith('guide.')) continue
      obs.push({ kind: 'command', command: m.command, args: m.args, at: now })
      any = true
    }
    if (frames.length) since = frames[frames.length - 1].seq
    const model = layoutModel()
    const next = places(model)
    const was = new Set(layout.map((t) => t.kind))
    for (const t of next) {
      if (!was.has(t.kind)) {
        obs.push({ kind: 'tabOpened', tab: t.kind, at: now })
        any = true
        continue
      }
      const d = dockOf(t.kind, layout, next)
      if (d) {
        obs.push({ kind: 'docked', tab: t.kind, tabset: d.tabset, side: d.side, at: now })
        any = true
      }
    }
    layout = next
    const max = model?.getMaximizedTabset()
    if (max && max.getId() !== maximized) {
      const kind = max.getSelectedNode() instanceof TabNode ? (max.getSelectedNode() as TabNode).getComponent() : undefined
      if (kind) {
        obs.push({ kind: 'maximized', tabset: kind, at: now })
        any = true
      }
    }
    maximized = max?.getId()
    if (any) changed()
  }, POLL)

  return {
    steps: () => steps,
    stop: () => {
      clearInterval(tick)
      document.removeEventListener('click', onClick, true)
      document.removeEventListener('input', onInput, true)
      return steps
    },
  }
}
