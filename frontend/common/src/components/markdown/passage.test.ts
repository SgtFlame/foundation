import assert from 'node:assert/strict'
import { test } from 'node:test'
import { findPassage } from './passage.ts'

test('a passage is found, nearest its line', () => {
  const text = 'Be kind.\n\n## Rules\n\nBe kind.\n'
  assert.deepEqual(findPassage(text, 'Be kind.'), { from: 0, to: 8 })
  assert.deepEqual(findPassage(text, 'Be kind.', 5), { from: 20, to: 28 })
  assert.equal(findPassage(text, 'Be rude.'), undefined)
  assert.equal(findPassage(text, ''), undefined)
})
