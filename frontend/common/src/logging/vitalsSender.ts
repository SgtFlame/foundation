// Reports what vitals.ts counted over the live call monitoring.vitals, once
// a minute and when the page is hidden (forge 72e-2).

import { live } from '../live/LiveConnection.ts'
import { counted, tally, took } from './vitals.ts'
import { log } from './Logger.ts'

const every = 60_000
const apart = 31_000 // the server ignores a connection's reports closer than 30 s

const logger = log.In('logs').Tags('vitals')

let last = 0
let refused = false

async function send(tenant?: string) {
  if (refused || live.getStatus() !== 'open' || Date.now() - last < apart) return
  const rows = tally.take()
  if (rows.length === 0) return
  last = Date.now()
  try {
    await live.call('monitoring.vitals', { rows }, () => undefined, undefined, tenant)
  } catch (err) {
    const status = (err as { status?: number }).status ?? 0
    if (status === 0 || status === 429) tally.keep(rows)
    else refused = status === 404 // an older server
    logger.fromError(err).debug('the measurements were not taken')
  }
}

let started = false

// Starts reporting once there is a session. of names the tenant a guest's
// reports are for; nothing is sent while it gives none
export function startVitals(of?: () => string | undefined) {
  if (started) return
  started = true
  const report = () => {
    const tenant = of?.()
    if (!of || tenant) void send(tenant)
  }
  setInterval(report, every)
  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState === 'hidden') report()
  })
  window.addEventListener('error', () => counted('error'))
  window.addEventListener('unhandledrejection', () => counted('error'))
  // Only Chromium's browsers tell of long tasks
  if (typeof PerformanceObserver !== 'undefined' && PerformanceObserver.supportedEntryTypes?.includes('longtask')) {
    new PerformanceObserver((list) => {
      for (const e of list.getEntries()) if (e.duration > 200) took('blocked', performance.now() - e.duration)
    }).observe({ type: 'longtask' })
  }
}
