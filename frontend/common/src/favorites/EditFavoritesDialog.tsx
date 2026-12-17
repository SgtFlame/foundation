// The dialog the Favorites section's pen opens (forge 89b): the
// workspace's favorites, to reorder and remove, and everything that can be added, by
// section, then what features offer (workbench.favoriteSource).

import { Suspense, useState, type ReactNode } from 'react'
import {
  Alert, Box, Button, Dialog, DialogActions, DialogContent, DialogTitle, IconButton, InputAdornment, List, ListItem, ListItemIcon, ListItemText, TextField, Tooltip, Typography,
} from '@mui/material'
import AddIcon from '@mui/icons-material/Add'
import ArrowDownwardIcon from '@mui/icons-material/ArrowDownward'
import ArrowUpwardIcon from '@mui/icons-material/ArrowUpward'
import DeleteIcon from '@mui/icons-material/DeleteOutlined'
import SearchIcon from '@mui/icons-material/Search'
import { log } from '../logging/index.ts'
import { iconOf, showFavorite, type MenuIcon, type MenuSection } from '../pages/workbench/menuEntries.ts'
import { useContributions } from '../workbench/extensions/index.ts'
import { favoriteSources } from '../workbench/points.ts'
import type { Favorite } from './favorites.ts'
import { useFavorites } from './useFavorites.ts'

const favoritesLog = log.In('favorites')

interface Offer {
  favorite: Favorite
  icon: MenuIcon
}

function Group({ title, offers, words, onAdd }: { title: string; offers: Offer[]; words: string; onAdd: (f: Favorite) => void }) {
  const shown = offers.filter((o) => `${title} ${o.favorite.title}`.toLowerCase().includes(words))
  if (shown.length === 0) return null
  return (
    <List dense disablePadding aria-label={`Add from ${title}`}>
      <Typography variant="caption" color="text.secondary" sx={{ display: 'block', pt: 1 }}>{title}</Typography>
      {shown.map(({ favorite: f, icon: Icon }) => (
        <ListItem
          key={f.link}
          disableGutters
          sx={{ py: 0 }}
          secondaryAction={
            <IconButton size="small" edge="end" aria-label={`Add ${f.title}`} onClick={() => onAdd(f)}>
              <AddIcon fontSize="small" />
            </IconButton>
          }
        >
          <ListItemIcon sx={{ minWidth: 32 }}><Icon fontSize="small" /></ListItemIcon>
          <ListItemText primary={f.title} slotProps={{ primary: { noWrap: true } }} />
        </ListItem>
      ))}
    </List>
  )
}

export default function EditFavoritesDialog({ sections, onClose }: { sections: readonly MenuSection[]; onClose: () => void }) {
  const favorites = useFavorites()
  const sources = useContributions(favoriteSources)
  const [find, setFind] = useState('')
  const [error, setError] = useState<string>()
  const words = find.trim().toLowerCase()
  const run = (change: Promise<void>) => {
    setError(undefined)
    change.catch((err) => {
      favoritesLog.fromError(err).warn('cannot change the favorites')
      setError(err instanceof Error ? err.message : String(err))
    })
  }
  const group = (title: string, offers: Offer[]): ReactNode => (
    <Group key={title} title={title} words={words} offers={offers.filter((o) => !favorites.has(o.favorite))} onAdd={(f) => run(favorites.add(f))} />
  )

  return (
    <Dialog open onClose={onClose} maxWidth="xs" fullWidth aria-labelledby="edit-favorites">
      <DialogTitle id="edit-favorites">Edit favorites</DialogTitle>
      <DialogContent sx={{ display: 'flex', flexDirection: 'column', gap: 1 }}>
        {error && <Alert severity="error">{error}</Alert>}
        {favorites.workspace && <Typography variant="body2" color="text.secondary">In the workspace {favorites.workspace.name}. Each workspace has its own.</Typography>}
        {favorites.list.length === 0 && <Typography variant="body2" color="text.secondary">No favorites yet. Add some below, or right-click an entry of the menu.</Typography>}
        <List dense disablePadding aria-label="Your favorites">
          {favorites.list.map((f, i) => {
            const shown = showFavorite(f, sections)
            const Icon = shown?.icon ?? iconOf(f.icon)
            const title = shown?.title ?? f.title
            return (
              <ListItem key={f.link} disableGutters sx={{ py: 0 }}>
                <ListItemIcon sx={{ minWidth: 32 }}><Icon fontSize="small" /></ListItemIcon>
                <ListItemText primary={title} secondary={shown ? undefined : 'Not available'} slotProps={{ primary: { noWrap: true, color: shown ? undefined : 'text.disabled' } }} />
                <IconButton size="small" aria-label={`Move ${title} up`} disabled={i === 0} onClick={() => run(favorites.move(f, i - 1))}><ArrowUpwardIcon fontSize="small" /></IconButton>
                <IconButton size="small" aria-label={`Move ${title} down`} disabled={i === favorites.list.length - 1} onClick={() => run(favorites.move(f, i + 1))}><ArrowDownwardIcon fontSize="small" /></IconButton>
                <Tooltip title="Remove from favorites">
                  <IconButton size="small" edge="end" aria-label={`Remove ${title}`} onClick={() => run(favorites.remove(f))}><DeleteIcon fontSize="small" /></IconButton>
                </Tooltip>
              </ListItem>
            )
          })}
        </List>
        <Typography variant="subtitle2" sx={{ mt: 1 }}>Add</Typography>
        <TextField
          size="small" placeholder="Find something to add" value={find} onChange={(e) => setFind(e.target.value)}
          slotProps={{ htmlInput: { 'aria-label': 'Find something to add' }, input: { startAdornment: <InputAdornment position="start"><SearchIcon fontSize="small" /></InputAdornment> } }}
        />
        <Box sx={{ height: 280, overflowY: 'auto', flexShrink: 0 }}>
          {sections.map((s) => group(s.id, s.entries.map((e) => ({ favorite: { link: e.link, title: e.title }, icon: e.icon ?? iconOf(undefined) }))))}
          {sources.map((src) => (
            <Suspense key={src.id} fallback={null}>
              <src.component>{(items) => group(src.title, items.map((f) => ({ favorite: f, icon: iconOf(f.icon) })))}</src.component>
            </Suspense>
          ))}
        </Box>
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose}>Done</Button>
      </DialogActions>
    </Dialog>
  )
}
