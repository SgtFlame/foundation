// figures.question (forge 72c-2): what a chart asks, picked instead of typed:
// a metric by what it says, how it is read, what it is split by and which of
// it is meant. The expression this makes is shown and can be written by hand;
// a question of the logs is a LogsQL query ending in stats.

import { lazy, Suspense, useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { Autocomplete, Box, Button, ButtonBase, Chip, MenuItem, Popover, Stack, TextField, ToggleButton, ToggleButtonGroup, Typography, alpha, useTheme } from '@mui/material'
import type { RendererProps } from '../../points.ts'
import { live } from '../../../live/index.ts'
import { Logs } from '../../../services/Logs.ts'
import { NamedIcon } from '../mui/icons.tsx'
import { lookOf } from './look.ts'
import type { Unit } from './say.ts'
import { ask, blank, firstPick, howName, metricsOf, pickOf, questionOf, says, titleOf, waysOf, type Filter, type How, type Metric, type Pick, type Question as Asked } from './question.ts'
import { ListIndex, words } from '../../../search/listIndex.ts'

const MetricsEditor = lazy(() => import('./MetricsEditor.tsx'))
const LogsQuery = lazy(() => import('../../../editors/logs/QueryEditor.tsx'))

const groups: Record<string, string> = {
  backup: 'Backups', blueprint: 'Blueprints', certificate: 'Certificates', clock: 'Clock', collect: 'Monitoring itself', command: 'Commands', connection: 'Connections', connector: 'Connectors', container: 'Containers',
  database: 'Database', disk: 'Disks', follower: 'Followers', hook: 'Connectors', index: 'Search', job: 'Jobs', live: 'Live connections', machine: 'Machines', model: 'Models', nats: 'NATS', page: 'Pages',
  postgres: 'PostgreSQL', process: 'The server', projection: 'Projections', query: 'Queries', request: 'Requests', site: 'Websites', store: 'Monitoring itself', systemd: 'Services', unit: 'Services', vault: 'Vault',
}
const groupOf = (m: Metric) => groups[m.group] ?? m.group.charAt(0).toUpperCase() + m.group.slice(1)
const labels: Record<string, string> = { machine: 'Machine', instance: 'Process', type: 'Type', outcome: 'How it ended', tenant: 'Tenant', command: 'Command', route: 'Address', consumer: 'Consumer', mount: 'File system' }
const labelOf = (l: string) => labels[l] ?? l.charAt(0).toUpperCase() + l.slice(1)
const units: [Unit, string][] = [['count', 'Count'], ['rate', 'A second'], ['seconds', 'Time'], ['bytes', 'Size'], ['bytesRate', 'Size a second'], ['share', 'Share'], ['usd', 'US dollars']]

interface Value { value: string; name: string }

// A metric's labels and their values, read once and kept while the page is open
const read = new Map<string, Promise<Record<string, Value[]>>>()
function valuesOf(metric: string): Promise<Record<string, Value[]>> {
  let p = read.get(metric)
  if (!p) {
    p = new Promise((resolve) => {
      const done = (v: Record<string, Value[]>) => {
        resolve(v)
        setTimeout(() => stop(), 0)
      }
      const stop = live.subscribe('monitoring.labels', { metric }, {
        onSnapshot: (data) => done((data as { labels?: Record<string, Value[]> }).labels ?? {}),
        onChange: () => undefined,
        onError: () => done({}),
      })
    })
    read.set(metric, p)
    setTimeout(() => read.delete(metric), 300_000)
  }
  return p
}

export default function Question(p: RendererProps) {
  const theme = useTheme()
  const look = lookOf(theme.palette.mode)
  const metrics = useMemo(() => metricsOf(p.props.metrics), [p.props.metrics])
  const q = useMemo(() => questionOf(p.props.value), [p.props.value])
  const pick = useMemo(() => pickOf(q.expr, metrics), [q.expr, metrics])
  const metric = metrics.find((m) => m.name === pick?.metric)
  const [source, setSource] = useState<'figures' | 'logs'>(q.logs ? 'logs' : 'figures')
  const [byHand, setByHand] = useState(false)
  const [draft, setDraft] = useState(q.logs || q.expr)
  const [values, setValues] = useState<Record<string, Value[]>>({})
  const latest = useRef(metrics)
  latest.current = metrics
  useEffect(() => {
    setDraft(q.logs || q.expr)
    if (q.logs || q.expr) setSource(q.logs ? 'logs' : 'figures')
  }, [q.logs, q.expr])
  useEffect(() => {
    let on = true
    setValues({})
    if (metric) void valuesOf(metric.name).then((v) => on && setValues(v))
    return () => {
      on = false
    }
  }, [metric?.name]) // eslint-disable-line react-hooks/exhaustive-deps

  const send = (next: Asked) => p.emit('change', { question: { ...next, title: titleOf(next, metrics) } })
  const change = (next: Pick) => metric && send(ask(next, metric, q))
  const run = () => {
    const text = draft.trim()
    if (source === 'logs') send({ ...q, logs: text, expr: '', legend: '', unit: q.logs ? q.unit : 'count' })
    else {
      // An expression the pickers know says itself how it is written
      const known = pickOf(text, metrics)
      const m = known && metrics.find((x) => x.name === known.metric)
      send(known && m ? { ...ask(known, m, q), expr: text } : { ...q, logs: '', expr: text })
    }
  }
  const problem = p.props.problem as { message?: string; position?: number } | undefined
  const wrong = useMemo(() => (problem?.message ? { message: problem.message, position: problem.position } : undefined), [problem?.message, problem?.position])
  const names = useMemo(() => ({ metrics: () => latest.current, values: async (m: string, l: string) => (await valuesOf(m))[l] ?? [] }), [])
  const completion = useMemo(() => {
    const hour = () => ({ start: new Date(Date.now() - 3600_000).toISOString(), end: new Date().toISOString() })
    return {
      fieldNames: () => Logs.fieldNames({ query: '*', ...hour() }).then((r) => r.names.map((n) => n.value)),
      fieldValues: (field: string) => Logs.fieldValues({ query: '*', field, ...hour() }).then((r) => r.values),
      streamValues: (field: string) => Logs.streams({ query: '*', field, ...hour() }).then((r) => r.values),
    }
  }, [])

  const hand = source === 'figures' && q.expr !== '' && !pick
  const editing = source === 'logs' || byHand || hand
  const asked = q.expr !== '' || q.logs !== ''

  return (
    <Stack spacing={1.25} sx={{ minWidth: 0, ...(p.props.sx as object) }}>
      <Box sx={{ display: 'flex', flexWrap: 'wrap', gap: 1.25, alignItems: 'center' }}>
        <ToggleButtonGroup exclusive size="small" value={source} aria-label="What it reads" onChange={(_, v: 'figures' | 'logs' | null) => {
          if (!v) return
          setSource(v)
          setDraft(v === 'logs' ? q.logs || 'level:error | stats by (app) count() errors' : q.expr)
        }}>
          <ToggleButton value="figures">Figures</ToggleButton>
          <ToggleButton value="logs">Logs</ToggleButton>
        </ToggleButtonGroup>
        {source === 'figures' && (
          <Autocomplete<Metric> size="small" options={metrics} value={metric ?? null} autoHighlight disablePortal={false}
            groupBy={groupOf} getOptionLabel={says} getOptionKey={(m) => m.name} isOptionEqualToValue={(a, b) => a.name === b.name}
            filterOptions={(all, s) => {
              if (s.inputValue === (metric && says(metric)) || words(s.inputValue).length === 0) return all
              const found = new ListIndex(all.map((m) => ({ id: m.name, title: says(m), keywords: m.name, text: `${m.help} ${groupOf(m)}` }))).search(s.inputValue)
              return all.filter((m) => found.includes(m.name)) // in their groups
            }}
            onChange={(_, m) => m && send(ask(firstPick(m), m, q))}
            renderOption={({ key, ...props }, m) => (
              <Box component="li" key={key as string} {...props} sx={{ display: 'block !important', opacity: m.heard ? 1 : 0.55 }}>
                <Typography variant="body2">{says(m)}</Typography>
                <Typography variant="caption" color="text.secondary" sx={{ fontFamily: 'monospace' }}>{m.name}{m.heard ? '' : ' · no figures in the last day'}</Typography>
              </Box>
            )}
            renderInput={(params) => <TextField {...params} label="What to look at" placeholder="Search by what it says, such as memory or commands" />}
            sx={{ flex: '1 1 340px', minWidth: 0 }} />
        )}
        {p.slot('actions')}
      </Box>

      {source === 'figures' && pick && metric && (
        <Box sx={{ display: 'flex', flexWrap: 'wrap', gap: 1.25, alignItems: 'center' }}>
          <TextField select size="small" label="Show" value={pick.how} onChange={(e) => change({ ...pick, how: e.target.value as How })} sx={{ minWidth: 150 }}>
            {waysOf(metric).map((h) => <MenuItem key={h} value={h}>{howName(metric, h)}</MenuItem>)}
          </TextField>
          <Autocomplete multiple size="small" options={metric.labels} value={pick.by} getOptionLabel={labelOf} disableCloseOnSelect onChange={(_, by) => change({ ...pick, by })}
            renderInput={(params) => <TextField {...params} label="A line for each" placeholder={pick.by.length ? '' : 'All in one line'} />} sx={{ minWidth: 220, flex: '0 1 auto' }} />
          {pick.where.map((f, i) => (
            <FilterChip key={`${f.label}-${i}`} filter={f} values={values[f.label] ?? []} color={look.frame}
              onChange={(next) => change({ ...pick, where: next ? pick.where.map((w, n) => (n === i ? next : w)) : pick.where.filter((_, n) => n !== i) })} />
          ))}
          <AddFilter options={metric.labels.filter((l) => !pick.where.some((f) => f.label === l))} values={values} onAdd={(f) => change({ ...pick, where: [...pick.where, f] })} />
        </Box>
      )}

      {(editing || pick) && (
        <Box>
          {editing ? (
            <Box>
              {hand && <Typography variant="caption" color="text.secondary" sx={{ display: 'block', mb: 0.5 }}>Written by hand. Choosing a metric above starts again.</Typography>}
              <Box sx={{ border: 1, borderColor: wrong ? look.attention : 'divider' }}>
                <Suspense fallback={<Box sx={{ height: 72 }} />}>
                  {source === 'logs'
                    ? <LogsQuery value={draft} onChange={setDraft} onRun={run} error={wrong && { message: wrong.message, offset: wrong.position ?? -1 }} completion={completion} />
                    : <MetricsEditor value={draft} onChange={setDraft} onRun={run} problem={wrong} names={names} />}
                </Suspense>
              </Box>
              <Box sx={{ display: 'flex', flexWrap: 'wrap', gap: 1, alignItems: 'center', mt: 0.75 }}>
                <Button size="small" variant="outlined" onClick={run} disabled={!draft.trim() || draft.trim() === (source === 'logs' ? q.logs : q.expr)}>Draw it</Button>
                {(hand || (source === 'logs' && q.logs)) && (
                  <TextField select size="small" label="Written as" value={q.unit} onChange={(e) => send({ ...q, unit: e.target.value as Unit })} sx={{ minWidth: 130 }}>
                    {units.map(([u, name]) => <MenuItem key={u} value={u}>{name}</MenuItem>)}
                  </TextField>
                )}
                {!hand && source === 'figures' && <Button size="small" onClick={() => setByHand(false)}>Hide the expression</Button>}
                {source === 'logs' && <Typography variant="caption" color="text.secondary">A LogsQL query that ends in stats: it is counted once for each step of the chart.</Typography>}
              </Box>
            </Box>
          ) : (
            <ButtonBase onClick={() => setByHand(true)} title="Write it by hand" sx={{ display: 'flex', maxWidth: '100%', gap: 0.75, color: 'text.secondary', '&:hover, &:focus-visible': { color: look.frame } }}>
              <NamedIcon name="code" sx={{ fontSize: 16 }} />
              <Box component="code" sx={{ fontSize: 12, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>{q.expr}</Box>
            </ButtonBase>
          )}
        </Box>
      )}

      {asked && (
        <Box sx={{ display: 'flex', flexWrap: 'wrap', gap: 1.25, alignItems: 'center' }}>
          <Choice label="Compare with" value={q.before} options={[['', 'Nothing'], ['1d', 'The day before'], ['1w', 'The week before']]} onChange={(v) => send({ ...q, before: v as Asked['before'] })} />
          <Choice label="Lines" value={q.stacked ? 'stacked' : ''} options={[['', 'Apart'], ['stacked', 'On each other']]} onChange={(v) => send({ ...q, stacked: v === 'stacked' })} />
          <Button size="small" onClick={() => {
            setByHand(false)
            setSource('figures')
            send(blank)
          }} sx={{ color: 'text.secondary' }}>Clear</Button>
        </Box>
      )}
    </Stack>
  )
}

function Choice({ label, value, options, onChange }: { label: string; value: string; options: [string, ReactNode][]; onChange: (v: string) => void }) {
  return (
    <Box sx={{ display: 'flex', flexWrap: 'wrap', alignItems: 'center', gap: 0.75 }}>
      <Typography variant="caption" color="text.secondary">{label}</Typography>
      {options.map(([v, name]) => <Chip key={v} size="small" variant="outlined" color={v === value ? 'primary' : 'default'} aria-pressed={v === value} label={name} onClick={() => v !== value && onChange(v)} />)}
    </Box>
  )
}

const say = (f: Filter, values: Value[]) => {
  const names = f.values.map((v) => values.find((x) => x.value === v)?.name ?? v)
  return `${labelOf(f.label)} ${f.not ? 'is not' : 'is'} ${names.length > 2 ? `${names[0]} or ${names.length - 1} more` : names.join(' or ')}`
}

function FilterChip({ filter, values, color, onChange }: { filter: Filter; values: Value[]; color: string; onChange: (f?: Filter) => void }) {
  const [at, setAt] = useState<HTMLElement | null>(null)
  return (
    <>
      <Chip label={say(filter, values)} onClick={(e) => setAt(e.currentTarget)} onDelete={() => onChange(undefined)} sx={{ bgcolor: alpha(color, 0.12) }} />
      <Popover open={!!at} anchorEl={at} onClose={() => setAt(null)} anchorOrigin={{ vertical: 'bottom', horizontal: 'left' }}>
        <Values filter={filter} values={values} onChange={(f) => (f.values.length ? onChange(f) : onChange(undefined))} />
      </Popover>
    </>
  )
}

function Values({ filter, values, onChange }: { filter: Filter; values: Value[]; onChange: (f: Filter) => void }) {
  return (
    <Stack spacing={1.25} sx={{ p: 1.5, width: 340, maxWidth: '90vw' }}>
      <Choice label={labelOf(filter.label)} value={filter.not ? 'not' : ''} options={[['', 'is'], ['not', 'is not']]} onChange={(v) => onChange({ ...filter, not: v === 'not' })} />
      <Autocomplete multiple size="small" disableCloseOnSelect autoHighlight openOnFocus options={values.map((v) => v.value)} value={filter.values} getOptionLabel={(v) => values.find((x) => x.value === v)?.name ?? v}
        noOptionsText="No figures in the last day" onChange={(_, next) => onChange({ ...filter, values: next })} renderInput={(params) => <TextField {...params} autoFocus label={labelOf(filter.label)} />} />
    </Stack>
  )
}

function AddFilter({ options, values, onAdd }: { options: string[]; values: Record<string, Value[]>; onAdd: (f: Filter) => void }) {
  const [at, setAt] = useState<HTMLElement | null>(null)
  const [draft, setDraft] = useState<Filter | null>(null)
  if (!options.length) return null
  const close = () => {
    setAt(null)
    if (draft?.values.length) onAdd(draft)
    setDraft(null)
  }
  return (
    <>
      <Button size="small" startIcon={<NamedIcon name="filter_list" sx={{ fontSize: 18 }} />} onClick={(e) => setAt(e.currentTarget)}>Only…</Button>
      <Popover open={!!at} anchorEl={at} onClose={close} anchorOrigin={{ vertical: 'bottom', horizontal: 'left' }}>
        {draft ? (
          <Box>
            <Values filter={draft} values={values[draft.label] ?? []} onChange={setDraft} />
            <Box sx={{ px: 1.5, pb: 1.5 }}><Button size="small" variant="outlined" disabled={!draft.values.length} onClick={close}>Done</Button></Box>
          </Box>
        ) : options.map((l) => <MenuItem key={l} onClick={() => setDraft({ label: l, not: false, values: [] })}>{labelOf(l)}</MenuItem>)}
      </Popover>
    </>
  )
}
