import { test } from 'node:test'
import assert from 'node:assert/strict'
import { timeText, timeTitle } from './timeText.ts'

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

test('a value that is only a date is the same day in every zone', () => {
  for (const zone of ['America/Chicago', 'UTC', 'Asia/Tokyo']) {
    assert.equal(timeText('2026-11-20', 'date', now, 'en-US', zone), 'Nov 20, 2026')
    assert.equal(timeText('2026-11-20', 'dateTime', now, 'en-US', zone), 'Nov 20, 2026')
    assert.equal(timeText('2026-11-20', 'time', now, 'en-US', zone), '')
    assert.equal(timeTitle('2026-11-20', 'en-US', zone), 'Nov 20, 2026')
  }
  // An instant still follows the zone
  assert.equal(timeText('2026-11-20T00:00:00Z', 'date', now, 'en-US', 'America/Chicago'), 'Nov 19, 2026')
  assert.equal(timeText('2026-11-20T00:00:00Z', 'date', now, 'en-US', 'Asia/Tokyo'), 'Nov 20, 2026')
  assert.match(timeTitle('2026-11-20T00:00:00Z', 'en-US', 'America/Chicago'), /^11\/19\/2026, 6:00:00/)
})

test('a relative date counts days from today in the zone', () => {
  // 9 PM on Dec 2 in Chicago, already Dec 3 in UTC and Tokyo
  const late = new Date('2026-12-03T03:00:00Z')
  assert.equal(timeText('2026-12-02', 'relative', late, 'en', 'America/Chicago'), 'today')
  assert.equal(timeText('2026-12-02', 'relative', late, 'en', 'Asia/Tokyo'), 'yesterday')
  assert.equal(timeText('2026-12-03', 'relative', late, 'en', 'America/Chicago'), 'tomorrow')
  assert.equal(timeText('2026-12-03', 'relative', late, 'en', 'UTC'), 'today')
})
