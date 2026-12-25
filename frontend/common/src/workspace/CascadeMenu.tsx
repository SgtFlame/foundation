// A menu pulled out beside an item of another menu (forge 89j). The menus
// under it stay usable: moving to another of their items takes its place, a
// click outside closes them all, ← or Escape goes back one. On a phone there
// is no room beside, so it takes its parent's place, with a way back.

import { useRef, type KeyboardEvent, type ReactElement } from 'react'
import { ListItemIcon, ListItemText, ListSubheader, Menu, MenuItem } from '@mui/material'
import ArrowBackIcon from '@mui/icons-material/ArrowBack'
import ListSearchBox from '../search/ListSearchBox.tsx'
import { useListSearch } from '../search/useListSearch.ts'

interface Props<T> {
  title: string
  anchor: HTMLElement
  items: readonly T[]
  loading?: boolean
  row: (item: T) => ReactElement // a MenuItem
  phone: boolean
  onBack: () => void
  onEnter: () => void // the pointer is in this menu
}

export default function CascadeMenu<T extends { id: string; name: string }>({ title, anchor, items, loading, row, phone, onBack, onEnter }: Props<T>) {
  const { shown, searching, needed, box } = useListSearch(items, (i) => ({ id: i.id, title: i.name }))
  const input = useRef<HTMLInputElement>(null)
  const back = (e: KeyboardEvent) => {
    if (e.key !== 'ArrowLeft') return
    e.preventDefault()
    onBack()
  }
  return (
    <Menu
      open anchorEl={anchor} onClose={onBack} transitionDuration={0} autoFocus={!needed}
      hideBackdrop={!phone}
      anchorOrigin={{ vertical: 'top', horizontal: 'right' }}
      transformOrigin={{ vertical: phone ? 'bottom' : 'top', horizontal: 'left' }}
      sx={phone ? undefined : { pointerEvents: 'none' }}
      slotProps={{
        // On a phone the keyboard would cover the items: it opens on a tap.
        // Later, since the menu takes the focus itself as it opens
        transition: { onEntered: () => { if (!phone) setTimeout(() => input.current?.focus()) } },
        list: { 'aria-label': title, dense: !phone, onKeyDown: back },
        paper: { onMouseEnter: onEnter, sx: { pointerEvents: 'auto', minWidth: 200, maxWidth: 360, maxHeight: 'min(480px, 80vh)' } },
      }}
    >
      {phone && (
        <MenuItem onClick={onBack} aria-label="Back">
          <ListItemIcon><ArrowBackIcon fontSize="small" /></ListItemIcon>
          <ListItemText>{title}</ListItemText>
        </MenuItem>
      )}
      {needed && (
        <ListSubheader
          disableGutters sx={{ p: 1, lineHeight: 'normal', bgcolor: 'background.paper', backgroundImage: 'var(--Paper-overlay)' }}
          onKeyDown={(e) => {
            // The menu's own keys pick items by their first letters
            if (e.key === 'Escape') return
            e.stopPropagation()
            const first = e.currentTarget.parentElement?.querySelector<HTMLElement>('[data-row]')
            if (e.key === 'ArrowDown' || (e.key === 'Enter' && searching)) {
              e.preventDefault()
              if (e.key === 'Enter') first?.click()
              else first?.focus()
            }
          }}
        >
          <ListSearchBox {...box} label={`Search ${title.toLowerCase()}`} inputRef={input} />
        </ListSubheader>
      )}
      {loading && <MenuItem disabled>Loading…</MenuItem>}
      {shown.map(row)}
    </Menu>
  )
}
