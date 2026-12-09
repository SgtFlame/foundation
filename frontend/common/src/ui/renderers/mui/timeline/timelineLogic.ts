// mui.timeline's pure logic (forge 47a), kept apart so it is tested with
// node --test: dates as day numbers and pixels at each zoom, the rows a
// timeline draws (items in lanes), the links between them and the routes
// their arrows take, and the holds that keep a dragged bar where it was
// dropped until its record changes (as mui.kanban does).
//
// Days are UTC day numbers (days since 1970-01-01, fractions for times).
// A date-only end is inclusive, so a task from 2026-12-08 to 2026-12-09
// covers two days: its bar ends at the start of 2026-12-10.

export type Zoom = 'day' | 'week' | 'month' | 'quarter'

export const ZOOMS: Zoom[] = ['day', 'week', 'month', 'quarter']

// Pixels a day takes at each zoom
export const PX_PER_DAY: Record<Zoom, number> = { day: 48, week: 20, month: 5, quarter: 1.6 }

export const HOLD_MS = 5000
const DAY_MS = 86_400_000

const str = (v: unknown) => (v === undefined || v === null ? '' : String(v))

export function zoomOf(v: unknown): Zoom {
  return ZOOMS.includes(v as Zoom) ? (v as Zoom) : 'week'
}

// A day as read from a field: its day number and whether it was a bare
// date (so a move reports a date back, not a time).
export interface Day {
  day: number
  dateOnly: boolean
}

const DATE_ONLY = /^\d{4}-\d{2}-\d{2}$/

export function dayOf(v: unknown): Day | undefined {
  const s = str(v).trim()
  if (!s) return undefined
  if (DATE_ONLY.test(s)) {
    const t = Date.parse(s + 'T00:00:00Z')
    return Number.isFinite(t) ? { day: t / DAY_MS, dateOnly: true } : undefined
  }
  const t = Date.parse(s)
  return Number.isFinite(t) ? { day: t / DAY_MS, dateOnly: false } : undefined
}

// textOf writes a day back as the field had it: a date, or an RFC 3339
// time in UTC.
export function textOf(day: number, dateOnly: boolean): string {
  const iso = new Date(Math.round(day * DAY_MS)).toISOString()
  return dateOnly ? iso.slice(0, 10) : iso.replace('.000Z', 'Z')
}

// An item is one record's bar or milestone, its end exclusive.
export interface Item {
  id: string
  label: string
  start: number
  end: number
  milestone: boolean
  color: string
  group: string
  groupKey: string // the group field's raw value: a relation's id (forge 47a-2)
  version: unknown
  dateOnly: boolean
  links: string[] // the items it follows (linkField)
}

export interface Fields {
  highlight?: unknown // ids drawn in highlightColor (forge 47a-2)
  highlightColor?: unknown
  startField?: unknown
  endField?: unknown
  durationField?: unknown
  milestoneField?: unknown
  groupField?: unknown
  labelField?: unknown
  colorField?: unknown
  linkField?: unknown
}

function rowsOf(v: unknown): Record<string, unknown>[] {
  if (v && !Array.isArray(v) && typeof v === 'object') v = (v as { records?: unknown }).records
  return Array.isArray(v) ? v.map((r) => (r ?? {}) as Record<string, unknown>) : []
}

function idOf(v: unknown): string {
  if (Array.isArray(v)) return v.length ? idOf(v[0]) : ''
  if (v && typeof v === 'object') {
    const o = v as Record<string, unknown>
    return str(o._id ?? o.id)
  }
  return str(v)
}

function idsOf(v: unknown): string[] {
  if (Array.isArray(v)) return v.map(idOf).filter(Boolean)
  const one = idOf(v)
  return one ? [one] : []
}

function labelOf(v: unknown): string {
  if (Array.isArray(v)) return v.map(labelOf).filter(Boolean).join(', ')
  if (v && typeof v === 'object') {
    const o = v as Record<string, unknown>
    return str(o._title ?? o.title ?? o.name ?? o._id ?? o.id)
  }
  return str(v)
}

