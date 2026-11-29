import { test } from 'node:test'
import assert from 'node:assert/strict'
import { aiMessage, pageOfPath } from './aiActions.ts'

test('an action names the page and quotes the selection', () => {
  assert.equal(aiMessage({ action: 'rewrite', text: 'One.\nTwo.' }, '42'), 'Rewrite this passage of page 42 so it reads better, keeping its meaning:\n\n> One.\n> Two.')
  assert.equal(aiMessage({ action: 'ask', text: '', instruction: 'Add a conclusion' }), 'Add a conclusion\n\n(About the open document.)')
  assert.match(aiMessage({ action: 'table', text: 'a, b' }, '7'), /^Turn this passage of page 7 into a table/)
})

test('a page is known by its file\'s place', () => {
  assert.equal(pageOfPath(['handbook', 'pages', '120332870357660047']), '120332870357660047')
  assert.equal(pageOfPath(['handbook', 'notes', 'x']), undefined)
})
