import { test } from 'node:test'
import assert from 'node:assert/strict'
import { atQuery, chipChoices, chipMarkdown, chipText, dateChoices } from './chips.ts'

// The twin of Chips.go's TestChips (backend/features/text/prosemirror)
test('chips in the derived Markdown', () => {
  assert.equal(chipMarkdown({ kind: 'user', id: '7', label: 'Ana' }), '@Ana')
  assert.equal(chipMarkdown({ kind: 'record', entity: 'crmContact', id: '42', label: 'Acme [EU]' }), '[Acme \\[EU\\]](workbench:crmContact/42)')
  assert.equal(chipMarkdown({ kind: 'date', date: '2026-12-01', label: 'Dec 1, 2026' }), 'Dec 1, 2026')
  assert.equal(chipMarkdown({ kind: 'record', entity: 'docsPage', id: '9' }), '[Untitled](workbench:docsPage/9)')
  assert.equal(chipText({ kind: 'record', entity: 'docsPage', id: '9' }), '9')
  assert.equal(chipText({ kind: 'date', date: '2026-12-01' }), '2026-12-01')
})

test('@ is read before the caret', () => {
  assert.equal(atQuery('Ask @an'), 'an')
  assert.equal(atQuery('@'), '')
  assert.equal(atQuery('mail@example'), null)
  assert.equal(atQuery('Ask @ an'), null)
  assert.equal(atQuery('by @2026-12-01'), '2026-12-01')
})

test('@ offers people, records and dates', () => {
  const today = new Date(2026, 10, 29) // a Sunday
  const people = [{ kind: 'user' as const, id: '7', label: 'Ana Silva' }, { kind: 'user' as const, id: '8', label: 'Ben Ng' }]
  const records = [{ kind: 'record' as const, entity: 'docsPage', id: '9', label: 'Onboarding', detail: 'Page' }]
  assert.deepEqual(chipChoices('an', people, records, today).map((c) => c.label), ['Ana Silva'])
  assert.deepEqual(chipChoices('onb', people, records, today).map((c) => c.label), ['Onboarding'])
  assert.deepEqual(chipChoices('tom', people, records, today).map((c) => c.detail), ['Tomorrow'])
  assert.equal(chipChoices('', people, records, today).length, 5)
  const d = dateChoices(today, '2026-12-25')
  assert.equal(d[0].date, '2026-12-25')
  assert.deepEqual(d.map((c) => c.detail), ['Date', 'Today', 'Tomorrow']) // tomorrow is next Monday
  assert.equal(dateChoices(today, '2026-02-30').length, 2) // no such day: today and tomorrow
})
