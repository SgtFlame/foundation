// The emoji offered while a :name: is typed, for text boxes
// (useShortcodes) and the rich-text editor.

import { Box, List, ListItemButton, ListItemText } from '@mui/material'
import type { Emoji } from './emoji.ts'

export function EmojiMenu({ items, active, onChoose }: { items: readonly Emoji[]; active: number; onChoose: (e: Emoji) => void }) {
  return (
    <List dense disablePadding role="listbox" aria-label="Emoji">
      {items.map((e, i) => (
        // The press must not take the focus from the text
        <ListItemButton key={e.char} role="option" aria-selected={i === active} selected={i === active} onMouseDown={(ev) => { ev.preventDefault(); onChoose(e) }}>
          <Box component="span" sx={{ mr: 1, fontSize: 18 }}>{e.char}</Box>
          <ListItemText primary={`:${e.names[0]}:`} />
        </ListItemButton>
      ))}
    </List>
  )
}
