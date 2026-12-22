import { test } from 'node:test'
import assert from 'node:assert/strict'
import { choices, decideAll, jobKey, jobTitle, undecided, type HeldJob, type Listing } from './held.ts'

const job = (tenant: string, id: string, more: Partial<HeldJob> = {}): HeldJob =>
  ({ tenant, id, graph: 'g', status: 'queued', at: '2026-12-22T14:00:00Z', enqueuedAt: '2026-12-22T13:00:00Z', attempts: 0, ...more })

const listing: Listing = {
  since: '2026-12-22T13:30:00Z',
  tenants: [
    { tenant: '1', name: 'Default', jobs: [job('1', 'a'), job('1', 'b')], schedules: [{ tenant: '1', app: 'mail', trigger: 'sync', times: 9, last: '2026-12-22T14:00:00Z' }] },
    { tenant: '7', name: 'Acme', jobs: [job('7', 'a')], schedules: [] },
  ],
}

test('the same job id in two tenants is decided twice', () => {
  const v = { [jobKey(listing.tenants[0].jobs[0])]: 'run' as const }
  assert.equal(undecided(listing, v), 2)
  assert.equal(undecided(listing, decideAll(listing, 'cancel')), 0)
})

test('choices name each job once and only the schedules asked for', () => {
  const v = { ...decideAll(listing, 'cancel'), '1|a': 'run' as const }
  assert.deepEqual(choices(listing, v, {}), [
    { tenant: '1', run: ['a'], cancel: ['b'], once: [] },
    { tenant: '7', run: [], cancel: ['a'], once: [] },
  ])
  assert.deepEqual(choices(listing, v, { '1|mail/sync': true })[0].once, ['mail/sync'])
})

test('a job is named by its trigger, else its graph', () => {
  assert.equal(jobTitle(job('1', 'a')), 'g')
  assert.equal(jobTitle(job('1', 'a', { app: 'mail', trigger: 'sync' })), 'mail: sync')
})
