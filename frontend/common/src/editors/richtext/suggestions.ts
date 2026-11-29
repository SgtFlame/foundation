// Suggesting mode (forge 35b-3): edits kept as marks in the document, so
// everyone sees them live and the room needs nothing new. Text someone
// suggests adding carries the insertion mark, text they suggest removing
// the deletion mark (and stays until accepted); both carry {author, name,
// time, id}. Accepting or rejecting is an ordinary edit. A Commenter's
// editor is always in this mode, and the room refuses their save when it
// is more than suggestions (the server's prosemirror.SuggestionsOnly).
//
// Pure ProseMirror, so `yarn test` runs it without a browser.

import { Fragment, type Mark, type MarkType, type Node, type Schema } from 'prosemirror-model'
import { TextSelection, type EditorState, type Transaction } from 'prosemirror-state'
import { ReplaceStep } from 'prosemirror-transform'

export const insertionMark = 'insertion'
export const deletionMark = 'deletion'

export type SuggestionKind = 'insertion' | 'deletion'

export interface Author {
  id: string
  name?: string
}

// One suggestion: a run of text one person suggested adding or removing
export interface Suggestion {
  id: string
  kind: SuggestionKind
  author: string
  name: string
  time: number
  from: number
  to: number
  text: string
  // Part of blocks suggested whole (35b-5), which rejecting removes whole
  block?: boolean
}

// What the plugin puts on the transactions it makes, so it never rewrites
// its own
export const suggestedMeta = 'suggested'

// suggestEdit turns a transaction a person made while suggesting into the
// one that records it as suggestions: inserted text gets the insertion
// mark, removed text the deletion mark and stays, and removing one's own
// suggested text removes it for real. It returns null for a transaction it
// cannot express as suggestions (formatting, splitting or joining blocks,
// several replacements at once), which is then dropped, and the given
// transaction when it changes no text.
export function suggestEdit(state: EditorState, tr: Transaction, author: Author, now: number, newId: () => string): Transaction | null {
  if (!tr.docChanged) return tr
  const steps = tr.steps
  if (steps.length !== 1 || !(steps[0] instanceof ReplaceStep)) return null
  const { from, to, slice } = steps[0] as ReplaceStep
  const schema = state.schema
  const ins = schema.marks[insertionMark]
  const del = schema.marks[deletionMark]
  if (!ins || !del) return null
  // A replacement that opens or closes blocks (Enter, joining paragraphs)
  // changes the structure, which a suggestion cannot hold; one inside or
  // across text blocks that only removes text is marked
  const inserted = inlineOf(slice.content, schema)
  if (inserted === null || (inserted.size === 0 && from === to)) return null
  if (slice.size > 0 && (slice.openStart > 0 || slice.openEnd > 0) && !sameBlock(state.doc, from, to)) return null

  const out = state.tr
  out.setMeta(suggestedMeta, true)
  out.setMeta('addToHistory', tr.getMeta('addToHistory'))
  // Removed text, from the end: one's own suggested text goes, the rest is marked
  const runs: { from: number; to: number; own: boolean }[] = []
  state.doc.nodesBetween(from, to, (n, pos) => {
    if (!n.isInline) return true
    const start = Math.max(pos, from)
    const end = Math.min(pos + n.nodeSize, to)
    if (end > start) runs.push({ from: start, to: end, own: ownInsertion(n.marks, ins, author.id) })
    return false
  })
  const id = adjacentId(state.doc, from, to, ins, author.id) ?? newId()
  const attrs = { author: author.id, name: author.name ?? '', time: now, id }
  for (const r of runs.reverse()) {
    if (r.own) out.delete(r.from, r.to)
    else out.addMark(r.from, r.to, del.create({ ...attrs, id: deletionId(state.doc, r.from, del, author.id) ?? id }))
  }
  // Inserted text, after what it replaces, marked as the author's
  const at = out.mapping.map(to)
  let end = at
  if (inserted.size > 0) {
    const nodes: Node[] = []
    inserted.forEach((n) => {
      const marks = n.marks.filter((m) => m.type !== ins && m.type !== del)
      nodes.push(n.mark(ins.create(attrs).addToSet(marks)))
    })
    out.insert(at, Fragment.fromArray(nodes))
    end = at + inserted.size
  }
  // Where the cursor goes: after inserted text; before text marked by
  // Backspace; past text marked by Delete, so the next key goes on
  const sel = state.selection
  let head = end
  if (inserted.size === 0) {
    if (sel.empty && sel.head === to) head = out.mapping.map(from, -1)
    else if (sel.empty && sel.head === from) head = out.mapping.map(to)
    else head = out.mapping.map(to)
  }
  out.setSelection(TextSelection.create(out.doc, Math.min(head, out.doc.content.size)))
  if (tr.storedMarks) out.setStoredMarks(tr.storedMarks)
  return out
}

// The inline nodes of a slice's content, or null when it holds blocks it
// cannot flatten; blocks of text are joined with spaces
function inlineOf(content: Fragment, schema: Schema): Fragment | null {
  if (content.size === 0) return Fragment.empty
  let inline = true
  content.forEach((n) => {
    if (!n.isInline) inline = false
  })
  if (inline) return content
  const parts: Node[] = []
  let ok = true
  content.forEach((block, _o, i) => {
    if (!block.isTextblock) {
      ok = false
      return
    }
    if (i > 0 && parts.length > 0) parts.push(schema.text(' '))
    block.forEach((n) => parts.push(n))
  })
  return ok ? Fragment.fromArray(parts) : null
}

function sameBlock(doc: Node, from: number, to: number): boolean {
  return doc.resolve(from).sameParent(doc.resolve(to))
}

