// What a browser has measured since its last report (forge 72e-2): how many
// times each thing took about how long, by app and kind of screen. Only
// counts are kept, so a report says nothing of what was on a page.

// The names a report may use; the server drops any other
// (features/monitoring/vitals/Vitals.go has the same)
export type VitalTime =
  | 'start' // until the workbench could be used
  | 'open' // an app or tab, until its content was drawn
  | 'click' // until the change it made showed
  | 'roundtrip' // to the server and back
  | 'return' // the connection, after a break
  | 'blocked' // the page did nothing else
export type VitalCount = 'error' | 'break'

export interface VitalRow {
  what: VitalTime | VitalCount
  app: string
  on: string // the kind of screen: phone, tablet or desktop
  times?: Record<string, number> // how many, by bucket
  count?: number
}

// Each bucket ends a quarter later than the one before: bucket n holds
// what took up to 1.25^n ms, the last about eleven minutes
export const lastBucket = 60
const longest = 1.25 ** lastBucket

// The bucket for ms; none for what no timer should say
export function bucketOf(ms: number): number | undefined {
  if (!Number.isFinite(ms) || ms < 0 || ms > longest) return undefined
  return Math.max(0, Math.ceil(Math.log(Math.max(ms, 1)) / Math.log(1.25) - 1e-9))
}

// How many rows wait at most, while nothing can be sent
const maxRows = 100

export class VitalsTally {
  private rows = new Map<string, VitalRow>()

  private row(what: VitalRow['what'], app: string, on: string): VitalRow | undefined {
    const key = `${what}|${app}|${on}`
    let r = this.rows.get(key)
    if (!r) {
      if (this.rows.size >= maxRows) return undefined
      this.rows.set(key, (r = { what, app, on }))
    }
    return r
  }

  time(what: VitalTime, app: string, on: string, ms: number) {
    const b = bucketOf(ms)
    const r = b === undefined ? undefined : this.row(what, app, on)
    if (!r) return
    r.times ??= {}
    r.times[b!] = (r.times[b!] ?? 0) + 1
  }

  count(what: VitalCount, app: string, on: string) {
    const r = this.row(what, app, on)
    if (r) r.count = (r.count ?? 0) + 1
  }

  // What there is to report, taken out
  take(): VitalRow[] {
    const out = [...this.rows.values()]
    this.rows.clear()
    return out
  }

  // Puts back a report that did not arrive
  keep(report: VitalRow[]) {
    for (const back of report) {
      const r = this.row(back.what, back.app, back.on)
      if (!r) continue
      for (const [b, n] of Object.entries(back.times ?? {})) {
        r.times ??= {}
        r.times[b] = (r.times[b] ?? 0) + n
      }
      if (back.count) r.count = (r.count ?? 0) + back.count
    }
  }
}
