// A query as React state: its snapshot, then its changes, until unmounted
// (documentation/Live.md › Queries are subscriptions).

import { createContext, useContext, useEffect, useState } from 'react'
import type { ServiceError } from '../services/http/client.ts'
import { live, type Delta, type Position } from './LiveConnection.ts'

// The tenant the queries and commands below it run in (forge 68g-1: a
// guest's channel names its tenant on every frame); the session's own
// when none is given
export const LiveTenant = createContext<string | undefined>(undefined)

export function useLiveTenant(): string | undefined {
  return useContext(LiveTenant)
}

export interface QueryState<T> {
  data?: T
  pos: Position
  loading: boolean
  error?: ServiceError
}

// Applies one change to a query's result
export function applyDelta<T>(data: T | undefined, delta: Delta): T {
  if (delta.list) {
    const obj = data as Record<string, unknown>
    const list = [...((obj?.[delta.list] as unknown[]) ?? [])]
    const from = delta.from ?? -1
    const index = delta.index ?? -1
    switch (delta.op) {
      case 'insert':
        list.splice(index, 0, delta.value)
        break
      case 'update':
        list[from] = delta.value
        break
      case 'move':
        list.splice(from, 1)
        list.splice(index, 0, delta.value)
        break
      case 'remove':
        list.splice(from, 1)
        break
    }
    return { ...obj, [delta.list]: list } as T
  }
  switch (delta.op) {
    case 'replace':
      return delta.value as T
    case 'upsert':
      return { ...(data as Record<string, unknown>), [delta.key ?? '']: delta.value } as T
    case 'remove': {
      const next = { ...(data as Record<string, unknown>) }
      delete next[delta.key ?? '']
      return next as T
    }
  }
  return data as T
}

// Subscribes to query with params while mounted; params are compared by
// their JSON, so a new object with the same values keeps the subscription
export function useQuery<T>(query: string | undefined, params: unknown = {}, options: { tenant?: string } = {}): QueryState<T> {
  const scoped = useLiveTenant()
  const tenant = options.tenant ?? scoped ?? ''
  const key = `${tenant}|${query ?? ''}|${JSON.stringify(params ?? {})}`
  // The state carries the key it is for, so a new query reads as loading
  // until its snapshot arrives
  const [state, setState] = useState<QueryState<T> & { key?: string }>({ pos: {}, loading: true })
  useEffect(() => {
    if (!query) return
    const rest = key.slice(key.indexOf('|') + 1)
    const params = JSON.parse(rest.slice(rest.indexOf('|') + 1)) as unknown
    return live.subscribe(query, params, {
      onSnapshot: (data, pos) => setState({ key, data: data as T, pos: { ...pos }, loading: false }),
      onChange: (delta, pos) =>
        setState((s) =>
          s.key === key
            ? { ...s, data: delta.op === 'reached' ? s.data : applyDelta(s.data, delta), pos: { ...s.pos, ...max(s.pos, pos) }, loading: false }
            : s,
        ),
      onError: (error) => setState({ key, pos: {}, loading: false, error }),
    }, tenant || undefined)
  }, [query, key, tenant])
  return state.key === key ? state : { pos: {}, loading: !!query }
}

function max(a: Position, b: Position): Position {
  const out: Position = {}
  for (const [k, v] of Object.entries(b)) out[k] = Math.max(v, a[k] ?? 0)
  return out
}
