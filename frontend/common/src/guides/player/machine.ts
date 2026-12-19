// The guide player's state (forge 170k-3): which step plays, whether it
// waits on its until, has held, or cannot go on, and the bar's settings.
// Pure, with only type imports, so yarn test runs it on recorded sequences.

import type { Until } from '../until.ts'

export type Show = 'callout' | 'pointer' | 'spotlight' | 'arrow' | 'highlight' | 'caption'

export interface GuideAt {
  ms?: number
  segment?: string
}

export interface GuideCue {
  id: string
  at: GuideAt
  show: Show
  anchor?: string
  until?: GuideAt
}

export interface NarrationSpan {
  text?: string
  alias?: string
}

export interface Narration {
  segments: { id: string; spans: NarrationSpan[] }[]
}

export interface GuideStep {
  id: string
  title?: string
  do: string
  anchor?: string
  to?: string
  text?: string
  until?: Until
  say?: string
  narration?: Narration
  cues?: GuideCue[]
}

export interface GuideContent {
  title: string
  description?: string
  voice?: string
  steps: GuideStep[]
}

// play: the step's cues and narration play and its until is watched;
// held: it held (✓ shows for a moment); missing: its anchor is not on the
// page; done: the last step held; exited: the learner left.
export type Phase = 'play' | 'held' | 'missing' | 'done' | 'exited'

export interface PlayerState {
  index: number
  phase: Phase
  reason?: string
  // the step's clock: elapsed narration time, scaled by speed
  clockBase: number
  clockAt: number
  paused: boolean
  speed: number
  muted: boolean
  captions: boolean
  // when the step began waiting or was last nudged
  nudgedAt: number
  nudges: number
  // Replay step presses, so its clip plays again
  replays: number
}

export type PlayerEvent =
  | { type: 'held'; at: number }
  | { type: 'advance'; at: number }
  | { type: 'missing'; reason: string }
  | { type: 'found'; at: number }
  | { type: 'next'; at: number }
  | { type: 'back'; at: number }
  | { type: 'replay'; at: number }
  // the step's clips are ready and begin: its clock starts again with them
  | { type: 'narrate'; at: number }
  | { type: 'pause'; at: number }
  | { type: 'resume'; at: number }
  | { type: 'speed'; speed: number; at: number }
  | { type: 'mute' }
  | { type: 'captions' }
  | { type: 'nudge'; at: number }
  | { type: 'exit' }

export const speeds = [0.75, 1, 1.25]

export function initial(at: number, prefs: Partial<Pick<PlayerState, 'speed' | 'muted' | 'captions'>> = {}): PlayerState {
  return { index: 0, phase: 'play', clockBase: 0, clockAt: at, paused: false, speed: prefs.speed ?? 1, muted: prefs.muted ?? false, captions: prefs.captions ?? true, nudgedAt: at, nudges: 0, replays: 0 }
}

// elapsed is the step's narration time at now
export function elapsed(s: PlayerState, now: number): number {
  return s.paused ? s.clockBase : s.clockBase + Math.max(0, now - s.clockAt) * s.speed
}

function goTo(s: PlayerState, index: number, at: number, steps: number): PlayerState {
  if (index >= steps) return { ...s, phase: 'done', reason: undefined }
  return { ...s, index: Math.max(0, index), phase: 'play', reason: undefined, clockBase: 0, clockAt: at, nudgedAt: at, nudges: 0 }
}

export function reduce(s: PlayerState, e: PlayerEvent, steps: readonly GuideStep[]): PlayerState {
  if (s.phase === 'exited') return s
  switch (e.type) {
    case 'held':
      return s.phase === 'play' ? { ...s, phase: 'held' } : s
    case 'advance':
      return s.phase === 'held' ? goTo(s, s.index + 1, e.at, steps.length) : s
    case 'missing':
      return s.phase === 'play' ? { ...s, phase: 'missing', reason: e.reason } : s
    case 'found':
      return s.phase === 'missing' ? { ...s, phase: 'play', reason: undefined, nudgedAt: e.at } : s
    case 'next':
      // a step that waits on the learner's Next, or Skip on any other
      if (s.phase === 'done') return s
      return goTo(s, s.index + 1, e.at, steps.length)
    case 'back':
      return goTo(s, s.phase === 'done' ? steps.length - 1 : s.index - 1, e.at, steps.length)
    case 'replay':
      return s.phase === 'done' ? s : { ...s, clockBase: 0, clockAt: e.at, nudgedAt: e.at, replays: s.replays + 1 }
    case 'narrate':
      return s.phase === 'play' ? { ...s, clockBase: 0, clockAt: e.at } : s
    case 'pause':
      return s.paused ? s : { ...s, paused: true, clockBase: elapsed(s, e.at) }
    case 'resume':
      return s.paused ? { ...s, paused: false, clockAt: e.at } : s
    case 'speed':
      return { ...s, clockBase: elapsed(s, e.at), clockAt: e.at, speed: e.speed }
    case 'mute':
      return { ...s, muted: !s.muted }
    case 'captions':
      return { ...s, captions: !s.captions }
    case 'nudge':
      return s.phase === 'play' ? { ...s, nudgedAt: e.at, nudges: s.nudges + 1, clockBase: 0, clockAt: e.at } : s
    case 'exit':
      return { ...s, phase: 'exited' }
  }
}

// narrationText is what a step says, for captions
export function narrationText(step: GuideStep): string {
  if (step.narration?.segments?.length) {
    return step.narration.segments
      .map((g) => g.spans.map((sp) => sp.alias || sp.text || '').join(''))
      .join(' ')
      .replace(/\s+/g, ' ')
      .trim()
  }
  return (step.say ?? '').trim()
}

