// Comment highlights (forge 35b-3): the ranges a page's open comment
// threads are anchored to, drawn as decorations (never marks: a comment
// does not write the document). The comments panel finds the ranges from
// the anchors (anchors.ts) and hands them over with setCommentRanges; the
// plugin maps them through edits until the panel finds them again.

import { Extension } from '@tiptap/core'
import { Plugin, PluginKey, type EditorState, type Transaction } from '@tiptap/pm/state'
import { Decoration, DecorationSet } from '@tiptap/pm/view'

export interface CommentRange {
  id: string
  from: number
  to: number
}

interface HighlightState {
  ranges: CommentRange[]
  active?: string
  set: DecorationSet
}

export const commentsKey = new PluginKey<HighlightState>('commentHighlights')

function decorate(state: EditorState, ranges: CommentRange[], active?: string): DecorationSet {
  const size = state.doc.content.size
  const decos = ranges
    .filter((r) => r.from >= 0 && r.to <= size && r.to > r.from)
    .map((r) => Decoration.inline(r.from, r.to, { class: r.id === active ? 'rt-comment rt-comment-active' : 'rt-comment', 'data-comment': r.id }))
  return DecorationSet.create(state.doc, decos)
}

// Hands the editor the threads' ranges and the one in focus
export function setCommentRanges(tr: Transaction, ranges: CommentRange[], active?: string): Transaction {
  return tr.setMeta(commentsKey, { ranges, active }).setMeta('addToHistory', false)
}

export const CommentHighlights = Extension.create<{ onClick?: (id: string) => void }>({
  name: 'commentHighlights',
  addOptions: () => ({ onClick: undefined }),
  addProseMirrorPlugins() {
    const options = this.options
    return [
      new Plugin<HighlightState>({
        key: commentsKey,
        state: {
          init: (_c, state) => ({ ranges: [], set: DecorationSet.create(state.doc, []) }),
          apply(tr, prev, _old, state) {
            const meta = tr.getMeta(commentsKey) as { ranges: CommentRange[]; active?: string } | undefined
            if (meta) return { ranges: meta.ranges, active: meta.active, set: decorate(state, meta.ranges, meta.active) }
            if (!tr.docChanged) return prev
            const ranges = prev.ranges.map((r) => ({ id: r.id, from: tr.mapping.map(r.from, 1), to: tr.mapping.map(r.to, -1) }))
            return { ranges, active: prev.active, set: prev.set.map(tr.mapping, tr.doc) }
          },
        },
        props: {
          decorations: (state) => commentsKey.getState(state)?.set,
          handleClick(view, pos) {
            const hit = commentsKey.getState(view.state)?.ranges.find((r) => pos >= r.from && pos <= r.to)
            if (hit) options.onClick?.(hit.id)
            return false
          },
        },
      }),
    ]
  },
})
