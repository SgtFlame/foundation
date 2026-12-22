// chart.states (forge 72c-1): how something was over a stretch of time, a
// bar per moment. What is worse is taller as well as another colour.

import { Box, alpha, useTheme } from '@mui/material'
import type { RendererProps } from '../../points.ts'
import { colorOf, lookOf, stateOf, stateWord, type State } from './look.ts'
import { useBox } from './useBox.ts'
import { mergeStates } from './states.ts'

const tall: Record<State, number> = { fine: 0.38, slow: 0.7, noNews: 0.5, down: 1 }

export default function States(p: RendererProps) {
  const theme = useTheme()
  const look = lookOf(theme.palette.mode)
  const { ref, size } = useBox<HTMLDivElement>()
  const all = Array.isArray(p.props.states) ? p.props.states.map(stateOf) : []
  const height = typeof p.props.height === 'number' ? p.props.height : 18
  const shown = mergeStates(all, Math.max(10, Math.min(60, Math.floor(size.w / 4))))
  const worst = (['down', 'noNews', 'slow'] as State[]).filter((s) => all.includes(s))
  const each = shown.length ? size.w / shown.length : 0
  const label = `${p.props.label ? `${String(p.props.label)}: ` : ''}${worst.length ? worst.map((s) => stateWord[s].toLowerCase()).join(', ') + ' for part of it' : all.some(Boolean) ? 'fine throughout' : 'nothing known'}`
  return (
    <Box ref={ref} role="img" aria-label={label} title={label} sx={{ height, width: '100%', ...(p.props.sx as object) }}>
      <svg width={size.w} height={height} aria-hidden style={{ display: 'block' }}>
        {shown.map((s, i) => {
          const h = Math.max(2, height * (s ? tall[s] : 0.08))
          const c = colorOf(look, s)
          return <rect key={i} x={i * each} y={height - h} width={Math.max(1, each - 1.5)} height={h} fill={s === 'noNews' ? 'none' : s === undefined ? alpha(c, 0.3) : s === 'fine' ? alpha(c, 0.55) : c} stroke={s === 'noNews' ? c : 'none'} strokeWidth={1} />
        })}
      </svg>
    </Box>
  )
}
