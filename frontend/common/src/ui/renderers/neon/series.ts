// chart.timeSeries' pure part (forge 72c-1): what the server sends made safe
// to draw, stacked, cut at its gaps and read at a time. Tested by
// series.test.ts.

export type Point = [number, number] // Unix seconds, value

export interface Line {
  key: string
  label: string
  points: Point[]
}

export interface Mark {
  at: number
  kind: string
  label: string
}

const num = (v: unknown) => (typeof v === 'number' && Number.isFinite(v) ? v : undefined)

export const maxLines = 50

export function linesOf(v: unknown): Line[] {
  if (!Array.isArray(v)) return []
  const out: Line[] = []
  for (const raw of v.slice(0, maxLines)) {
    if (!raw || typeof raw !== 'object') continue
    const r = raw as Record<string, unknown>
    const points: Point[] = []
    for (const p of Array.isArray(r.points) ? r.points : []) {
      const t = num(p?.[0])
      const y = num(p?.[1])
      if (t !== undefined && y !== undefined) points.push([t, y])
    }
    out.push({ key: String(r.key ?? out.length), label: String(r.label ?? ''), points })
  }
  return out
}

export function marksOf(v: unknown): Mark[] {
  if (!Array.isArray(v)) return []
  return v.filter((m) => m && num(m.at) !== undefined).map((m) => ({ at: m.at, kind: String(m.kind ?? ''), label: String(m.label ?? '') }))
}

// A line in pieces: where more than one figure is missing it is broken,
// never drawn across
export function pieces(points: Point[], step: number): Point[][] {
  const out: Point[][] = []
  let last = -Infinity
  for (const p of points) {
    if (p[0] - last > step * 1.5) out.push([])
    out[out.length - 1].push(p)
    last = p[0]
  }
  return out
}

// With more lines than there are colours to tell apart, the ones that matter
// come first and get them: the highest over the time shown. Those chosen
// before stay chosen while they are there, so no line changes its colour as
// figures arrive.
export function foremost(lines: Line[], n: number, chosen: string[] = []): Line[] {
  if (lines.length <= n) return lines
  const area = new Map(lines.map((l) => [l.key, l.points.reduce((a, p) => a + Math.abs(p[1]), 0)]))
  const high = [...lines].sort((a, b) => area.get(b.key)! - area.get(a.key)!)
  const keep = new Set(chosen.filter((k) => area.has(k)).slice(0, n))
  for (const l of high) if (keep.size < n) keep.add(l.key)
  return [...lines.filter((l) => keep.has(l.key)), ...high.filter((l) => !keep.has(l.key))]
}

// Lines put on top of each other: each point's value with what lies under it
export function stack(lines: Line[]): { line: Line; under: Point[] }[] {
  const sums = new Map<number, number>()
  return lines.map((line) => {
    const under: Point[] = []
    const points = line.points.map(([t, y]): Point => {
      const base = sums.get(t) ?? 0
      under.push([t, base])
      sums.set(t, base + y)
      return [t, base + y]
    })
    return { line: { ...line, points }, under }
  })
}

export function highest(lines: Line[]): number {
  let max = 0
  for (const l of lines) for (const p of l.points) if (p[1] > max) max = p[1]
  return max
}

export function lowest(lines: Line[]): number {
  let min = 0
  for (const l of lines) for (const p of l.points) if (p[1] < min) min = p[1]
  return min
}

// The value nearest a time, unless the line has a gap there
export function valueAt(points: Point[], t: number, step: number): number | undefined {
  let lo = 0
  let hi = points.length - 1
  while (lo < hi) {
    const mid = (lo + hi) >> 1
    if (points[mid][0] < t) lo = mid + 1
    else hi = mid
  }
  let best: Point | undefined
  for (const i of [lo - 1, lo]) {
    const p = points[i]
    if (p && (!best || Math.abs(p[0] - t) < Math.abs(best[0] - t))) best = p
  }
  return best && Math.abs(best[0] - t) <= step * 0.75 ? best[1] : undefined
}

// Times for the axis, round in the viewer's own zone: offset is how far
// that is from UTC, in seconds
export function timeTicks(from: number, to: number, wanted: number, offset: number): number[] {
  const span = to - from
  const steps = [60, 300, 600, 900, 1800, 3600, 7200, 10800, 14400, 21600, 43200, 86400, 2 * 86400, 5 * 86400, 7 * 86400, 14 * 86400, 30 * 86400]
  const step = steps.find((s) => span / s <= wanted) ?? steps[steps.length - 1]
  const out: number[] = []
  for (let t = Math.ceil((from + offset) / step) * step - offset; t <= to; t += step) out.push(t)
  return out
}

// How far a zone is from UTC at a time, in seconds
export function zoneOffset(at: number, zone: string): number {
  try {
    const parts = new Intl.DateTimeFormat('en-US', { timeZone: zone, hourCycle: 'h23', year: 'numeric', month: 'numeric', day: 'numeric', hour: 'numeric', minute: 'numeric', second: 'numeric' }).formatToParts(at * 1000)
    const of = (type: string) => Number(parts.find((p) => p.type === type)?.value)
    return Date.UTC(of('year'), of('month') - 1, of('day'), of('hour'), of('minute'), of('second')) / 1000 - at
  } catch {
    return 0
  }
}
