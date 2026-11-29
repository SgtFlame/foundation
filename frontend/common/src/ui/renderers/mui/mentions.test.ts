import assert from 'node:assert/strict'
import { test } from 'node:test'
import { mentionOptions, mentionQuery, pickMention } from './mentions.ts'

test('a mention is typed after an @ at the start or after a space', () => {
  assert.deepEqual(mentionQuery('@an', 3), { start: 0, query: 'an' })
  assert.deepEqual(mentionQuery('Please ask @', 12), { start: 11, query: '' })
  assert.deepEqual(mentionQuery('hi @be there', 6), { start: 3, query: 'be' })
})

test('an @ inside a word or a finished mention is not a query', () => {
  assert.equal(mentionQuery('mail@example', 12), undefined)
  assert.equal(mentionQuery('@ana is here', 12), undefined)
  assert.equal(mentionQuery('no mention', 10), undefined)
})

test('options match the label or the value in any case', () => {
  const o = [{ value: '1', label: 'Ana' }, { value: '2', label: 'Ben' }, { value: '3' }]
  assert.deepEqual(mentionOptions(o, 'AN').map((x) => x.value), ['1'])
  assert.deepEqual(mentionOptions(o, '').length, 3)
  assert.deepEqual(mentionOptions(o, '3').map((x) => x.value), ['3'])
})

test('picking replaces the query and moves the caret past the space', () => {
  const q = mentionQuery('Please ask @be now', 14)!
  assert.deepEqual(pickMention('Please ask @be now', 14, q, '120'), { text: 'Please ask @120  now', caret: 16 })
})
