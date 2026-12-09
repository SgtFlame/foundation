// node --test src/**/*.test.ts (yarn test in frontend/common)
import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  PX_PER_DAY,
  dayAt,
  dayOf,
  held,
  isWorking,
  itemsFrom,
  itemOf,
  recordRange,
  windowRows,
  linksFrom,
  live,
  moved,
  periodStart,
  route,
  rowsFor,
  span,
  ticks,
  xOf,
  type Item,
} from './timelineLogic.ts'

const D = (s: string) => dayOf(s)!.day
const rows = [
  { _id: 'copy', _seq: 1, title: 'Copy', start: '2026-12-07', due: '2026-12-08', project: { _id: 'p', _title: 'Web' } },
  { _id: 'layout', _seq: 1, title: 'Layout', start: '2026-12-09', due: '2026-12-10', project: { _id: 'p', _title: 'Web' }, blockedBy: ['copy'] },
  { _id: 'launch', _seq: 1, title: 'Launch', start: '2026-12-14', milestone: true, project: { _id: 'q', _title: 'Ops' }, blockedBy: [{ _id: 'layout' }] },
  { _id: 'nostart', title: 'Later' },
  { _id: 'call', title: 'Call', start: '2026-12-08T14:00:00Z', minutes: 90 },
]
const f = { startField: 'start', endField: 'due', milestoneField: 'milestone', groupField: 'project', linkField: 'blockedBy', durationField: 'minutes' }

test('items read dates with inclusive ends, times with durations, milestones without length', () => {
  const its = itemsFrom({ records: rows }, f)
  assert.deepEqual(
    its.map((i) => i.id),
    ['copy', 'layout', 'launch', 'call'],
  )
  const [copy, , launch, call] = its
  assert.equal(copy.end - copy.start, 2) // the 7th and the 8th
  assert.equal(copy.group, 'Web')
  assert.equal(launch.end, launch.start)
  assert.equal(launch.start, D('2026-12-15')) // the end of the 14th
  assert.deepEqual(moved(launch, D('2026-12-17'), D('2026-12-17')), { id: 'launch', start: '2026-12-16', end: '2026-12-16' })
  assert.equal(launch.milestone, true)
  assert.equal(call.end - call.start, 90 / 1440)
  assert.equal(call.dateOnly, false)
})

test('lanes group items and collapse to their header', () => {
  const its = itemsFrom(rows, f)
  const r = rowsFor(its, true, new Set(['Ops']))
  assert.deepEqual(
    r.map((x) => (x.kind === 'group' ? `[${x.group}:${x.count}${x.collapsed ? '-' : ''}]` : x.item.id)),
    ['[Web:2]', 'copy', 'layout', '[Ops:1-]', '[:1]', 'call'],
  )
  assert.equal(rowsFor(its, false, new Set()).length, 4)
})

test('links come from the prop and the link field, once each, between known items', () => {
  const its = itemsFrom(rows, f)
  const ls = linksFrom([{ from: 'copy', to: 'layout', kind: 'fs', lagDays: 1 }, { from: 'x', to: 'copy' }, { from: 'copy', to: 'call', kind: 'ss' }], its)
  assert.deepEqual(ls, [
    { from: 'copy', to: 'layout', lagDays: 1 },
    { from: 'layout', to: 'launch', lagDays: 0 },
  ])
})

test('days and pixels agree at each zoom', () => {
  for (const z of ['day', 'week', 'month', 'quarter'] as const) {
    const from = D('2026-12-01')
    const x = xOf(D('2026-12-11'), from, z)
    assert.equal(x, 10 * PX_PER_DAY[z])
    assert.equal(dayAt(x, from, z), D('2026-12-11'))
  }
})

test('periods start on Mondays, firsts of months and quarters', () => {
  const d = D('2026-12-10') // a Thursday
  assert.equal(periodStart(d, 'day'), d)
  assert.equal(periodStart(d, 'week'), D('2026-12-07'))
  assert.equal(periodStart(d, 'month'), D('2026-12-01'))
  assert.equal(periodStart(d, 'quarter'), D('2026-10-01'))
  const t = ticks(D('2026-11-20'), D('2027-02-02'), 'month')
  assert.deepEqual(
    t.map((x) => x.label),
    ['Nov', 'Dec', 'Jan 2027', 'Feb'],
  )
  assert.equal(t[2].major, true)
  assert.equal(ticks(D('2026-12-07'), D('2026-12-21'), 'week')[0].label, 'Dec 7')
})

