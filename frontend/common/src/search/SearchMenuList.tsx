// The menu of every Select and <TextField select> (forge 89i, through
// searchComponents.ts): MUI's own list, with a search over it once there are
// more options than fit at a glance. Its children are the options as MUI's
// SelectInput prepared them, so picking one works as it always did.

import { Children, isValidElement, useImperativeHandle, useRef, type ComponentType, type ReactElement, type ReactNode, type Ref } from 'react'
import { Box, MenuList, type MenuListProps } from '@mui/material'
import { useCompact } from '../ui/compact.ts'
import ListSearchBox from './ListSearchBox.tsx'
import { useListSearch } from './useListSearch.ts'

const enough = 8 // options before the search is offered

interface ListActions {
  adjustStyleForScrollbar?: (...args: never[]) => unknown
  focusInitialTarget?: () => void
}

// The words a node shows, for the options' search
function wordsOf(node: ReactNode): string {
  if (typeof node === 'string' || typeof node === 'number') return String(node)
  if (Array.isArray(node)) return node.map(wordsOf).join(' ')
  if (!isValidElement(node)) return ''
  const p = node.props as Record<string, unknown>
  return [p.primary, p.label, p.name, p.title, p.secondary, p.children].map((c) => wordsOf(c as ReactNode)).filter(Boolean).join(' ')
}

// MUI's Menu also gives its list actions, which MenuList's types leave out
const Options = MenuList as ComponentType<MenuListProps & { ref?: Ref<HTMLUListElement>; actions?: Ref<ListActions> }>

type Item = ReactElement<{ children?: ReactNode; title?: string; 'data-value'?: unknown }>

export default function SearchMenuList({ ref, actions, autoFocus, autoFocusItem, children, ...rest }: MenuListProps & { ref?: Ref<HTMLUListElement>; actions?: Ref<ListActions> }) {
  const all = Children.toArray(children).filter((c): c is Item => isValidElement(c))
  // Headers and dividers between the options have no value
  const options = all.filter((c) => c.props['data-value'] !== undefined)
  const compact = useCompact()
  const inner = useRef<ListActions>(null)
  const input = useRef<HTMLInputElement>(null)
  const frame = useRef<HTMLDivElement>(null)
  const { shown, searching, needed, box } = useListSearch(options, (o) => ({ id: String(o.key), title: wordsOf(o.props.children), text: o.props.title }), { min: enough })
  // On a phone the keyboard would cover the options: it opens on a tap
  const typeFirst = needed && !compact

  useImperativeHandle(actions, () => ({
    adjustStyleForScrollbar: (...args) => inner.current?.adjustStyleForScrollbar?.(...args),
    focusInitialTarget: () => {
      if (!typeFirst) {
        inner.current?.focusInitialTarget?.()
        return
      }
      frame.current?.querySelector('[role=option][aria-selected=true]')?.scrollIntoView({ block: 'center' })
      input.current?.focus({ preventScroll: true })
    },
  }))

  if (!needed) {
    return <Options ref={ref} actions={inner} autoFocus={autoFocus} autoFocusItem={autoFocusItem} {...rest}>{children}</Options>
  }
  const option = () => frame.current?.querySelector<HTMLElement>('[role=option]:not([aria-disabled=true])')
  return (
    <Box ref={frame} sx={{ minWidth: 260 }}>
      <Box sx={{ position: 'sticky', top: 0, zIndex: 2, bgcolor: 'background.paper', backgroundImage: 'inherit', p: 1 }}>
        <ListSearchBox {...box} inputRef={input}
          onKeyDown={(e) => {
            if (e.key === 'Escape') return // closes the menu
            // The menu's own keys pick options by their first letters
            e.stopPropagation()
            if (e.key === 'ArrowDown') {
              e.preventDefault()
              option()?.focus()
            } else if (e.key === 'Enter' && searching) {
              e.preventDefault()
              option()?.click()
            }
          }} />
      </Box>
      <Options ref={ref} actions={inner} autoFocus={autoFocus && !typeFirst} autoFocusItem={autoFocusItem && !typeFirst} {...rest}
        sx={searching ? { '& [role=option]:first-of-type': { bgcolor: 'action.hover' } } : undefined}>
        {searching ? shown : all}
      </Options>
    </Box>
  )
}
