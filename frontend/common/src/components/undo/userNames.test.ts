// node --test src/**/*.test.ts (yarn test in frontend/common)
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { idsToAsk } from './userNames.ts'

test('a person the list does not name yet is asked for once (099-016)', () => {
  const known = new Map([['1', 'Maya Lin']])
  const asked = new Set<string>()
  // A guest invited after the list was read
  assert.deepEqual(idsToAsk(known, ['1', '123932568396971917', '123932568396971917', ''], asked, false), ['123932568396971917'])
  asked.add('123932568396971917')
  assert.deepEqual(idsToAsk(known, ['1', '123932568396971917'], asked, false), [])
  assert.deepEqual(idsToAsk(known, ['1'], new Set(), false), [])
  // Never again once the person may not list the tenant's people
  assert.deepEqual(idsToAsk(new Map(), ['2'], new Set(), true), [])
})
