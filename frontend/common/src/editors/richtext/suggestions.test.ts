import { test } from 'node:test'
import assert from 'node:assert/strict'
import { Schema, type Node } from 'prosemirror-model'
import { schema as basic } from 'prosemirror-schema-basic'
import { EditorState, TextSelection } from 'prosemirror-state'
import { rejectedText, resolveSuggestions, suggestEdit, suggestionsOf } from './suggestions.ts'

const suggestionAttrs = { author: { default: '' }, name: { default: '' }, time: { default: 0 }, id: { default: '' } }
const schema = new Schema({
  nodes: basic.spec.nodes,
  marks: basic.spec.marks.append({
    insertion: { attrs: suggestionAttrs, inclusive: false },
    deletion: { attrs: suggestionAttrs, inclusive: false },
  }),
})

const p = (text: string) => schema.node('paragraph', null, text ? [schema.text(text)] : [])
const stateOf = (...texts: string[]) => EditorState.create({ doc: schema.node('doc', null, texts.map(p)) })
let n = 0
const newId = () => `s${++n}`
const ana = { id: '7', name: 'Ana' }
const bo = { id: '8', name: 'Bo' }

// The text with each suggestion shown: [+added+] and [-removed-]
function shown(doc: Node): string {
  const parts: string[] = []
  doc.forEach((block) => {
    let t = ''
    block.forEach((c) => {
      const ins = c.marks.some((m) => m.type.name === 'insertion')
      const del = c.marks.some((m) => m.type.name === 'deletion')
      const text = c.text ?? ''
      t += ins && del ? `[+-${text}-+]` : ins ? `[+${text}+]` : del ? `[-${text}-]` : text
    })
    parts.push(t)
  })
  return parts.join('|')
}

// Applies what a person did, as suggesting mode records it
function suggest(state: EditorState, author: typeof ana, edit: (s: EditorState) => import('prosemirror-state').Transaction): EditorState {
  const tr = suggestEdit(state, edit(state), author, 1000, newId)
  assert.ok(tr, 'the edit is a suggestion')
  return state.apply(tr)
}
const at = (s: EditorState, pos: number) => s.apply(s.tr.setSelection(TextSelection.create(s.doc, pos)))
const typeAt = (pos: number, text: string) => (s: EditorState) => at(s, pos).tr.insertText(text, pos)
const remove = (from: number, to: number) => (s: EditorState) => s.tr.delete(from, to)

test('typing suggests an insertion, extended as one suggestion', () => {
  let s = stateOf('The fox')
  s = suggest(s, ana, typeAt(5, 'q'))
  s = suggest(s, ana, (st) => st.tr.insertText('uick ', st.selection.from))
  assert.equal(shown(s.doc), 'The [+quick +]fox')
  const all = suggestionsOf(s.doc)
  assert.equal(all.length, 1)
  assert.deepEqual([all[0].kind, all[0].author, all[0].text], ['insertion', '7', 'quick '])
  assert.equal(rejectedText(s.doc), 'The fox')
})

test('deleting marks text, and deleting one\'s own suggested text removes it', () => {
  let s = stateOf('The quick fox')
  s = suggest(s, ana, remove(5, 11))
  assert.equal(shown(s.doc), 'The [-quick -]fox')
  assert.equal(rejectedText(s.doc), 'The quick fox')
  s = suggest(s, ana, typeAt(1, 'Oh '))
  assert.equal(shown(s.doc), '[+Oh +]The [-quick -]fox')
  s = suggest(s, ana, remove(1, 4))
  assert.equal(shown(s.doc), 'The [-quick -]fox')
})

test('Backspace leaves the cursor before what it marked, Delete after', () => {
  let s = at(stateOf('abc'), 3)
  s = suggest(s, ana, (st) => st.tr.delete(2, 3))
  assert.equal(s.selection.head, 2)
  // Delete on marked text steps over it
  s = at(s, 2)
  s = suggest(s, ana, (st) => st.tr.delete(2, 3))
  assert.equal(shown(s.doc), 'a[-b-]c')
  assert.equal(s.selection.head, 3)
  s = suggest(s, ana, (st) => st.tr.delete(3, 4))
  assert.equal(shown(s.doc), 'a[-bc-]')
  assert.equal(s.selection.head, 4)
})

test('formatting and splitting blocks are not suggestions', () => {
  const s = stateOf('The fox')
  assert.ok(suggestEdit(s, s.tr.addMark(1, 4, schema.marks.strong.create()), ana, 1, newId) === null)
  assert.ok(suggestEdit(s, s.tr.split(3), ana, 1, newId) === null)
})

// Two authors overlap: Ana suggests "quick brown", Bo suggests removing
// "brown fox" (part of Ana's text and the original)
function overlapping(): EditorState {
  let s = stateOf('The fox')
  s = suggest(s, ana, typeAt(5, 'quick brown '))
  assert.equal(shown(s.doc), 'The [+quick brown +]fox')
  s = suggest(s, bo, remove(11, 20))
  assert.equal(shown(s.doc), 'The [+quick +][+-brown -+][-fox-]')
  return s
}

test('accepting one author keeps the other\'s suggestions', () => {
  let s = overlapping()
  s = s.apply(resolveSuggestions(s, true, (x) => x.author === '7')!)
  assert.equal(shown(s.doc), 'The quick [-brown fox-]')
  assert.equal(suggestionsOf(s.doc).length, 1)
  s = s.apply(resolveSuggestions(s, false, () => true)!)
  assert.equal(shown(s.doc), 'The quick brown fox')
})

test('rejecting an insertion takes another\'s deletion inside it along', () => {
  let s = overlapping()
  s = s.apply(resolveSuggestions(s, false, (x) => x.author === '7')!)
  assert.equal(shown(s.doc), 'The [-fox-]')
  s = s.apply(resolveSuggestions(s, true, () => true)!)
  assert.equal(shown(s.doc), 'The ')
})

test('accepting a deletion over an insertion removes the text', () => {
  let s = overlapping()
  s = s.apply(resolveSuggestions(s, true, (x) => x.author === '8')!)
  assert.equal(shown(s.doc), 'The [+quick +]')
  assert.ok(resolveSuggestions(s, true, (x) => x.author === '8') === null)
})

test('one change is accepted alone', () => {
  let s = stateOf('one two three')
  s = suggest(s, ana, remove(1, 5))
  s = suggest(s, ana, typeAt(14, ' four'))
  const [first] = suggestionsOf(s.doc)
  s = s.apply(resolveSuggestions(s, true, (x) => x.id === first.id)!)
  assert.equal(shown(s.doc), 'two three[+ four+]')
})
