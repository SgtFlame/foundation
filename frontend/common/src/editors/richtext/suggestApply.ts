// A tool's suggestions applied by a room's writer (forge 35b-5:
// docs.suggest), straight to the room's Y.XmlFragment, so no editor is
// needed: the found text gets the deletion mark and stays, the replacement
// follows it with the insertion mark (keeping the found text's other
// marks), and blocks are added after the top-level block holding a text,
// or replace a section's body (forge 62m-2a: a page keeper's write).
// The server does the same to a file nobody has open
// (backend/features/text/prosemirror/Suggest.go); keep the two in step.
//
// Pure Yjs and ProseMirror, so `yarn test` runs it without a browser.

import * as Y from 'yjs'
import type { Mark, Node, Schema } from 'prosemirror-model'
import { deletionMark, insertionMark } from './suggestions.ts'

export interface SuggestEdit {
  find?: string
  replace?: string
  after?: string
  section?: string
  blocks?: Record<string, unknown>[]
}

export interface SuggestedBy {
  author: string
  name: string
  time: number
  id: string
}

// An inline atom (a break, a mention) in the text a find is matched
// against, so a find never spans one
const object = '￼'

type Attrs = Record<string, unknown>

interface TextBlock {
  el: Y.XmlElement
  visible: string
}

// The text blocks under parent: elements holding text, with their text as
// it reads with every suggestion rejected
function textBlocks(parent: Y.XmlFragment | Y.XmlElement, out: TextBlock[] = []): TextBlock[] {
  for (const c of parent.toArray()) {
    if (!(c instanceof Y.XmlElement)) continue
    const kids = c.toArray()
    if (kids.some((k) => k instanceof Y.XmlText)) out.push({ el: c, visible: visibleText(c) })
    else textBlocks(c, out)
  }
  return out
}

function visibleText(el: Y.XmlElement): string {
  let t = ''
  for (const k of el.toArray()) {
    if (k instanceof Y.XmlText) {
      for (const op of k.toDelta() as { insert: unknown; attributes?: Attrs }[]) {
        if (typeof op.insert === 'string' && !op.attributes?.[insertionMark]) t += op.insert
      }
    } else t += object
  }
  return t
}

const count = (s: string, find: string) => s.split(find).length - 1

const clip = (s: string) => (s.length > 60 ? `${s.slice(0, 60)}…` : s)

// The one text block holding find once, and where; else why not
function locate(fragment: Y.XmlFragment, find: string | undefined): { block: TextBlock; at: number } | string {
  if (!find) return 'there is no text to find'
  if (find.includes(object)) return 'the text to find holds an object'
  let found: { block: TextBlock; at: number } | undefined
  let n = 0
  for (const b of textBlocks(fragment)) {
    const k = count(b.visible, find)
    if (k > 0) {
      n += k
      found = { block: b, at: b.visible.indexOf(find) }
    }
  }
  if (n === 0) return `the text "${clip(find)}" is not in the document (match one block's text exactly, without Markdown)`
  if (n > 1) return `the text "${clip(find)}" occurs ${n} times; include more of the text around it`
  return found!
}

const markAttrs = (by: SuggestedBy, block: boolean) => ({ author: by.author, name: by.name, time: by.time, id: by.id, block })

// applySuggestions applies edits to fragment as by's suggestions, all or
// none, in one transaction; it returns why not when they cannot apply.
export function applySuggestions(schema: Schema, fragment: Y.XmlFragment, edits: SuggestEdit[], by: SuggestedBy, origin?: unknown): string | undefined {
  // Suggesting never changes the text as it reads with suggestions
  // rejected, so every edit can be checked before any applies
  const blocks: Node[][] = []
  for (const [i, e] of edits.entries()) {
    if (e.blocks) {
      if (e.blocks.length === 0) return `edit ${i + 1}: there are no blocks to add`
      try {
        blocks[i] = e.blocks.map((b) => schema.nodeFromJSON(b))
      } catch (err) {
        return `edit ${i + 1}: ${(err as Error).message}`
      }
      if (e.section) {
        const at = locateSection(fragment, e.section)
        if (typeof at === 'string') return `edit ${i + 1}: ${at}`
      } else if (e.after) {
        const at = locate(fragment, e.after)
        if (typeof at === 'string') return `edit ${i + 1}: ${at}`
      }
    } else {
      const at = locate(fragment, e.find)
      if (typeof at === 'string') return `edit ${i + 1}: ${at}`
    }
  }
  const doc = fragment.doc
  const run = () => {
    for (const [i, e] of edits.entries()) {
      if (e.blocks && e.section) replaceSection(fragment, e.section, blocks[i], { ...by, id: `${by.id}.${i + 1}` })
      else if (e.blocks) addBlocks(fragment, e.after, blocks[i])
      // Each edit is its own suggestion, <id>.<n>, as on the server
      else replace(fragment, e.find!, e.replace ?? '', { ...by, id: `${by.id}.${i + 1}` })
    }
  }
  if (doc) doc.transact(run, origin)
  else run()
  return undefined
}

