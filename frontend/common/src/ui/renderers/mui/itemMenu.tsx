// What a list's items offer beside being chosen (forge 099-066): a menu on a
// right-click, the keyboard's menu key or a long press, and one button after
// the item's name.

import { useEffect, useRef, useState, type HTMLAttributes, type MouseEvent, type ReactNode, type SyntheticEvent } from 'react'
import { IconButton, ListItemIcon, ListItemText, Menu, MenuItem, Tooltip } from '@mui/material'
import { TOUCH } from '../../compact.ts'
import { NamedIcon } from './icons.tsx'

export interface ListAction {
  id: string
  label: string
  icon?: string
}

type ItemHandlers = Omit<HTMLAttributes<HTMLElement>, 'color'>

interface Item {
  id: string
  primary?: string
  menu?: ListAction[]
}

// How long a finger rests on an item before its menu opens, for the phones
// that send no contextmenu event of their own (iOS), and how far it may move
const PRESS = 550
const DRIFT = 10

// Gives the handlers that open an item's menu, and the menu to draw once.
// pressed tells whether the click that ends a long press is still to come,
// so it does not choose the item too.
export function useItemMenu(run: (id: string, action: string) => void): { on: (i: Item) => ItemHandlers; pressed: () => boolean; menu: ReactNode } {
  const [at, setAt] = useState<{ left: number; top: number; item: Item }>()
  const [shown, setShown] = useState(false)
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined)
  const start = useRef({ x: 0, y: 0 })
  const held = useRef(false)
  useEffect(() => () => clearTimeout(timer.current), [])

  const open = (item: Item, left: number, top: number) => {
    clearTimeout(timer.current)
    setAt({ left, top, item })
    setShown(true)
  }
  const on = (item: Item): ItemHandlers => {
    if (!item.menu?.length) return {}
    return {
      'aria-haspopup': 'menu',
      onContextMenu: (e: MouseEvent<HTMLElement>) => {
        e.preventDefault()
        e.stopPropagation()
        // the keyboard's menu key gives no place: under the item instead
        const box = e.currentTarget.getBoundingClientRect()
        const placed = e.clientX !== 0 || e.clientY !== 0
        open(item, placed ? e.clientX : box.left + 24, placed ? e.clientY : box.bottom)
      },
      onTouchStart: (e) => {
        const t = e.touches[0]
        held.current = false
        start.current = { x: t.clientX, y: t.clientY }
        clearTimeout(timer.current)
        timer.current = setTimeout(() => {
          held.current = true
          open(item, t.clientX, t.clientY)
        }, PRESS)
      },
      onTouchMove: (e) => {
        const t = e.touches[0]
        if (Math.hypot(t.clientX - start.current.x, t.clientY - start.current.y) > DRIFT) clearTimeout(timer.current)
      },
      onTouchEnd: () => clearTimeout(timer.current),
      onTouchCancel: () => clearTimeout(timer.current),
    }
  }
  const pressed = () => {
    const was = held.current
    held.current = false
    return was
  }
  const menu = (
    <Menu
      open={shown}
      onClose={() => {
        // the finger that opened it lifts over the backdrop: not a dismissal
        if (!pressed()) setShown(false)
      }}
      anchorReference="anchorPosition"
      anchorPosition={at}
      slotProps={{
        list: { dense: true, 'aria-label': at?.item.primary ?? at?.item.id },
        root: { onContextMenu: (e: MouseEvent) => { e.preventDefault(); setShown(false) } },
      }}
    >
      {(at?.item.menu ?? []).map((a) => (
        <MenuItem key={a.id} data-action={a.id} onClick={() => { setShown(false); if (at) run(at.item.id, a.id) }}>
          {a.icon && (
            <ListItemIcon>
              <NamedIcon name={a.icon} fontSize="small" />
            </ListItemIcon>
          )}
          <ListItemText>{a.label}</ListItemText>
        </MenuItem>
      ))}
    </Menu>
  )
  return { on, pressed, menu }
}

// The button after an item's name; what follows it goes to the item's end
export function ItemAction({ action, compact, run }: { action: ListAction; compact: boolean; run: (id: string) => void }) {
  const only = (e: SyntheticEvent) => e.stopPropagation() // the item is not chosen, nor does it ripple
  return (
    <Tooltip title={action.label}>
      <IconButton
        size="small"
        aria-label={action.label}
        data-action={action.id}
        sx={{ ml: 0.5, mr: 'auto', flexShrink: 0, ...(compact ? { width: TOUCH, height: TOUCH } : { p: 0.25 }) }}
        onMouseDown={only}
        onTouchStart={only}
        onKeyDown={only}
        onKeyUp={only}
        onDoubleClick={only}
        onClick={(e) => {
          e.stopPropagation()
          run(action.id)
        }}
      >
        <NamedIcon name={action.icon || 'more_vert'} sx={{ fontSize: compact ? 22 : 18 }} />
      </IconButton>
    </Tooltip>
  )
}
