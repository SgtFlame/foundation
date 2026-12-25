// Search by meaning in the lists a browser holds (forge 89i): off until
// someone turns it on, since each search asks the embedding model; the
// choice is this browser's, for every list.

import { useEffect, useState, useSyncExternalStore } from 'react'
import { Embed } from '../services/Embed.ts'
import { useCan } from '../session/permissions.ts'
import { closest, type SearchDoc } from './listIndex.ts'

const key = 'foundation.search.meaning'
const pause = 350 // ms without typing before the model is asked
const shortest = 3 // letters
const maxItems = 1000 // as the server takes
const maxText = 400 // characters of an item

let on = read()
const listeners = new Set<() => void>()

function read(): boolean {
  try {
    return localStorage.getItem(key) === 'on'
  } catch {
    return false
  }
}

function setOn(next: boolean) {
  on = next
  try {
    localStorage.setItem(key, next ? 'on' : 'off')
  } catch {
    // private windows: it lasts until the page is closed
  }
  for (const l of listeners) l()
}

function subscribe(l: () => void) {
  listeners.add(l)
  return () => listeners.delete(l)
}

export interface Meaning {
  allowed: boolean // whether this person may use it, so whether to offer it
  on: boolean
  toggle: () => void
  busy: boolean
  problem?: string
  ids: readonly string[] // what it found for the query, best first
}

interface Answer {
  asked: string
  ids: string[]
  problem?: string
}

const none: string[] = []

const textOf = (d: SearchDoc) => [d.title, d.keywords, d.text].filter(Boolean).join('. ').slice(0, maxText)

// useMeaning finds the items closest in meaning to the query, once typing
// pauses; docs is only read while it is on and something is typed
export function useMeaning(query: string, docs: readonly SearchDoc[]): Meaning {
  const enabled = useSyncExternalStore(subscribe, () => on)
  const allowed = useCan()('retrieval.read')
  const [answer, setAnswer] = useState<Answer>()
  const typed = query.trim()
  const wanted = allowed && enabled && typed.length >= shortest && docs.length > 0
  const asked = wanted ? JSON.stringify([typed, docs.map((d) => [d.id, textOf(d)])]) : ''

  useEffect(() => {
    if (!asked) return
    const abort = new AbortController()
    const timer = setTimeout(async () => {
      const [q, items] = JSON.parse(asked) as [string, [string, string][]]
      try {
        // A list longer than one request may hold is asked about in several
        const parts = Array.from({ length: Math.ceil(items.length / maxItems) }, (_, i) => items.slice(i * maxItems, (i + 1) * maxItems))
        const found = await Promise.all(parts.map((part) => Embed.rank({ query: q, items: part.map(([id, text]) => ({ id, text })) }, abort.signal)))
        setAnswer({ asked, ids: closest(found.map((f) => f.matches ?? [])) })
      } catch (err) {
        if (!abort.signal.aborted) setAnswer({ asked, ids: [], problem: err instanceof Error ? err.message : String(err) })
      }
    }, pause)
    return () => {
      clearTimeout(timer)
      abort.abort()
    }
  }, [asked])

  const mine = asked !== '' && answer?.asked === asked ? answer : undefined
  return {
    allowed,
    on: enabled,
    toggle: () => setOn(!enabled),
    busy: wanted && !mine,
    problem: mine?.problem,
    ids: mine?.ids ?? none,
  }
}
