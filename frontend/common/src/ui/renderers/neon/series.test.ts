import assert from 'node:assert/strict'
import { test } from 'node:test'
import { mergeStates } from './states.ts'
import { foremost, highest, linesOf, marksOf, pieces, stack, timeTicks, valueAt, zoneOffset } from './series.ts'

test('what cannot be drawn is left out', () => {
  assert.deepEqual(linesOf(null), [])
  assert.deepEqual(linesOf([{ key: 'a', label: 'A', points: [[1, 2], [2, null], ['x', 1], null, [3, 4]] }, 7]), [{ key: 'a', label: 'A', points: [[1, 2], [3, 4]] }])
  assert.equal(linesOf(Array.from({ length: 80 }, (_, i) => ({ key: String(i) }))).length, 50)
  assert.deepEqual(marksOf([{ at: 5, label: 'v1' }, { label: 'no time' }]), [{ at: 5, kind: '', label: 'v1' }])
})

test('the highest of too many lines come first, and stay there', () => {
  const at = (key: string, y: number) => ({ key, label: key, points: [[0, y]] as [number, number][] })
  const keys = (all: { key: string }[]) => all.map((l) => l.key).join('')
  const lines = [at('a', 1), at('b', 9), at('c', 3), at('d', 5)]
  assert.equal(keys(foremost(lines, 4)), 'abcd')
  assert.equal(keys(foremost(lines, 2)), 'bdca')
  assert.equal(keys(foremost(lines, 2, ['c', 'b'])), 'bcda') // chosen before
  assert.equal(keys(foremost(lines, 2, ['gone', 'a'])), 'abdc')
})

test('a gap breaks a line', () => {
  assert.deepEqual(pieces([[0, 1], [15, 1], [60, 1], [75, 1]], 15).map((p) => p.length), [2, 2])
  assert.deepEqual(pieces([], 15), [])
})

test('stacked lines lie on each other, a missing figure adding nothing', () => {
  const all = stack([{ key: 'a', label: '', points: [[0, 1], [15, 2]] }, { key: 'b', label: '', points: [[0, 3], [30, 4]] }])
  assert.deepEqual(all[1].line.points, [[0, 4], [30, 4]])
  assert.deepEqual(all[1].under, [[0, 1], [30, 0]])
  assert.equal(highest(all.map((a) => a.line)), 4)
})

test('a time is read at its nearest figure, and not across a gap', () => {
  const points: [number, number][] = [[0, 1], [15, 2], [60, 3]]
  assert.equal(valueAt(points, 13, 15), 2)
  assert.equal(valueAt(points, 38, 15), undefined)
  assert.equal(valueAt(points, 62, 15), 3)
  assert.equal(valueAt([], 5, 15), undefined)
})

test('times of an axis are round where the reader is', () => {
  const noon = Date.UTC(2026, 11, 22, 12) / 1000
  assert.equal(zoneOffset(noon, 'America/Chicago'), -6 * 3600)
  assert.equal(zoneOffset(noon, 'Asia/Kolkata'), 5.5 * 3600)
  for (const t of timeTicks(noon - 86400, noon, 6, 5.5 * 3600)) assert.equal((t + 5.5 * 3600) % 14400, 0)
  for (const t of timeTicks(noon - 30 * 86400, noon, 6, -6 * 3600)) assert.equal((t - 6 * 3600) % 86400, 0)
  assert.ok(timeTicks(noon - 3600, noon, 6, 0).length >= 3)
})

test('fewer moments keep the worst of those they stand for', () => {
  const hour = Array.from({ length: 121 }, (_, i) => (i === 77 ? 'down' : i > 100 ? 'slow' : 'fine')) as ('down' | 'slow' | 'fine')[]
  const short = mergeStates(hour, 40)
  assert.equal(short.length, 40)
  assert.equal(short.filter((s) => s === 'down').length, 1)
  assert.equal(short[39], 'slow')
  assert.equal(mergeStates(hour, 200), hour)
})