test('the span covers the items and today, aligned to the zoom', () => {
  const its = itemsFrom(rows, f)
  const s = span(its, 'week', D('2026-12-08'))
  assert.equal(s.from, periodStart(D('2026-12-07') - 7, 'week'))
  assert.ok(s.to >= D('2026-12-15'))
})

test('arrows go straight with room, around without', () => {
  assert.deepEqual(route({ x: 0, y: 10 }, { x: 100, y: 50 }, 40), [
    { x: 0, y: 10 },
    { x: 10, y: 10 },
    { x: 10, y: 50 },
    { x: 100, y: 50 },
  ])
  const back = route({ x: 100, y: 10 }, { x: 50, y: 90 }, 40)
  assert.equal(back.length, 6)
  assert.equal(back[2].y, 30) // turns between the rows
  assert.equal(back[3].x, 40) // passes left of the target's start
})

test('a drop is held until the record changes or the hold expires', () => {
  const its = itemsFrom(rows, f)
  const hold = { id: 'copy', start: D('2026-12-09'), end: D('2026-12-11'), version: 1, at: 1000 }
  assert.equal(held(its, [hold])[0].start, D('2026-12-09'))
  assert.equal(live([hold], its, 2000).length, 1)
  assert.equal(live([hold], its, 1000 + 5000).length, 0)
  const changed: Item[] = its.map((i) => (i.id === 'copy' ? { ...i, version: 2 } : i))
  assert.equal(live([hold], changed, 2000).length, 0)
})

test('a move reports dates back as dates with inclusive ends, times as times', () => {
  const [copy, , , call] = itemsFrom(rows, f)
  assert.deepEqual(moved(copy, D('2026-12-09'), D('2026-12-11')), { id: 'copy', start: '2026-12-09', end: '2026-12-10' })
  assert.deepEqual(moved(call, D('2026-12-08T15:00:00Z'), D('2026-12-08T16:30:00Z')), { id: 'call', start: '2026-12-08T15:00:00Z', end: '2026-12-08T16:30:00Z' })
})

test('working days default to Monday to Friday', () => {
  assert.equal(isWorking(D('2026-12-12')), false)
  assert.equal(isWorking(D('2026-12-11')), true)
  assert.equal(isWorking(D('2026-12-12'), [6]), true)
})

// Forge 47a-2: a window's rows
test('windowRows lays out every record, lanes first, slots where not held', () => {
  const f = { startField: 'start', endField: 'due', groupField: 'lane', labelField: 'title' }
  const rec = (id: string, lane: string) => itemOf({ _id: id, title: id, lane, start: '2027-01-01', _expanded: { lane: { _title: lane.toUpperCase() } } }, 0, f)
  const loaded = [rec('b2', 'b'), rec('b3', 'b'), undefined]
  const rows = windowRows(6, 2, loaded, [{ key: 'a', count: 2 }, { key: 'b', count: 4 }], new Set())
  assert.deepEqual(rows.map((r) => (r.kind === 'group' ? 'g:' + r.group : r.kind === 'slot' ? 's' + r.index : 'i' + r.index)), ['g:…', 's0', 's1', 'g:B', 'i2', 'i3', 's4', 's5'])
  assert.deepEqual(recordRange(rows, 2, 5), { first: 1, last: 3 })
  // a collapsed lane: its header alone; a range of headers looks ahead
  const folded = windowRows(6, 2, loaded, [{ key: 'a', count: 2 }, { key: 'b', count: 4 }], new Set(['a']))
  assert.equal(folded.length, 6)
  assert.deepEqual(recordRange(folded, 0, 1), { first: 2, last: 2 })
  // ungrouped: one row per record
  assert.equal(windowRows(3, 0, [], undefined, new Set()).length, 3)
})
