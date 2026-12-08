import { test } from 'node:test'
import assert from 'node:assert/strict'
import * as Y from 'yjs'
import { Schema, Node } from 'prosemirror-model'
import { schema as basic } from 'prosemirror-schema-basic'
import { prosemirrorJSONToYXmlFragment, yXmlFragmentToProsemirrorJSON } from 'y-prosemirror'
import { EditorState } from 'prosemirror-state'
import { applySuggestions } from './suggestApply.ts'
import { rejectedText, resolveSuggestions, suggestionsOf } from './suggestions.ts'

const suggestionAttrs = { author: { default: '' }, name: { default: '' }, time: { default: 0 }, id: { default: '' } }
const schema = new Schema({
  nodes: basic.spec.nodes,
  marks: basic.spec.marks.append({
    insertion: { attrs: { ...suggestionAttrs, block: { default: false } }, inclusive: false },
    deletion: { attrs: suggestionAttrs, inclusive: false },
  }),
})

const by = { author: 'agent:7', name: 'Editor', time: 1000, id: 'round-1' }

function fragmentOf(content: unknown[]) {
  const doc = new Y.Doc()
  const f = doc.getXmlFragment('prosemirror')
  prosemirrorJSONToYXmlFragment(schema, { type: 'doc', content }, f)
  return f
}
const pmDoc = (f: Y.XmlFragment) => Node.fromJSON(schema, yXmlFragmentToProsemirrorJSON(f))

// The text with each suggestion shown: [+added+] and [-removed-]
function shown(doc: Node): string {
  const parts: string[] = []
  doc.forEach((block) => {
    let t = ''
    block.forEach((c) => {
      const ins = c.marks.some((m) => m.type.name === 'insertion')
      const del = c.marks.some((m) => m.type.name === 'deletion')
      const bold = c.marks.some((m) => m.type.name === 'strong')
      let text = c.text ?? ''
      if (bold) text = `*${text}*`
      t += ins ? `[+${text}+]` : del ? `[-${text}-]` : text
    })
    parts.push(t)
  })
  return parts.join('|')
}

const para = (...runs: unknown[]) => ({ type: 'paragraph', content: runs })
const text = (t: string, marks?: unknown[]) => (marks ? { type: 'text', text: t, marks } : { type: 'text', text: t })

test('a replacement is suggested in place, keeping the text as it reads', () => {
  const f = fragmentOf([para(text('The '), text('quick brown', [{ type: 'strong' }]), text(' fox.')), para(text('It jumps.'))])
  const before = rejectedText(pmDoc(f))
  assert.equal(applySuggestions(schema, f, [{ find: 'brown fox', replace: 'red fox' }], by), undefined)
  const doc = pmDoc(f)
  assert.equal(shown(doc), 'The *quick *[-*brown*-][- fox-][+*red fox*+].|It jumps.')
  assert.equal(rejectedText(doc), before)
  const s = suggestionsOf(doc).find((x) => x.kind === 'insertion')!
  assert.equal(s.author, 'agent:7')
  assert.equal(s.id, 'round-1.1')
})

test('finds follow the server\'s rules, all or none', () => {
  const f = fragmentOf([para(text('one two'), { type: 'hard_break' }, text('three')), para(text('two'), text(' four', [{ type: 'insertion', attrs: { id: 'x' } }]))])
  for (const [find, why] of [['two', 'occurs 2 times'], ['four', 'not in the document'], ['two three', 'not in the document'], ['', 'no text']]) {
    assert.match(applySuggestions(schema, f, [{ find, replace: 'x' }], by) ?? '', new RegExp(why))
  }
  const was = shown(pmDoc(f))
  assert.match(applySuggestions(schema, f, [{ find: 'one two', replace: '1 2' }, { find: 'missing' }], by) ?? '', /^edit 2:/)
  assert.equal(shown(pmDoc(f)), was)
})

test('blocks suggested whole are added after a block, and go whole when rejected', () => {
  const f = fragmentOf([para(text('Intro')), para(text('The end.'))])
  const before = rejectedText(pmDoc(f))
  const ins = { type: 'insertion', attrs: { ...by, block: true } }
  const blocks = [{ type: 'heading', attrs: { level: 2 }, content: [text('Dates', [ins])] }, para(text('Friday', [ins]))]
  assert.equal(applySuggestions(schema, f, [{ after: 'Intro', blocks }], by), undefined)
  let doc = pmDoc(f)
  assert.equal(shown(doc), 'Intro|[+Dates+]|[+Friday+]|The end.')
  assert.equal(doc.child(1).type.name, 'heading')
  assert.equal(rejectedText(doc), before)
  // Rejecting the round's suggestions removes the blocks, not just their text
  const state = EditorState.create({ doc })
  const tr = resolveSuggestions(state, false, (s) => s.id.startsWith('round-1'))!
  doc = tr.doc
  assert.equal(shown(doc), 'Intro|The end.')
})

test('a section\'s body is suggested replaced, as the server does', () => {
  const heading = (t: string, level = 2) => ({ type: 'heading', attrs: { level }, content: [text(t)] })
  const f = fragmentOf([heading('Where it stands'), para(text('Old status.')), heading('Still open'), para(text('Pricing.'))])
  const before = rejectedText(pmDoc(f))
  const ins = { type: 'insertion', attrs: { ...by, id: 'round-1.1', block: true } }
  assert.equal(applySuggestions(schema, f, [{ section: 'Where it stands', blocks: [para(text('New status.', [ins]))] }], by), undefined)
  const doc = pmDoc(f)
  assert.equal(shown(doc), 'Where it stands|[-Old status.-]|[+New status.+]|Still open|Pricing.')
  assert.equal(rejectedText(doc), before)
  assert.match(applySuggestions(schema, f, [{ section: 'Nowhere', blocks: [para(text('x', [ins]))] }], by) ?? '', /no section headed/)
})
