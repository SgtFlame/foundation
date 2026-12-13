// A person's (or an agent's) name with a small status dot (forge 26l-3b):
// clicking it, or Enter or Space on it, opens their card in a popover.
// Every place that names a person uses it, so the card is everywhere.

import { Box, Chip, Popover, Typography, type TypographyProps } from '@mui/material'
import { lazy, Suspense, useState, type MouseEvent, type KeyboardEvent, type ReactNode } from 'react'
import type { EditorRegistry } from '../pages/workbench/EditorRegistry.ts'
import { useStatusOf } from './availabilityStore.ts'
import { StatusDot } from './StatusDot.tsx'

const PeopleCard = lazy(() => import('./PeopleCard.tsx'))

export interface PeopleNameProps {
  user?: string
  name: string
  agent?: string
  agentEntity?: string
  variant?: TypographyProps['variant']
  color?: string
  bold?: boolean
  // Show the status dot (a person only); true when left out
  dot?: boolean
  // Badges drawn after the name (forge 68j-2): at most three, then +N
  badges?: NameBadge[]
  registry?: EditorRegistry
}

// A badge beside a name (forge 68j-2): no access, only a label
export interface NameBadge {
  name: string
  icon?: string
  color?: string
}

const badgeColors = ['primary', 'secondary', 'success', 'warning', 'info', 'error'] as const
type BadgeColor = (typeof badgeColors)[number]

// Badges draws a name's badges as small chips
export function Badges({ badges }: { badges?: NameBadge[] }) {
  if (!badges || badges.length === 0) return null
  const shown = badges.slice(0, 3)
  const more = badges.length - shown.length
  return (
    <Box component="span" sx={{ display: 'inline-flex', gap: 0.5, ml: 0.5, verticalAlign: 'middle' }}>
      {shown.map((b, i) => (
        <Chip key={`${b.name}-${i}`} size="small" variant="outlined" label={(b.icon ? `${b.icon} ` : '') + b.name}
          color={badgeColors.includes(b.color as BadgeColor) ? (b.color as BadgeColor) : 'primary'}
          sx={{ height: 18, fontSize: '0.7rem', '& .MuiChip-label': { px: 0.75 } }} />
      ))}
      {more > 0 && <Chip size="small" variant="outlined" label={`+${more}`} title={badges.slice(3).map((b) => b.name).join(', ')} sx={{ height: 18, fontSize: '0.7rem', '& .MuiChip-label': { px: 0.75 } }} />}
    </Box>
  )
}

export function PeopleName({ user, name, agent, agentEntity, variant = 'body2', color, bold, dot = true, badges, registry }: PeopleNameProps) {
  const [anchor, setAnchor] = useState<HTMLElement | null>(null)
  const status = useStatusOf(!agent && dot ? user : undefined)
  const card = !!(user || agent)
  const label = (
    <Typography component="span" variant={variant} color={color} sx={{ fontWeight: bold ? 600 : undefined }}>
      {name}
    </Typography>
  )
  if (!card) return (
    <>
      {label}
      <Badges badges={badges} />
    </>
  )
  const open = (e: MouseEvent<HTMLElement> | KeyboardEvent<HTMLElement>) => {
    e.stopPropagation()
    setAnchor(e.currentTarget)
  }
  return (
    <>
      <Box
        component="span"
        role="button"
        tabIndex={0}
        aria-haspopup="dialog"
        aria-label={`${name}${status ? `, ${status.label}` : ''}: open card`}
        data-people-name={agent ? `agent:${agent}` : user}
        onClick={open}
        onKeyDown={(e) => {
          if (e.key === 'Enter' || e.key === ' ') {
            e.preventDefault()
            open(e)
          }
        }}
        sx={{ display: 'inline-flex', alignItems: 'center', gap: 0.5, cursor: 'pointer', borderRadius: 0.5, '&:hover .people-name, &:focus-visible .people-name': { textDecoration: 'underline' }, '&:focus-visible': { outline: 2, outlineColor: 'primary.main', outlineStyle: 'solid' } }}
      >
        <Box component="span" className="people-name">
          {label}
        </Box>
        {status && <StatusDot state={status.state} size={8} label={status.label} />}
      </Box>
      <Badges badges={badges} />
      <CardPopover anchor={anchor} onClose={() => setAnchor(null)}>
        <PeopleCard user={user} name={name} agent={agent} agentEntity={agentEntity} registry={registry} onDone={() => setAnchor(null)} />
      </CardPopover>
    </>
  )
}

// CardPopover holds a card under what opened it
export function CardPopover({ anchor, onClose, children }: { anchor: HTMLElement | null; onClose: () => void; children: ReactNode }) {
  return (
    <Popover open={!!anchor} anchorEl={anchor} onClose={onClose} anchorOrigin={{ vertical: 'bottom', horizontal: 'left' }} transformOrigin={{ vertical: 'top', horizontal: 'left' }} onClick={(e) => e.stopPropagation()}>
      {anchor && <Suspense fallback={<Box sx={{ width: 320, height: 120 }} />}>{children}</Suspense>}
    </Popover>
  )
}

export default PeopleName
