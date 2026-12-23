// A request as the monitoring.trace query gives it, and what of it is drawn
// (forge 72e-1). Pure, tested by view.test.ts.

export interface TraceRow {
  id: string
  depth: number
  kind: string
  name: string
  outcome?: string // a step's
  level?: string // a log record's
  where: string
  offset: number // ms after the request began
  took: number
  span: number
  own: number // what no step under it accounts for
  count?: number
  main?: boolean // what the request waited for
  later?: boolean // nobody waited for it
}

export interface Trace {
  trace: string
  away: string
  at: number // Unix ms
  took: number
  all: number
  until: number // when its answer was there, after at
  name: string
  most: string
  count: number
  left: number
  rows: TraceRow[]
}

const kinds: Record<string, string> = {
  request: 'Request',
  service: 'Service',
  command: 'Command',
  query: 'Query',
  call: 'Call',
  page: 'Page',
  event: 'Page event',
  fold: 'Projection',
  follower: 'Follow-up',
  job: 'Job',
  wait: 'Waited for',
  decide: 'Decided',
  commit: 'Committed',
  draw: 'Drew',
  database: 'Database',
  blueprint: 'Blueprint',
  node: 'Node',
  model: 'AI model',
  search: 'Search',
  tool: 'Tool',
  connector: 'Connector',
  'service.call': 'Asked service',
  log: 'Log',
}

export const kindWord = (kind: string): string => kinds[kind] ?? kind

// What the server could not do, drawn in red. What it refused, or decided
// again, is only said.
export const isProblem = (row: TraceRow): boolean => (row.kind === 'log' ? row.level === 'error' : ['failed', '5xx', 'timeout', 'error'].includes(row.outcome ?? ''))

// How a step ended, when that is worth a word
export const endedAs = (row: TraceRow): string => (!row.outcome || row.outcome === 'ok' ? '' : row.outcome === '5xx' ? 'failed' : row.outcome === '4xx' ? 'refused' : row.outcome)

export interface Shown {
  logs: boolean
  later: boolean
  closed: ReadonlySet<string>
}

export interface ShownRow extends TraceRow {
  under: boolean // whether it has rows of its own to open and close
}

// The rows to draw: without what is under a closed one, without log records
// or what nobody waited for unless wanted
export function rowsOf(rows: TraceRow[], shown: Shown): ShownRow[] {
  const out: ShownRow[] = []
  let hidden = Infinity // rows deeper than this are left out
  const wanted = (r: TraceRow) => shown.logs || r.kind !== 'log'
  for (let i = 0; i < rows.length; i++) {
    const row = rows[i]
    if (row.depth > hidden) continue
    hidden = Infinity
    if (!wanted(row)) continue
    if (row.later && !shown.later) {
      hidden = row.depth
      continue
    }
    let under = false
    for (let k = i + 1; k < rows.length && rows[k].depth > row.depth && !under; k++) {
      under = rows[k].depth === row.depth + 1 && wanted(rows[k]) && (shown.later || !rows[k].later)
    }
    if (under && shown.closed.has(row.id)) hidden = row.depth
    out.push({ ...row, under })
  }
  return out
}

// How long the drawn time is, in ms: until the last of what is shown ended
export function lengthOf(trace: Trace, later: boolean): number {
  return Math.max(later ? trace.all : trace.until, 0.1)
}

export interface Bar {
  left: number // of the width, 0 to 1
  width: number
}

export function barOf(row: TraceRow, length: number): Bar {
  const left = Math.min(1, Math.max(0, row.offset / length))
  return { left, width: Math.max(0, Math.min(1, (row.offset + row.span) / length) - left) }
}

// The time axis: about five round steps, in ms
export function stepsOf(length: number, wanted = 5): number[] {
  const raw = length / wanted
  const power = 10 ** Math.floor(Math.log10(raw))
  const step = ([1, 2, 5, 10].find((m) => m * power >= raw * 0.999) ?? 10) * power
  const out: number[] = []
  for (let i = 0; i * step <= length * 1.0001; i++) out.push(Number((i * step).toPrecision(12)))
  return out
}

// A length of time, to three digits: 0.42 ms, 38 ms, 1.24 s
export function sayMs(ms: number): string {
  if (ms <= 0) return '0 ms'
  if (ms < 0.01) return '<0.01 ms'
  if (ms < 999.5) return `${Number(ms.toPrecision(ms >= 100 ? 3 : 2))} ms`
  const s = ms / 1000
  if (s < 119.5) return `${Number(s.toPrecision(3))} s`
  return `${Math.floor(s / 60)} min ${Math.round(s % 60)} s`
}
