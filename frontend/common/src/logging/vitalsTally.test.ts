import assert from 'node:assert/strict'
import { test } from 'node:test'
import { bucketOf, lastBucket, VitalsTally } from './vitalsTally.ts'

test('a bucket holds what took up to a quarter more than the one before', () => {
  assert.equal(bucketOf(0), 0)
  assert.equal(bucketOf(1), 0)
  assert.equal(bucketOf(1.2), 1)
  for (let n = 1; n <= lastBucket; n++) {
    assert.equal(bucketOf(1.25 ** n), n)
    assert.equal(bucketOf(1.25 ** (n - 1) * 1.01), n)
  }
  for (const ms of [-1, NaN, Infinity, 1.25 ** lastBucket * 1.01]) assert.equal(bucketOf(ms), undefined)
})

test('a report counts by thing, app and screen, and is taken once', () => {
  const t = new VitalsTally()
  t.time('click', 'mail', 'phone', 100)
  t.time('click', 'mail', 'phone', 101)
  t.time('click', 'mail', 'desktop', 10)
  t.time('click', 'mail', 'desktop', NaN)
  t.count('break', 'workbench', 'phone')
  assert.deepEqual(t.take(), [
    { what: 'click', app: 'mail', on: 'phone', times: { 21: 2 } },
    { what: 'click', app: 'mail', on: 'desktop', times: { 11: 1 } },
    { what: 'break', app: 'workbench', on: 'phone', count: 1 },
  ])
  assert.deepEqual(t.take(), [])
})

test('a report that did not arrive goes with the next', () => {
  const t = new VitalsTally()
  t.time('open', 'mail', 'phone', 100)
  t.count('error', 'workbench', 'phone')
  const lost = t.take()
  t.time('open', 'mail', 'phone', 100)
  t.keep(lost)
  assert.deepEqual(t.take(), [
    { what: 'open', app: 'mail', on: 'phone', times: { 21: 2 } },
    { what: 'error', app: 'workbench', on: 'phone', count: 1 },
  ])
})

test('what waits stays small', () => {
  const t = new VitalsTally()
  for (let i = 0; i < 500; i++) t.count('error', `app${i}`, 'phone')
  assert.equal(t.take().length, 100)
})