// itemOf reads one row (forge 47a-2: one at a time for a window): none
// without a start or a date end; a row without an end lasts its duration (in minutes,
// durationField), else a day for a date and nothing for a time; a
// milestone has no length. A group field's label is its expanded
// record's title when the row has one (_expanded).
export function itemOf(r: Record<string, unknown>, i: number, f: Fields): Item | undefined {
  const start = str(f.startField) || 'start'
  const end = str(f.endField)
  const duration = str(f.durationField)
  const label = str(f.labelField) || 'title'
  const id = str(r._id ?? r.id) || String(i)
  const milestone = !!f.milestoneField && r[str(f.milestoneField)] === true
  const e = end ? dayOf(r[end]) : undefined
  // a milestone sits on its end when it has one (a task's due), and a row
  // with only an end is a day long at it (forge 47a-2)
  const s = milestone ? (e ?? dayOf(r[start])) : (dayOf(r[start]) ?? (e?.dateOnly ? e : undefined))
  if (!s) return undefined
  let endDay: number
  // a dated milestone sits at the end of its day, after the work due that day
  if (milestone) endDay = s.dateOnly ? s.day + 1 : s.day
  else if (e) endDay = e.dateOnly ? e.day + 1 : e.day
  else if (duration && typeof r[duration] === 'number') endDay = s.day + (r[duration] as number) / 1440
  else endDay = s.dateOnly ? s.day + 1 : s.day
  if (endDay < s.day) endDay = s.day
  const g = str(f.groupField)
  const expanded = (r._expanded ?? {}) as Record<string, unknown>
  return {
    id,
    label: labelOf(r[label]) || str(r._title) || id,
    start: milestone ? endDay : s.day,
    end: endDay,
    milestone,
    color: Array.isArray(f.highlight) && f.highlight.map(str).includes(id) ? str(f.highlightColor) || 'warning' : f.colorField ? labelOf(r[str(f.colorField)]) : '',
    group: g ? labelOf(expanded[g] ?? r[g]) : '',
    groupKey: g ? idsOf(r[g]).join(',') : '',
    version: r._seq,
    dateOnly: s.dateOnly,
    links: f.linkField ? idsOf(r[str(f.linkField)]) : [],
  }
}

// itemsFrom reads the rows, leaving out those without a start.
export function itemsFrom(rows: unknown, f: Fields): Item[] {
  const out: Item[] = []
  const seen = new Set<string>()
  rowsOf(rows).forEach((r, i) => {
    const it = itemOf(r, i, f)
    if (!it || seen.has(it.id)) return
    seen.add(it.id)
    out.push(it)
  })
  return out
}

// A row is what one line of the timeline shows: a lane's header or an
// item; in a window (forge 47a-2) items carry their record's index, and a
// record the window does not hold (or that has no start) is a slot.
export type Row =
  | { kind: 'group'; group: string; count: number; collapsed: boolean; key?: string }
  | { kind: 'item'; item: Item; index?: number }
  | { kind: 'slot'; index: number }

// A lane of a window: its group value and how many records it holds.
export interface Lane {
  key: string
  count: number
}

export function lanesOf(v: unknown): Lane[] | undefined {
  if (!Array.isArray(v)) return undefined
  return v.map((l) => {
    const o = (l ?? {}) as Record<string, unknown>
    return { key: idOf(o.key), count: typeof o.count === 'number' ? o.count : 0 }
  })
}

// windowRows lays out every record of a window (forge 47a-2): count
// records in the order the server sorted them, lanes (when grouped) each
// a header then its records, those from offset on held in loaded (by
// index; undefined for a record without a start). A collapsed lane shows
// its header alone. A lane's label is the label of a record of it the
// window holds, else its key, or None.
export function windowRows(count: number, offset: number, loaded: (Item | undefined)[], lanes: Lane[] | undefined, collapsed: Set<string>): Row[] {
  const at = (i: number): Row => {
    const it = i >= offset && i < offset + loaded.length ? loaded[i - offset] : undefined
    return it ? { kind: 'item', item: it, index: i } : { kind: 'slot', index: i }
  }
  const out: Row[] = []
  if (!lanes) {
    for (let i = 0; i < count; i++) out.push(at(i))
    return out
  }
  const labels = new Map<string, string>()
  for (const it of loaded) if (it && !labels.has(it.groupKey)) labels.set(it.groupKey, it.group)
  let i = 0
  for (const l of lanes) {
    const c = collapsed.has(l.key)
    out.push({ kind: 'group', group: labels.get(l.key) || (l.key ? '…' : ''), count: l.count, collapsed: c, key: l.key })
    if (!c) for (let j = 0; j < l.count; j++) out.push(at(i + j))
    i += l.count
  }
  return out
}

