// A request step by step (forge 72e-1, documentation/Monitoring.md): each
// step a bar in time under what caused it, the steps the request waited for
// lit, what nobody waited for drawn as an outline, and the log records
// written meanwhile between them. In the monitoring pages' look.

import { useMemo, useRef, useState, type ReactNode } from 'react'
import { Alert, Box, Button, FormControlLabel, IconButton, Stack, Switch, Tooltip, Typography, alpha, useTheme } from '@mui/material'
import ChevronRightIcon from '@mui/icons-material/ChevronRight'
import ExpandMoreIcon from '@mui/icons-material/ExpandMore'
import { useVirtualizer } from '@tanstack/react-virtual'
import { logsOn } from '../logs/LogsObject.ts'
import { useQuery } from '../../live/useQuery.ts'
import { useFormFactor } from '../../ui/formFactor.ts'
import { brackets, lookOf, outline } from '../../ui/renderers/neon/look.ts'
import { useBox } from '../../ui/renderers/neon/useBox.ts'
import type { EditorProps } from '../../workbench/points.ts'
import type { TraceObject } from './TraceObject.ts'
import { barOf, endedAs, isProblem, kindWord, lengthOf, rowsOf, sayMs, stepsOf, type ShownRow, type Trace, type TraceRow } from './view.ts'

const TALL = 24
const INDENT = 14
const DEEPEST = 12 // indents drawn; what is deeper stays readable

function Figure({ label, value, note }: { label: string; value: string; note?: string }) {
  return (
    <Box sx={{ minWidth: 0 }}>
      <Box sx={{ fontSize: 10.5, fontWeight: 600, letterSpacing: '0.14em', textTransform: 'uppercase', color: 'text.secondary' }}>{label}</Box>
      <Box sx={{ fontSize: 20, lineHeight: 1.3, overflowWrap: 'anywhere' }}>{value}</Box>
      {note && <Box sx={{ fontSize: 12, color: 'text.secondary' }}>{note}</Box>}
    </Box>
  )
}

function Line({ label, children }: { label: string; children: ReactNode }) {
  return (
    <>
      <Box component="dt" sx={{ color: 'text.secondary' }}>{label}</Box>
      <Box component="dd" sx={{ m: 0, overflowWrap: 'anywhere' }}>{children}</Box>
    </>
  )
}

// What one step is, in words
function Details({ row, trace }: { row: ShownRow; trace: Trace }) {
  const log = row.kind === 'log'
  return (
    <Box component="dl" sx={{ m: 0, py: 1, px: 2, display: 'grid', gridTemplateColumns: 'max-content 1fr', columnGap: 2, rowGap: 0.25, fontSize: 12.5, bgcolor: 'action.hover' }}>
      <Line label={kindWord(row.kind)}>{row.name}</Line>
      <Line label={log ? 'Written' : 'Began'}>{sayMs(row.offset)} after the request, at {new Date(trace.at + row.offset).toLocaleTimeString(undefined, { hour12: false })}</Line>
      {!log && <Line label="Took">{sayMs(row.took)}{row.count ? `, ${row.count} times together, over ${sayMs(row.span)}` : ''}</Line>}
      {!log && row.under && <Line label="Itself">{sayMs(row.own)} not explained by the steps under it</Line>}
      <Line label={log ? 'Level' : 'Ended'}>{log ? row.level : endedAs(row) || 'well'}</Line>
      <Line label="Where">{row.where || 'unknown'}</Line>
      {row.later && <Line label="Later">The request caused this but did not wait for it.</Line>}
      {row.main && row.depth > 0 && <Line label="Waited for">The request could not go on until this was done.</Line>}
    </Box>
  )
}

