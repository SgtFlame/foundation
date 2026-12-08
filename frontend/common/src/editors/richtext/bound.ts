// Bound blocks (forge 62m-1b): a page's boundTable (rows of an entity
// type) or boundFigure (one aggregate, alone or by group), live as the
// reader. The pure half, twin of the server's docs.Written and
// docs.CellText (backend/features/docs/Bound.go): the queries a binding
// runs and the values an editor writes back into the block, so the saved
// file and its derived Markdown follow the records. Kept free of the
// editor so node --test runs it.

import type { EntityField, EntityType } from '../../services/Entities.ts'
import type { AggregateRecordsRequest, FindRecordsRequest, RecordGroup } from '../../services/Records.ts'

export const boundTable = 'boundTable'
export const boundFigure = 'boundFigure'
export type BoundType = typeof boundTable | typeof boundFigure

export const defaultBoundRows = 20
export const maxBoundRows = 200

export type AggregateOp = 'count' | 'sum' | 'avg' | 'min' | 'max'

// A bound block's binding (docs.Binding)
export interface Binding {
  entity?: string
  where?: Record<string, unknown>
  filter?: FindRecordsRequest['filter']
  sort?: { field: string; desc?: boolean }[]
  columns?: string[]
  limit?: number
  status?: string
  groupBy?: string
  aggregates?: { op: AggregateOp; field?: string; as?: string }[]
}

// The values a block keeps (prosemirror.BoundWritten)
export interface BoundWritten {
  columns?: { id: string; name: string }[]
  rows?: { id: string; cells: string[] }[]
  more?: boolean
  value?: string
  groups?: { key: string; value: string }[]
  at?: string
}

type Row = Record<string, unknown>

const fieldOf = (t: EntityType | undefined, id: string | undefined): EntityField | undefined =>
  id ? t?.fields.find((f) => f.id === id && !f.hidden) : undefined

// A table's columns: its own, else the type's title field
export function columnsOf(b: Binding, t: EntityType | undefined): string[] {
  if (b.columns?.length) return b.columns
  return t?.titleField ? [t.titleField] : []
}

export function limitOf(b: Binding): number {
  return Math.min(b.limit && b.limit > 0 ? b.limit : defaultBoundRows, maxBoundRows)
}

// The live records.find a table runs
export function findRequest(b: Binding, t: EntityType): FindRecordsRequest {
  const columns = columnsOf(b, t)
  const fields = b.status && !columns.includes(b.status) ? [...columns, b.status] : [...columns]
  const expand = columns.filter((c) => fieldOf(t, c)?.type === 'relation')
  return {
    entity: b.entity ?? '', where: b.where, filter: b.filter, sort: b.sort, limit: limitOf(b), fields,
    ...(expand.length ? { expand } : {}),
  }
}

export function aggregatesOf(b: Binding): NonNullable<Binding['aggregates']> {
  return b.aggregates?.length ? b.aggregates : [{ op: 'count' }]
}

// The live records.aggregate a figure runs
export function aggregateRequest(b: Binding): AggregateRecordsRequest {
  return { entity: b.entity ?? '', where: b.where, filter: b.filter, groupBy: b.groupBy || undefined, aggregates: aggregatesOf(b) }
}

const str = (v: unknown): string => (v === undefined || v === null ? '' : typeof v === 'string' ? v : typeof v === 'object' ? JSON.stringify(v) : String(v))

function optionName(f: EntityField | undefined, id: string): string {
  return f?.options?.find((o) => o.id === id)?.name ?? id
}

export function titleOf(r: Row | undefined | null): string {
  if (!r) return ''
  for (const k of ['_title', 'title', 'name', 'displayName', 'username']) {
    const v = r[k]
    if (typeof v === 'string' && v) return v
  }
  return str(r._id)
}

