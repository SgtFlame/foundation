import assert from 'node:assert/strict'
import { test } from 'node:test'
import { barOf, isProblem, lengthOf, rowsOf, sayMs, stepsOf, type Trace, type TraceRow } from './view.ts'

const row = (id: string, depth: number, more: Partial<TraceRow> = {}): TraceRow => ({ id, depth, kind: 'database', name: id, where: 'a', offset: 0, took: 1, span: 1, own: 1, ...more })
const rows = [
  row('page', 0, { kind: 'page' }),
  row('query', 1, { kind: 'query' }),
  row('sql', 2),
  row('note', 2, { kind: 'log', level: 'error', outcome: undefined }),
  row('job', 1, { kind: 'job', later: true }),
  row('mail', 2),
  row('draw', 1, { kind: 'draw' }),
]
const ids = (r: TraceRow[]) => r.map((x) => x.id).join(' ')

test('what is under a closed step, log records and later work are left out', () => {
  const all = { logs: true, later: true, closed: new Set<string>() }
  assert.equal(ids(rowsOf(rows, all)), 'page query sql note job mail draw')
  assert.equal(ids(rowsOf(rows, { ...all, logs: false })), 'page query sql job mail draw')
  assert.equal(ids(rowsOf(rows, { ...all, later: false })), 'page query sql note draw')
  assert.equal(ids(rowsOf(rows, { ...all, closed: new Set(['query']) })), 'page query job mail draw')
  assert.equal(ids(rowsOf(rows, { ...all, closed: new Set(['page']) })), 'page')
})

test('only what has rows of its own can be opened', () => {
  const under = (logs: boolean, later: boolean) => ids(rowsOf([...rows, row('b', 0), row('c', 1, { kind: 'log' }), row('d', 0), row('e', 1, { later: true })], { logs, later, closed: new Set() }).filter((r) => r.under))
  assert.equal(under(true, true), 'page query job b d')
  assert.equal(under(false, false), 'page query')
})

test('bars stay inside the time that is drawn', () => {
  const trace = { took: 95, until: 100, all: 400 } as Trace
  assert.equal(lengthOf(trace, false), 100)
  assert.equal(lengthOf(trace, true), 400)
  assert.deepEqual(barOf(row('x', 0, { offset: 50, span: 25 }), 100), { left: 0.5, width: 0.25 })
  assert.deepEqual(barOf(row('x', 0, { offset: 50, span: 250 }), 100), { left: 0.5, width: 0.5 })
  assert.deepEqual(barOf(row('x', 0, { offset: 500, span: 250 }), 100), { left: 1, width: 0 })
})

test('the axis has round steps', () => {
  assert.deepEqual(stepsOf(100), [0, 20, 40, 60, 80, 100])
  assert.deepEqual(stepsOf(0.7), [0, 0.2, 0.4, 0.6])
  assert.deepEqual(stepsOf(4300), [0, 1000, 2000, 3000, 4000])
})

test('times are said shortly', () => {
  assert.deepEqual([0, 0.001, 0.42, 1.249, 38.4, 512.6, 1240, 61_000, 150_000].map(sayMs), ['0 ms', '<0.01 ms', '0.42 ms', '1.2 ms', '38 ms', '513 ms', '1.24 s', '61 s', '2 min 30 s'])
})

test('a failure is a problem, a refusal is not', () => {
  assert.equal(isProblem(row('x', 0, { outcome: 'failed' })), true)
  assert.equal(isProblem(row('x', 0, { outcome: 'refused' })), false)
  assert.equal(isProblem(row('x', 0, { kind: 'log', level: 'error' })), true)
})
