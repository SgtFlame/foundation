// mui.timeline (forge 47a): records as bars on a time scale, in lanes,
// with finish-to-start arrows, milestones, a today line and zoom from
// days to quarters. Where things go is timelineLogic.ts (pure, tested);
// this draws it. Rows are windowed (@tanstack/react-virtual) and placed
// by inline style; arrows are one SVG over the rows in view. Drags are
// reported, never applied: a dropped bar is held where it fell until its
// record changes or 5 s pass, as mui.kanban does.

import { useEffect, useMemo, useRef, useState, type KeyboardEvent, type PointerEvent as ReactPointerEvent } from 'react'
import { Box, IconButton, ToggleButton, ToggleButtonGroup, Tooltip, Typography, alpha, useTheme, type Theme } from '@mui/material'
import ExpandMoreIcon from '@mui/icons-material/ExpandMore'
import ChevronRightIcon from '@mui/icons-material/ChevronRight'
import TodayIcon from '@mui/icons-material/Today'
import { useVirtualizer } from '@tanstack/react-virtual'
import type { RendererProps } from '../../../points.ts'
import { useCompact } from '../../../compact.ts'
import {
  HOLD_MS,
  ZOOMS,
  dayAt,
  dayOf,
  held,
  isWorking,
  itemOf,
  itemsFrom,
  lanesOf,
  linksFrom,
  live,
  moved,
  pathOf,
  recordRange,
  route,
  rowsFor,
  snap,
  span,
  ticks,
  todayOf,
  windowRows,
  xOf,
  zoomOf,
  type Hold,
  type Item,
  type Zoom,
} from './timelineLogic.ts'

const str = (v: unknown) => (v === undefined || v === null ? '' : String(v))
const ROW = 36
const HEAD = 40
const BAR = 22
const EDGE = 8 // the pixels at a bar's end that resize it
const SLOP = 4

// fits tells whether a label fits inside a bar (about 7 px a letter)
const fits = (label: string, w: number) => label.length * 7 + 12 <= w

type Mode = 'move' | 'resize' | 'link'

interface Drag {
  id: string
  mode: Mode
  x0: number
  y0: number
  start: number
  end: number
  dx: number
  alt: boolean
  over?: string // the bar under the pointer, when linking
  px: number // the pointer, in chart pixels, when linking
  py: number
}

