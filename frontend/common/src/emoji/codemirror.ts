// :shortcodes: in a CodeMirror editor (a mail's body, a record's Markdown
// field, Live Preview): the same menu and conversion as text boxes, but
// never inside code.

import { autocompletion, type CompletionContext, type CompletionResult } from '@codemirror/autocomplete'
import { syntaxTree } from '@codemirror/language'
import type { EditorState, Extension } from '@codemirror/state'
import { EditorView } from '@codemirror/view'
import { closedShortcode, loadEmoji, openShortcode, searchEmoji, warmEmoji } from './emoji.ts'

function inCodeAt(state: EditorState, pos: number): boolean {
  for (let n: { name: string; parent: unknown } | null = syntaxTree(state).resolveInner(pos, -1); n; n = n.parent as typeof n) {
    if (/Code/.test(n.name)) return true
  }
  return false
}

async function complete(ctx: CompletionContext): Promise<CompletionResult | null> {
  const line = ctx.state.doc.lineAt(ctx.pos)
  const open = openShortcode(line.text.slice(0, ctx.pos - line.from))
  if (!open || inCodeAt(ctx.state, ctx.pos)) return null
  await loadEmoji()
  const found = searchEmoji(open.query)
  if (ctx.aborted || found.length === 0) return null
  return {
    from: line.from + open.from,
    filter: false, // already ranked
    options: found.map((e) => ({ label: `:${e.names[0]}:`, displayLabel: `${e.char}  :${e.names[0]}:`, apply: e.char })),
  }
}

const convert = EditorView.inputHandler.of((view, from, to, text) => {
  if (text !== ':' || view.state.readOnly || view.composing) return false
  const line = view.state.doc.lineAt(from)
  const done = closedShortcode(line.text.slice(0, from - line.from) + ':')
  if (!done || inCodeAt(view.state, from)) return false
  const at = line.from + done.from
  view.dispatch({ changes: { from: at, to, insert: done.char }, selection: { anchor: at + done.char.length }, userEvent: 'input.type' })
  return true
})

// The list is fetched as the editor is entered, so the first :name: typed
// converts too.
const warm = EditorView.domEventHandlers({
  focus: () => {
    warmEmoji()
    return false
  },
})

export function emojiShortcodes(): Extension {
  return [autocompletion({ override: [complete], icons: false }), convert, warm]
}
