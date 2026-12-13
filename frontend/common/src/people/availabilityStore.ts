// Availability for many names at once (forge 26l-3b): every PeopleName on
// screen asks for its person, and the store follows people.availability
// over all of them in chunks of 50 (the query's limit), so a channel of a
// hundred messages holds two subscriptions, not a hundred.

import { useEffect, useSyncExternalStore } from 'react'
import { live } from '../live/LiveConnection.ts'
import { applyDelta, useLiveTenant } from '../live/useQuery.ts'
import type { Availability } from './usePeople.ts'

const Chunk = 50
const wanted = new Map<string, number>()
const chunks = new Map<string, { users: string[]; data?: { people: Availability[] }; stop: () => void }>()
let byUser = new Map<string, Availability>()
const listeners = new Set<() => void>()
let timer: ReturnType<typeof setTimeout> | undefined
// The chunks the last reconcile wants
let current = new Set<string>()

function dropUnwanted() {
  for (const [k, old] of chunks) if (!current.has(k)) {
    old.stop()
    chunks.delete(k)
  }
}

function publish() {
  const next = new Map<string, Availability>()
  for (const c of chunks.values()) for (const p of c.data?.people ?? []) next.set(p.user, p)
  byUser = next
  listeners.forEach((l) => l())
}

function reconcile() {
  timer = undefined
  const ids = [...wanted.keys()].sort()
  const keys = new Set<string>()
  let created = false
  current = keys
  for (let i = 0; i < ids.length; i += Chunk) {
    const users = ids.slice(i, i + Chunk)
    const key = users.join(',')
    keys.add(key)
    if (chunks.has(key)) continue
    created = true
    const c: { users: string[]; data?: { people: Availability[] }; stop: () => void } = { users, stop: () => {} }
    chunks.set(key, c)
    c.stop = live.subscribe('people.availability', { users }, {
      onSnapshot: (data) => {
        c.data = data as { people: Availability[] }
        // the chunks this one replaces go once it has its data
        dropUnwanted()
        publish()
      },
      onChange: (delta) => {
        c.data = applyDelta(c.data, delta)
        publish()
      },
      onError: () => {},
    })
  }
  if (!created) {
    // nothing new to wait for: drop the chunks no longer wanted now
    dropUnwanted()
    publish()
  }
}

function schedule() {
  if (!timer) timer = setTimeout(reconcile, 50)
}

function subscribe(l: () => void) {
  listeners.add(l)
  return () => listeners.delete(l)
}

// useStatusOf is a person's availability, shared with every other name on
// screen; undefined while it loads or without the People app, and in a
// page of another tenant (a guest's channel, forge 68g-2), which shows none
export function useStatusOf(who: string | undefined): Availability | undefined {
  const user = useLiveTenant() ? undefined : who
  useEffect(() => {
    if (!user) return
    wanted.set(user, (wanted.get(user) ?? 0) + 1)
    schedule()
    return () => {
      const n = (wanted.get(user) ?? 1) - 1
      if (n > 0) wanted.set(user, n)
      else {
        wanted.delete(user)
        schedule()
      }
    }
  }, [user])
  return useSyncExternalStore(subscribe, () => (user ? byUser.get(user) : undefined))
}
