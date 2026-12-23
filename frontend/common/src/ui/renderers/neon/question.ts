// What a chart asks, picked instead of typed (forge 72c-2): a metric, how it
// is read, by what it is split and which of it is meant, as the MetricsQL it
// becomes, and that MetricsQL read back. An expression the pickers cannot
// show is written by hand and stays so. Tested by question.test.ts.

import { unitOf, type Unit } from './say.ts'

// Question is one chart's, as a page or a board keeps it
export interface Question {
  expr: string
  logs: string // a LogsQL query ending in stats, in place of expr
  legend: string
  unit: Unit
  before: '' | '1d' | '1w'
  stacked: boolean
  title: string // what it shows, in words
}

export interface Metric {
  name: string
  help: string
  kind: 'counter' | 'gauge' | 'histogram'
  unit: '' | 'seconds' | 'bytes'
  labels: string[]
  group: string
  heard: boolean
}

export type How = 'rate' | 'total' | 'sum' | 'average' | 'highest' | 'lowest' | 'slowest' | 'usual'

export interface Filter {
  label: string
  not: boolean
  values: string[]
}

export interface Pick {
  metric: string
  how: How
  by: string[]
  where: Filter[]
}

export const blank: Question = { expr: '', logs: '', legend: '', unit: 'count', before: '', stacked: false, title: '' }

const text = (v: unknown) => (typeof v === 'string' ? v : '')

// A question as it was kept or sent, made whole
export function questionOf(v: unknown): Question {
  const r = (v && typeof v === 'object' ? v : {}) as Record<string, unknown>
  return {
    expr: text(r.expr),
    logs: text(r.logs),
    legend: text(r.legend),
    unit: unitOf(r.unit),
    before: r.before === '1d' || r.before === '1w' ? r.before : '',
    stacked: r.stacked === true,
    title: text(r.title),
  }
}

export function metricsOf(v: unknown): Metric[] {
  if (!Array.isArray(v)) return []
  return v.filter((m) => m && typeof m.name === 'string').map((m) => ({
    name: m.name, help: text(m.help), kind: m.kind === 'counter' || m.kind === 'histogram' ? m.kind : 'gauge', unit: m.unit === 'seconds' || m.unit === 'bytes' ? m.unit : '',
    labels: [...(Array.isArray(m.labels) ? m.labels : []), 'machine', 'instance'], group: text(m.group), heard: m.heard !== false,
  }))
}

export const howLabel: Record<How, string> = {
  rate: 'Each second', total: 'How many', sum: 'Together', average: 'Average', highest: 'Highest', lowest: 'Lowest', slowest: 'Slowest 5%', usual: 'Usual (median)',
}

// The ways a metric can be read, the best first
export function waysOf(m: Metric): How[] {
  switch (m.kind) {
    case 'counter':
      return ['rate', 'total']
    case 'histogram':
      return ['slowest', 'usual', 'average', 'rate']
    default:
      return m.unit === 'seconds' ? ['highest', 'average', 'lowest', 'sum'] : ['sum', 'average', 'highest', 'lowest']
  }
}

export function howName(m: Metric, how: How): string {
  if (m.kind === 'counter' && m.unit === 'seconds') return how === 'rate' ? 'Share of the time' : 'Time'
  if (m.kind === 'counter' && m.unit === 'bytes' && how === 'total') return 'How much'
  if (m.kind === 'histogram' && how === 'rate') return 'How many each second'
  return howLabel[how]
}

// How the figures are written
export function unitFor(m: Metric, how: How): Unit {
  if (m.kind === 'histogram' && how === 'rate') return 'rate'
  if (m.kind === 'counter' && how === 'rate') return m.unit === 'bytes' ? 'bytesRate' : m.unit === 'seconds' ? 'share' : 'rate'
  return m.unit || 'count'
}

const plain = (v: string) => v.replace(/[\\^$.*+?()[\]{}|]/g, '\\$&')

function matcher(where: Filter[]): string {
  const terms = where.filter((f) => f.values.length > 0).map((f) =>
    f.values.length === 1 ? `${f.label}${f.not ? '!=' : '='}${JSON.stringify(f.values[0])}` : `${f.label}${f.not ? '!~' : '=~'}${JSON.stringify(f.values.map(plain).join('|'))}`)
  return terms.length ? `{${terms.join(', ')}}` : ''
}

const SUMS: Partial<Record<How, string>> = { sum: 'sum', average: 'avg', highest: 'max', lowest: 'min' }

export function exprOf(p: Pick, m: Metric): string {
  const w = matcher(p.where)
  const by = p.by.length ? ` by (${p.by.join(', ')})` : ''
  if (m.kind === 'counter') return `sum(${p.how === 'total' ? 'increase' : 'rate'}(${m.name}${w}[$every]))${by}`
  if (m.kind === 'gauge') return `${SUMS[p.how] ?? 'sum'}(${m.name}${w})${by}`
  switch (p.how) {
    case 'rate':
      return `sum(rate(${m.name}_count${w}[$every]))${by}`
    case 'average':
      return `sum(rate(${m.name}_sum${w}[$every]))${by} / sum(rate(${m.name}_count${w}[$every]))${by}`
    default:
      return `histogram_quantile(${p.how === 'usual' ? '0.5' : '0.95'}, sum(increase(${m.name}_bucket${w}[$every])) by (${[...p.by, 'vmrange'].join(', ')}))`
  }
}

