// The viewer's time zone (forge 26l-1): the browser's until a profile
// gives one (26l-2 calls setViewerZone), read by every stamp and day
// divider through useViewerZone, so they all change together.

import { useSyncExternalStore } from 'react'

const browserZone = (() => {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC'
  } catch {
    return 'UTC'
  }
})()

let zone = browserZone
const listeners = new Set<() => void>()

// browserTimeZone is this computer's zone
export function browserTimeZone(): string {
  return browserZone
}

// viewerZone is the zone times are shown in
export function viewerZone(): string {
  return zone
}

// setViewerZone shows times in another zone; empty goes back to the
// browser's
export function setViewerZone(next: string | undefined) {
  const z = next || browserZone
  if (z === zone) return
  zone = z
  listeners.forEach((l) => l())
}

function subscribe(l: () => void) {
  listeners.add(l)
  return () => listeners.delete(l)
}

export function useViewerZone(): string {
  return useSyncExternalStore(subscribe, viewerZone)
}

// One minute ticker for every stamp that reads the clock (relative times,
// Today turning into Yesterday), so a long list keeps one timer
let now = Date.now()
const ticks = new Set<() => void>()
let timer: ReturnType<typeof setInterval> | undefined

function subscribeTick(l: () => void) {
  ticks.add(l)
  if (!timer) {
    timer = setInterval(() => {
      now = Date.now()
      ticks.forEach((t) => t())
    }, 60_000)
  }
  return () => {
    ticks.delete(l)
    if (ticks.size === 0 && timer) {
      clearInterval(timer)
      timer = undefined
    }
  }
}

// useMinute is the time, moving once a minute
export function useMinute(): number {
  return useSyncExternalStore(subscribeTick, () => now)
}
