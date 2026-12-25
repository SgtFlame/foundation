import assert from 'node:assert/strict'
import { test } from 'node:test'
import { closest, fuse, ListIndex, words } from './listIndex.ts'

const docs = [
  { id: 'reply', title: 'Reply drafter', keywords: 'app:mail', text: 'Drafts an answer to each thread that needs one' },
  { id: 'triage', title: 'Triage', keywords: 'app:mail', text: 'Sorts the mail that arrives, and asks the Reply drafter for drafts' },
  { id: 'invoice', title: 'Invoice chaser', keywords: 'app:billing', text: 'Writes to customers with an overdue invoice' },
  { id: 'onSave', title: 'cmd-billing-invoiceSave', text: '' },
  { id: 'cafe', title: 'Café menu', text: '' },
]
const index = new ListIndex(docs)

test('words split camelCase, ids and accents', () => {
  assert.deepEqual(words('cmd-billing-invoiceSave Café v2'), ['cmd', 'billing', 'invoice', 'save', 'cafe', 'v2'])
})

test('a title counts more than a description', () => {
  assert.deepEqual(index.search('reply'), ['reply', 'triage'])
})

test('the start of a word is enough', () => {
  assert.deepEqual(index.search('tri'), ['triage'])
  assert.deepEqual(index.search('caf'), ['cafe'])
})

test('every word must match while some item has them all', () => {
  assert.deepEqual(index.search('invoice save'), ['onSave'])
  assert.deepEqual(index.search('invoice zebra').sort(), ['invoice', 'onSave'])
})

test('other forms of a word, parts of one and a slip of the finger', () => {
  assert.ok(index.search('invoices').includes('invoice'))
  assert.ok(index.search('voice').includes('invoice'))
  assert.deepEqual(index.search('traige'), ['triage'])
  assert.deepEqual(index.search('trage'), ['triage'])
})

test('a rarer word counts more', () => {
  const many = new ListIndex([
    { id: 'a', title: 'mail mail agent' },
    { id: 'b', title: 'mail settings' },
    { id: 'c', title: 'mail rules' },
    { id: 'd', title: 'planner agent' },
  ])
  assert.equal(many.search('mail agent')[0], 'a')
  assert.equal(many.search('mail planner zzzz')[0], 'd')
})

test('ties keep the order of the list, and nothing finds nothing', () => {
  const same = new ListIndex([{ id: '2', title: 'Role' }, { id: '1', title: 'Role' }])
  assert.deepEqual(same.search('role'), ['2', '1'])
  assert.deepEqual(index.search('zzzz'), [])
  assert.deepEqual(index.search('  '), [])
  assert.deepEqual(new ListIndex([]).search('a'), [])
})

test('text without spaces is found by a part of it', () => {
  assert.deepEqual(new ListIndex([{ id: 'x', title: '顧客管理' }]).search('管理'), ['x'])
})

test('fusion puts what both searches found first', () => {
  assert.deepEqual(fuse(['a', 'b'], ['c', 'b']), ['b', 'a', 'c'])
  assert.deepEqual(fuse(['a'], []), ['a'])
})

test('matches of several parts keep only those near the best', () => {
  assert.deepEqual(closest([[{ id: 'a', score: 0.5 }], [{ id: 'b', score: 0.9 }, { id: 'c', score: 0.85 }]]), ['b', 'c'])
  assert.deepEqual(closest([[], []]), [])
})
