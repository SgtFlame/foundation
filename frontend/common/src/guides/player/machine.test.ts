import assert from 'node:assert/strict'
import { test } from 'node:test'
import { calloutText, elapsed, inlineMarks, narrationText, plainMarks, initial, narrationMs, nudgeDue, reduce, segmentStarts, showing, uiOnly, type GuideStep, type PlayerEvent } from './machine.ts'

const steps: GuideStep[] = [
  { id: 's1', do: 'click', anchor: 'editors:open-chat', until: { kind: 'tabOpen', tab: 'chat' }, say: 'Open the chat.' },
  { id: 's2', do: 'read', say: 'Sections group lessons.' },
  { id: 's3', do: 'type', anchor: 'ui:lessons.section.title', text: 'Intro', until: { kind: 'field', anchor: 'ui:lessons.section.title', value: 'Intro' } },
]

const run = (events: PlayerEvent[]) => events.reduce((s, e) => reduce(s, e, steps), initial(0))

test('a step moves on only once its until held, then after the tick', () => {
  let s = run([{ type: 'held', at: 100 }])
  assert.equal(s.phase, 'held')
  assert.equal(s.index, 0)
  s = reduce(s, { type: 'advance', at: 1000 }, steps)
  assert.equal(s.index, 1)
  assert.equal(s.phase, 'play')
  // an advance that comes without a hold (a wrong click) moves nothing
  assert.equal(reduce(s, { type: 'advance', at: 1100 }, steps).index, 1)
})

test('read steps go on with Next; the last held step ends the guide', () => {
  const s = run([{ type: 'held', at: 1 }, { type: 'advance', at: 2 }, { type: 'next', at: 3 }, { type: 'held', at: 4 }, { type: 'advance', at: 5 }])
  assert.equal(s.phase, 'done')
  assert.equal(reduce(s, { type: 'back', at: 6 }, steps).index, 2)
})

test('a missing anchor stops the step until it is found', () => {
  let s = run([{ type: 'missing', reason: 'nothing on the page is lessons.newSection' }])
  assert.equal(s.phase, 'missing')
  assert.equal(reduce(s, { type: 'held', at: 1 }, steps).phase, 'missing')
  s = reduce(s, { type: 'found', at: 2 }, steps)
  assert.equal(s.phase, 'play')
})

test('the clock pauses and runs at the chosen speed', () => {
  let s = initial(0)
  s = reduce(s, { type: 'speed', speed: 1.25, at: 1000 }, steps)
  assert.equal(elapsed(s, 2000), 1000 + 1250)
  s = reduce(s, { type: 'pause', at: 2000 }, steps)
  assert.equal(elapsed(s, 9000), 2250)
  s = reduce(s, { type: 'resume', at: 9000 }, steps)
  assert.equal(elapsed(s, 10000), 2250 + 1250)
})

test('the callout says its line again after a long wait, not on read steps', () => {
  const s = initial(0)
  assert.equal(nudgeDue(s, steps[0], 9_000), false)
  assert.equal(nudgeDue(s, steps[0], 10_000), true)
  const n = reduce(s, { type: 'nudge', at: 10_000 }, steps)
  assert.equal(n.nudges, 1)
  assert.equal(nudgeDue(n, steps[0], 15_000), false)
  assert.equal(nudgeDue(s, steps[1], 60_000), false)
})

test('only layout steps may be done for the learner', () => {
  assert.equal(uiOnly({ id: 'a', do: 'dock', anchor: 'tab:chat', to: 'dock:main:right' }), true)
  assert.equal(uiOnly({ id: 'a', do: 'maximize', anchor: 'maximize:active' }), true)
  assert.equal(uiOnly({ id: 'a', do: 'click', anchor: 'ui:lessons.section.create', until: { kind: 'command', command: 'nexus.lessonSection.add' } }), false)
  assert.equal(uiOnly(steps[2]), false)
})

test('cues show in their windows, beside the callout', () => {
  const step: GuideStep = {
    id: 's', do: 'dock', anchor: 'tab:chat', to: 'dock:main:right',
    cues: [{ id: 'c1', at: { ms: 0 }, show: 'spotlight', until: { ms: 2000 } }, { id: 'c2', at: { ms: 1500 }, show: 'arrow' }],
  }
  const at = (ms: number) => showing(step, ms).map((x) => x.show).sort().join(',')
  assert.equal(at(0), 'callout,caption,spotlight')
  assert.equal(at(1600), 'arrow,callout,caption,spotlight')
  assert.equal(at(2500), 'arrow,callout,caption')
  assert.deepEqual(showing({ id: 'x', do: 'type', anchor: 'ui:t' }, 0).map((x) => x.show), ['callout', 'highlight', 'caption'])
})

test('cues at a segment start when its clip says it does', () => {
  const step: GuideStep = {
    id: 's', do: 'dock', anchor: 'tab:chat', to: 'dock:main:right',
    narration: { segments: [{ id: 's1', spans: [{ text: 'Drag this tab to the right half.' }] }, { id: 's2', spans: [{ text: 'Then let go.' }] }] },
    cues: [{ id: 'c1', at: { segment: 's2' }, show: 'arrow' }],
  }
  // estimated: 32 characters at fifteen a second
  assert.deepEqual(segmentStarts(step), { s1: 0, s2: 2133 })
  assert.equal(narrationMs(step), 2133 + 1500)
  const durations = { s1: 900, s2: 700 }
  assert.deepEqual(segmentStarts(step, durations), { s1: 0, s2: 900 })
  assert.equal(narrationMs(step, durations), 1600)
  const has = (ms: number) => showing(step, ms, durations).some((x) => x.show === 'arrow')
  // the clock starts again when the clips are ready
  let st = reduce(initial(0), { type: 'narrate', at: 5000 }, [step])
  assert.equal(elapsed(st, 5800), 800)
  st = reduce({ ...st, phase: 'held' }, { type: 'narrate', at: 9000 }, [step])
  assert.equal(st.clockAt, 5000)
  assert.equal(has(800), false)
  assert.equal(has(950), true)
})

test('a callout says its own short Markdown, a caption reads it plain', () => {
  const step = { do: 'click', anchor: 'a', say: 'Click **Chat** in the *menu*, then `Enter`' } as GuideStep
  assert.equal(calloutText(step), 'Click **Chat** in the *menu*, then `Enter`')
  assert.deepEqual(inlineMarks(calloutText(step)), [
    { text: 'Click ' },
    { text: 'Chat', mark: 'strong' },
    { text: ' in the ' },
    { text: 'menu', mark: 'em' },
    { text: ', then ' },
    { text: 'Enter', mark: 'code' },
  ])
  assert.equal(plainMarks(narrationText(step)), 'Click Chat in the menu, then Enter')
  const narrated = { ...step, narration: { segments: [{ id: 's1', spans: [{ text: 'Open the chat.' }] }] } } as GuideStep
  assert.equal(calloutText(narrated), 'Click **Chat** in the *menu*, then `Enter`')
  assert.equal(narrationText(narrated), 'Open the chat.')
})