function TraceView({ trace, onLogs }: { trace: Trace; onLogs: () => void }) {
  const theme = useTheme()
  const look = lookOf(theme.palette.mode)
  const compact = useFormFactor() === 'phone'
  const hasLater = trace.rows.some((r) => r.later)
  const hasLogs = trace.rows.some((r) => r.kind === 'log')
  const [logs, setLogs] = useState(true)
  const [later, setLater] = useState(false)
  const [closed, setClosed] = useState<ReadonlySet<string>>(new Set())
  const [open, setOpen] = useState<string>()
  const list = useRef<HTMLDivElement>(null)
  const { ref: head, size } = useBox<HTMLDivElement>()
  const rows = useMemo(() => rowsOf(trace.rows, { logs, later, closed }), [trace.rows, logs, later, closed])
  const length = lengthOf(trace, later)
  const ticks = useMemo(() => stepsOf(length), [length])
  const most = trace.rows.find((r) => r.id === trace.most)
  const names = compact ? '46%' : 'minmax(260px, 38%)'
  const virtualizer = useVirtualizer({
    count: rows.length,
    getScrollElement: () => list.current,
    estimateSize: () => (compact ? 44 : TALL),
    getItemKey: (i) => rows[i].id,
    overscan: 20,
  })
  const fold = (id: string) =>
    setClosed((c) => {
      const next = new Set(c)
      if (!next.delete(id)) next.add(id)
      return next
    })

  const text = (r: TraceRow) => [r.count ? `${r.count} ×` : '', r.kind === 'log' ? '' : kindWord(r.kind), r.name].filter(Boolean).join(' ')
  const grid = ticks.map((t) => <Box key={t} aria-hidden sx={{ position: 'absolute', top: 0, bottom: 0, left: `${(t / length) * 100}%`, borderLeft: 1, borderColor: 'divider', opacity: 0.6 }} />)

  const mark = (r: ShownRow) => {
    const bad = isProblem(r)
    const bar = barOf(r, length)
    if (r.kind === 'log') {
      const color = bad ? look.down : r.level === 'warn' ? look.attention : look.quiet
      return <Box sx={{ position: 'absolute', left: `${bar.left * 100}%`, top: '50%', width: 7, height: 7, ml: '-3.5px', mt: '-3.5px', transform: 'rotate(45deg)', border: `1.5px solid ${color}`, bgcolor: 'background.paper' }} />
    }
    const color = bad ? look.down : r.main ? look.frame : look.quiet
    const right = bar.left + bar.width
    // How long it took beside its bar, on the side that has room for it
    const room = compact ? 0.32 : 0.08
    const before = right > 1 - room
    return (
      <>
        <Box
          sx={{
            position: 'absolute', left: `${bar.left * 100}%`, width: `max(2px, ${bar.width * 100}%)`, top: 6, bottom: 6, boxSizing: 'border-box', borderRadius: '1px',
            border: `1px ${r.later ? 'dashed' : 'solid'} ${color}`,
            bgcolor: r.later ? 'transparent' : alpha(color, r.count ? 0.15 : r.main ? 0.55 : 0.3),
            boxShadow: look.glow && r.main ? `0 0 8px ${alpha(color, 0.55)}` : undefined,
            maxWidth: `calc(${(1 - bar.left) * 100}% + 2px)`,
          }}
        />
        <Box sx={{ position: 'absolute', top: 0, lineHeight: `${TALL}px`, fontSize: 11, color: 'text.secondary', whiteSpace: 'nowrap', px: 0.75, ...(before ? (bar.left > room ? { right: `${(1 - bar.left) * 100}%` } : { right: `${(1 - right) * 100}%`, color: 'text.primary' }) : { left: `${right * 100}%` }) }}>{sayMs(r.took)}</Box>
      </>
    )
  }

  return (
    <Box sx={{ height: '100%', display: 'flex', flexDirection: 'column', minHeight: 0, p: compact ? 1 : 2, gap: 1.5, boxSizing: 'border-box' }}>
      <Box ref={head} sx={{ position: 'relative', p: 2, flexShrink: 0 }}>
        <Box component="svg" aria-hidden width={size.w} height={size.h} sx={{ position: 'absolute', inset: 0, pointerEvents: 'none', overflow: 'visible' }}>
          {size.w > 0 && (
            <g fill="none" stroke={look.frame} strokeLinejoin="round">
              <path d={outline(size.w, size.h, 14)} fill={alpha(look.frame, 0.03)} strokeWidth={1} opacity={0.6} />
              {look.glow > 0 && <path d={brackets(size.w, size.h, 14, 34)} strokeWidth={6} opacity={0.18} />}
              <path d={brackets(size.w, size.h, 14, 34)} strokeWidth={2} />
            </g>
          )}
        </Box>
        <Box sx={{ display: 'grid', gap: 2, gridTemplateColumns: compact ? '1fr' : 'minmax(0, 2fr) minmax(0, 1fr) minmax(0, 2fr)' }}>
          <Figure label={kindWord(trace.name.split(' ')[0])} value={trace.name.slice(trace.name.indexOf(' ') + 1)} note={new Date(trace.at).toLocaleString()} />
          <Figure label="Took" value={sayMs(trace.took)} note={[`${trace.count} step${trace.count === 1 ? '' : 's'}`, hasLater ? `all over after ${sayMs(trace.all)}` : ''].filter(Boolean).join(', ')} />
          {most && <Figure label="Most of it" value={text(most)} note={`${sayMs(most.own)} by itself, ${Math.min(100, Math.round((most.own / Math.max(trace.took, 0.001)) * 100))}% of the request`} />}
        </Box>
      </Box>
      {trace.left > 0 && <Alert severity="info" sx={{ py: 0, flexShrink: 0 }}>{trace.left} more steps were left out: at most 500 are kept of each part.</Alert>}
      <Stack direction="row" sx={{ alignItems: 'center', flexWrap: 'wrap', columnGap: 1, flexShrink: 0 }}>
        {hasLater && <FormControlLabel control={<Switch size="small" checked={later} onChange={(_, on) => setLater(on)} />} label={<Typography sx={{ fontSize: 13 }}>What nobody waited for</Typography>} />}
        {hasLogs && <FormControlLabel control={<Switch size="small" checked={logs} onChange={(_, on) => setLogs(on)} />} label={<Typography sx={{ fontSize: 13 }}>Log records</Typography>} />}
        <Stack direction="row" spacing={2} aria-hidden sx={{ ml: 'auto', fontSize: 12, color: 'text.secondary', alignItems: 'center', display: compact ? 'none' : 'flex' }}>
          <Stack direction="row" spacing={0.75} sx={{ alignItems: 'center' }}><Box sx={{ width: 18, height: 10, border: `1px solid ${look.frame}`, bgcolor: alpha(look.frame, 0.55) }} /><span>The request waited for it</span></Stack>
          <Stack direction="row" spacing={0.75} sx={{ alignItems: 'center' }}><Box sx={{ width: 18, height: 10, border: `1px solid ${look.quiet}`, bgcolor: alpha(look.quiet, 0.3) }} /><span>Meanwhile</span></Stack>
          {later && <Stack direction="row" spacing={0.75} sx={{ alignItems: 'center' }}><Box sx={{ width: 18, height: 10, border: `1px dashed ${look.quiet}` }} /><span>Later</span></Stack>}
        </Stack>
        <Button size="small" onClick={onLogs}>Its log records</Button>
      </Stack>
      <Box sx={{ flex: 1, minHeight: 0, display: 'flex', flexDirection: 'column' }}>
        <Box sx={{ display: 'grid', gridTemplateColumns: `${names} 1fr`, height: 20, flexShrink: 0, borderBottom: 1, borderColor: 'divider', pr: '10px' }}>
          <span />
          <Box sx={{ position: 'relative', fontSize: 11, color: 'text.secondary' }}>
            {ticks.filter((t, i) => (!compact || i % 2 === 0) && (t / length < (compact ? 0.75 : 0.93) || t === 0)).map((t) => <Box key={t} component="span" sx={{ position: 'absolute', left: `${(t / length) * 100}%`, pl: 0.5, whiteSpace: 'nowrap' }}>{sayMs(t)}</Box>)}
          </Box>
        </Box>
        <Box ref={list} role="list" aria-label="Steps" sx={{ flex: 1, minHeight: 0, overflowY: 'scroll', overflowX: 'hidden', scrollbarWidth: 'thin' }}>
          <Box sx={{ position: 'relative', height: virtualizer.getTotalSize() }}>
            {virtualizer.getVirtualItems().map((item) => {
              const r = rows[item.index]
              const said = endedAs(r)
              return (
                <Box key={item.key} role="listitem" data-index={item.index} data-step={r.kind} ref={virtualizer.measureElement} style={{ transform: `translateY(${item.start}px)` }} sx={{ position: 'absolute', top: 0, left: 0, width: '100%' }}>
                  <Box
                    role="button" tabIndex={0} aria-expanded={open === r.id} aria-label={`${text(r)}, ${r.kind === 'log' ? `after ${sayMs(r.offset)}` : sayMs(r.took)}${said ? `, ${said}` : ''}`}
                    onClick={() => setOpen(open === r.id ? undefined : r.id)}
                    onKeyDown={(e) => {
                      if (e.target !== e.currentTarget) return
                      if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); setOpen(open === r.id ? undefined : r.id) }
                      if (r.under && (e.key === 'ArrowLeft' ? !closed.has(r.id) : e.key === 'ArrowRight' && closed.has(r.id))) fold(r.id)
                    }}
                    sx={{ display: 'grid', gridTemplateColumns: `${names} 1fr`, height: compact ? 44 : TALL, alignItems: 'center', cursor: 'pointer', '&:hover, &:focus-visible': { bgcolor: 'action.hover' }, outline: 'none' }}
                  >
                    <Stack direction="row" sx={{ alignItems: 'center', minWidth: 0, pr: 1, pl: `${Math.min(r.depth, compact ? 4 : DEEPEST) * (compact ? 8 : INDENT)}px`, fontSize: 12.5, whiteSpace: 'nowrap', color: r.kind === 'log' ? 'text.secondary' : 'text.primary' }}>
                      {r.under ? (
                        <IconButton size="small" tabIndex={-1} aria-label={closed.has(r.id) ? 'Show what is under it' : 'Hide what is under it'} onClick={(e) => { e.stopPropagation(); fold(r.id) }} sx={{ p: 0, width: 18, flexShrink: 0 }}>
                          {closed.has(r.id) ? <ChevronRightIcon sx={{ fontSize: 16 }} /> : <ExpandMoreIcon sx={{ fontSize: 16 }} />}
                        </IconButton>
                      ) : <Box sx={{ width: 18, flexShrink: 0 }} />}
                      {said && <Box component="span" sx={{ color: isProblem(r) ? look.down : 'text.secondary', fontWeight: 600, mr: 0.75 }}>{said}</Box>}
                      <Tooltip title={text(r)} enterDelay={600} placement="bottom-start">
                        <Box component="span" sx={{ overflow: 'hidden', textOverflow: 'ellipsis' }}>
                          {r.count ? <b>{r.count} × </b> : null}
                          {r.kind !== 'log' && <Box component="span" sx={{ color: 'text.secondary' }}>{kindWord(r.kind)} </Box>}
                          <Box component="span" sx={{ fontWeight: r.id === trace.most ? 700 : undefined }}>{r.name}</Box>
                        </Box>
                      </Tooltip>
                    </Stack>
                    <Box sx={{ position: 'relative', height: '100%' }}>
                      {grid}
                      <Box sx={{ position: 'absolute', left: 0, right: 0, top: '50%', height: TALL, mt: `-${TALL / 2}px` }}>{mark(r)}</Box>
                    </Box>
                  </Box>
                  {open === r.id && <Details row={r} trace={trace} />}
                </Box>
              )
            })}
          </Box>
        </Box>
      </Box>
    </Box>
  )
}

export default function TraceEditor({ object, registry }: EditorProps<TraceObject>) {
  const { data, loading, error } = useQuery<Trace>('monitoring.trace', { trace: object.id, ...(object.around ? { around: object.around } : {}) })
  const showLogs = () => registry.edit(logsOn({ query: `trace:=${JSON.stringify(object.id)}`, range: object.around ? { start: new Date((object.around - 3600) * 1000).toISOString(), end: new Date((object.around + 3600) * 1000).toISOString() } : { relative: '24h' } }))
  if (error) return <Alert severity="error" sx={{ m: 2 }}>{error.message}</Alert>
  if (loading || !data) return <Typography sx={{ p: 2, color: 'text.secondary' }}>Looking for the request…</Typography>
  if (data.away)
    return (
      <Stack spacing={1} sx={{ p: 3, maxWidth: 560, alignItems: 'flex-start' }}>
        <Typography>{data.away}</Typography>
        <Typography variant="body2" color="text.secondary">Settings › System › Slow requests says how slow is slow. The next request that slow is kept.</Typography>
        <Button size="small" onClick={showLogs}>Its log records</Button>
      </Stack>
    )
  return <TraceView trace={data} onLogs={showLogs} />
}