// What a new pick asks, keeping what the reader chose about the chart itself
export function ask(p: Pick, m: Metric, was: Question): Question {
  return { ...was, logs: '', expr: exprOf(p, m), legend: p.by.map((l) => `{${l}}`).join(' '), unit: unitFor(m, p.how) }
}

export function firstPick(m: Metric): Pick {
  return { metric: m.name, how: waysOf(m)[0], by: [], where: [] }
}

const NAME = '(axiom_[a-z0-9_]+)'
const WHERE = '(\\{(?:[^{}"]|"(?:[^"\\\\]|\\\\.)*")*\\})?'
const BY = '(?: ?by ?\\(([^()]*)\\))?'
const shapes: { re: RegExp; how: (m: RegExpMatchArray) => How; suffix: string; at: [number, number, number] }[] = [
  { re: new RegExp(`^sum\\((rate|increase)\\(${NAME}${WHERE}\\[\\$every\\]\\)\\)${BY}$`), how: (m) => (m[1] === 'rate' ? 'rate' : 'total'), suffix: '', at: [2, 3, 4] },
  { re: new RegExp(`^sum\\((rate)\\(${NAME}_count${WHERE}\\[\\$every\\]\\)\\)${BY}$`), how: () => 'rate', suffix: '_count', at: [2, 3, 4] },
  { re: new RegExp(`^(sum|avg|max|min)\\(${NAME}${WHERE}\\)${BY}$`), how: (m) => ({ sum: 'sum', avg: 'average', max: 'highest', min: 'lowest' })[m[1]] as How, suffix: '', at: [2, 3, 4] },
  { re: new RegExp(`^histogram_quantile\\((0\\.5|0\\.95), ?sum\\(increase\\(${NAME}_bucket${WHERE}\\[\\$every\\]\\)\\)${BY}\\)$`), how: (m) => (m[1] === '0.5' ? 'usual' : 'slowest'), suffix: '_bucket', at: [2, 3, 4] },
  { re: new RegExp(`^sum\\((rate)\\(${NAME}_sum${WHERE}\\[\\$every\\]\\)\\)${BY} / .+$`), how: () => 'average', suffix: '_sum', at: [2, 3, 4] },
]

function filtersOf(s: string | undefined): Filter[] | undefined {
  if (!s) return []
  const out: Filter[] = []
  let rest = s.slice(1, -1).trim()
  while (rest) {
    const m = rest.match(/^([A-Za-z_][A-Za-z0-9_]*) ?(=~|!~|!=|=) ?("(?:[^"\\]|\\.)*") ?(?:, ?|$)/)
    if (!m) return undefined
    let v: string
    try {
      v = JSON.parse(m[3]) as string
    } catch {
      return undefined
    }
    // Two or more values are a pattern of escaped ones
    const values = m[2].endsWith('~') ? v.split(/(?<!\\)\|/).map((x) => x.replace(/\\(.)/g, '$1')) : [v]
    out.push({ label: m[1], not: m[2].startsWith('!'), values })
    rest = rest.slice(m[0].length)
  }
  return out
}

const same = (s: string) => s.replace(/("(?:[^"\\]|\\.)*")|\s+/g, (_, q: string | undefined) => q ?? '')

// The pick an expression stands for, undefined for one the pickers cannot
// show. What is read is written again and compared, so nothing is dropped
// unseen.
export function pickOf(expr: string, metrics: Metric[]): Pick | undefined {
  const line = expr.trim().replace(/("(?:[^"\\]|\\.)*")|\s+/g, (_, q: string | undefined) => q ?? ' ')
  for (const shape of shapes) {
    const m = line.match(shape.re)
    if (!m) continue
    const metric = metrics.find((x) => x.name === m[shape.at[0]])
    const where = filtersOf(m[shape.at[1]])
    if (!metric || !where) continue
    const by = (m[shape.at[2]] ?? '').split(',').map((s) => s.trim()).filter((s) => s && !(shape.suffix === '_bucket' && s === 'vmrange'))
    const p: Pick = { metric: metric.name, how: shape.how(m), by, where }
    if (waysOf(metric).includes(p.how) && same(exprOf(p, metric)) === same(line)) return p
  }
  return undefined
}

// The metric's sentence without its end, for a name
export const says = (m: Metric) => m.help.replace(/\.$/, '')

// A title for a chart: what it says, how it is read and by what
export function titleOf(q: Question, metrics: Metric[]): string {
  if (q.logs) return 'Logs'
  const p = pickOf(q.expr, metrics)
  const m = p && metrics.find((x) => x.name === p.metric)
  if (!p || !m) return q.expr ? 'Figures' : ''
  const [what] = says(m).split(/, by |: |, which |\. | \(/)
  return `${what}, ${howName(m, p.how).toLowerCase()}${p.by.length ? ` by ${p.by.join(' and ')}` : ''}`
}
