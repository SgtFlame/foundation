// Guides in the browser (forge 170k): anchors, a step's until (170k-2)
// and the player (170k-3). window.axiomGuides gives walks and the Lesson
// editor's Pick the same functions, and play() starts a guide.

export { formatAnchor, parseAnchor, uiAnchor, zoneRect, type Anchor } from './anchors.ts'
export { layoutIds, layoutModel, registerLayout } from './layouts.ts'
export { holds, mark, type Until } from './until.ts'
export { findTab, findTabset, list, resolve, reveal, REVEAL, type Rect, type Resolved } from './resolve.ts'

export { madeSince, sentIn, type Made } from './frames.ts'
export type { GuideContent, GuideStep, GuideCue, PlayerState } from './player/machine.ts'
export { endGuide, playGuide, useGuideRun, type PlayOptions, type RunResult } from './player/run.ts'
export { registerRemover, type Removal, type Remover } from './player/removers.ts'
export { loadGuide, type GuideRef } from './player/load.ts'
export { guideClips, recordClip, type StepClips } from './player/clips.ts'
export * as narration from './narration.ts'
export type { Narration, Segment as NarrationSegment, Span as NarrationSpan, Mark as NarrationMark } from './narration.ts'
export { anchorAt, pickAnchor } from './pick.ts'
export { startRecording, type Recording } from './recorder.ts'
export { stepsFrom, type Observation, type RecordedStep } from './recording.ts'

import { list, resolve, reveal } from './resolve.ts'
import { holds, mark } from './until.ts'
import { loadGuide } from './player/load.ts'
import { audioNow, dispatch, endGuide, guideRun, playGuide } from './player/run.ts'
import type { PlayerEvent } from './player/machine.ts'

// player is where the playing guide is, for walks: its step, phase and why
// it stopped
function player() {
  const r = guideRun.get()
  return r ? { title: r.guide.title, index: r.state.index, steps: r.guide.steps.length, phase: r.state.phase, reason: r.state.reason, workspace: r.workspace, audio: audioNow() } : undefined
}

export const guides = {
  resolve,
  reveal,
  list,
  holds,
  mark,
  play: playGuide,
  load: loadGuide,
  player,
  control: (e: PlayerEvent) => dispatch(e),
  end: endGuide,
}

declare global {
  interface Window {
    axiomGuides?: typeof guides
  }
}

if (typeof window !== 'undefined') window.axiomGuides = guides
