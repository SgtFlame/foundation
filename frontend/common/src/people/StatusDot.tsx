// A person's status dot (forge 26l-3): green available, red do not
// disturb (a bar across it), amber away (hollow), a red ring in a meeting,
// grey outside working hours; the shape tells them apart without colour.

import { Badge, Box } from '@mui/material'
import type { ReactNode } from 'react'
import type { State } from './usePeople.ts'

export const stateNames: Record<State, string> = {
  available: 'Available',
  dnd: 'Do not disturb',
  away: 'Away',
  busy: 'In a meeting',
  off: 'Outside working hours',
}

const colours: Record<State, string> = {
  available: 'success.main',
  dnd: 'error.main',
  away: 'warning.main',
  busy: 'error.main',
  off: 'grey.500',
}

export function StatusDot({ state, size = 10, label }: { state: State; size?: number; label?: string }) {
  const c = colours[state]
  const hollow = state === 'away' || state === 'busy' || state === 'off'
  return (
    <Box
      component="span"
      role="img"
      aria-label={label ?? stateNames[state]}
      title={label ?? stateNames[state]}
      sx={{
        display: 'inline-flex', alignItems: 'center', justifyContent: 'center', flex: 'none',
        width: size, height: size, borderRadius: '50%', boxSizing: 'border-box',
        bgcolor: hollow ? 'background.paper' : c,
        border: 2, borderColor: c,
        boxShadow: (t) => `0 0 0 2px ${t.palette.background.paper}`,
      }}
    >
      {state === 'dnd' && <Box component="span" sx={{ width: '60%', height: 2, bgcolor: 'background.paper', borderRadius: 1 }} />}
      {state === 'away' && <Box component="span" sx={{ width: '40%', height: '40%', borderRadius: '50%', bgcolor: c }} />}
    </Box>
  )
}

// WithStatus puts a status dot at an avatar's bottom right
export function WithStatus({ state, label, children }: { state?: State; label?: string; children: ReactNode }) {
  if (!state) return <>{children}</>
  return (
    <Badge overlap="circular" anchorOrigin={{ vertical: 'bottom', horizontal: 'right' }} badgeContent={<StatusDot state={state} label={label} />}>
      {children}
    </Badge>
  )
}
