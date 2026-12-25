import assert from 'node:assert/strict'
import { test } from 'node:test'
import { entryOf, notLoaded, replaced } from './staleBuild.ts'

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
