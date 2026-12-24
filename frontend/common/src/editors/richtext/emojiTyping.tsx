// :shortcodes: in the rich-text editor: :gr offers emoji in a menu at the
// text, and :grin: becomes 😁 as its last colon is typed. Never in code.

import { useEffect, useState, type ReactNode } from 'react'
import { Extension } from '@tiptap/core'
import type { Editor } from '@tiptap/react'
import type { EditorState } from '@tiptap/pm/state'
import { Plugin } from '@tiptap/pm/state'
import { Paper } from '@mui/material'
import { closedShortcode, openShortcode, searchEmoji, warmEmoji, type Emoji } from '../../emoji/emoji.ts'
import { EmojiMenu } from '../../emoji/EmojiMenu.tsx'

// The text before the caret in its block, one character to a position;
// undefined in code and with a selection
function textBefore(state: EditorState): string | undefined {
  const { empty, $from } = state.selection
  if (!empty || !$from.parent.isTextblock || $from.parent.type.spec.code) return undefined
  if ($from.marks().some((m) => m.type.spec.code || m.type.name === 'code')) return undefined
  return $from.parent.textBetween(0, $from.parentOffset, undefined, '￼')
}

export const EmojiShortcodes = Extension.create({
  name: 'emojiShortcodes',
  addProseMirrorPlugins() {
    return [
      new Plugin({
        props: {
          handleDOMEvents: {
            focus: () => {
              warmEmoji() // so the first :name: typed converts too
              return false
            },
          },
          handleTextInput(view, from, to, text) {
            if (text !== ':' || from !== to || view.composing) return false
            const before = textBefore(view.state)
            const done = before === undefined ? undefined : closedShortcode(before + ':')
            if (before === undefined || !done) return false
            view.dispatch(view.state.tr.insertText(done.char, from - (before.length - done.from), from).scrollIntoView())
            return true
          },
        },
      }),
    ]
  },
})

interface Open {
  query: string
  from: number
  to: number
}

// EmojiTyping wraps the editor's content, always in the same place in the
// tree (as ChipMenu does)
export function EmojiTyping({ editor, disabled, children }: { editor: Editor; disabled?: boolean; children: ReactNode }) {
  const [open, setOpen] = useState<Open>()
  const [dismissed, setDismissed] = useState<number>()
  const [active, setActive] = useState(0)
  useEffect(() => {
    const update = () => {
      const before = editor.isEditable ? textBefore(editor.state) : undefined
      if (before?.includes(':')) warmEmoji()
      const o = before === undefined ? undefined : openShortcode(before)
      const at = editor.state.selection.from
      const next = o && before !== undefined ? { query: o.query, from: at - (before.length - o.from), to: at } : undefined
      setOpen((old) => (old && next && old.from === next.from && old.query === next.query ? old : next))
      if (!next) setDismissed(undefined)
    }
    editor.on('transaction', update)
    return () => {
      editor.off('transaction', update)
    }
  }, [editor])
  useEffect(() => setActive(0), [open?.query, open?.from])
  const items = !disabled && open && open.from !== dismissed ? searchEmoji(open.query) : []
  const choose = (e: Emoji) => {
    if (!open) return
    editor.chain().focus().command(({ tr }) => (tr.insertText(e.char, open.from, open.to), true)).run()
  }
  const onKeyDownCapture = (e: React.KeyboardEvent) => {
    if (items.length === 0 || !open) return
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') setActive((a) => (a + (e.key === 'ArrowDown' ? 1 : items.length - 1)) % items.length)
    else if (e.key === 'Enter' || e.key === 'Tab') choose(items[Math.min(active, items.length - 1)])
    else if (e.key === 'Escape') setDismissed(open.from)
    else return
    e.preventDefault()
    e.stopPropagation()
  }
  let at: { left: number; bottom: number } | undefined
  if (items.length > 0 && open) {
    try {
      at = editor.view.coordsAtPos(open.from)
    } catch {
      at = undefined
    }
  }
  return (
    <span onKeyDownCapture={onKeyDownCapture} style={{ display: 'contents' }}>
      {children}
      {at && (
        <Paper elevation={6} sx={{ position: 'fixed', left: at.left, top: at.bottom + 4, zIndex: 1400, minWidth: 220, maxHeight: 300, overflow: 'auto' }} data-emoji-menu>
          <EmojiMenu items={items} active={Math.min(active, items.length - 1)} onChoose={choose} />
        </Paper>
      )}
    </span>
  )
}
