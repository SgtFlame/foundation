// :shortcodes: in a text box: :gr offers emoji in a menu (EmojiMenu) and
// :grin: becomes 😁 as its last colon is typed. The box calls typed from
// onChange, moved from onSelect and key first in onKeyDown.

import { useRef, useState, type KeyboardEvent, type RefObject } from 'react'
import { closedShortcode, openShortcode, replaceAt, searchEmoji, warmEmoji, type Emoji } from './emoji.ts'

type Box = HTMLInputElement | HTMLTextAreaElement

interface Open {
  from: number
  to: number
  query: string
}

export function useShortcodes({ text, setText, input, enabled = true }: {
  text: string
  setText: (text: string) => void
  input: RefObject<Box | null>
  enabled?: boolean
}) {
  const [open, setOpen] = useState<Open>()
  const [active, setActive] = useState(0)
  const caret = useRef<number>(undefined) // the last known, for a pick from the picker
  const items = enabled && open ? searchEmoji(open.query) : []

  const put = (from: number, to: number, insert: string, whole = text) => {
    const next = replaceAt(whole, from, to, insert)
    setText(next.text)
    setOpen(undefined)
    caret.current = next.caret
    requestAnimationFrame(() => {
      input.current?.focus()
      input.current?.setSelectionRange(next.caret, next.caret)
    })
  }

  const follow = (value: string, at: number) => {
    caret.current = at
    const o = enabled ? openShortcode(value.slice(0, at)) : undefined
    setOpen(o && { ...o, to: at })
  }

  return {
    items,
    active: Math.min(active, Math.max(0, items.length - 1)),
    // typed takes the box's new text, and says whether it put an emoji in
    // it (and set the text itself)
    typed(value: string, at: number): boolean {
      setActive(0)
      const done = enabled && value.length > text.length ? closedShortcode(value.slice(0, at)) : undefined
      if (done) {
        put(done.from, at, done.char, value)
        return true
      }
      if (enabled && value.includes(':')) warmEmoji()
      follow(value, at)
      return false
    },
    moved: follow,
    choose(e: Emoji) {
      if (open) put(open.from, open.to, e.char)
    },
    // insert puts an emoji where the caret last was
    insert(char: string) {
      const at = Math.min(caret.current ?? text.length, text.length)
      put(at, at, char)
    },
    close: () => setOpen(undefined),
    // key handles a key press while the menu is open
    key(e: KeyboardEvent): boolean {
      if (items.length === 0 || !open) return false
      if (e.key === 'ArrowDown') setActive((a) => (a + 1) % items.length)
      else if (e.key === 'ArrowUp') setActive((a) => (a + items.length - 1) % items.length)
      else if (e.key === 'Enter' || e.key === 'Tab') put(open.from, open.to, items[Math.min(active, items.length - 1)].char)
      else if (e.key === 'Escape') setOpen(undefined)
      else return false
      e.preventDefault()
      return true
    },
  }
}
