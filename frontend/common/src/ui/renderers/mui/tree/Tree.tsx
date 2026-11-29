// mui.tree (forge 35a-4): a tree of items given flat, each under its
// parent, its children drawn while it is open. It holds nothing itself:
// expanded and selected come from the server, toggling sends toggle (the
// page loads the children it then needs), and a drag sends move with the
// siblings the item lands between. What the rows are and what a drop
// means are treeRows.ts (pure, tested).

import { useMemo, useState, type DragEvent, type MouseEvent } from 'react'
import { Box, IconButton, ListItemIcon, Menu, MenuItem, Typography, alpha, useTheme } from '@mui/material'
import ChevronRightIcon from '@mui/icons-material/ChevronRight'
import ExpandMoreIcon from '@mui/icons-material/ExpandMore'
import MoreHorizIcon from '@mui/icons-material/MoreHoriz'
import type { RendererProps } from '../../../points.ts'
import { NamedIcon } from '../icons.tsx'
import { moveFor, rows, zoneOf, type TreeItem, type Zone } from './treeRows.ts'

interface Action {
  id: string
  label?: string
  icon?: string
}

const DRAG_TYPE = 'application/x-foundation-tree'

export default function Tree(p: RendererProps) {
  const theme = useTheme()
  const items = useMemo(() => ((p.props.items as TreeItem[]) ?? []).filter((i) => i && i.id), [p.props.items])
  const expanded = useMemo(() => ((p.props.expanded as string[]) ?? []).map(String), [p.props.expanded])
  const selected = p.props.selected === undefined ? '' : String(p.props.selected)
  const actions = (p.props.actions as Action[]) ?? []
  const draggable = !!p.props.draggable && p.handles('move')
  const drawn = useMemo(() => rows(items, expanded), [items, expanded])
  const [dragging, setDragging] = useState('')
  const [over, setOver] = useState<{ id: string; zone: Zone } | null>(null)
  const [menu, setMenu] = useState<{ id: string; anchor: HTMLElement } | null>(null)

  const onDragOver = (e: DragEvent<HTMLElement>, id: string) => {
    if (!dragging) return
    const r = e.currentTarget.getBoundingClientRect()
    const zone = zoneOf(e.clientY, r.top, r.height)
    if (!moveFor(items, dragging, id, zone)) {
      setOver(null)
      return
    }
    e.preventDefault()
    e.dataTransfer.dropEffect = 'move'
    if (over?.id !== id || over.zone !== zone) setOver({ id, zone })
  }
  const onDrop = (e: DragEvent<HTMLElement>, id: string) => {
    e.preventDefault()
    const r = e.currentTarget.getBoundingClientRect()
    const m = moveFor(items, dragging, id, zoneOf(e.clientY, r.top, r.height))
    setDragging('')
    setOver(null)
    if (m) p.emit('move', { ...m })
  }

  const width = typeof p.props.width === 'number' && p.props.width > 0 ? p.props.width : undefined
  if (drawn.length === 0 && p.props.empty) {
    return (
      <Typography variant="body2" color="text.secondary" sx={{ px: 2, py: 0.5, width }}>
        {String(p.props.empty)}
      </Typography>
    )
  }

  return (
    <Box role="tree" data-tree sx={{ width }}>
      {drawn.map((r) => {
        const id = r.item.id
        const isOver = over?.id === id
        const line = (z: Zone) => (isOver && over?.zone === z ? `2px solid ${theme.palette.primary.main}` : '2px solid transparent')
        return (
          <Box
            key={id}
            role="treeitem"
            aria-expanded={r.branch ? r.open : undefined}
            aria-selected={selected === id}
            aria-level={r.depth + 1}
            data-tree-item={id}
            draggable={draggable}
            onDragStart={(e: DragEvent<HTMLElement>) => {
              e.dataTransfer.setData(DRAG_TYPE, id)
              e.dataTransfer.effectAllowed = 'move'
              setDragging(id)
            }}
            onDragEnd={() => {
              setDragging('')
              setOver(null)
            }}
            onDragOver={(e: DragEvent<HTMLElement>) => onDragOver(e, id)}
            onDragLeave={() => isOver && setOver(null)}
            onDrop={(e: DragEvent<HTMLElement>) => onDrop(e, id)}
            onClick={() => p.emit('select', { id })}
            onContextMenu={(e: MouseEvent<HTMLElement>) => {
              if (!actions.length) return
              e.preventDefault()
              setMenu({ id, anchor: e.currentTarget })
            }}
            sx={{
              display: 'flex',
              alignItems: 'center',
              gap: 0.5,
              pl: 0.5 + r.depth * 2,
              pr: 0.5,
              minHeight: 30,
              cursor: 'pointer',
              borderRadius: 1,
              borderTop: line('before'),
              borderBottom: line('after'),
              bgcolor: isOver && over?.zone === 'into' ? alpha(theme.palette.primary.main, 0.16) : selected === id ? 'action.selected' : undefined,
              opacity: dragging === id ? 0.5 : 1,
              '&:hover': { bgcolor: selected === id ? 'action.selected' : 'action.hover' },
              '&:hover .tree-more': { visibility: 'visible' },
            }}
          >
            <IconButton
              size="small"
              aria-label={r.open ? 'Collapse' : 'Expand'}
              sx={{ p: 0.25, visibility: r.branch ? 'visible' : 'hidden' }}
              onClick={(e) => {
                e.stopPropagation()
                p.emit('toggle', { id, open: !r.open })
              }}
            >
              {r.open ? <ExpandMoreIcon fontSize="small" /> : <ChevronRightIcon fontSize="small" />}
            </IconButton>
            {r.item.icon ? (
              /^[a-z_]+$/.test(r.item.icon) ? (
                <NamedIcon name={r.item.icon} fontSize="small" />
              ) : (
                <Box component="span" sx={{ width: 20, textAlign: 'center' }}>
                  {r.item.icon}
                </Box>
              )
            ) : null}
            <Typography variant="body2" noWrap sx={{ flex: 1, minWidth: 0 }}>
              {r.item.title || 'Untitled'}
            </Typography>
            {actions.length > 0 && (
              <IconButton
                className="tree-more"
                size="small"
                aria-label="More"
                sx={{ p: 0.25, visibility: menu?.id === id ? 'visible' : 'hidden' }}
                onClick={(e) => {
                  e.stopPropagation()
                  setMenu({ id, anchor: e.currentTarget })
                }}
              >
                <MoreHorizIcon fontSize="small" />
              </IconButton>
            )}
          </Box>
        )
      })}
      <Menu open={!!menu} anchorEl={menu?.anchor} onClose={() => setMenu(null)}>
        {actions.map((a) => (
          <MenuItem
            key={a.id}
            onClick={() => {
              const id = menu?.id ?? ''
              setMenu(null)
              p.emit('action', { id, action: a.id })
            }}
          >
            {a.icon && (
              <ListItemIcon>
                <NamedIcon name={a.icon} fontSize="small" />
              </ListItemIcon>
            )}
            {a.label ?? a.id}
          </MenuItem>
        ))}
      </Menu>
    </Box>
  )
}
