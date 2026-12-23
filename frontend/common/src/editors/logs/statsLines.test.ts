import assert from 'node:assert/strict'
import { test } from 'node:test'
import { endsInStats, linesOfStats } from './statsLines.ts'

const points: [number, number][] = [[60, 1]]

test('lines are named by what the figure is by', () => {
  const lines = linesOfStats([
    { name: 'hits', fields: { level: 'warn', app: 'mail' }, points },
    { name: 'hits', fields: { level: '', app: 'crm' }, points },
  ])
  assert.deepEqual(lines.map((l) => l.label), ['none crm', 'warn mail'])
  assert.equal(new Set(lines.map((l) => l.key)).size, 2)
})

test('several figures, or one number, are named by the figure', () => {
  assert.deepEqual(linesOfStats([{ name: 'hits', fields: {}, points }]).map((l) => l.label), ['hits'])
  assert.deepEqual(
    linesOfStats([
      { name: 'slowest', fields: { app: 'mail' }, points },
      { name: 'hits', fields: { app: 'mail' }, points },
    ]).map((l) => l.label),
    ['mail hits', 'mail slowest'],
  )
  assert.deepEqual(linesOfStats([]), [])
})

test('only a stats query has figures over time', () => {
  assert.ok(endsInStats('level:error | stats by (app) count() hits'))
  assert.ok(!endsInStats('level:error | sort by (_time)'))
  assert.ok(!endsInStats('statsd error'))
})
