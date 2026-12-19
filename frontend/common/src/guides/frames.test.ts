import assert from 'node:assert/strict'
import { test } from 'node:test'
import { madeSince, sentIn, type FrameLike } from './frames.ts'

// A recorded run: a command this browser sent and its ack, one refused, a
// handler's ui.sent, and a frame before the mark
const frames: FrameLike[] = [
  { seq: 1, direction: 'out', type: 'command', text: JSON.stringify({ id: 'c0', command: 'record.create', target: '', args: { entity: 'task' } }) },
  { seq: 2, direction: 'in', type: 'ack', text: JSON.stringify({ id: 'c0', target: 't0' }) },
  { seq: 3, direction: 'out', type: 'ui.event', text: JSON.stringify({ handler: 'create' }) },
  { seq: 4, direction: 'in', type: 'ui.sent', text: JSON.stringify({ session: 's', command: 'nexus.lessonSection.add', target: 'sec1', args: { channel: 'c', title: 'Intro' } }) },
  { seq: 5, direction: 'out', type: 'command', text: JSON.stringify({ id: 'c1', command: 'record.create', target: '', args: { entity: 'task', values: { title: 'My first task' } } }) },
  { seq: 6, direction: 'in', type: 'ack', text: JSON.stringify({ id: 'c1', target: 't1' }) },
  { seq: 7, direction: 'out', type: 'command', text: JSON.stringify({ id: 'c2', command: 'record.delete', target: 'x', args: { entity: 'task' } }) },
  { seq: 8, direction: 'in', type: 'rejected', text: JSON.stringify({ id: 'c2' }) },
]

test('a command is seen whoever sent it, only after the mark', () => {
  assert.equal(sentIn(frames, 'nexus.lessonSection.add', { title: 'Intro' }, 2), true)
  assert.equal(sentIn(frames, 'nexus.lessonSection.add', { title: 'Other' }, 2), false)
  assert.equal(sentIn(frames, 'record.create', { values: { title: 'My first task' } }, 2), true)
  assert.equal(sentIn(frames, 'record.create', { entity: 'task' }, 6), false)
})

test('what a run made: accepted commands with their targets, in order', () => {
  assert.deepEqual(
    madeSince(frames, 2).map((m) => `${m.command} ${m.target}`),
    ['nexus.lessonSection.add sec1', 'record.create t1'],
  )
})
