// The menu a right-click (or the keyboard's menu key) opens on anything
// that can be a favorite (forge 89b): Add to favorites, or Remove.

import { useState, type MouseEvent, type ReactNode } from 'react'
import { Alert, ListItemIcon, ListItemText, Menu, MenuItem, Snackbar } from '@mui/material'
import StarIcon from '@mui/icons-material/Star'
import StarBorderIcon from '@mui/icons-material/StarBorder'
import { log } from '../logging/index.ts'
import type { Favorite } from './favorites.ts'
import { useFavorites } from './useFavorites.ts'

const favoritesLog = log.In('favorites')

// Gives the onContextMenu handler for a favorite, and the menu to draw once
export function useFavoriteMenu(): { open: (e: MouseEvent, f: Favorite) => void; menu: ReactNode } {
  const favorites = useFavorites()
  const [at, setAt] = useState<{ left: number; top: number; favorite: Favorite }>()
  const [shown, setShown] = useState(false)
  const [error, setError] = useState<string>()
  const open = (e: MouseEvent, favorite: Favorite) => {
    e.preventDefault()
    e.stopPropagation()
    // the keyboard's menu key gives no place: under the entry instead
    const box = e.currentTarget.getBoundingClientRect()
    const placed = e.clientX !== 0 || e.clientY !== 0
    setAt({ left: placed ? e.clientX : box.left + 24, top: placed ? e.clientY : box.bottom, favorite })
    setShown(true)
  }
  const marked = !!at && favorites.has(at.favorite)
  const toggle = () => {
    setShown(false)
    if (!at) return
    const change = marked ? favorites.remove(at.favorite) : favorites.add(at.favorite)
    change.catch((err) => {
      favoritesLog.fromError(err).With('link', at.favorite.link).warn('cannot change the favorites')
      setError(err instanceof Error ? err.message : String(err))
    })
  }
  const menu = (
    <>
      <Menu
        open={shown}
        onClose={() => setShown(false)}
        anchorReference="anchorPosition"
        anchorPosition={at}
        slotProps={{ list: { dense: true, 'aria-label': at?.favorite.title }, root: { onContextMenu: (e: MouseEvent) => { e.preventDefault(); setShown(false) } } }}
      >
        <MenuItem onClick={toggle}>
          <ListItemIcon>{marked ? <StarIcon fontSize="small" /> : <StarBorderIcon fontSize="small" />}</ListItemIcon>
          <ListItemText>{marked ? 'Remove from favorites' : 'Add to favorites'}</ListItemText>
        </MenuItem>
      </Menu>
      <Snackbar open={!!error} autoHideDuration={6000} onClose={() => setError(undefined)}>
        <Alert severity="error" onClose={() => setError(undefined)}>The favorites were not changed: {error}</Alert>
      </Snackbar>
    </>
  )
  return { open, menu }
}
