import { test } from 'node:test'
import assert from 'node:assert/strict'
import type { EntityType } from '../../services/Entities.ts'
import { aggregateRequest, cellText, findRequest, limitOf, sameWritten, writtenFigure, writtenTable } from './bound.ts'

const campaign: EntityType = {
  id: 'campaign', name: 'Campaign', titleField: 'title', indexes: [], access: {}, version: 1,
  fields: [
    { id: 'title', name: 'title', type: 'text' },
    { id: 'status', name: 'status', type: 'enum', options: [{ id: 'planned', name: 'Planned' }, { id: 'live', name: 'Live' }] },
    { id: 'budget', name: 'budget', type: 'money', currency: 'USD' },
    { id: 'owner', name: 'owner', type: 'relation', relation: { entity: 'owner' } },
  ],
}

// The twin of docs' TestWrittenValues (backend/features/docs)
test('a table writes its rows as the server would', () => {
  const b = { entity: 'campaign', columns: ['title', 'status', 'budget', 'owner'], limit: 3 }
  const req = findRequest(b, campaign)
  assert.deepEqual(req.expand, ['owner'])
  assert.equal(req.limit, 3)
  const w = writtenTable(b, campaign, [
    { _id: '1', title: 'Launch week', status: 'live', budget: '1200.00', owner: '9', _expanded: { owner: { _id: '9', _title: 'Ana' } } },
  ], 'cursor')
  assert.deepEqual(w.rows, [{ id: '1', cells: ['Launch week', 'Live', '1200.00 USD', 'Ana'] }])
  assert.equal(w.more, true)
  assert.deepEqual(findRequest({ entity: 'campaign', status: 'status' }, campaign).fields, ['title', 'status'])
  assert.equal(limitOf({ limit: 1000 }), 200)
  assert.equal(limitOf({}), 20)
})

test('cells and figures', () => {
  assert.equal(cellText({ id: 'b', name: 'b', type: 'bool' }, false), 'No')
  assert.equal(cellText({ id: 't', name: 't', type: 'multiEnum', options: [{ id: 'a', name: 'A' }] }, ['a', 'x']), 'A, x')
  assert.equal(cellText(undefined, null), '')
  assert.deepEqual(aggregateRequest({ entity: 'campaign' }).aggregates, [{ op: 'count' }])
  assert.deepEqual(writtenFigure({ entity: 'campaign' }, campaign, [{ key: null, values: { count: 4 } }]), { value: '4' })
  assert.deepEqual(writtenFigure({ entity: 'campaign' }, campaign, []), { value: '0' })
  const by = writtenFigure({ entity: 'campaign', groupBy: 'status', aggregates: [{ op: 'sum', field: 'budget' }] }, campaign,
    [{ key: 'live', values: { sum_budget: '1250.00' } }, { key: 'planned', values: {} }])
  assert.deepEqual(by.groups, [{ key: 'Live', value: '1250.00 USD' }, { key: 'Planned', value: '0' }])
})

test('written values compare without their time', () => {
  assert.ok(sameWritten({ value: '4', at: '2026-12-08T00:00:00Z' }, { value: '4' }))
  assert.ok(sameWritten({ rows: [], more: false }, {}))
  assert.ok(!sameWritten({ value: '4' }, { value: '5' }))
  assert.ok(sameWritten(undefined, {}))
})
