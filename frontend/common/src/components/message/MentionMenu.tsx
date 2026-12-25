// The people and agents a typed @ offers, in a message box and in the
// formatting editor

import { List, ListItemButton, ListItemText } from '@mui/material'
import SmartToyIcon from '@mui/icons-material/SmartToy'
import type { Mentionable } from '../../ui/renderers/doc/composerText.ts'

export function MentionMenu({ people, active, onChoose }: { people: readonly Mentionable[]; active: number; onChoose: (i: number) => void }) {
  return (
    <List dense disablePadding aria-label="People">
      {people.map((m, i) => (
        <ListItemButton key={m.id} selected={i === active} onMouseDown={(e) => { e.preventDefault(); onChoose(i) }}>
          {m.kind === 'agent' && <SmartToyIcon fontSize="small" sx={{ mr: 1, color: 'text.secondary' }} />}
          <ListItemText primary={m.label ?? m.name} secondary={`@${m.name}`} />
        </ListItemButton>
      ))}
    </List>
  )
}
