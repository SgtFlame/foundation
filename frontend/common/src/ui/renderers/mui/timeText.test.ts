import { test } from 'node:test'
import assert from 'node:assert/strict'
import { timeText } from './timeText.ts'

const now = new Date('2026-12-03T15:00:00Z')

test('relative times count the largest whole unit', () => {
  assert.equal(timeText('2026-12-03T12:00:00Z', 'relative', now, 'en'), '3 hours ago')
  assert.equal(timeText('2026-12-05T15:00:00Z', 'relative', now, 'en'), 'in 2 days')
  assert.equal(timeText('2026-12-02T15:00:00Z', 'relative', now, 'en'), 'yesterday')
  assert.equal(timeText('2026-12-03T14:59:40Z', 'relative', now, 'en'), 'this minute')
})

test('absolute times are in the given zone', () => {
  assert.equal(timeText('2026-12-03T14:00:00Z', 'dateTime', now, 'en-GB', 'Europe/London'), '3 Dec 2026, 14:00')
  assert.equal(timeText('2026-12-03T14:00:00Z', 'date', now, 'en-US', 'America/Chicago'), 'Dec 3, 2026')
  assert.equal(timeText('2026-12-03T14:00:00Z', 'time', now, 'en-US', 'America/Chicago'), '8:00 AM')
})

test('what is not a time shows nothing', () => {
  assert.equal(timeText('', 'relative', now), '')
  assert.equal(timeText('soon', 'dateTime', now), '')
  assert.equal(timeText(undefined, 'dateTime', now), '')
})
