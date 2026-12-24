import assert from 'node:assert/strict'
import { test } from 'node:test'
import { keptWhileHidden } from './hiddenList.ts'

// A row 1 of 80 px, and a list that knows it as such
const row = (height: number, shown: boolean) => ({ offsetHeight: height, getClientRects: () => (shown ? [{}] : []) }) as unknown as Element
const list = {
  options: { horizontal: false, getItemKey: (i: number) => i, estimateSize: () => 120 },
  itemSizeCache: new Map(),
  measurementsCache: [{ size: 50 }, { size: 80 }],
  indexFromElement: () => 1,
} as unknown as Parameters<typeof keptWhileHidden.measureElement>[2]
const hiddenEntry = { borderBoxSize: [{ blockSize: 0, inlineSize: 0 }] } as unknown as ResizeObserverEntry

test('a row in a hidden tab keeps the height it had', () => {
  assert.equal(keptWhileHidden.measureElement(row(0, false), hiddenEntry, list), 80)
  assert.equal(keptWhileHidden.measureElement(row(0, false), undefined, list), 80)
})

test('a row on screen is measured, also one that draws nothing', () => {
  assert.equal(keptWhileHidden.measureElement(row(95, true), undefined, list), 95)
  assert.equal(keptWhileHidden.measureElement(row(0, true), hiddenEntry, list), 0)
})
