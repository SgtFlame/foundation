import { test } from 'node:test'
import assert from 'node:assert/strict'
import * as Y from 'yjs'
import { schema } from 'prosemirror-schema-basic'
import { prosemirrorJSONToYXmlFragment, yXmlFragmentToProsemirrorJSON } from 'y-prosemirror'
import { restoreDocument } from './restore.ts'

const para = (text: string) => ({ type: 'paragraph', content: [{ type: 'text', text }] })
const docOf = (...texts: string[]) => ({ type: 'doc', content: texts.map(para) })
const textsOf = (f: Y.XmlFragment) =>
  (yXmlFragmentToProsemirrorJSON(f).content as { content?: { text: string }[] }[]).map((p) => (p.content ?? []).map((t) => t.text).join(''))

function room(...texts: string[]) {
  const doc = new Y.Doc()
  const f = doc.getXmlFragment('prosemirror')
  prosemirrorJSONToYXmlFragment(schema, docOf(...texts), f)
  return { doc, f }
}

const restore = (doc: Y.Doc, f: Y.XmlFragment, json: Record<string, unknown>) =>
  restoreDocument(schema, doc, f, (n) => doc.getXmlFragment(n), ['header'], json, () => {})

test('a version replaces the document as one change', () => {
  const { doc, f } = room('Intro', 'Changed later', 'Outro')
  let updates = 0
  doc.on('update', () => updates++)
  assert.equal(restore(doc, f, { format: 1, doc: docOf('Intro', 'First draft', 'Outro') }), undefined)
  assert.deepEqual(textsOf(f), ['Intro', 'First draft', 'Outro'])
  assert.equal(updates, 1)
})

test('an edit made at the same time as a restore is kept', () => {
  const a = room('Intro', 'Changed later')
  const b = new Y.Doc()
  Y.applyUpdate(b, Y.encodeStateAsUpdate(a.doc))
  const fb = b.getXmlFragment('prosemirror')
  // Bob adds a paragraph while Alice's writer restores the first draft
  const bob = new Y.Doc()
  Y.applyUpdate(bob, Y.encodeStateAsUpdate(b))
  const fbob = bob.getXmlFragment('prosemirror')
  fbob.insert(fbob.length, [new Y.XmlElement('paragraph')])
  ;(fbob.get(fbob.length - 1) as Y.XmlElement).insert(0, [new Y.XmlText('Bob was here')])
  restore(b, fb, docOf('Intro', 'First draft'))
  Y.applyUpdate(b, Y.encodeStateAsUpdate(bob))
  Y.applyUpdate(bob, Y.encodeStateAsUpdate(b))
  assert.deepEqual(textsOf(fb), textsOf(fbob))
  assert.ok(textsOf(fb).includes('Bob was here'))
  assert.ok(textsOf(fb).includes('First draft'))
  assert.ok(!textsOf(fb).includes('Changed later'))
})

test('a header the version lacks is cleared, a bare doc is taken', () => {
  const { doc, f } = room('Body')
  prosemirrorJSONToYXmlFragment(schema, docOf('A header'), doc.getXmlFragment('header'))
  assert.equal(restore(doc, f, docOf('Old body')), undefined)
  assert.equal(doc.getXmlFragment('header').length, 0)
  assert.deepEqual(textsOf(f), ['Old body'])
})

test('what is not a document is refused', () => {
  const { doc, f } = room('Body')
  assert.match(restore(doc, f, { format: 1, doc: { type: 'paragraph' } }) ?? '', /not a document/)
  assert.match(restore(doc, f, { type: 'doc', content: [{ type: 'nosuch' }] }) ?? '', /cannot show/)
  assert.deepEqual(textsOf(f), ['Body'])
})
