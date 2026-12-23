// chart.timeSeries (forge 72c-1): figures over time, drawn on a canvas so
// that fifty lines of a thousand figures cost nothing. A page's charts share
// one crosshair, a drag chooses a stretch of time to look into, and the same
// figures can be read as a table.

import { useCallback, useEffect, useMemo, useRef, useState, type KeyboardEvent, type PointerEvent } from 'react'
import { Box, ButtonBase, alpha, useTheme } from '@mui/material'
import type { RendererProps } from '../../points.ts'
import { useViewerZone } from '../../../time/zone.ts'
import { useCompact } from '../../compact.ts'
import { follow, point } from './crosshair.ts'
import { lineColor, lineColors, lookOf } from './look.ts'
import { axis, say, sayTick, unitOf } from './say.ts'
import { foremost, highest, linesOf, lowest, marksOf, pieces, stack, timeTicks, valueAt, zoneOffset, type Line } from './series.ts'
import { useBox } from './useBox.ts'

const TOP = 12
const BOTTOM = 22
const COLOURS = lineColors('dark').length
const SHOWN = 8 // lines named under a chart and in its tooltip

const num = (v: unknown) => (typeof v === 'number' && Number.isFinite(v) ? v : undefined)

export default function TimeSeries(p: RendererProps) {
  return <TimeChart props={p.props} page={p.session.id || 'page'} onZoom={p.handles('zoom') ? (from, to) => p.emit('zoom', { from, to, range: `${from}-${to}` }) : undefined} />
}

export interface TimeChartProps {
  props: Record<string, unknown> // chart.timeSeries's
  page: string // whose charts share a crosshair
  onZoom?(from: number, to: number): void // Unix seconds
}