function colorOf(theme: Theme, c: string): string {
  const named = c && (theme.palette as unknown as Record<string, { main?: string }>)[c]
  if (named && typeof named === 'object' && named.main) return named.main
  if (c && /^(#|rgb|hsl)/.test(c)) return c
  return theme.palette.primary.main
}

export default function Timeline(p: RendererProps) {
  const theme = useTheme()
  const compact = useCompact()
  const props = p.props
  // A window (forge 47a-2): the server holds the records near the screen
  // and says how many there are, where they start and each lane's count
  const windowed = typeof props.count === 'number' && typeof props.offset === 'number'
  const count = windowed ? (props.count as number) : 0
  const offset = windowed ? (props.offset as number) : 0
  const loaded = useMemo(
    () => (windowed && Array.isArray(props.rows) ? (props.rows as Record<string, unknown>[]).map((r, i) => itemOf(r ?? {}, offset + i, props)) : []),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [windowed, offset, props.rows, props.startField, props.endField, props.durationField, props.milestoneField, props.groupField, props.labelField, props.colorField, props.linkField, props.highlight, props.highlightColor],
  )
  const items0 = useMemo(
    () => (windowed ? loaded.filter((x): x is Item => !!x) : itemsFrom(props.rows, props)),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [windowed, loaded, props.rows, props.startField, props.endField, props.durationField, props.milestoneField, props.groupField, props.labelField, props.colorField, props.linkField, props.highlight, props.highlightColor],
  )
  const [zoom, setZoom] = useState<Zoom>(zoomOf(props.zoom))
  useEffect(() => setZoom(zoomOf(props.zoom)), [props.zoom])
  const [collapsed, setCollapsed] = useState<Set<string>>(() => new Set(((props.collapsed as unknown[]) ?? []).map(str)))
  const [holds, setHolds] = useState<Hold[]>([])
  const [drag, setDrag] = useState<Drag | null>(null)
  const [selected, setSelected] = useState<string>('') // a link, from>to
  const readOnly = props.readOnly === true
  const canMove = !readOnly && p.handles('move')
  const canResize = !readOnly && p.handles('resize')
  const canLink = !readOnly && p.handles('link')
  const workingDays = Array.isArray(props.workingDays) ? (props.workingDays as unknown[]).filter((d): d is number => typeof d === 'number') : undefined
  const labelWidth = compact ? 120 : typeof props.labelWidth === 'number' ? props.labelWidth : 220
  const height = typeof props.height === 'number' ? props.height : undefined

  // Holds end when their record changes or they expire
  useEffect(() => {
    setHolds((h) => live(h, items0, Date.now()))
    if (!holds.length) return
    const t = setTimeout(() => setHolds((h) => live(h, items0, Date.now())), HOLD_MS)
    return () => clearTimeout(t)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [items0, holds.length])

  const items = useMemo(() => held(items0, holds), [items0, holds])
  const byId = useMemo(() => new Map(items.map((i) => [i.id, i])), [items])
  const links = useMemo(() => linksFrom(props.links, items), [props.links, items])
  const heldLoaded = useMemo(() => (windowed ? loaded.map((x) => (x ? byId.get(x.id) ?? x : undefined)) : []), [windowed, loaded, byId])
  const rows = useMemo(
    () => (windowed ? windowRows(count, offset, heldLoaded, str(props.groupField) ? lanesOf(props.lanes) ?? [] : undefined, collapsed) : rowsFor(items, !!str(props.groupField), collapsed)),
    [windowed, count, offset, heldLoaded, props.lanes, items, props.groupField, collapsed],
  )
  const today = useMemo(() => todayOf(props.today, Date.now()), [props.today])
  const [view, setView] = useState({ left: 0, width: 800 })
  const spanned = useMemo(() => {
    // a window's scale covers every record, not only those held
    const edges = [props.spanFrom, props.spanTo].map((v) => {
      const d = dayOf(v)
      return d ? ({ start: d.day, end: d.day + (d.dateOnly ? 1 : 0) } as Item) : undefined
    }).filter((x): x is Item => !!x)
    return span([...items0, ...edges], zoom, today)
  }, [items0, zoom, today, props.spanFrom, props.spanTo])
  const from = spanned.from
  // the scale runs at least to the right edge of the view
  const to = Math.max(spanned.to, Math.ceil(dayAt(Math.max(0, view.width - labelWidth), from, zoom)))
  const width = Math.ceil(xOf(to, from, zoom))
  const scale = useMemo(() => ticks(from, to, zoom), [from, to, zoom])
  const rowOf = useMemo(() => {
    const m = new Map<string, number>()
    rows.forEach((r, i) => r.kind === 'item' && m.set(r.item.id, i))
    return m
  }, [rows])

  const scroller = useRef<HTMLDivElement>(null)
  const virtual = useVirtualizer({ count: rows.length, getScrollElement: () => scroller.current, estimateSize: () => ROW, overscan: 8 })
  const onScroll = () => {
    const el = scroller.current
    if (el) setView({ left: el.scrollLeft, width: el.clientWidth })
  }
  useEffect(onScroll, [])

  // Scroll to today when first drawn and when the zoom changes
  const toToday = () => {
    const el = scroller.current
    if (el) el.scrollLeft = Math.max(0, xOf(today, from, zoom) - (el.clientWidth - labelWidth) / 3)
  }
  // eslint-disable-next-line react-hooks/exhaustive-deps
  useEffect(toToday, [zoom])

  const changeZoom = (z: Zoom) => {
    setZoom(z)
    if (p.handles('zoom')) p.emit('zoom', { zoom: z })
  }

  // Where a dragged bar is drawn
  const preview = (it: Item): { start: number; end: number } => {
    if (!drag || drag.id !== it.id || drag.mode === 'link') return it
    const d = drag.dx / (xOf(1, 0, zoom) || 1)
    if (drag.mode === 'move') {
      const s = snap(drag.start + d, it.dateOnly, zoom)
      return { start: s, end: s + (drag.end - drag.start) }
    }
    return { start: drag.start, end: Math.max(drag.start + (it.dateOnly ? 1 : 1 / 96), snap(drag.end + d, it.dateOnly, zoom)) }
  }

  const chartPoint = (e: { clientX: number; clientY: number }) => {
    const el = scroller.current!
    const r = el.getBoundingClientRect()
    return { x: e.clientX - r.left + el.scrollLeft - labelWidth, y: e.clientY - r.top + el.scrollTop - HEAD }
  }

  const begin = (e: ReactPointerEvent, it: Item, mode: Mode) => {
    if (e.button !== 0) return
    e.stopPropagation()
    ;(e.target as Element).setPointerCapture?.(e.pointerId)
    const pt = chartPoint(e)
    setSelected('')
    setDrag({ id: it.id, mode, x0: e.clientX, y0: e.clientY, start: it.start, end: it.end, dx: 0, alt: e.altKey, px: pt.x, py: pt.y })
  }

  const onMove = (e: ReactPointerEvent) => {
    if (!drag) return
    const dx = e.clientX - drag.x0
    if (drag.mode === 'link') {
      const pt = chartPoint(e)
      const row = Math.floor(pt.y / ROW)
      const r = rows[row]
      setDrag({ ...drag, dx, px: pt.x, py: pt.y, over: r && r.kind === 'item' && r.item.id !== drag.id ? r.item.id : undefined })
      return
    }
    setDrag({ ...drag, dx, alt: drag.alt || e.altKey })
  }

  const end = (e: ReactPointerEvent) => {
    const d = drag
    if (!d) return
    setDrag(null)
    const it = byId.get(d.id)
    if (!it) return
    if (d.mode === 'link') {
      if (d.over) p.emit('link', { from: d.id, to: d.over })
      return
    }
    if (Math.abs(e.clientX - d.x0) < SLOP && Math.abs(e.clientY - d.y0) < SLOP) {
      if (p.handles('open')) p.emit('open', { id: it.id })
      return
    }
    const at = preview(it)
    if (at.start === it.start && at.end === it.end) return
    const out = moved(it, at.start, at.end)
    setHolds((h) => [...h.filter((x) => x.id !== it.id), { id: it.id, start: at.start, end: at.end, version: items0.find((x) => x.id === it.id)?.version, at: Date.now() }])
    if (d.mode === 'move') p.emit('move', { ...out, alt: d.alt, milestone: it.milestone, seq: it.version })
    else p.emit('resize', { id: out.id, end: out.end, seq: it.version })
  }

  const onKey = (e: KeyboardEvent) => {
    if (selected && (e.key === 'Delete' || e.key === 'Backspace') && p.handles('unlink')) {
      const [a, b] = selected.split('>')
      p.emit('unlink', { from: a, to: b })
      setSelected('')
    }
    if (e.key === 'Escape') {
      setDrag(null)
      setSelected('')
    }
  }

  const vitems = virtual.getVirtualItems()
  const first = vitems[0]?.index ?? 0
  const last = vitems[vitems.length - 1]?.index ?? -1
  const totalHeight = virtual.getTotalSize()

  // window: the records shown, when they near the edge of those held (or
  // on first sight, so the server sizes it to the screen); at most every
  // 100 ms (as the windowed lists do)
  const sent = useRef('')
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined)
  const lastSent = useRef(0)
  const emitRef = useRef(p.emit)
  emitRef.current = p.emit
  const shownRange = windowed ? recordRange(rows, first, last) : undefined
  useEffect(() => {
    if (!windowed || !shownRange || !p.handles('window')) return
    const { first: a, last: b } = shownRange
    const margin = Math.ceil((b - a + 1) / 2)
    const end = offset + loaded.length
    const near = (a < offset + margin && offset > 0) || (b > end - 1 - margin && end < count) || a < offset || b >= end
    const key = `${a}:${b}`
    if ((!near && sent.current !== '') || sent.current === key) return
    const send = () => {
      sent.current = key
      lastSent.current = Date.now()
      emitRef.current('window', { first: a, last: b })
    }
    clearTimeout(timer.current)
    const wait = 100 - (Date.now() - lastSent.current)
    if (wait <= 0) send()
    else timer.current = setTimeout(send, wait)
    // p.handles is stable for the node
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [windowed, shownRange?.first, shownRange?.last, offset, loaded.length, count])
  useEffect(() => () => clearTimeout(timer.current), [])
  const ppd = xOf(1, 0, zoom)

  // Non-working days in view, shaded at day and week zoom
  const shade = useMemo(() => {
    if (zoom !== 'day' && zoom !== 'week') return []
    const a = Math.floor(dayAt(Math.max(0, view.left - labelWidth), from, zoom))
    const b = Math.ceil(dayAt(view.left + view.width, from, zoom))
    const out: number[] = []
    for (let d = Math.max(a, Math.floor(from)); d <= Math.min(b, to - 1); d++) if (!isWorking(d, workingDays)) out.push(d)
    return out
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [zoom, view, from, to, labelWidth, JSON.stringify(workingDays)])

  // The arrows touching the rows in view
  const arrows = links
    .map((l) => {
      const ra = rowOf.get(l.from)
      const rb = rowOf.get(l.to)
      const a = byId.get(l.from)
      const b = byId.get(l.to)
      if (ra === undefined || rb === undefined || !a || !b) return null
      if (Math.max(ra, rb) < first || Math.min(ra, rb) > last) return null
      const pa = preview(a)
      const pb = preview(b)
      const pts = route(
        { x: xOf(pa.end, from, zoom) + (a.milestone ? BAR / 2 : 0), y: ra * ROW + ROW / 2 },
        { x: xOf(pb.start, from, zoom) - (b.milestone ? BAR / 2 : 0), y: rb * ROW + ROW / 2 },
        ROW,
      )
      const late = pb.start < pa.end + l.lagDays - 1e-9
      return { key: l.from + '>' + l.to, d: pathOf(pts), late }
    })
    .filter((x): x is { key: string; d: string; late: boolean } => !!x)

  const line = theme.palette.divider
  const todayX = xOf(today, from, zoom)

  return (
    <Box
      sx={{ display: 'flex', flexDirection: 'column', minHeight: 0, flex: height ? undefined : 1, height, border: 1, borderColor: 'divider', borderRadius: 1, ...((props.sx as object) ?? {}) }}
      tabIndex={0}
      onKeyDown={onKey}
      aria-label={str(props.label) || 'Timeline'}
    >
      <Box sx={{ display: 'flex', alignItems: 'center', gap: 1, px: 1, py: 0.5, borderBottom: 1, borderColor: 'divider' }}>
        <ToggleButtonGroup size="small" exclusive value={zoom} onChange={(_, z) => z && changeZoom(z)} aria-label="Zoom">
          {ZOOMS.map((z) => (
            <ToggleButton key={z} value={z} sx={{ textTransform: 'none', py: 0.25 }}>
              {z[0].toUpperCase() + z.slice(1)}
            </ToggleButton>
          ))}
        </ToggleButtonGroup>
        <Tooltip title="Today">
          <IconButton size="small" aria-label="Scroll to today" onClick={toToday}>
            <TodayIcon fontSize="small" />
          </IconButton>
        </Tooltip>
      </Box>
      <Box ref={scroller} onScroll={onScroll} sx={{ flex: 1, minHeight: 0, overflow: 'auto', position: 'relative' }}>
        <Box sx={{ position: 'relative', width: labelWidth + width, height: HEAD + totalHeight }}>
          {/* The scale */}
          <Box sx={{ position: 'sticky', top: 0, zIndex: 3, height: HEAD, display: 'flex', bgcolor: 'background.paper', borderBottom: 1, borderColor: 'divider' }}>
            <Box sx={{ position: 'sticky', left: 0, zIndex: 4, width: labelWidth, flex: 'none', boxSizing: 'border-box', bgcolor: 'background.paper', borderRight: 1, borderColor: 'divider' }} />
            <Box sx={{ position: 'relative', width, flex: 'none' }}>
              {scale.map((t, i) => {
                const x = xOf(t.day, from, zoom)
                const w = (scale[i + 1] ? xOf(scale[i + 1].day, from, zoom) : width) - x
                if (x + w < view.left - labelWidth - 200 || x > view.left + view.width + 200) return null
                return (
                  <Typography
                    key={t.day}
                    variant="caption"
                    noWrap
                    style={{ position: 'absolute', left: x, width: w, top: 0, height: HEAD, lineHeight: `${HEAD}px`, paddingLeft: 6, borderLeft: `1px solid ${line}` }}
                    sx={{ color: t.major ? 'text.primary' : 'text.secondary', fontWeight: t.major ? 600 : 400 }}
                  >
                    {t.label}
                  </Typography>
                )
              })}
            </Box>
          </Box>
          {/* Shading, grid lines and today, under the rows */}
          <Box style={{ position: 'absolute', left: labelWidth, top: HEAD, width, height: totalHeight }} sx={{ pointerEvents: 'none' }}>
            {shade.map((d) => (
              <Box key={d} style={{ position: 'absolute', left: xOf(d, from, zoom), width: ppd, top: 0, bottom: 0 }} sx={{ bgcolor: alpha(theme.palette.text.primary, 0.035) }} />
            ))}
            {scale.map((t) => {
              const x = xOf(t.day, from, zoom)
              if (x < view.left - labelWidth - 50 || x > view.left + view.width + 50) return null
              return <Box key={t.day} style={{ position: 'absolute', left: x, top: 0, bottom: 0, width: 1 }} sx={{ bgcolor: t.major ? 'divider' : alpha(theme.palette.divider, 0.4) }} />
            })}
            <Box style={{ position: 'absolute', left: todayX, top: 0, bottom: 0, width: 2 }} sx={{ bgcolor: 'error.main', opacity: 0.8 }} aria-label="Today" />
          </Box>
          {/* Rows */}
          {vitems.map((v) => {
            const r = rows[v.index]
            const top = HEAD + v.start
            if (r.kind === 'group') {
              return (
                <Box key={'g:' + (r.key ?? r.group)} style={{ position: 'absolute', top, left: 0, height: ROW, width: labelWidth + width }} sx={{ bgcolor: alpha(theme.palette.text.primary, 0.05), borderBottom: 1, borderColor: 'divider' }}>
                  <Box
                    style={{ position: 'sticky', left: 0, width: labelWidth, height: ROW, boxSizing: 'border-box' }}
                    sx={{ display: 'flex', alignItems: 'center', gap: 0.5, px: 0.5, cursor: 'pointer', bgcolor: 'background.paper', borderRight: 1, borderColor: 'divider' }}
                    role="button"
                    aria-expanded={!r.collapsed}
                    onClick={() =>
                      setCollapsed((c) => {
                        const k = r.key ?? r.group
                        const n = new Set(c)
                        if (n.has(k)) n.delete(k)
                        else n.add(k)
                        return n
                      })
                    }
                  >
                    {r.collapsed ? <ChevronRightIcon fontSize="small" /> : <ExpandMoreIcon fontSize="small" />}
                    <Typography variant="subtitle2" noWrap>
                      {r.group || 'None'}
                    </Typography>
                    <Typography variant="caption" color="text.secondary">
                      {r.count}
                    </Typography>
                  </Box>
                </Box>
              )
            }
            if (r.kind === 'slot') {
              // a record the window does not hold yet, or one without a start
              return (
                <Box key={'s:' + r.index} style={{ position: 'absolute', top, left: 0, height: ROW, width: labelWidth + width }} sx={{ borderBottom: 1, borderColor: alpha(theme.palette.divider, 0.4) }}>
                  <Box style={{ position: 'sticky', left: 0, width: labelWidth, height: ROW, zIndex: 2, boxSizing: 'border-box' }} sx={{ display: 'flex', alignItems: 'center', px: 1, bgcolor: 'background.paper', borderRight: 1, borderColor: 'divider' }}>
                    <Typography variant="body2" color="text.disabled">
                      {props.loading || r.index < offset || r.index >= offset + loaded.length ? '…' : 'No start'}
                    </Typography>
                  </Box>
                </Box>
              )
            }
            const it = r.item
            const at = preview(it)
            const x = xOf(at.start, from, zoom)
            const w = Math.max(it.milestone ? 0 : 6, xOf(at.end, from, zoom) - x)
            const color = colorOf(theme, it.color)
            const linking = drag?.mode === 'link' && drag.over === it.id
            return (
              <Box key={it.id} style={{ position: 'absolute', top, left: 0, height: ROW, width: labelWidth + width }} sx={{ borderBottom: 1, borderColor: alpha(theme.palette.divider, 0.4) }}>
                <Box
                  style={{ position: 'sticky', left: 0, width: labelWidth, height: ROW, zIndex: 2, boxSizing: 'border-box' }}
                  sx={{ display: 'flex', alignItems: 'center', px: 1, bgcolor: 'background.paper', borderRight: 1, borderColor: 'divider', cursor: p.handles('open') ? 'pointer' : undefined }}
                  onClick={() => p.handles('open') && p.emit('open', { id: it.id })}
                >
                  <Typography variant="body2" noWrap title={it.label}>
                    {it.label}
                  </Typography>
                </Box>
                {it.milestone ? (
                  <Box
                    role="button"
                    aria-label={`${it.label}, milestone`}
                    onPointerDown={(e) => (canMove ? begin(e, it, 'move') : undefined)}
                    onPointerMove={onMove}
                    onPointerUp={end}
                    onClick={(e) => !canMove && p.handles('open') && (e.stopPropagation(), p.emit('open', { id: it.id }))}
                    style={{ position: 'absolute', left: labelWidth + x - (BAR - 6) / 2, top: (ROW - BAR) / 2 + 3, width: BAR - 6, height: BAR - 6, transform: 'rotate(45deg)', cursor: canMove ? 'grab' : 'pointer', touchAction: 'none' }}
                    sx={{ bgcolor: color, outline: linking ? `2px solid ${theme.palette.warning.main}` : undefined }}
                  />
                ) : (
                  <Box
                    role="button"
                    aria-label={it.label}
                    onPointerDown={(e) => {
                      if (!canMove && !canResize) return
                      const local = e.clientX - (e.currentTarget as HTMLElement).getBoundingClientRect().left
                      begin(e, it, canResize && local > w - EDGE ? 'resize' : canMove ? 'move' : 'resize')
                    }}
                    onPointerMove={onMove}
                    onPointerUp={end}
                    onClick={(e) => !canMove && !canResize && p.handles('open') && (e.stopPropagation(), p.emit('open', { id: it.id }))}
                    style={{ position: 'absolute', left: labelWidth + x, top: (ROW - BAR) / 2, width: w, height: BAR, cursor: canMove ? 'grab' : 'pointer', touchAction: 'none' }}
                    sx={{
                      bgcolor: alpha(color, 0.35),
                      border: 1,
                      borderColor: linking ? 'warning.main' : color,
                      borderRadius: 0.75,
                      display: 'flex',
                      alignItems: 'center',
                      overflow: 'visible',
                      '&:hover .tl-link': { opacity: 1 },
                    }}
                  >
                    {canResize && <Box style={{ position: 'absolute', right: 0, top: 0, bottom: 0, width: EDGE, cursor: 'ew-resize' }} />}
                    {fits(it.label, w) && (
                      <Typography variant="caption" noWrap style={{ paddingLeft: 6, pointerEvents: 'none', maxWidth: Math.max(0, w - 8) }}>
                        {it.label}
                      </Typography>
                    )}
                    {canLink && (
                      <Box
                        className="tl-link"
                        aria-label={`Link from ${it.label}`}
                        onPointerDown={(e) => begin(e, it, 'link')}
                        style={{ position: 'absolute', right: -14, top: BAR / 2 - 5, width: 10, height: 10, opacity: 0, cursor: 'crosshair' }}
                        sx={{ borderRadius: '50%', border: 2, borderColor: color, bgcolor: 'background.paper' }}
                      />
                    )}
                  </Box>
                )}
                {!it.milestone && !fits(it.label, w) && (
                  <Typography variant="caption" noWrap style={{ position: 'absolute', left: labelWidth + x + w + (canLink ? 18 : 6), top: 0, lineHeight: `${ROW}px`, pointerEvents: 'none' }} sx={{ color: 'text.secondary' }}>
                    {it.label}
                  </Typography>
                )}
                {it.milestone && (
                  <Typography variant="caption" noWrap style={{ position: 'absolute', left: labelWidth + x + BAR / 2 + 4, top: 0, lineHeight: `${ROW}px`, pointerEvents: 'none' }}>
                    {it.label}
                  </Typography>
                )}
              </Box>
            )
          })}
          {/* Arrows over the rows */}
          <svg style={{ position: 'absolute', left: labelWidth, top: HEAD, width, height: totalHeight, overflow: 'visible', pointerEvents: 'none', zIndex: 1 }}>
            <defs>
              <marker id={`tl-arrow-${p.path.join('-')}`} viewBox="0 0 8 8" refX="7" refY="4" markerWidth="7" markerHeight="7" orient="auto">
                <path d="M0,0 L8,4 L0,8 z" fill={theme.palette.text.secondary} />
              </marker>
              <marker id={`tl-arrow-late-${p.path.join('-')}`} viewBox="0 0 8 8" refX="7" refY="4" markerWidth="7" markerHeight="7" orient="auto">
                <path d="M0,0 L8,4 L0,8 z" fill={theme.palette.error.main} />
              </marker>
            </defs>
            {arrows.map((a) => (
              <g key={a.key}>
                <path
                  d={a.d}
                  fill="none"
                  stroke={selected === a.key ? theme.palette.warning.main : a.late ? theme.palette.error.main : theme.palette.text.secondary}
                  strokeWidth={selected === a.key ? 2.5 : 1.5}
                  markerEnd={`url(#tl-arrow${a.late ? '-late' : ''}-${p.path.join('-')})`}
                />
                {p.handles('unlink') && !readOnly && (
                  <path d={a.d} fill="none" stroke="transparent" strokeWidth={10} style={{ pointerEvents: 'stroke', cursor: 'pointer' }} onClick={() => setSelected(a.key)}>
                    <title>Select, then Delete to remove</title>
                  </path>
                )}
              </g>
            ))}
            {drag?.mode === 'link' &&
              (() => {
                const a = byId.get(drag.id)
                const ra = rowOf.get(drag.id)
                if (!a || ra === undefined) return null
                return <line x1={xOf(a.end, from, zoom)} y1={ra * ROW + ROW / 2} x2={drag.px} y2={drag.py} stroke={theme.palette.warning.main} strokeWidth={2} strokeDasharray="4 3" />
              })()}
          </svg>
        </Box>
      </Box>
    </Box>
  )
}
