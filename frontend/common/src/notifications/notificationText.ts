// The notification centre's logic (forge 26e-2), free of React so it is
// tested with node --test: which notifications are new since the last
// look, and how long ago one was sent.

export interface Notification {
  _id: string
  title?: string
  body?: string
  link?: string
  kind?: string
  app?: string
  read?: boolean
  created?: string
  // One button (forge 49c-2): a command of the sending app, sent as the
  // recipient, such as Done on a step an agent gave them
  action?: { title?: string; command?: string; target?: string; args?: unknown }
}

// fresh are the unread notifications not in seen, oldest first; seen then
// holds every id given. The first call (seen undefined) finds none, so a
// page that opens with notifications waiting does not toast them all.
export function fresh(list: readonly Notification[], seen: Set<string> | undefined): { fresh: Notification[]; seen: Set<string> } {
  const next = new Set(list.map((n) => n._id))
  if (!seen) return { fresh: [], seen: next }
  const out = list.filter((n) => !n.read && !seen.has(n._id))
  out.sort((a, b) => (a.created ?? '').localeCompare(b.created ?? ''))
  return { fresh: out, seen: new Set([...seen, ...next]) }
}

// ago says how long ago a time was, shortly: now, 5m, 3h, 2d, else the date.
export function ago(when: string | undefined, now: number = Date.now()): string {
  if (!when) return ''
  const t = Date.parse(when)
  if (Number.isNaN(t)) return ''
  const s = Math.max(0, Math.round((now - t) / 1000))
  if (s < 60) return 'now'
  if (s < 3600) return `${Math.floor(s / 60)}m`
  if (s < 86400) return `${Math.floor(s / 3600)}h`
  if (s < 7 * 86400) return `${Math.floor(s / 86400)}d`
  return new Date(t).toLocaleDateString()
}

// countOf reads notifications.count's result: {groups: [{values: {count}}]}.
export function countOf(v: unknown): number {
  const groups = (v as { groups?: { values?: { count?: number } }[] } | undefined)?.groups
  const n = groups?.[0]?.values?.count
  return typeof n === 'number' ? n : 0
}

// Quiet times (forge 26l-3c): while a person is on Do not disturb or away,
// new notifications are held, neither toasted nor shown by the browser,
// and given once when the quiet time ends.

// quiet says whether a person's state holds notifications
export function quiet(state: string | undefined): boolean {
  return state === 'dnd' || state === 'away'
}

// deliver splits fresh notifications into those to show now and those to
// hold, adding to what is already held
export function deliver(fresh: readonly Notification[], paused: boolean, held: readonly Notification[]): { show: Notification[]; held: Notification[] } {
  if (paused) {
    const ids = new Set(held.map((n) => n._id))
    return { show: [], held: [...held, ...fresh.filter((n) => !ids.has(n._id))] }
  }
  return { show: [...fresh], held: [...held] }
}

// released is what to show once a quiet time ends: the held notifications
// still unread in the current list, as the one notification when only one
// is, else one summary naming how many (its body their titles); undefined
// when none is left
export function released(held: readonly Notification[], list: readonly Notification[]): Notification | undefined {
  const read = new Set(list.filter((n) => n.read).map((n) => n._id))
  const left = held.filter((n) => !read.has(n._id) && !n.read)
  if (left.length === 0) return undefined
  if (left.length === 1) return left[0]
  const titles = left.map((n) => n.title).filter(Boolean)
  return {
    _id: `held-${left[left.length - 1]._id}`,
    title: `${left.length} notifications while you were not disturbed`,
    body: titles.slice(0, 3).join(' · ') + (titles.length > 3 ? ` and ${titles.length - 3} more` : ''),
  }
}