function replace(fragment: Y.XmlFragment, find: string, with_: string, by: SuggestedBy) {
  const found = locate(fragment, find)
  if (typeof found === 'string') return
  const start = found.at
  const end = start + find.length
  const del = { [deletionMark]: { author: by.author, name: by.name, time: by.time, id: by.id } }
  let v = 0
  let first: Attrs | undefined
  let insertAt: { text: Y.XmlText; index: number } | undefined
  for (const k of found.block.el.toArray()) {
    if (!(k instanceof Y.XmlText)) {
      v += object.length
      continue
    }
    let r = 0 // the raw index in this text
    const formats: [number, number][] = []
    for (const op of k.toDelta() as { insert: unknown; attributes?: Attrs }[]) {
      const len = typeof op.insert === 'string' ? op.insert.length : 1
      if (typeof op.insert !== 'string' || op.attributes?.[insertionMark]) {
        r += len
        continue
      }
      const a = v
      const b = v + len
      v = b
      const lo = Math.max(a, start)
      const hi = Math.min(b, end)
      if (lo < hi) {
        first ??= op.attributes ?? {}
        if (!op.attributes?.[deletionMark]) formats.push([r + (lo - a), hi - lo])
        if (hi === end) insertAt = { text: k, index: r + (hi - a) }
      }
      r += len
    }
    for (const [at, len] of formats) k.format(at, len, del)
  }
  if (insertAt && with_) {
    const attrs: Attrs = { ...(first ?? {}) }
    delete attrs[insertionMark]
    delete attrs[deletionMark]
    attrs[insertionMark] = markAttrs(by, false)
    insertAt.text.insert(insertAt.index, with_, attrs)
  }
}

function addBlocks(fragment: Y.XmlFragment, after: string | undefined, nodes: Node[]) {
  let index = fragment.length
  if (after) {
    const found = locate(fragment, after)
    if (typeof found === 'string') return
    let top: Y.XmlElement | Y.XmlFragment = found.block.el
    while (top.parent && top.parent !== fragment) top = top.parent as Y.XmlElement
    index = fragment.toArray().indexOf(top as Y.XmlElement) + 1
  }
  fragment.insert(index, nodes.map(typeOf))
}

function headingLevel(el: Y.XmlElement | Y.XmlText | Y.XmlHook): number | undefined {
  if (!(el instanceof Y.XmlElement) || el.nodeName !== 'heading') return undefined
  return Number(el.getAttribute('level') ?? 1)
}

// The top-level section whose heading reads heading (with suggestions
// rejected): its heading's index and its body's end, as the server's
// prosemirror.Sections finds it
function locateSection(fragment: Y.XmlFragment, heading: string): { index: number; end: number } | string {
  const want = heading.trim()
  const kids = fragment.toArray()
  const found: { index: number; end: number }[] = []
  for (const [i, k] of kids.entries()) {
    const level = headingLevel(k)
    if (level === undefined || visibleText(k as Y.XmlElement).trim() !== want || want === '') continue
    let end = kids.length
    for (let j = i + 1; j < kids.length; j++) {
      const l = headingLevel(kids[j])
      if (l !== undefined && l <= level && visibleText(kids[j] as Y.XmlElement).trim() !== '') {
        end = j
        break
      }
    }
    found.push({ index: i, end })
  }
  if (found.length === 0) return `there is no section headed "${clip(want)}"`
  if (found.length > 1) return `${found.length} sections are headed "${clip(want)}"`
  return found[0]
}

function replaceSection(fragment: Y.XmlFragment, heading: string, nodes: Node[], by: SuggestedBy) {
  const at = locateSection(fragment, heading)
  if (typeof at === 'string') return
  const del = { [deletionMark]: { author: by.author, name: by.name, time: by.time, id: by.id } }
  const mark = (el: Y.XmlElement) => {
    for (const k of el.toArray()) {
      if (k instanceof Y.XmlElement) mark(k)
      else if (k instanceof Y.XmlText) {
        let r = 0
        const formats: [number, number][] = []
        for (const op of k.toDelta() as { insert: unknown; attributes?: Attrs }[]) {
          const len = typeof op.insert === 'string' ? op.insert.length : 1
          if (typeof op.insert === 'string' && !op.attributes?.[insertionMark] && !op.attributes?.[deletionMark]) formats.push([r, len])
          r += len
        }
        for (const [i, len] of formats) k.format(i, len, del)
      }
    }
  }
  const kids = fragment.toArray()
  for (let j = at.index + 1; j < at.end; j++) if (kids[j] instanceof Y.XmlElement) mark(kids[j] as Y.XmlElement)
  fragment.insert(at.end, nodes.map(typeOf))
}

// A node as y-prosemirror keeps it: an element per node, a Y.XmlText per
// run of text, marks as the text's attributes
function typeOf(node: Node): Y.XmlElement {
  const el = new Y.XmlElement(node.type.name)
  for (const [k, v] of Object.entries(node.attrs)) if (v !== null) el.setAttribute(k, v as string)
  const kids: (Y.XmlElement | Y.XmlText)[] = []
  let run: Node[] = []
  const flush = () => {
    if (run.length === 0) return
    const text = new Y.XmlText()
    text.applyDelta(run.map((t) => ({ insert: t.text ?? '', attributes: attributesOf(t.marks) })))
    kids.push(text)
    run = []
  }
  node.forEach((c) => {
    if (c.isText) run.push(c)
    else {
      flush()
      kids.push(typeOf(c))
    }
  })
  flush()
  el.insert(0, kids)
  return el
}

function attributesOf(marks: readonly Mark[]): Attrs {
  const out: Attrs = {}
  for (const m of marks) out[m.type.name] = m.attrs
  return out
}
