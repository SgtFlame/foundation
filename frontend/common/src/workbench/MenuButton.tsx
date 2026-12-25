// A button at the foot of the main menu (forge 89a): its icon and its label
// on a line, or in the collapsed menu only the icon, with the tooltip.

import type { MouseEvent, ReactNode } from 'react'
import { Box, ListItemButton, ListItemText, Tooltip } from '@mui/material'

export interface MenuButtonProps {
  name: string // what a screen reader says
  label: string // shown beside the icon
  text?: ReactNode // drawn in place of label, when it is more than words
  tooltip?: string // when it says more than label; always shown collapsed
  collapsed?: boolean
  color?: string
  popup?: 'menu' | 'dialog'
  guide?: string // its anchor, data-guide (forge 170k-1)
  onClick: (e: MouseEvent<HTMLElement>) => void
  children: ReactNode // the icon
}

export function MenuButton({ name, label, text, tooltip, collapsed, color, popup, guide, onClick, children }: MenuButtonProps) {
  return (
    <Tooltip title={collapsed ? (tooltip ?? label) : tooltip && tooltip !== label ? tooltip : ''} placement="right">
      <ListItemButton
        dense
        aria-label={name}
        aria-haspopup={popup}
        data-guide={guide}
        onClick={onClick}
        sx={{ flexGrow: 0, minHeight: 40, py: 0, px: collapsed ? 0 : 1.5, gap: 1.5, justifyContent: collapsed ? 'center' : undefined, color }}
      >
        <Box sx={{ position: 'relative', display: 'flex', alignItems: 'center', justifyContent: 'center', width: 26, minHeight: 26, flexShrink: 0 }}>{children}</Box>
        {!collapsed && <ListItemText primary={text ?? label} slotProps={{ primary: { noWrap: true } }} />}
      </ListItemButton>
    </Tooltip>
  )
}
