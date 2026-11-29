// node --test src/**/*.test.ts (yarn test in frontend/common)
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { moveFor, rows, within, zoneOf, type TreeItem } from './treeRows.ts'

const items: TreeItem[] = [
  { id: 'a', parent: null, childCount: 2 },
  { id: 'a1', parent: 'a' },
  { id: 'a2', parent: 'a', childCount: 1 },
  { id: 'a2x', parent: 'a2' },
  { id: 'b', parent: null },
  { id: 'c', parent: '', childCount: 3 },
]
const ids = (r: ReturnType<typeof rows>) => r.map((x) => `${'.'.repeat(x.depth)}${x.item.id}`).join(' ')

test('rows draws children only under open items', () => {
  assert.equal(ids(rows(items, [])), 'a b c')
  assert.equal(ids(rows(items, ['a'])), 'a .a1 .a2 b c')
  assert.equal(ids(rows(items, ['a', 'a2'])), 'a .a1 .a2 ..a2x b c')
  assert.equal(ids(rows(items, ['a2'])), 'a b c')
  const r = rows(items, ['a'])
  assert.equal(r[0].open, true)
  assert.equal(r.find((x) => x.item.id === 'c')!.branch, true, 'a childCount makes a branch before its children load')
  assert.equal(r.find((x) => x.item.id === 'b')!.branch, false)
})

test('rows treats items whose parent is missing as top level and survives cycles', () => {
  assert.equal(ids(rows([{ id: 'x', parent: 'gone' }, { id: 'y', parent: 'x' }], ['x'])), 'x .y')
  assert.equal(ids(rows([{ id: 'p', parent: 'q' }, { id: 'q', parent: 'p' }, { id: 'r' }], ['p', 'q'])), 'r')
})

test('zoneOf splits a row in quarters', () => {
  assert.equal(zoneOf(101, 100, 40), 'before')
  assert.equal(zoneOf(120, 100, 40), 'into')
  assert.equal(zoneOf(139, 100, 40), 'after')
})

test('within finds a subtree', () => {
  assert.equal(within(items, 'a', 'a2x'), true)
  assert.equal(within(items, 'a2', 'a1'), false)
  assert.equal(within(items, 'b', 'b'), true)
})

test('moveFor asks for a move by siblings', () => {
  assert.deepEqual(moveFor(items, 'b', 'a1', 'before'), { id: 'b', parent: 'a', after: '', before: 'a1' })
  assert.deepEqual(moveFor(items, 'b', 'a1', 'after'), { id: 'b', parent: 'a', after: 'a1', before: 'a2' })
  assert.deepEqual(moveFor(items, 'b', 'a', 'into'), { id: 'b', parent: 'a', after: 'a2', before: '' })
  assert.deepEqual(moveFor(items, 'c', 'a', 'before'), { id: 'c', parent: '', after: '', before: 'a' })
  assert.deepEqual(moveFor(items, 'a1', 'b', 'into'), { id: 'a1', parent: 'b', after: '', before: '' })
})

test('moveFor refuses its own subtree and moves that change nothing', () => {
  assert.equal(moveFor(items, 'a', 'a2x', 'into'), null)
  assert.equal(moveFor(items, 'a', 'a1', 'after'), null)
  assert.equal(moveFor(items, 'a', 'a', 'into'), null)
  assert.equal(moveFor(items, 'a1', 'a2', 'before'), null)
  assert.equal(moveFor(items, 'b', 'a', 'after'), null)
  assert.equal(moveFor(items, 'zz', 'a', 'into'), null)
})
