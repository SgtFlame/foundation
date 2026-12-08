import { test } from 'node:test'
import assert from 'node:assert/strict'
import { keeperChip, keeperOf, keptHeading } from './keepers.ts'

test('a heading is kept by its trimmed text', () => {
  assert.equal(keptHeading(' Where it stands ', ['Where it stands']), true)
  assert.equal(keptHeading('Where it stands', [' Where it stands']), true)
  assert.equal(keptHeading('where it stands', ['Where it stands']), false)
  assert.equal(keptHeading('Decisions', ['Where it stands']), false)
  assert.equal(keptHeading('  ', ['']), false)
})

test('a keeper comes from the prop only with sections', () => {
  assert.equal(keeperOf(undefined), undefined)
  assert.equal(keeperOf({ name: 'Plan keeper', sections: [] }), undefined)
  assert.deepEqual(keeperOf({ name: 'Plan keeper', sections: ['Still open', 3, ''], mode: 'edit' }), { name: 'Plan keeper', sections: ['Still open'], mode: 'edit' })
})

test('the chip names the keeper and how it writes', () => {
  assert.equal(keeperChip({ name: '', sections: ['a'] }).label, '🤖 Page keeper')
  assert.match(keeperChip({ name: 'Plan keeper', sections: ['a'] }).title, /suggestions/)
  assert.match(keeperChip({ name: 'Plan keeper', sections: ['a'], mode: 'edit' }).title, /rewrites/)
})