// The same chart outside a server-driven page, such as the Log Explorer's
export function TimeChart(p: TimeChartProps) {
  const theme = useTheme()
  const mode = theme.palette.mode
  const look = lookOf(mode)
  const zone = useViewerZone()
  const compact = useCompact()
  const { ref, size, seen } = useBox<HTMLDivElement>()
  const plot = useRef<HTMLCanvasElement>(null)
  const over = useRef<HTMLCanvasElement>(null)
  const [table, setTable] = useState(false)
  const [alone, setAlone] = useState<string | null>(null) // the line shown by itself
  const [bright, setBright] = useState<string | null>(null) // the one pointed at in the legend
  const [at, setAt] = useState<number | null>(null)
  const [drag, setDrag] = useState<[number, number] | null>(null)

  const unit = unitOf(p.props.unit)
  const height = num(p.props.height) ?? 200
  const step = num(p.props.step) ?? 60
  const from = num(p.props.from) ?? 0
  const to = num(p.props.to) ?? 0
  const limit = num(p.props.limit)
  const stacked = p.props.stacked === true
  const page = p.page
  const front = useRef<string[]>([])
  const all = useMemo(() => foremost(linesOf(p.props.series), COLOURS, front.current), [p.props.series])
  useEffect(() => {
    front.current = all.length > COLOURS ? all.slice(0, COLOURS).map((l) => l.key) : []
  }, [all])
  const before = useMemo(() => linesOf(p.props.before), [p.props.before])
  const marks = useMemo(() => marksOf(p.props.marks), [p.props.marks])
  const lines = useMemo(() => (alone && all.some((l) => l.key === alone) ? all.filter((l) => l.key === alone) : all), [all, alone])
  const drawn = useMemo(() => (stacked ? stack(lines) : lines.map((line) => ({ line, under: undefined }))), [lines, stacked])
  // The same lines a day or a week earlier, drawn thin and dashed; never of
  // stacked ones, which would not lie where they belong
  const old = useMemo(() => (stacked ? [] : before.filter((b) => lines.some((l) => l.key === b.key))), [before, lines, stacked])
  const problem = p.props.problem as { message?: string; position?: number } | string | undefined
  const say1 = typeof problem === 'string' ? problem : problem?.message ? `${problem.message}${num(problem.position) !== undefined ? ` (at character ${problem.position! + 1})` : ''}` : ''
  const away = p.props.away ? String(p.props.away) : ''
  const empty = away || say1 || (from > 0 && !all.some((l) => l.points.length) ? String(p.props.empty ?? 'No figures for this time') : '')

  const scale = useMemo(() => {
    const top = Math.max(highest(drawn.map((d) => d.line)), highest(old), num(p.props.max) ?? 0)
    // A limit is shown when the figures come near it, not when it would
    // press them flat
    const need = limit !== undefined && top > 0 && limit <= top * 2.2 ? Math.max(top, limit * 1.06) : top
    const wish = num(p.props.max) && need <= num(p.props.max)! ? num(p.props.max)! : need
    // Below nothing, such as a clock that is behind
    const low = Math.min(lowest(drawn.map((d) => d.line)), lowest(old))
    const ticks = axis(low, wish, unit, height < 140 ? 2 : 4)
    return { ticks, min: ticks[0], max: ticks[ticks.length - 1], labels: ticks.map((t) => sayTick(t, unit, ticks[1] - ticks[0])) }
  }, [drawn, old, limit, p.props.max, unit, height])
  const left = Math.max(...scale.labels.map((l) => l.length)) * 6.3 + 12
  const right = 10
  const wide = Math.max(1, size.w - left - right)
  const tall = height - TOP - BOTTOM
  const x = useCallback((t: number) => left + ((t - from) / Math.max(1, to - from)) * wide, [left, from, to, wide])
  const y = useCallback((v: number) => TOP + tall - ((v - scale.min) / Math.max(1e-12, scale.max - scale.min)) * tall, [scale.min, scale.max, tall])
  const color = useCallback((key: string) => lineColor(mode, all.findIndex((l) => l.key === key)), [all, mode])

  // The figures: drawn again only when they, the size or the theme change
  useEffect(() => {
    const c = plot.current
    const ctx = c?.getContext('2d')
    if (!c || !ctx || !seen || to <= from) return
    const dpr = Math.min(window.devicePixelRatio || 1, 3)
    c.width = Math.round(size.w * dpr)
    c.height = Math.round(height * dpr)
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
    ctx.clearRect(0, 0, size.w, height)
    const ink = theme.palette.text.secondary
    ctx.font = `11px ${theme.typography.fontFamily}`
    ctx.fillStyle = ink
    ctx.textBaseline = 'middle'
    ctx.textAlign = 'right'
    ctx.lineWidth = 1
    scale.ticks.forEach((t, i) => {
      const v = Math.round(y(t)) + 0.5
      ctx.fillText(scale.labels[i], left - 8, v)
      ctx.strokeStyle = alpha(look.frame, t === 0 ? 0.45 : look.glow ? 0.13 : 0.16)
      ctx.beginPath()
      ctx.moveTo(left, v)
      ctx.lineTo(size.w - right, v)
      ctx.stroke()
    })
    ctx.textBaseline = 'alphabetic'
    ctx.textAlign = 'center'
    const offset = zoneOffset(from, zone)
    const times = timeTicks(from, to, Math.max(2, Math.floor(wide / 84)), offset)
    const days = times.length > 1 && times[1] - times[0] >= 86400
    const clock = new Intl.DateTimeFormat(undefined, days || to - from > 2 * 86400 ? { timeZone: zone, day: 'numeric', month: 'short', ...(days ? {} : { hour: 'numeric' }) } : { timeZone: zone, hour: 'numeric', minute: '2-digit' })
    let free = left - 20
    for (const t of times) {
      const label = clock.format(t * 1000)
      const w = ctx.measureText(label).width
      const px = Math.max(left + w / 2 - 4, Math.min(size.w - w / 2 - 1, x(t)))
      ctx.strokeStyle = alpha(look.frame, look.glow ? 0.07 : 0.09)
      ctx.beginPath()
      ctx.moveTo(Math.round(x(t)) + 0.5, TOP)
      ctx.lineTo(Math.round(x(t)) + 0.5, TOP + tall)
      ctx.stroke()
      if (px - w / 2 < free + 8) continue
      ctx.fillText(label, px, height - 6)
      free = px + w / 2
    }
    if (limit !== undefined && limit < scale.max) {
      const v = y(limit)
      const band = ctx.createLinearGradient(0, TOP, 0, v)
      band.addColorStop(0, alpha(look.attention, 0.16))
      band.addColorStop(1, alpha(look.attention, 0.03))
      ctx.fillStyle = band
      ctx.fillRect(left, TOP, wide, v - TOP)
      ctx.strokeStyle = alpha(look.attention, 0.8)
      ctx.setLineDash([5, 4])
      ctx.beginPath()
      ctx.moveTo(left, v)
      ctx.lineTo(size.w - right, v)
      ctx.stroke()
      ctx.setLineDash([])
    }
    for (const m of marks) {
      if (m.at < from || m.at > to) continue
      const px = Math.round(x(m.at)) + 0.5
      ctx.strokeStyle = alpha(theme.palette.text.primary, 0.4)
      ctx.setLineDash([2, 3])
      ctx.beginPath()
      ctx.moveTo(px, TOP)
      ctx.lineTo(px, TOP + tall)
      ctx.stroke()
      ctx.setLineDash([])
      ctx.fillStyle = theme.palette.text.primary
      ctx.beginPath()
      ctx.moveTo(px - 4, TOP - 7)
      ctx.lineTo(px + 4, TOP - 7)
      ctx.lineTo(px, TOP - 1)
      ctx.fill()
    }
    ctx.lineJoin = 'round'
    ctx.lineCap = 'round'
    const order = bright ? [...drawn].sort((a, b) => Number(a.line.key === bright) - Number(b.line.key === bright)) : drawn
    const fill = stacked || drawn.length <= 3
    if (stacked) for (const d of drawn) area(ctx, d.line, d.under, color(d.line.key), bright && d.line.key !== bright ? 0.12 : 0.42, 0.24)
    ctx.setLineDash([3, 4])
    ctx.lineWidth = 1.25
    for (const line of old) {
      ctx.strokeStyle = color(line.key)
      ctx.globalAlpha = bright !== null && line.key !== bright ? 0.15 : 0.6
      for (const part of pieces(line.points, step)) {
        ctx.beginPath()
        part.forEach((q, i) => (i ? ctx.lineTo(x(q[0]), y(q[1])) : ctx.moveTo(x(q[0]), y(q[1]))))
        ctx.stroke()
      }
    }
    ctx.setLineDash([])
    ctx.globalAlpha = 1
    for (const { line, under } of order) {
      const c = color(line.key)
      const dim = bright !== null && line.key !== bright
      if (fill && !stacked && !dim) area(ctx, line, under, c, look.glow ? 0.3 : 0.18, 0)
      const quiet = drawn.length > 7 && line.key !== bright
      ctx.strokeStyle = c
      for (const part of pieces(line.points, step)) {
        ctx.beginPath()
        part.forEach((q, i) => (i ? ctx.lineTo(x(q[0]), y(q[1])) : ctx.moveTo(x(q[0]), y(q[1]))))
        if (part.length === 1) ctx.arc(x(part[0][0]), y(part[0][1]), 1.25, 0, Math.PI * 2) // one figure alone is still seen
        if (look.glow && !dim && !quiet) {
          ctx.globalAlpha = 0.1
          ctx.lineWidth = 8
          ctx.stroke()
          ctx.globalAlpha = 0.2
          ctx.lineWidth = 4
          ctx.stroke()
        }
        ctx.globalAlpha = dim ? 0.2 : quiet ? 0.7 : 1
        ctx.lineWidth = quiet || dim ? 1 : 1.75
        ctx.stroke()
        ctx.globalAlpha = 1
      }
      // The newest figure, bright
      const last = line.points[line.points.length - 1]
      if (last && to - last[0] <= step * 2 && drawn.length <= 7 && !dim) dot(ctx, x(last[0]), y(last[1]), c, look.glow > 0, theme.palette.background.default)
    }

    function area(g: CanvasRenderingContext2D, line: Line, under: Line['points'] | undefined, c: string, high: number, low: number) {
      const shade = g.createLinearGradient(0, y(highest([line])), 0, TOP + tall)
      shade.addColorStop(0, alpha(c, high))
      shade.addColorStop(1, alpha(c, low))
      g.fillStyle = shade
      let i = 0
      for (const part of pieces(line.points, step)) {
        g.beginPath()
        part.forEach((q, n) => (n ? g.lineTo(x(q[0]), y(q[1])) : g.moveTo(x(q[0]), y(q[1]))))
        if (under) for (let n = part.length - 1; n >= 0; n--) g.lineTo(x(under[i + n][0]), y(under[i + n][1]))
        else {
          g.lineTo(x(part[part.length - 1][0]), TOP + tall)
          g.lineTo(x(part[0][0]), TOP + tall)
        }
        g.fill()
        i += part.length
      }
    }
  }, [seen, size.w, height, from, to, step, drawn, old, scale, marks, limit, bright, color, look, theme, zone, stacked, left, wide, tall, x, y])

  // The crosshair, on a layer of its own
  useEffect(() => follow(page, setAt), [page])
  useEffect(() => {
    const c = over.current
    const ctx = c?.getContext('2d')
    if (!c || !ctx || !seen) return
    const dpr = Math.min(window.devicePixelRatio || 1, 3)
    c.width = Math.round(size.w * dpr)
    c.height = Math.round(height * dpr)
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
    if (drag) {
      const [a, b] = [Math.min(...drag), Math.max(...drag)]
      ctx.fillStyle = alpha(look.frame, 0.16)
      ctx.fillRect(x(a), TOP, x(b) - x(a), tall)
      ctx.strokeStyle = look.frame
      ctx.strokeRect(Math.round(x(a)) + 0.5, TOP + 0.5, x(b) - x(a), tall - 1)
    }
    if (at === null || at < from || at > to || empty) return
    const px = Math.round(x(at)) + 0.5
    if (look.glow) {
      ctx.strokeStyle = alpha(look.frame, 0.16)
      ctx.lineWidth = 7
      line()
    }
    ctx.strokeStyle = alpha(look.frame, 0.9)
    ctx.lineWidth = 1
    line()
    if (drawn.length <= 7) {
      for (const d of drawn) {
        const v = valueAt(d.line.points, at, step)
        if (v !== undefined) dot(ctx, px, y(v), color(d.line.key), look.glow > 0, theme.palette.background.default)
      }
    }
    function line() {
      ctx!.beginPath()
      ctx!.moveTo(px, TOP)
      ctx!.lineTo(px, TOP + tall)
      ctx!.stroke()
    }
  }, [at, drag, seen, size.w, height, from, to, x, y, drawn, color, look, step, tall, empty, theme])

  const timeAt = (e: PointerEvent) => {
    const box = e.currentTarget.getBoundingClientRect()
    const t = from + ((e.clientX - box.left - left) / wide) * (to - from)
    const near = from + Math.round((t - from) / step) * step
    return Math.max(from, Math.min(to, near))
  }
  const zooms = p.onZoom !== undefined
  const mine = useRef(false) // whether the pointer is in this chart, which then shows the figures
  const [pointed, setPointed] = useState(false)
  const leave = () => {
    mine.current = false
    setPointed(false)
    setDrag(null)
    point(page, null)
  }
  const keys = (e: KeyboardEvent) => {
    if (e.key === 'Escape') return leave()
    const by = e.key === 'ArrowLeft' ? -1 : e.key === 'ArrowRight' ? 1 : 0
    if (!by || !to) return
    e.preventDefault()
    setPointed(true)
    point(page, Math.max(from, Math.min(to, (at ?? to) + by * step * (e.shiftKey ? 10 : 1))))
  }

  const latest = (l: Line) => (l.points.length && to - l.points[l.points.length - 1][0] <= step * 2 ? l.points[l.points.length - 1][1] : undefined)
  const legend = p.props.legend !== false && all.length > 1
  const label = `${p.props.label ? String(p.props.label) : 'Figures over time'}${empty ? `: ${empty}` : ''}`
  const when = (t: number) => new Intl.DateTimeFormat(undefined, { timeZone: zone, weekday: 'short', hour: 'numeric', minute: '2-digit', ...(to - from <= 3600 ? { second: '2-digit' } : {}), ...(to - from > 6 * 86400 ? { day: 'numeric', month: 'short' } : {}) }).format(t * 1000)
  const earlier = (key: string, t: number) => {
    const b = old.find((o) => o.key === key)
    return b && valueAt(b.points, t, step)
  }
  const ago = String(p.props.beforeLabel ?? 'before')
  const read = at === null ? [] : lines.map((l) => ({ l, v: valueAt(l.points, at, step), was: earlier(l.key, at) })).filter((r): r is { l: Line; v: number; was: number | undefined } => r.v !== undefined).sort((a, b) => b.v - a.v)
  const mark = at === null ? undefined : marks.find((m) => Math.abs(x(m.at) - x(at)) < 6)
  const flip = at !== null && x(at) > size.w * 0.55

  return (
    <Box sx={{ minWidth: 0, width: '100%', ...(p.props.sx as object) }}>
      <Box ref={ref} tabIndex={empty ? undefined : 0} role="img" aria-label={label} onKeyDown={keys} onBlur={() => pointed && !mine.current && leave()}
        onPointerMove={(e) => {
          if (empty) return
          mine.current = true
          setPointed(true)
          const t = timeAt(e)
          if (drag) setDrag([drag[0], t])
          point(page, t)
        }}
        onPointerLeave={() => !drag && leave()}
        onPointerDown={(e) => {
          if (!zooms || empty || e.pointerType !== 'mouse' || e.button !== 0) return
          e.currentTarget.setPointerCapture(e.pointerId)
          setDrag([timeAt(e), timeAt(e)])
        }}
        onPointerUp={() => {
          if (!drag) return
          const [a, b] = [Math.min(...drag), Math.max(...drag)]
          setDrag(null)
          if (b - a >= Math.max(step * 2, 120)) p.onZoom?.(a, b)
        }}
        sx={{ position: 'relative', height, touchAction: 'pan-y', cursor: zooms && !empty ? 'crosshair' : undefined, borderRadius: 0.5, '&:focus-visible': { outline: `1px solid ${look.frame}`, outlineOffset: 2 } }}>
        {!empty && <canvas ref={plot} aria-hidden style={{ position: 'absolute', inset: 0, width: size.w, height }} />}
        {!empty && <canvas ref={over} aria-hidden style={{ position: 'absolute', inset: 0, width: size.w, height }} />}
        {empty && (
          <Box sx={{ position: 'absolute', inset: 0, display: 'flex', alignItems: 'center', justifyContent: 'center', textAlign: 'center', px: 2, fontSize: 13, color: say1 && !away ? look.attention : 'text.secondary', border: `1px dashed ${alpha(look.quiet, 0.35)}` }}>{empty}</Box>
        )}
        {pointed && at !== null && !drag && (read.length > 0 || mark) && (
          <Box sx={{ position: 'absolute', zIndex: 2, top: 4, left: flip ? undefined : x(at) + 12, right: flip ? size.w - x(at) + 12 : undefined, maxWidth: 300, pointerEvents: 'none', bgcolor: alpha(theme.palette.background.paper, 0.94), border: `1px solid ${alpha(look.frame, 0.6)}`, px: 1.25, py: 0.75, fontSize: 12, fontVariantNumeric: 'tabular-nums' }}>
            <Box sx={{ color: 'text.secondary', mb: 0.25, whiteSpace: 'nowrap' }}>{when(at)}</Box>
            {mark && <Box sx={{ mb: 0.25 }}>{mark.label}</Box>}
            {read.slice(0, SHOWN).map(({ l, v, was }) => (
              <Box key={l.key} sx={{ display: 'flex', alignItems: 'center', gap: 0.75, lineHeight: 1.6 }}>
                <Swatch color={color(l.key)} />
                {l.label && <Box sx={{ flex: 1, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap', color: 'text.secondary' }}>{l.label}</Box>}
                <Box sx={{ fontWeight: 600, whiteSpace: 'nowrap', ml: l.label ? 1 : 0 }}>{say(v, unit)}</Box>
                {was !== undefined && <Box sx={{ color: 'text.secondary', whiteSpace: 'nowrap' }}>{say(was, unit)} {ago}</Box>}
              </Box>
            ))}
            {read.length > SHOWN && <Box sx={{ color: 'text.secondary' }}>and {read.length - SHOWN} more</Box>}
          </Box>
        )}
      </Box>
      {!empty && (legend || p.props.table !== false) && (
        <Box sx={{ display: 'flex', alignItems: 'flex-start', gap: 1, mt: 0.5 }}>
          <Box sx={{ flex: 1, minWidth: 0, display: 'flex', flexWrap: 'wrap', columnGap: 1.5 }}>
            {old.length > 0 && <Box sx={{ fontSize: 12, color: 'text.secondary', lineHeight: '22px', display: 'flex', alignItems: 'center', gap: 0.75 }}><Box component="span" sx={{ width: 16, borderTop: '1px dashed', borderColor: 'text.secondary' }} />{ago}</Box>}
            {legend && all.slice(0, SHOWN).map((l) => {
              const v = latest(l)
              return (
                <ButtonBase key={l.key} aria-pressed={alone === l.key} aria-label={`${l.label}${v === undefined ? '' : `, now ${say(v, unit)}`}. Show alone`} onClick={() => setAlone(alone === l.key ? null : l.key)} onMouseEnter={() => setBright(l.key)} onMouseLeave={() => setBright(null)}
                  sx={{ fontSize: 12, gap: 0.75, minHeight: compact ? 44 : 22, maxWidth: '100%', opacity: alone && alone !== l.key ? 0.45 : 1, color: 'text.secondary', '&:hover, &:focus-visible': { color: 'text.primary' } }}>
                  <Swatch color={color(l.key)} />
                  <Box component="span" sx={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>{l.label}</Box>
                  {v !== undefined && <Box component="span" sx={{ color: 'text.primary', fontWeight: 600, fontVariantNumeric: 'tabular-nums' }}>{say(v, unit)}</Box>}
                </ButtonBase>
              )
            })}
            {legend && all.length > SHOWN && <Box sx={{ fontSize: 12, color: 'text.secondary', lineHeight: '22px' }}>and {all.length - SHOWN} more</Box>}
          </Box>
          {p.props.table !== false && (
            <ButtonBase onClick={() => setTable(!table)} aria-expanded={table} sx={{ fontSize: 12, minHeight: compact ? 44 : 22, color: 'text.secondary', '&:hover, &:focus-visible': { color: look.frame } }}>{table ? 'Hide table' : 'Table'}</ButtonBase>
          )}
        </Box>
      )}
      {table && !empty && <Figures lines={all} old={old} ago={ago} say={(v) => say(v, unit)} latest={latest} />}
    </Box>
  )
}

const average = (points: Line['points'] | undefined, say: (v: number) => string) => (points?.length ? say(points.reduce((a, q) => a + q[1], 0) / points.length) : '–')

function Swatch({ color }: { color: string }) {
  return <Box component="span" sx={{ width: 10, height: 3, flex: 'none', bgcolor: color }} />
}

function dot(ctx: CanvasRenderingContext2D, x: number, y: number, color: string, glow: boolean, ground: string) {
  const ring = (r: number, c: string, a: number) => {
    ctx.globalAlpha = a
    ctx.fillStyle = c
    ctx.beginPath()
    ctx.arc(x, y, r, 0, Math.PI * 2)
    ctx.fill()
  }
  if (glow) ring(9, color, 0.22)
  ring(4.5, ground, 1)
  ring(3.25, color, 1)
  if (glow) ring(1.4, '#ffffff', 0.9)
  ctx.globalAlpha = 1
}

function Figures({ lines, old, ago, say, latest }: { lines: Line[]; old: Line[]; ago: string; say: (v: number) => string; latest: (l: Line) => number | undefined }) {
  return (
    <Box sx={{ maxHeight: 260, overflow: 'auto', mt: 0.5 }}>
      <Box component="table" sx={{ width: '100%', borderCollapse: 'collapse', fontSize: 12.5, fontVariantNumeric: 'tabular-nums', '& th, & td': { textAlign: 'right', py: 0.4, px: 1, borderBottom: 1, borderColor: 'divider' }, '& th:first-of-type, & td:first-of-type': { textAlign: 'left', pl: 0 }, '& th': { color: 'text.secondary', fontWeight: 500 } }}>
        <thead><tr><th>Line</th><th>Now</th><th>Lowest</th><th>Average</th><th>Highest</th>{old.length > 0 && <th>Average {ago}</th>}</tr></thead>
        <tbody>
          {lines.map((l) => {
            const v = l.points.map((q) => q[1])
            const now = latest(l)
            return (
              <tr key={l.key}>
                <td>{l.label || 'Figures'}</td>
                <td>{now === undefined ? '–' : say(now)}</td>
                <td>{v.length ? say(Math.min(...v)) : '–'}</td>
                <td>{v.length ? say(v.reduce((a, b) => a + b, 0) / v.length) : '–'}</td>
                <td>{v.length ? say(Math.max(...v)) : '–'}</td>
                {old.length > 0 && <td>{average(old.find((o) => o.key === l.key)?.points, say)}</td>}
              </tr>
            )
          })}
        </tbody>
      </Box>
    </Box>
  )
}
