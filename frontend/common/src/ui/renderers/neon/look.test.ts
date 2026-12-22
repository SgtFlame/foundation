import assert from 'node:assert/strict'
import { test } from 'node:test'
import { colorOf, lineColor, lookOf, outline, segments, stateOfTone } from './look.ts'

test('only down is red, and the light theme does not glow', () => {
  for (const mode of ['dark', 'light']) {
    const look = lookOf(mode)
    const all = [undefined, 'fine', 'slow', 'noNews', 'down'] as const
    assert.deepEqual(all.filter((s) => colorOf(look, s) === look.down), ['down'])
  }
  assert.equal(lookOf('light').glow, 0)
  assert.equal(stateOfTone('error', 'Down'), 'down')
  assert.equal(stateOfTone('default', 'No news'), 'noNews')
})

test('lines keep their colours in order, and past the last are grey, never repeated', () => {
  const seven = Array.from({ length: 7 }, (_, i) => lineColor('dark', i, 7))
  assert.equal(new Set(seven).size, 7)
  assert.deepEqual(Array.from({ length: 6 }, (_, i) => lineColor('dark', i, 30)), seven.slice(0, 6))
  assert.equal(lineColor('dark', 6, 30), lookOf('dark').quiet)
  assert.equal(lineColor('dark', 29, 30), lookOf('dark').quiet)
})

test('an outline is open for its title and closed without room for one', () => {
  assert.match(outline(300, 100, 14, [26, 120]), /^M120 .*H26$/)
  assert.match(outline(300, 100, 14), /Z$/)
  assert.match(outline(100, 100, 14, [26, 99]), /Z$/)
})

test('a ring has its segments', () => {
  const all = segments(50, 50, 40, 36, -135, 135, 1.6)
  assert.equal(all.length, 36)
  assert.ok(all.every((d) => !d.includes('NaN')))
})
