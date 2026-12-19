import assert from 'node:assert/strict'
import { test } from 'node:test'
import { formatAnchor, parseAnchor, zoneRect } from './anchors.ts'

test('layout anchors read from their text and back', () => {
  const cases: [string, unknown][] = [
    ['tab:chat', { kind: 'tab', layout: 'main', tab: 'chat' }],
    ['tab:app:messaging:main#c42', { kind: 'tab', layout: 'main', tab: 'app:messaging:main', object: 'c42' }],
    ['tabset:active', { kind: 'tabset', layout: 'main', tabset: 'active' }],
    ['dock:main:right', { kind: 'dock', layout: 'main', tabset: 'main', side: 'right' }],
    ['dock:app:tasks:main:center', { kind: 'dock', layout: 'main', tabset: 'app:tasks:main', side: 'center' }],
    ['splitter:chat:left', { kind: 'splitter', layout: 'main', tabset: 'chat', side: 'left' }],
    ['maximize:active', { kind: 'maximize', layout: 'main', tabset: 'active' }],
    ['border:right', { kind: 'border', layout: 'main', border: 'right' }],
    ['layout:markdown-1/tab:source', { kind: 'tab', layout: 'markdown-1', tab: 'source' }],
    ['graph:triage/node:branch1/pin:out:true', { kind: 'node', graph: 'triage', node: 'branch1', pin: { dir: 'out', id: 'true' } }],
    ['graph:triage/edge:a->b', { kind: 'edge', graph: 'triage', from: 'a', to: 'b' }],
    ['editors:open-chat', { kind: 'mark', name: 'editors:open-chat' }],
    ['ui:lessons.new', { kind: 'mark', name: 'ui:lessons.new' }],
    ['composer', { kind: 'mark', name: 'composer' }],
  ]
  for (const [s, want] of cases) {
    const a = parseAnchor(s)
    assert.deepEqual(a, want, s)
    assert.equal(formatAnchor(a), s)
  }
})

test('malformed anchors say what is wrong', () => {
  for (const s of ['', 'dock:main', 'dock:main:middle', 'splitter:x:center', 'tab:', 'layout:x', 'layout:x/editors:y', 'graph:g', 'graph:g/node:n/pin:sideways:x', 'graph:g/edge:a']) {
    assert.throws(() => parseAnchor(s), undefined, s)
  }
})

test('dock zones are the outer quarters and the middle', () => {
  const r = { x: 0, y: 0, width: 400, height: 200 }
  assert.deepEqual(zoneRect(r, 'right'), { x: 300, y: 0, width: 100, height: 200 })
  assert.deepEqual(zoneRect(r, 'top'), { x: 0, y: 0, width: 400, height: 50 })
  assert.deepEqual(zoneRect(r, 'center'), { x: 100, y: 50, width: 200, height: 100 })
})
