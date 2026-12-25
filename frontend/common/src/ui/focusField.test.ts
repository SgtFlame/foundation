import assert from 'node:assert/strict'
import { test } from 'node:test'
import { fieldKey, focusField, onFocusField } from './focusField.ts'

const key = fieldKey('mailDraft', 'd1', 'body')

test('an editor shown after the request takes the focus once', () => {
  let n = 0
  focusField(key, 1000)
  onFocusField(fieldKey('mailDraft', 'd2', 'body'), () => assert.fail('another draft'), 1500)()
  const off = onFocusField(key, () => n++, 2000)
  assert.equal(n, 1)
  off()
  onFocusField(key, () => n++, 2500)()
  assert.equal(n, 1)
})

test('one already shown takes it at once, each time', () => {
  let n = 0
  const off = onFocusField(key, () => n++)
  focusField(key)
  focusField(key)
  assert.equal(n, 2)
  off()
})

test('a request too long ago is forgotten', () => {
  focusField(key, 1000)
  onFocusField(key, () => assert.fail('too late'), 12_000)()
})
