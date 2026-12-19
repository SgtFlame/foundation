// The guide that plays in this browser tab (forge 170k-3): one at a time,
// started by playGuide (the Lesson editor's Preview, a guided lesson's Start
// in Axiom, a workbench:guide link, window.axiomGuides.play) and drawn by
// GuidePlayer at the top of the workbench.

import { useSyncExternalStore } from 'react'
import { liveFrames } from '../../live/frames.ts'
import { copyName, maxWorkspaceName, nameProblem } from '../../workspace/current.ts'
import { workspaces } from '../../workspace/workspaceStore.ts'
import { madeSince, type Made } from '../frames.ts'
import { mark } from '../until.ts'
import { initial, reduce, type GuideContent, type GuideStep, type PlayerEvent, type PlayerState } from './machine.ts'
import { shown } from './removers.ts'

export interface PlayOptions {
  // the guide's id, for the end's result
  id?: string
  // play in a workspace of its own (Lesson: <title>), copied from the
  // learner's, so its layout steps never disturb their own
  workspace?: boolean
  // a step's narration clip (170k-5), else captions only
  clip?: (step: GuideStep, index: number) => string | undefined
  onEnd?: (result: RunResult) => void
}

export interface RunResult {
  id?: string
  completed: boolean
  made: Made[]
}

export interface Run {
  key: number
  guide: GuideContent
  options: PlayOptions
  state: PlayerState
  // the live frames' mark when the run and its step began
  since: number
  stepSince: number
  // the learner's workspace, and the lesson's own
  from?: string
  workspace?: string
}

let run: Run | undefined
let keys = 0
const listeners = new Set<() => void>()
const prefs: Partial<Pick<PlayerState, 'speed' | 'muted' | 'captions'>> = {}

function set(next: Run | undefined) {
  run = next
  for (const l of listeners) l()
}

function lessonName(title: string): string {
  const base = `Lesson: ${title}`.slice(0, maxWorkspaceName).trim()
  const list = workspaces.get().workspaces
  return nameProblem(base, list) ? copyName(base, list) : base
}

// playGuide starts a guide in this tab, ending the one playing
export async function playGuide(guide: GuideContent, options: PlayOptions = {}): Promise<void> {
  if (run) endGuide(false)
  const key = ++keys
  let from: string | undefined
  let workspace: string | undefined
  if (options.workspace) {
    from = workspaces.get().current?.id
    workspace = await workspaces.createAndSwitch(lessonName(guide.title), from)
  }
  const at = mark()
  set({ key, guide, options, state: initial(Date.now(), prefs), since: at, stepSince: at, from, workspace })
}

// dispatch moves the playing guide; a step that begins marks the frames
export function dispatch(e: PlayerEvent) {
  if (!run) return
  const state = reduce(run.state, e, run.guide.steps)
  if (state === run.state) return
  if (e.type === 'speed') prefs.speed = state.speed
  if (e.type === 'mute') prefs.muted = state.muted
  if (e.type === 'captions') prefs.captions = state.captions
  const begins = state.phase === 'play' && (state.index !== run.state.index || run.state.phase === 'held' || run.state.phase === 'done')
  set({ ...run, state, stepSince: begins ? mark() : run.stepSince })
}

// made is what the run's learner made so far
export function madeByRun(r: Run): Made[] {
  return shown(madeSince(liveFrames.snapshot(), r.since))
}

// endGuide stops the guide; keep false removes its workspace (the learner
// goes back to theirs)
export function endGuide(keep = true) {
  const r = run
  if (!r) return
  const made = madeByRun(r)
  set(undefined)
  if (r.workspace && !keep) {
    if (r.from) workspaces.switchTo(r.from, false, true)
    void workspaces.remove(r.workspace)
  }
  r.options.onEnd?.({ id: r.options.id, completed: r.state.phase === 'done', made })
}

export const guideRun = {
  get: () => run,
  subscribe(l: () => void) {
    listeners.add(l)
    return () => listeners.delete(l)
  },
}

export function useGuideRun(): Run | undefined {
  return useSyncExternalStore(guideRun.subscribe, guideRun.get)
}
