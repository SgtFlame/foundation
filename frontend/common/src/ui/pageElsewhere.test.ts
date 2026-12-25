import assert from 'node:assert/strict'
import { test } from 'node:test'
import { pageElsewhere } from './pageElsewhere.ts'

test('a tab of another tenant opens its page without an editor of the own tenant (forge 099-063)', () => {
  assert.equal(pageElsewhere({ kind: 'app:messaging:main', tenant: '2' }), 'messaging/main')
  assert.equal(pageElsewhere({ kind: 'app:messaging:channel', tenant: '2' }), 'messaging/channel')
})

test('the person\'s own tabs and other editors keep the editor of their kind', () => {
  assert.equal(pageElsewhere({ kind: 'app:messaging:main' }), undefined)
  assert.equal(pageElsewhere({ kind: 'volume', tenant: '2' }), undefined)
  assert.equal(pageElsewhere({ kind: 'app:messaging', tenant: '2' }), undefined)
})
