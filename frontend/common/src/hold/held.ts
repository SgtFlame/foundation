// What an administrator decides about a restored server's work before
// letting it run (forge 23d-7d; backend/features/hold/release).

export interface HoldState {
  held: boolean
  since?: string
}

export interface HeldJob {
  tenant: string
  id: string
  app?: string
  graph: string
  trigger?: string
  // its short inputs, which tell two jobs of one graph apart
  about?: string
  status: string
  at: string
  enqueuedAt: string
  attempts: number
}

export interface HeldSchedule {
  tenant: string
  app: string
  trigger: string
  times: number
  last: string
}

export interface HeldTenant {
  tenant: string
  name: string
  jobs: HeldJob[]
  schedules: HeldSchedule[]
}

export interface Listing {
  since: string
  tenants: HeldTenant[]
}

export interface ReleaseResult {
  released: boolean
  held?: Listing
}

export type Verdict = 'run' | 'cancel'

// By tenant and job, or tenant and schedule
export type Verdicts = Record<string, Verdict>
export type Once = Record<string, boolean>

export const jobKey = (j: HeldJob) => `${j.tenant}|${j.id}`
export const scheduleKey = (s: HeldSchedule) => `${s.tenant}|${s.app}/${s.trigger}`

const jobsOf = (l: Listing) => l.tenants.flatMap((t) => t.jobs)

// undecided counts the jobs nobody has said anything about.
export function undecided(l: Listing, verdicts: Verdicts): number {
  return jobsOf(l).filter((j) => !verdicts[jobKey(j)]).length
}

export function decideAll(l: Listing, verdict: Verdict): Verdicts {
  return Object.fromEntries(jobsOf(l).map((j) => [jobKey(j), verdict]))
}

export function choices(l: Listing, verdicts: Verdicts, once: Once) {
  return l.tenants.map((t) => ({
    tenant: t.tenant,
    run: t.jobs.filter((j) => verdicts[jobKey(j)] === 'run').map((j) => j.id),
    cancel: t.jobs.filter((j) => verdicts[jobKey(j)] === 'cancel').map((j) => j.id),
    once: t.schedules.filter((s) => once[scheduleKey(s)]).map((s) => `${s.app}/${s.trigger}`),
  }))
}

// jobTitle names a job by what a person may know of it.
export function jobTitle(j: HeldJob): string {
  if (j.trigger) return j.app ? `${j.app}: ${j.trigger}` : j.trigger
  return j.graph
}

export const statusText = (status: string) =>
  status === 'running' ? 'was running at the backup' : status === 'retrying' ? 'was waiting to try again' : 'was waiting'
