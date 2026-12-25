import assert from 'node:assert/strict'
import { test } from 'node:test'
import { due, entryOf, notLoaded, replaced, textOf, versionOf } from './staleBuild.ts'

const page = (entry: string) => `<!doctype html><html><head><link rel="icon" href="/favicon.svg">
<script type="module" crossorigin src="${entry}"></script></head><body><div id="root"></div></body></html>`

test('a build is known by its entry script', () => {
  assert.equal(entryOf(page('/assets/index-a1.js')), '/assets/index-a1.js')
  assert.equal(entryOf('<html>down for maintenance</html>'), '')
})

test('only another build asks for a reload', () => {
  assert.equal(replaced('/assets/index-a1.js', page('/assets/index-b2.js')), true)
  assert.equal(replaced('/assets/index-a1.js', page('/assets/index-a1.js')), false)
  assert.equal(replaced('/assets/index-a1.js', '<html>down for maintenance</html>'), false)
  assert.equal(replaced('/assets/index-a1.js', ''), false)
})

test("every browser's words for a file that did not load", () => {
  assert.ok(notLoaded('error loading dynamically imported module: https://x/assets/AppPanels-6Z.js'))
  assert.ok(notLoaded('Failed to fetch dynamically imported module: https://x/a.js'))
  assert.ok(notLoaded('Importing a module script failed.'))
  assert.ok(!notLoaded('x is not a function'))
})

test('a build may name its version, for the person to read', () => {
  assert.equal(versionOf('<meta name="axiom-version" content="0.3.10"><meta name="viewport" content="x">'), '0.3.10')
  assert.equal(versionOf(page('/assets/index-a1.js')), '')
  assert.match(textOf('0.3.10', false), /^Axiom has been updated to version 0\.3\.10\. Reload/)
  assert.match(textOf('', true), /^Axiom has been updated\. Part of this page/)
})

test('a page asks each minute after its connection returned, else seldom', () => {
  const m = 60_000
  const now = 1000 * m
  assert.equal(due(now, now - m, now - 5 * m, -Infinity), true)
  assert.equal(due(now, now - m / 2, now - 5 * m, -Infinity), false)
  assert.equal(due(now, now - m, now - 21 * m, -Infinity), false)
  assert.equal(due(now, now - 15 * m, -Infinity, -Infinity), true)
})

test('Later keeps the bar away until its time is over', () => {
  const m = 60_000
  const now = 1000 * m
  assert.equal(due(now, now - 30 * m, now - m, now + 1), false)
  assert.equal(due(now, now - 30 * m, now - m, now), true)
})
