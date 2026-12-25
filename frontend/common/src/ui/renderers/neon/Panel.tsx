// mui.panel (forge 72c-1): a box drawn as a thin luminous outline with cut
// corners and brighter brackets, its title set into the top edge. Its state
// colours the outline and is said in words beside the title.

import { type KeyboardEvent } from 'react'
import { Box, alpha, useTheme } from '@mui/material'
import type { RendererProps } from '../../points.ts'
import { useCompact } from '../../compact.ts'
import { NamedIcon } from '../mui/icons.tsx'
import { brackets, colorOf, lookOf, outline, stateOf, stateWord } from './look.ts'
import { useBox } from './useBox.ts'

const CUT = 14
const START = 26 // where the title begins on the top edge
const str = (v: unknown) => (v === undefined || v === null ? '' : String(v))

export default function Panel(p: RendererProps) {
  const theme = useTheme()
  const look = lookOf(theme.palette.mode)
  const state = stateOf(p.props.state)
  const color = colorOf(look, state)
  const title = str(p.props.title)
  const caption = str(p.props.caption)
  const word = state && state !== 'fine' ? str(p.props.word) || stateWord[state] : ''
  const { ref, size } = useBox<HTMLDivElement>()
  const { ref: head, size: { w: gap } } = useBox<HTMLDivElement>()
  const opens = p.handles('open')
  const open = () => p.emit('open', {})
  const line = outline(size.w, size.h, CUT, title ? [START, START + gap] : undefined)
  const actions = p.slot('actions')
  const compact = useCompact()
  return (
    <Box ref={ref} role={opens ? 'button' : title ? 'group' : undefined} aria-label={title ? [title, word].filter(Boolean).join(', ') : undefined} tabIndex={opens ? 0 : undefined}
      onClick={opens ? open : undefined}
      onKeyDown={opens ? (e: KeyboardEvent) => e.key === 'Enter' && e.target === e.currentTarget && open() : undefined}
      sx={{
        position: 'relative', minWidth: 0, overflowWrap: 'break-word', boxSizing: 'border-box', pt: title ? 2.25 : 1.75, pb: 1.75, px: 2, height: typeof p.props.height === 'number' ? p.props.height : '100%',
        display: 'flex', flexDirection: 'column', cursor: opens ? 'pointer' : undefined, outline: 'none', ['--line' as string]: alpha(color, look.glow ? 0.55 : 0.5),
        ...(opens && { '&:hover, &:focus-visible': { ['--line' as string]: color } }), ...(p.props.sx as object),
      }}>
      <Box component="svg" aria-hidden width={size.w} height={size.h} sx={{ position: 'absolute', inset: 0, pointerEvents: 'none', overflow: 'visible' }}>
        {size.w > 0 && (
          <g fill="none" stroke={color} strokeLinejoin="round">
            <path d={outline(size.w, size.h, CUT)} stroke="none" fill={alpha(color, state === 'down' ? 0.07 : look.glow ? 0.03 : 0.025)} />
            {look.glow > 0 && <path d={line} strokeWidth={7} opacity={0.06} />}
            {look.glow > 0 && <path d={line} strokeWidth={3} opacity={0.12} />}
            <Box component="path" d={line} sx={{ stroke: 'var(--line)', transition: 'stroke 200ms' }} strokeWidth={1} strokeDasharray={state === 'noNews' ? '6 5' : undefined} />
            {look.glow > 0 && <path d={brackets(size.w, size.h, CUT, 34)} strokeWidth={6} opacity={0.18} />}
            <path d={brackets(size.w, size.h, CUT, 34)} strokeWidth={2} />
          </g>
        )}
      </Box>
      {title && (
        <Box ref={head} sx={{ position: 'absolute', top: 0, left: START, transform: 'translateY(-50%)', px: 1, display: 'flex', alignItems: 'center', gap: 0.75, maxWidth: `calc(100% - ${START + 20}px)`, whiteSpace: 'nowrap', color: 'text.primary' }}>
          {p.props.icon ? <NamedIcon name={str(p.props.icon)} sx={{ fontSize: 15, color }} /> : null}
          <Box component="span" sx={{ fontSize: 11, fontWeight: 600, letterSpacing: '0.16em', textTransform: 'uppercase', overflow: 'hidden', textOverflow: 'ellipsis' }}>{title}</Box>
          {word && <Box component="span" sx={{ fontSize: 11, fontWeight: 600, letterSpacing: '0.04em', color }}>{word}</Box>}
        </Box>
      )}
      {caption && <Box sx={{ fontSize: 12.5, color: 'text.secondary', mb: 1, pr: actions.length ? 5 : 0 }}>{caption}</Box>}
      {actions.length > 0 && (
        <Box onClick={(e) => e.stopPropagation()} sx={{ position: 'absolute', zIndex: 1, top: 4, right: 8, display: 'flex', '& .MuiIconButton-root': { color: 'text.secondary', p: compact ? 1.25 : 0.5, '&:hover, &:focus-visible': { color } }, '& .MuiSvgIcon-root': { fontSize: 18 } }}>{actions}</Box>
      )}
      {p.children}
    </Box>
  )
}