// calloutText is what a step's callout says: its own short Markdown, else
// its narration (forge 170k-6)
export function calloutText(step: GuideStep): string {
  return (step.say ?? '').trim() || narrationText(step)
}

// plainMarks is short Markdown as it reads: strong, emphasis and code marks
// dropped (a caption)
export function plainMarks(text: string): string {
  return text.replace(/(\*\*|__)(.+?)\1/g, '$2').replace(/(\*|_)(.+?)\1/g, '$2').replace(/`([^`]+)`/g, '$1')
}

// inlineMarks splits short Markdown into runs: plain, strong, emphasis or
// code, for a callout to draw without a Markdown renderer
export function inlineMarks(text: string): { text: string; mark?: 'strong' | 'em' | 'code' }[] {
  const out: { text: string; mark?: 'strong' | 'em' | 'code' }[] = []
  const re = /(\*\*|__)(.+?)\1|`([^`]+)`|(\*|_)(.+?)\4/g
  let last = 0
  for (let m = re.exec(text); m; m = re.exec(text)) {
    if (m.index > last) out.push({ text: text.slice(last, m.index) })
    if (m[2] !== undefined) out.push({ text: m[2], mark: 'strong' })
    else if (m[3] !== undefined) out.push({ text: m[3], mark: 'code' })
    else out.push({ text: m[5], mark: 'em' })
    last = m.index + m[0].length
  }
  if (last < text.length) out.push({ text: text.slice(last) })
  return out
}

// Durations are a step's clips' lengths by segment id, in ms at 1×
// (forge 170k-5); a segment without a clip is estimated.
export type Durations = Record<string, number>

const estimate = (text: string) => (text ? Math.max(1500, Math.round((text.length / 15) * 1000)) : 0)

function segmentText(seg: { spans: NarrationSpan[] }): string {
  return seg.spans.map((sp) => sp.alias ?? sp.text ?? '').join('').trim()
}

// narrationMs is how long saying a step takes at 1×: its clips' lengths,
// else about fifteen characters a second
export function narrationMs(step: GuideStep, durations?: Durations): number {
  const segs = step.narration?.segments ?? []
  if (!segs.length) return estimate(narrationText(step))
  return segs.reduce((ms, seg) => ms + (durations?.[seg.id] ?? estimate(segmentText(seg))), 0)
}

// segmentStarts is when each narration segment begins, in ms at 1×: after
// the clips (or estimates) of the segments before it
export function segmentStarts(step: GuideStep, durations?: Durations): Record<string, number> {
  const out: Record<string, number> = {}
  let at = 0
  for (const seg of step.narration?.segments ?? []) {
    out[seg.id] = at
    at += durations?.[seg.id] ?? estimate(segmentText(seg))
  }
  return out
}

// waitsOnNext is a step the learner ends with Next: a read step, or one
// whose until is next (or missing)
export function waitsOnNext(step: GuideStep): boolean {
  return step.do === 'read' || !step.until || step.until.kind === 'next'
}

// uiOnly is a step the player may do for the learner (Do this for me): it
// changes only the layout, never data (96's question 2)
export function uiOnly(step: GuideStep): boolean {
  if (step.do === 'maximize' || step.do === 'dock') return true
  if (step.do === 'open') return step.until?.kind === 'tabOpen' || step.until?.kind === 'shown'
  return false
}

// nudgeDue says the learner has waited long enough on a step for the
// callout to say its line again: twice the narration, at least ten seconds
export function nudgeDue(s: PlayerState, step: GuideStep, now: number, durations?: Durations): boolean {
  if (s.phase !== 'play' || s.paused || waitsOnNext(step)) return false
  return now - s.nudgedAt >= Math.max(10_000, 2 * narrationMs(step, durations) / s.speed)
}

// defaultShows are what a step shows without cues of its own
export function defaultShows(step: GuideStep): Show[] {
  if (!step.anchor) return ['callout', 'caption']
  switch (step.do) {
    case 'drag':
    case 'dock':
    case 'connect':
      return ['callout', 'spotlight', 'arrow', 'caption']
    case 'type':
    case 'choose':
      return ['callout', 'highlight', 'caption']
    case 'wait':
    case 'read':
      return ['callout', 'highlight', 'caption']
    default:
      return ['callout', 'pointer', 'spotlight', 'caption']
  }
}

export interface Showing {
  show: Show
  anchor?: string
}

// showing gives what a step shows at a time into it: its own cues while
// they last (a cue at a segment from when that segment begins, by its
// clips' lengths or estimates), with the callout and caption always;
// without cues, its defaults.
export function showing(step: GuideStep, ms: number, durations?: Durations): Showing[] {
  if (!step.cues?.length) return defaultShows(step).map((show) => ({ show, anchor: step.anchor }))
  const starts = segmentStarts(step, durations)
  const at = (a: GuideAt | undefined) => (a === undefined ? undefined : a.segment !== undefined ? starts[a.segment] ?? 0 : a.ms ?? 0)
  const out: Showing[] = [{ show: 'callout', anchor: step.anchor }, { show: 'caption' }]
  for (const c of step.cues) {
    const from = at(c.at) ?? 0
    const to = at(c.until)
    if (ms < from || (to !== undefined && ms >= to)) continue
    if (c.show === 'callout' || c.show === 'caption') continue
    out.push({ show: c.show, anchor: c.anchor || step.anchor })
  }
  return out
}
