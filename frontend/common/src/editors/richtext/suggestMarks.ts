// Suggesting mode's marks and plugin (forge 35b-3): see suggestions.ts.
// The marks are part of the document's schema (baseExtensions), so every
// editor shows suggestions; the plugin records a person's edits as
// suggestions while suggesting is on, and always for someone who may only
// suggest (a page's Commenter).

import { Extension, Mark, mergeAttributes } from '@tiptap/core'
import { Plugin, PluginKey, type Transaction } from '@tiptap/pm/state'
import { ySyncPluginKey } from 'y-prosemirror'
import { deletionMark, insertionMark, suggestEdit, suggestedMeta, type Author } from './suggestions.ts'

const attrs = () => ({
  author: { default: '', parseHTML: (el: HTMLElement) => el.getAttribute('data-author') ?? '', renderHTML: (a: Record<string, unknown>) => ({ 'data-author': a.author }) },
  name: { default: '', parseHTML: (el: HTMLElement) => el.getAttribute('data-name') ?? '', renderHTML: (a: Record<string, unknown>) => ({ 'data-name': a.name, title: a.name ? `Suggested by ${String(a.name)}` : undefined }) },
  time: { default: 0, parseHTML: (el: HTMLElement) => Number(el.getAttribute('data-time') ?? 0), renderHTML: (a: Record<string, unknown>) => ({ 'data-time': a.time }) },
  id: { default: '', parseHTML: (el: HTMLElement) => el.getAttribute('data-suggestion') ?? '', renderHTML: (a: Record<string, unknown>) => ({ 'data-suggestion': a.id }) },
})

export const Insertion = Mark.create({
  name: insertionMark,
  inclusive: false,
  // block: part of blocks suggested whole (35b-5: docs.suggest), which
  // rejecting removes whole
  addAttributes: () => ({
    ...attrs(),
    block: { default: false, parseHTML: (el: HTMLElement) => el.getAttribute('data-block') === 'true', renderHTML: (a: Record<string, unknown>) => (a.block ? { 'data-block': 'true' } : {}) },
  }),
  parseHTML: () => [{ tag: 'ins[data-suggestion]' }],
  renderHTML: ({ HTMLAttributes }) => ['ins', mergeAttributes(HTMLAttributes, { class: 'rt-ins' }), 0],
})

export const Deletion = Mark.create({
  name: deletionMark,
  inclusive: false,
  addAttributes: attrs,
  parseHTML: () => [{ tag: 'del[data-suggestion]' }],
  renderHTML: ({ HTMLAttributes }) => ['del', mergeAttributes(HTMLAttributes, { class: 'rt-del' }), 0],
})

export const suggestingKey = new PluginKey('suggesting')

export interface SuggestingOptions {
  // Whether this person's edits are suggestions now
  active: () => boolean
  author: () => Author
}

let counter = 0
const newSuggestionId = () => `${Date.now().toString(36)}${(counter++).toString(36)}${Math.random().toString(36).slice(2, 6)}`

export const Suggesting = Extension.create<SuggestingOptions>({
  name: 'suggesting',
  addOptions: () => ({ active: () => false, author: () => ({ id: '' }) }),
  addProseMirrorPlugins() {
    const editor = this.editor
    const options = this.options
    return [
      new Plugin({
        key: suggestingKey,
        filterTransaction(tr: Transaction, state) {
          if (!tr.docChanged || !options.active() || tr.getMeta(ySyncPluginKey) || tr.getMeta(suggestedMeta)) return true
          const rewritten = suggestEdit(state, tr, options.author(), Date.now(), newSuggestionId)
          if (rewritten === tr) return true
          // The edit as suggestions goes in place of the edit, once this
          // dispatch is over (nothing is dispatched while filtering)
          if (rewritten) {
            queueMicrotask(() => {
              if (!editor.isDestroyed && editor.state.doc.eq(state.doc)) editor.view.dispatch(rewritten)
            })
          }
          return false
        },
      }),
    ]
  },
})
