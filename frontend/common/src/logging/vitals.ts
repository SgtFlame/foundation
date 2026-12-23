// The wait as a person has it (forge 72e-2, documentation/Monitoring.md):
// what the live connection, pages and tabs call to say when something
// began and when it could be seen. Nothing leaves the browser from here;
// vitalsSender.ts reports the counts once there is a session.
//
// A page nobody looks at is slowed down by the browser, so what was under
// way while it was hidden is not counted.

import { formFactor } from '../ui/formFactor.ts'
import { VitalsTally, type VitalCount, type VitalTime } from './vitalsTally.ts'

export const tally = new VitalsTally()

// The app of what belongs to no app: the workbench itself, or the guest
// client
let shell = 'workbench'
export function setVitalsShell(name: string) {
  shell = name
}

let hidden = document.visibilityState === 'hidden' ? 0 : -1 // when it last was, since it was opened
document.addEventListener('visibilitychange', () => {
  hidden = performance.now()
})

const seenSince = (at: number) => document.visibilityState !== 'hidden' && hidden < at

// took counts something that began at (performance.now()) and is over now,
// unless the page was hidden meanwhile
export function took(what: VitalTime, at: number, app = shell) {
  if (seenSince(at)) tally.time(what, app, formFactor(), performance.now() - at)
}

export function counted(what: VitalCount, app = shell) {
  if (document.visibilityState !== 'hidden') tally.count(what, app, formFactor())
}

// shown is took once what was just rendered is on the screen
export function shown(what: VitalTime, at: number, app = shell) {
  requestAnimationFrame(() => setTimeout(() => took(what, at, app)))
}

// The page can be used: counted once, from when the browser began to load
// it. A person who had to sign in first is not waiting for it
let started = false
export function usable() {
  if (started) return
  started = true
  shown('start', 0)
}
export function notStarting() {
  started = true
}

// Tabs being opened, by id, until their content is drawn
const opening = new Map<string, number>()

export function opens(id: string) {
  opening.delete(id)
  if (opening.size >= 20) opening.delete(opening.keys().next().value!)
  opening.set(id, performance.now())
}

export function drawn(id: string, app?: string) {
  const at = opening.get(id)
  if (at === undefined) return
  opening.delete(id)
  shown('open', at, app)
}

// When the click or key press being handled was made; none while anything
// else runs, such as typing or a timer
let gesture: number | undefined
const note = (e: Event) => {
  if (e instanceof KeyboardEvent && e.key !== 'Enter' && e.key !== ' ') return
  gesture = e.timeStamp
  setTimeout(() => {
    gesture = undefined
  })
}
for (const type of ['click', 'dblclick', 'keydown']) window.addEventListener(type, note, { capture: true, passive: true })

export function gestureAt(): number | undefined {
  return gesture
}

// The first click on a page that has not shown its change yet. The change
// is what the page draws next; when the server is done with the click and
// draws nothing within a second, there was none to wait for
const settles = 1000

export class ClickWatch {
  private readonly app: string
  private waiting?: { at: number; trace: string }

  constructor(app: string) {
    this.app = app
  }

  made(trace: string) {
    const at = gestureAt()
    if (at !== undefined && !this.waiting) this.waiting = { at, trace }
  }

  drew() {
    const w = this.waiting
    this.waiting = undefined
    if (w) shown('click', w.at, this.app)
  }

  done(trace: unknown) {
    const w = this.waiting
    if (w && w.trace === trace) setTimeout(() => {
      if (this.waiting === w) this.waiting = undefined
    }, settles)
  }
}
