// A phone's layout.flex draws a tab strip only for two tabs or more
// (forge 68w-2).
import assert from 'node:assert/strict'
import { test } from 'node:test'
import { stackOf } from './stacked.ts'

const tab = (id: string, name?: string) => ({ type: 'tab', id, name })
const row = (...sets: object[][]) => ({ type: 'row', children: sets.map((children) => ({ type: 'tabset', children })) })

test('one tab has no strip', () => {
  assert.deepEqual(stackOf(row([tab('main', 'Messages')]), undefined), { tabs: [{ id: 'main', name: 'Messages' }], shown: 'main', strip: false })
})

test('a second tab brings the strip, in reading order, and takes it away when it closes', () => {
  const two = stackOf(row([tab('main', 'Messages')], [tab('t1', 'Has anyone…')]), 't1')
  assert.equal(two.strip, true)
  assert.equal(two.shown, 't1')
  assert.deepEqual(two.tabs.map((t) => t.id), ['main', 't1'])
  // t1 closed while it was in front: the first is shown, alone
  const one = stackOf(row([tab('main', 'Messages')]), 't1')
  assert.equal(one.strip, false)
  assert.equal(one.shown, 'main')
})

test('an empty layout shows nothing', () => {
  assert.deepEqual(stackOf({}, undefined), { tabs: [], shown: undefined, strip: false })
})