// A value as a bound table shows it (docs.CellText): an option's name, a
// related record's title, Yes or No, money with its currency, items joined
export function cellText(f: EntityField | undefined, v: unknown, expanded?: unknown): string {
  if (v === undefined || v === null) return ''
  switch (f?.type) {
    case 'enum':
      return optionName(f, str(v))
    case 'multiEnum':
      return Array.isArray(v) ? v.map((id) => optionName(f, str(id))).join(', ') : str(v)
    case 'bool':
      return v === true ? 'Yes' : 'No'
    case 'money':
      if (f.currency) return `${str(v)} ${f.currency}`
      break
    case 'relation':
      if (expanded && typeof expanded === 'object') {
        return Array.isArray(expanded) ? expanded.map((m) => titleOf(m as Row)).join(', ') : titleOf(expanded as Row)
      }
      break
  }
  if (Array.isArray(v)) return v.map(str).join(', ')
  return str(v)
}

// An aggregate's value as a figure shows it
export function figureText(f: EntityField | undefined, op: AggregateOp, v: unknown): string {
  if (v === undefined || v === null) return op === 'count' || op === 'sum' ? '0' : '—'
  const s = str(v)
  return f?.type === 'money' && f.currency && op !== 'count' ? `${s} ${f.currency}` : s
}

// The name an aggregate's value has in a group: as, else op_field (count)
export function valueName(a: { op: AggregateOp; field?: string; as?: string }): string {
  return a.as || (a.field ? `${a.op}_${a.field}` : a.op)
}

// A table's written values from its live page
export function writtenTable(b: Binding, t: EntityType, records: Row[], next?: string): BoundWritten {
  const cols = columnsOf(b, t)
  return {
    columns: cols.map((id) => ({ id, name: fieldOf(t, id)?.name ?? id })),
    rows: records.map((r) => {
      const expanded = (r._expanded ?? {}) as Row
      return { id: str(r._id), cells: cols.map((c) => cellText(fieldOf(t, c), r[c], expanded[c])) }
    }),
    ...(next ? { more: true } : {}),
  }
}

// A figure's written values from its live groups
export function writtenFigure(b: Binding, t: EntityType, groups: RecordGroup[]): BoundWritten {
  const a = aggregatesOf(b)[0]
  const af = fieldOf(t, a.field)
  const value = (g?: RecordGroup) => figureText(af, a.op, g?.values?.[valueName(a)])
  if (!b.groupBy) return { value: value(groups[0]) }
  const gf = fieldOf(t, b.groupBy)
  return { groups: groups.map((g) => ({ key: cellText(gf, g.key), value: value(g) })) }
}

// Whether two written values are the same, whenever they were written
// (empty lists and a false more count as none)
export function sameWritten(a: BoundWritten | undefined, b: BoundWritten | undefined): boolean {
  return writtenKey(a) === writtenKey(b)
}

function writtenKey(w: BoundWritten | undefined): string {
  const rest = { ...(w ?? {}) } as Record<string, unknown>
  delete rest.at
  const keys = Object.keys(rest).filter((k) => {
    const v = rest[k]
    return !(v === undefined || v === false || v === '' || (Array.isArray(v) && v.length === 0))
  }).sort()
  return JSON.stringify(keys.map((k) => [k, rest[k]]))
}

// The fields a binding may name, for the source picker: the type's visible
// fields; a status must be an enum, a sum or average a number
export function pickable(t: EntityType | undefined, use: 'column' | 'status' | 'group' | 'measure'): EntityField[] {
  const visible = (t?.fields ?? []).filter((f) => !f.hidden)
  switch (use) {
    case 'status':
      return visible.filter((f) => f.type === 'enum')
    case 'group':
      return visible.filter((f) => ['enum', 'bool', 'text', 'relation', 'date'].includes(f.type))
    case 'measure':
      return visible.filter((f) => ['number', 'decimal', 'money'].includes(f.type) || (f.returns && ['number', 'decimal', 'money'].includes(f.returns)))
    default:
      return visible
  }
}
