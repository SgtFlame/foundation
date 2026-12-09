// Keeper chips (forge 62m-2c): a chip after each heading of a section the
// page's keeper owns, naming it. The keeper is read from the view's prop
// on every decoration pass; KeeperChips.refresh asks for one when it
// changes.

import { Extension } from '@tiptap/core'
import { Plugin, PluginKey } from '@tiptap/pm/state'
import { Decoration, DecorationSet } from '@tiptap/pm/view'
import type { EditorView } from '@tiptap/pm/view'
import { keeperChip, keptHeading, type KeeperInfo } from './keepers.ts'

export const keeperKey = new PluginKey('richtextKeeper')

export interface KeeperChipsOptions {
  keeper: () => KeeperInfo | undefined
}

// Draws the chips again after the keeper changed
export function refreshKeeperChips(view: EditorView) {
  view.dispatch(view.state.tr.setMeta(keeperKey, true).setMeta('addToHistory', false))
}

export const KeeperChips = Extension.create<KeeperChipsOptions>({
  name: 'richtextKeeper',
  addOptions() {
    return { keeper: () => undefined }
  },
  addProseMirrorPlugins() {
    const keeper = this.options.keeper
    return [
      new Plugin({
        key: keeperKey,
        props: {
          decorations(state) {
            const k = keeper()
            if (!k) return DecorationSet.empty
            const chip = keeperChip(k)
            const found: Decoration[] = []
            state.doc.forEach((node, offset) => {
              if (node.type.name !== 'heading' || !keptHeading(node.textContent, k.sections)) return
              found.push(Decoration.widget(offset + node.nodeSize - 1, () => {
                const span = document.createElement('span')
                span.className = 'rt-keeper-chip'
                span.contentEditable = 'false'
                span.textContent = chip.label
                span.title = chip.title
                span.setAttribute('data-keeper-chip', node.textContent.trim())
                return span
              }, { side: 1, ignoreSelection: true, key: `keeper:${chip.label}:${node.textContent}` }))
            })
            return DecorationSet.create(state.doc, found)
          },
        },
      }),
    ]
  },
})
