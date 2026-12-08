// The @ menu (forge 35b-4): typing @ in the text offers chips (chips.ts) —
// the people given, the records given (pages, contacts) and dates — and
// Enter puts the chosen one in place of the typed @query.

import { useEffect, useMemo, useState, type ReactNode } from 'react'
import type { Editor } from '@tiptap/react'
import { List, ListItemButton, ListItemIcon, ListItemText, Paper, Typography } from '@mui/material'
import { NamedIcon } from '../../ui/renderers/mui/icons.tsx'
import { atQuery, chipChoices, type ChipChoice } from './chips.ts'

interface Query {
  query: string
  from: number
  to: number
}

function queryOf(editor: Editor): Query | null {
  const { selection } = editor.state
  if (!editor.isEditable || !selection.empty) return null
  const $pos = selection.$from
  if (!$pos.parent.isTextblock || $pos.parent.type.spec.code) return null
  const q = atQuery($pos.parent.textBetween(0, $pos.parentOffset, undefined, '￼'))
  if (q === null) return null
  return { query: q, from: $pos.pos - q.length - 1, to: $pos.pos }
}

// disabled (a locked editor) keeps the menu shut; the editor stays inside it
// either way, since moving EditorContent in the tree loses React node views
export function ChipMenu({ editor, people, records, disabled, children }: { editor: Editor; people: ChipChoice[]; records: ChipChoice[]; disabled?: boolean; children: ReactNode }) {
  const [query, setQuery] = useState<Query>()
  const [dismissed, setDismissed] = useState<number>()
  const [active, setActive] = useState(0)
  useEffect(() => {
    const update = () => {
      const q = queryOf(editor)
      setQuery((old) => (q && old && q.from === old.from && q.query === old.query ? old : q ?? undefined))
    }
    update()
    editor.on('transaction', update)
    return () => {
      editor.off('transaction', update)
    }
  }, [editor])
  const shown = useMemo(() => (query ? chipChoices(query.query, people, records, new Date()) : []), [query, people, records])
  const open = !disabled && !!query && query.from !== dismissed && shown.length > 0
  useEffect(() => setActive(0), [query?.query, query?.from])

  const choose = (c: ChipChoice) => {
    if (!query) return
    const attrs = { kind: c.kind, entity: c.entity ?? null, id: c.id ?? null, label: c.label ?? null, date: c.date ?? null }
    editor.chain().focus().insertContentAt({ from: query.from, to: query.to }, [{ type: 'chip', attrs }, { type: 'text', text: ' ' }]).run()
    setQuery(undefined)
  }

  const onKeyDownCapture = (e: React.KeyboardEvent) => {
    if (!open || !query) return
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') setActive((a) => (a + (e.key === 'ArrowDown' ? 1 : shown.length - 1)) % shown.length)
    else if (e.key === 'Enter' || e.key === 'Tab') choose(shown[Math.min(active, shown.length - 1)])
    else if (e.key === 'Escape') setDismissed(query.from)
    else return
    e.preventDefault()
    e.stopPropagation()
  }

  let coords: { left: number; bottom: number } | undefined
  if (open && query) {
    try {
      coords = editor.view.coordsAtPos(query.from)
    } catch {
      coords = undefined
    }
  }
  return (
    <span onKeyDownCapture={onKeyDownCapture} style={{ display: 'contents' }}>
      {children}
      {open && coords && (
        <Paper elevation={6} sx={{ position: 'fixed', left: coords.left, top: coords.bottom + 4, zIndex: 1400, width: 300, maxHeight: 320, overflow: 'auto' }}
          onMouseDown={(e) => e.preventDefault()} role="listbox" aria-label="Insert a chip" data-chip-menu>
          <List dense disablePadding>
            {shown.map((c, i) => (
              <ListItemButton key={`${c.kind}:${c.entity ?? ''}:${c.id ?? c.date}`} selected={i === active} onClick={() => choose(c)} onMouseEnter={() => setActive(i)}
                role="option" aria-selected={i === active} data-chip-choice={c.id ?? c.date}>
                <ListItemIcon sx={{ minWidth: 32 }}>
                  <NamedIcon name={c.icon ?? (c.kind === 'user' ? 'person' : c.kind === 'date' ? 'event' : c.entity === 'docsPage' ? 'description' : 'link')} fontSize="small" />
                </ListItemIcon>
                <ListItemText primary={c.label} secondary={c.detail} slotProps={{ secondary: { noWrap: true } }} />
              </ListItemButton>
            ))}
          </List>
          <Typography variant="caption" color="text.secondary" sx={{ display: 'block', px: 2, py: 0.5, borderTop: 1, borderColor: 'divider' }}>
            People, pages and dates · Enter to insert
          </Typography>
        </Paper>
      )}
    </span>
  )
}
