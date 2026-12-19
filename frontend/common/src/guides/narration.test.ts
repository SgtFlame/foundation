import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { applyMark, check, clearMarks, estimateMs, fromText, insertPause, marksAt, newSegmentId, plainText, removeSpan, sentences, setText, type Narration, type Segment } from './narration.ts'

const seg = (spans: Segment['spans']): Segment => ({ id: 's1', spans })

test('check finds what ssml.Check finds (shared fixture)', () => {
  const url = new URL('../../../../backend/features/text/ssml/testdata/checks.json', import.meta.url)
  const cases = JSON.parse(readFileSync(url, 'utf8')) as { name: string; narration: Narration; problems: string[] }[]
  for (const c of cases) assert.deepEqual(check(c.narration).map((p) => p.path), c.problems, c.name)
})

test('applyMark marks a word and keeps the rest plain', () => {
  const s = applyMark(seg([{ text: 'Drag it right now.' }]), 8, 13, { emphasis: 'strong' })
  assert.deepEqual(s.spans, [{ text: 'Drag it ' }, { text: 'right', emphasis: 'strong' }, { text: ' now.' }])
  assert.equal(plainText(s), 'Drag it right now.')
  assert.deepEqual(marksAt(s, 9), { emphasis: 'strong' })
})

test('marks join, clear and override', () => {
  let s = applyMark(seg([{ text: 'one two three' }]), 0, 3, { rate: -20 })
  s = applyMark(s, 3, 7, { rate: -20 })
  assert.deepEqual(s.spans, [{ text: 'one two', rate: -20 }, { text: ' three' }])
  s = clearMarks(s, 0, 13)
  assert.deepEqual(s.spans, [{ text: 'one two three' }])
  s = applyMark(s, 0, 3, { sayAs: 'digits' })
  s = applyMark(s, 0, 3, { alias: 'won' })
  assert.deepEqual(s.spans[0], { text: 'one', alias: 'won' })
})

test('pauses go in at an offset and come out', () => {
  let s = insertPause(seg([{ text: 'Hello there.' }]), 6, 500)
  assert.deepEqual(s.spans, [{ text: 'Hello ' }, { breakMs: 500 }, { text: 'there.' }])
  s = removeSpan(s, 1)
  assert.deepEqual(s.spans, [{ text: 'Hello there.' }])
  assert.deepEqual(insertPause(seg([{ text: 'Hi.' }]), 3, 250).spans, [{ text: 'Hi.' }, { breakMs: 250 }])
})

test('setText keeps the marks of what did not change', () => {
  let s = applyMark(seg([{ text: 'Drag this tab to the right half.' }]), 21, 26, { emphasis: 'strong' })
  s = setText(s, 'Drag the tab to the right half.')
  assert.equal(plainText(s), 'Drag the tab to the right half.')
  assert.ok(s.spans.some((sp) => sp.text === 'right' && sp.emphasis === 'strong'))
  // typing inside a marked word extends it
  s = setText(s, 'Drag the tab to the rightmost half.')
  assert.ok(s.spans.some((sp) => sp.text === 'rightmost' && sp.emphasis === 'strong'))
  // deleting across a pause drops it
  let p = insertPause(seg([{ text: 'Hello there.' }]), 6, 500)
  p = setText(p, 'Hello.')
  assert.deepEqual(p.spans, [{ text: 'Hello.' }])
  assert.deepEqual(setText(seg([]), 'New').spans, [{ text: 'New' }])
})

test('sentences, ids and estimates', () => {
  assert.deepEqual(sentences('Drag this tab.  Then let go! Done'), ['Drag this tab.', 'Then let go!', 'Done'])
  const n = fromText('One. Two.')
  assert.deepEqual(n.segments.map((s) => s.id), ['s1', 's2'])
  assert.equal(newSegmentId(n), 's3')
  assert.equal(newSegmentId({ segments: [{ id: 's2', spans: [] }] }), 's3')
  assert.ok(estimateMs(seg([{ text: 'x'.repeat(30) }, { breakMs: 1000 }])) >= 2900)
})
