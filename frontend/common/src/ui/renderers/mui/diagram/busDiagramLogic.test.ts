// node --test src/**/*.test.ts (yarn test in frontend/common)
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { nodesOf, paletteOf, progressOf, spokenOf, toneOf } from './busDiagramLogic.ts'

test('nodes keep their order, skip those without an id and repeats', () => {
  const nodes = nodesOf([{ id: 'vault', tone: 'info', progress: 40, active: true }, { label: 'no id' }, { id: 'nats', label: 'NATS', caption: 'done' }, { id: 'vault' }, 7])
  assert.deepEqual(nodes.map((n) => n.id), ['vault', 'nats'])
  assert.equal(nodes[0].label, 'vault')
  assert.equal(nodes[0].active, true)
  assert.equal(nodes[1].label, 'NATS')
  assert.equal(nodes[1].tone, 'default')
  assert.deepEqual(nodesOf(undefined), [])
})

test('tones and progress are kept in range', () => {
  assert.equal(toneOf('error'), 'error')
  assert.equal(toneOf('purple'), 'default')
  assert.equal(progressOf(140), 100)
  assert.equal(progressOf(-3), 0)
  assert.equal(progressOf('55'), 55)
  assert.equal(progressOf(''), undefined)
  assert.equal(progressOf(undefined), undefined)
  assert.equal(paletteOf('default'), 'grey')
  assert.equal(paletteOf('warning'), 'warning')
})

test('a box is spoken with its caption and progress', () => {
  assert.equal(spokenOf(nodesOf([{ id: 'a', caption: 'upgrading', progress: 40.4 }])[0]), 'a, upgrading, 40%')
  assert.equal(spokenOf(nodesOf([{ id: 'b' }])[0]), 'b')
})
