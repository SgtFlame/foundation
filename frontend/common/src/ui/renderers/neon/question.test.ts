import { test } from 'node:test'
import assert from 'node:assert/strict'
import { ask, blank, exprOf, firstPick, metricsOf, pickOf, questionOf, titleOf, unitFor, waysOf, type Pick } from './question.ts'

const metrics = metricsOf([
  { name: 'axiom_command_total', help: 'Commands decided, by how they ended (outcome: ok, or why not).', kind: 'counter', labels: ['command', 'outcome'], group: 'command', heard: true },
  { name: 'axiom_command_seconds', help: 'Commands decided: how long they took.', kind: 'histogram', unit: 'seconds', labels: ['command'], group: 'command', heard: true },
  { name: 'axiom_disk_free_bytes', help: 'Space left on each file system.', kind: 'gauge', unit: 'bytes', labels: ['mount'], group: 'disk' },
  { name: 'axiom_disk_busy_seconds_total', help: 'Time each disk was doing anything.', kind: 'counter', unit: 'seconds', labels: ['device'], group: 'disk' },
])

test('what the pickers build is what the editor reads back', () => {
  const wheres: Pick['where'][] = [
    [],
    [{ label: 'machine', not: false, values: ['host_1'] }],
    [{ label: 'machine', not: true, values: ['a.b', 'c|d'] }, { label: 'instance', not: false, values: ['say "x", {y} \\ z'] }],
  ]
  for (const m of metrics) {
    for (const how of waysOf(m)) {
      for (const by of [[], [m.labels[0]], [m.labels[0], 'machine']]) {
        for (const where of wheres) {
          const p: Pick = { metric: m.name, how, by, where }
          assert.deepEqual(pickOf(exprOf(p, m), metrics), p, exprOf(p, m))
        }
      }
    }
  }
})

test('spaces and lines do not matter; anything more than the pickers can show does', () => {
  assert.equal(pickOf('sum(rate(axiom_command_total{ command = "a" }[$every]))\n  by (outcome)', metrics)?.by[0], 'outcome')
  for (const expr of [
    '', 'up', 'sum(rate(axiom_command_total[5m]))', 'sum(rate(axiom_command_total[$every])) * 2', 'sum(rate(axiom_unknown_total[$every]))', 'max(axiom_command_total)',
    'sum(rate(axiom_command_total{command=~"a.*"}[$every]))', 'histogram_quantile(0.99, sum(increase(axiom_command_seconds_bucket[$every])) by (vmrange))',
    'sum(rate(axiom_command_seconds_sum[$every])) / sum(rate(axiom_command_total[$every]))',
  ]) assert.equal(pickOf(expr, metrics), undefined, expr)
})

test('a pick says how its figures are written and keeps what was chosen about the chart', () => {
  const [total, took, free, busy] = metrics
  assert.deepEqual([unitFor(total, 'rate'), unitFor(total, 'total'), unitFor(took, 'slowest'), unitFor(took, 'rate'), unitFor(free, 'sum'), unitFor(busy, 'rate')], ['rate', 'count', 'seconds', 'rate', 'bytes', 'share'])
  const q = ask({ ...firstPick(total), by: ['command'] }, total, { ...blank, logs: 'x', before: '1w', stacked: true, title: '' })
  assert.deepEqual(q, { expr: 'sum(rate(axiom_command_total[$every])) by (command)', logs: '', legend: '{command}', unit: 'rate', before: '1w', stacked: true, title: '' })
  assert.equal(titleOf(q, metrics), 'Commands decided, each second by command')
  assert.deepEqual(questionOf({ expr: 1, unit: 'miles', before: '2y' }), blank)
})