// recordRange is the record indexes the rows first to last show, for the
// window event; the next record after them when they show none (collapsed
// lanes), undefined when there is none.
export function recordRange(rows: Row[], first: number, last: number): { first: number; last: number } | undefined {
  let lo = Infinity
  let hi = -Infinity
  for (let d = Math.max(0, first); d <= Math.min(rows.length - 1, last); d++) {
    const r = rows[d]
    if (r.kind === 'group') continue
    const i = r.kind === 'slot' ? r.index : (r.index ?? -1)
    if (i < 0) continue
    lo = Math.min(lo, i)
    hi = Math.max(hi, i)
  }
  if (lo !== Infinity) return { first: lo, last: hi }
  for (let d = last + 1; d < rows.length; d++) {
    const r = rows[d]
    if (r.kind === 'slot') return { first: r.index, last: r.index }
    if (r.kind === 'item' && r.index !== undefined) return { first: r.index, last: r.index }
  }
  return undefined
}

// rowsFor puts items in lanes by group, lanes in the order their first
// item came, items in the order they came; collapsed lanes show only
// their header. Without a group field there are no headers.
export function rowsFor(items: Item[], grouped: boolean, collapsed: Set<string>): Row[] {
  if (!grouped) return items.map((item) => ({ kind: 'item', item }))
  const lanes = new Map<string, Item[]>()
  for (const it of items) {
    const l = lanes.get(it.group)
    if (l) l.push(it)
    else lanes.set(it.group, [it])
  }
  const out: Row[] = []
  for (const [group, its] of lanes) {
    const c = collapsed.has(group)
    out.push({ kind: 'group', group, count: its.length, collapsed: c })
    if (!c) for (const item of its) out.push({ kind: 'item', item })
  }
  return out
}

// A link is a finish-to-start dependency: to starts after from ends.
export interface Link {
  from: string
  to: string
  lagDays: number
}

// linksFrom reads the links prop, then each item's linkField (the items
// it follows), once each.
export function linksFrom(prop: unknown, items: Item[]): Link[] {
  const ids = new Set(items.map((i) => i.id))
  const out: Link[] = []
  const seen = new Set<string>()
  const add = (from: string, to: string, lag: number) => {
    const k = from + '>' + to
    if (from === to || seen.has(k) || !ids.has(from) || !ids.has(to)) return
    seen.add(k)
    out.push({ from, to, lagDays: lag })
  }
  for (const l of rowsOf(prop)) {
    if (l.kind !== undefined && str(l.kind) !== 'fs') continue
    add(idOf(l.from), idOf(l.to), typeof l.lagDays === 'number' ? l.lagDays : 0)
  }
  for (const it of items) for (const from of it.links) add(from, it.id, 0)
  return out
}

// The span drawn: from the first item's start to the last item's end
// (and today), padded, its first day aligned to the zoom's period.
export function span(items: Item[], zoom: Zoom, today: number): { from: number; to: number } {
  let lo = Math.floor(today)
  let hi = Math.ceil(today)
  for (const it of items) {
    lo = Math.min(lo, Math.floor(it.start))
    hi = Math.max(hi, Math.ceil(it.end))
  }
  const pad = { day: 3, week: 7, month: 31, quarter: 92 }[zoom]
  return { from: periodStart(lo - pad, zoom), to: hi + pad }
}

const dateOf = (day: number) => new Date(Math.floor(day) * DAY_MS)

// periodStart is the first day of the period holding day: itself for
// days, the Monday for weeks, the first of the month, or of the quarter.
export function periodStart(day: number, zoom: Zoom): number {
  const d = Math.floor(day)
  if (zoom === 'day') return d
  if (zoom === 'week') return d - ((dateOf(d).getUTCDay() + 6) % 7)
  const t = dateOf(d)
  const m = zoom === 'month' ? t.getUTCMonth() : t.getUTCMonth() - (t.getUTCMonth() % 3)
  return Date.UTC(t.getUTCFullYear(), m, 1) / DAY_MS
}

function nextPeriod(day: number, zoom: Zoom): number {
  if (zoom === 'day') return day + 1
  if (zoom === 'week') return day + 7
  const t = dateOf(day)
  return Date.UTC(t.getUTCFullYear(), t.getUTCMonth() + (zoom === 'month' ? 1 : 3), 1) / DAY_MS
}

const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec']
const WEEKDAYS = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat']

export interface Tick {
  day: number
  label: string
  major: boolean // the start of a larger period (a month at day and week zoom, a year above)
}