function ownInsertion(marks: readonly Mark[], ins: MarkType, author: string): boolean {
  return marks.some((m) => m.type === ins && String(m.attrs.author) === author)
}

// The id of the author's insertion right before from or after to, so
// typing on extends one suggestion
function adjacentId(doc: Node, from: number, to: number, ins: MarkType, author: string): string | undefined {
  for (const n of [doc.resolve(from).nodeBefore, doc.resolve(to).nodeAfter]) {
    const m = n?.marks.find((x) => x.type === ins && String(x.attrs.author) === author)
    if (m) return String(m.attrs.id)
  }
  return undefined
}

// The id of the author's deletion right after pos, so deleting on extends it
function deletionId(doc: Node, pos: number, del: MarkType, author: string): string | undefined {
  const $p = doc.resolve(pos)
  for (const n of [$p.nodeBefore, $p.nodeAfter]) {
    const m = n?.marks.find((x) => x.type === del && String(x.attrs.author) === author)
    if (m) return String(m.attrs.id)
  }
  return undefined
}

// The document's suggestions in order, neighbouring runs with the same
// mark and id joined
export function suggestionsOf(doc: Node): Suggestion[] {
  const out: Suggestion[] = []
  doc.descendants((n, pos) => {
    if (!n.isInline) return true
    for (const m of n.marks) {
      const kind = m.type.name === insertionMark ? 'insertion' : m.type.name === deletionMark ? 'deletion' : undefined
      if (!kind) continue
      const id = String(m.attrs.id ?? '')
      const text = n.isText ? n.text ?? '' : ' '
      const last = [...out].reverse().find((s) => s.kind === kind && s.id === id && s.to === pos)
      if (last) {
        last.to = pos + n.nodeSize
        last.text += text
      } else {
        out.push({ id, kind, author: String(m.attrs.author ?? ''), name: String(m.attrs.name ?? ''), time: Number(m.attrs.time ?? 0), from: pos, to: pos + n.nodeSize, text, ...(kind === 'insertion' && m.attrs.block === true ? { block: true } : {}) })
      }
    }
    return false
  })
  return out.sort((a, b) => a.from - b.from || (a.kind === b.kind ? 0 : a.kind === 'deletion' ? -1 : 1))
}

// resolveSuggestions accepts or rejects the suggestions which picks (one
// change, an author's, or all) as one transaction: accepting an insertion
// or rejecting a deletion keeps the text without its mark; rejecting an
// insertion or accepting a deletion removes the text. Null when none match.
export function resolveSuggestions(state: EditorState, accept: boolean, which: (s: Suggestion) => boolean): Transaction | null {
  const ins = state.schema.marks[insertionMark]
  const del = state.schema.marks[deletionMark]
  const picked = suggestionsOf(state.doc).filter(which)
  if (picked.length === 0 || !ins || !del) return null
  const tr = state.tr
  // Blocks suggested whole that rejecting removes go whole (35b-5)
  const blockIds = new Set(picked.filter((s) => s.kind === 'insertion' && s.block && !accept).map((s) => s.id))
  const removals: { from: number; to: number }[] = blockIds.size ? suggestedBlocks(state.doc, (id) => blockIds.has(id)) : []
  const inRemoved = (s: Suggestion) => removals.some((r) => r.from <= s.from && s.to <= r.to)
  // Marks first (positions stay), then removals from the end
  for (const s of picked) {
    const type = s.kind === 'insertion' ? ins : del
    const keep = (s.kind === 'insertion') === accept
    if (keep) removeMarkById(tr, s, type)
    else if (!inRemoved(s)) removals.push({ from: s.from, to: s.to })
  }
  removals.sort((a, b) => b.from - a.from)
  for (const r of removals) tr.delete(tr.mapping.map(r.from), tr.mapping.map(r.to))
  return tr
}

// The outermost blocks suggested whole (35b-5) whose suggestion ids
// match: every text in them inserted with the insertion mark's block set,
// as the server's prosemirror.suggestedBlock reads them
export function suggestedBlocks(doc: Node, match: (id: string) => boolean = () => true): { from: number; to: number }[] {
  const out: { from: number; to: number }[] = []
  doc.descendants((n, pos) => {
    if (n.isInline) return false
    if (wholeBlock(n, match)) {
      out.push({ from: pos, to: pos + n.nodeSize })
      return false
    }
    return true
  })
  return out
}

function wholeBlock(n: Node, match: (id: string) => boolean): boolean {
  let texts = 0
  let all = true
  n.descendants((c) => {
    if (!all) return false
    if (!c.isText) return true
    texts++
    if (!c.marks.some((m) => m.type.name === insertionMark && m.attrs.block === true && match(String(m.attrs.id ?? '')))) all = false
    return false
  })
  return all && texts > 0
}

// Removes one suggestion's mark, leaving another's of the same type that
// overlaps it
function removeMarkById(tr: Transaction, s: Suggestion, type: MarkType) {
  tr.doc.nodesBetween(s.from, s.to, (n, pos) => {
    if (!n.isInline) return true
    const m = n.marks.find((x) => x.type === type && String(x.attrs.id) === s.id)
    if (m) tr.removeMark(Math.max(pos, s.from), Math.min(pos + n.nodeSize, s.to), m)
    return false
  })
}

// The text as it reads with every suggestion rejected, as the server's
// RejectSuggestions reads it
export function rejectedText(doc: Node): string {
  const parts: string[] = []
  doc.descendants((n) => {
    if (!n.isInline && wholeBlock(n, () => true)) return false
    if (n.isTextblock) {
      let t = ''
      n.forEach((c) => {
        if (!c.marks.some((m) => m.type.name === insertionMark)) t += c.isText ? c.text : ''
      })
      parts.push(t)
      return false
    }
    return true
  })
  return parts.join('\n')
}