// ticks are the scale's labelled periods between from and to.
export function ticks(from: number, to: number, zoom: Zoom): Tick[] {
  const out: Tick[] = []
  for (let d = periodStart(from, zoom); d < to && out.length < 5000; d = nextPeriod(d, zoom)) {
    const t = dateOf(d)
    let label: string
    let major: boolean
    if (zoom === 'day') {
      label = `${WEEKDAYS[t.getUTCDay()]} ${t.getUTCDate()}`
      major = t.getUTCDate() === 1
    } else if (zoom === 'week') {
      label = `${MONTHS[t.getUTCMonth()]} ${t.getUTCDate()}`
      major = t.getUTCDate() <= 7
    } else if (zoom === 'month') {
      label = MONTHS[t.getUTCMonth()] + (t.getUTCMonth() === 0 ? ` ${t.getUTCFullYear()}` : '')
      major = t.getUTCMonth() === 0
    } else {
      label = `Q${Math.floor(t.getUTCMonth() / 3) + 1} ${t.getUTCFullYear()}`
      major = t.getUTCMonth() === 0
    }
    out.push({ day: d, label, major })
  }
  return out
}

export const xOf = (day: number, from: number, zoom: Zoom) => (day - from) * PX_PER_DAY[zoom]
export const dayAt = (x: number, from: number, zoom: Zoom) => from + x / PX_PER_DAY[zoom]

// snap rounds a day to whole days for dates, to a quarter hour at day
// zoom for times, else to whole days.
export function snap(day: number, dateOnly: boolean, zoom: Zoom): number {
  if (!dateOnly && zoom === 'day') return Math.round(day * 96) / 96
  return Math.round(day)
}

// isWorking tells whether a day is a working day; workingDays are
// weekday numbers (0 Sunday), Monday to Friday when not given.
export function isWorking(day: number, workingDays?: number[]): boolean {
  const wd = dateOf(day).getUTCDay()
  return (workingDays && workingDays.length ? workingDays : [1, 2, 3, 4, 5]).includes(wd)
}

// A point of an arrow's route, in pixels
export interface Pt {
  x: number
  y: number
}

const GAP = 10

// route is the path an arrow takes from the end of one bar (a, at its
// row's middle) to the start of another (b): straight across and down
// when there is room, else out to the right, down between the rows, back
// left past b's start and in. rowHeight places the turn between rows.
export function route(a: Pt, b: Pt, rowHeight: number): Pt[] {
  if (b.x - a.x >= 2 * GAP) {
    const mid = a.x + GAP
    return [a, { x: mid, y: a.y }, { x: mid, y: b.y }, b]
  }
  const down = b.y >= a.y ? 1 : -1
  const between = a.y + (down * rowHeight) / 2
  return [a, { x: a.x + GAP, y: a.y }, { x: a.x + GAP, y: between }, { x: b.x - GAP, y: between }, { x: b.x - GAP, y: b.y }, b]
}

export const pathOf = (pts: Pt[]) => pts.map((p, i) => `${i ? 'L' : 'M'}${p.x.toFixed(1)},${p.y.toFixed(1)}`).join(' ')

// A hold keeps a dragged bar where it was dropped
export interface Hold {
  id: string
  start: number
  end: number
  version: unknown
  at: number
}

// live keeps the holds still in force: one ends when its item is gone, its
// record changed (the move committed, or someone else's later change wins)
// or it is older than ttl.
export function live(holds: Hold[], items: Item[], now: number, ttl = HOLD_MS): Hold[] {
  const byId = new Map(items.map((i) => [i.id, i]))
  return holds.filter((h) => {
    const it = byId.get(h.id)
    return !!it && str(it.version) === str(h.version) && now - h.at < ttl
  })
}

// held gives the items with each held one where it was dropped.
export function held(items: Item[], holds: Hold[]): Item[] {
  if (!holds.length) return items
  const by = new Map(holds.map((h) => [h.id, h]))
  return items.map((it) => {
    const h = by.get(it.id)
    return h ? { ...it, start: h.start, end: h.end } : it
  })
}

// moved is what a drag reports: the new start and end as the fields had
// them (an inclusive date for a date-only end).
export function moved(it: Item, start: number, end: number): { id: string; start: string; end: string } {
  if (it.milestone && it.dateOnly) {
    const day = textOf(start - 1, true)
    return { id: it.id, start: day, end: day }
  }
  return {
    id: it.id,
    start: textOf(start, it.dateOnly),
    end: it.dateOnly ? textOf(Math.max(start, end - 1), true) : textOf(end, false),
  }
}

// todayOf reads the today prop (a date or time), else now.
export function todayOf(v: unknown, now: number): number {
  return dayOf(v)?.day ?? now / DAY_MS
}
