// mui.gauge (forge 72c-1): a share of something that can run out, as a ring
// of segments with its limit marked and the number in its middle. Past the
// limit it turns amber and says so.

import { Box, alpha, useTheme } from '@mui/material'
import type { RendererProps } from '../../points.ts'
import { colorOf, lookOf, segments, stateOf, stateWord, type State } from './look.ts'
import { say, unitOf } from './say.ts'

const COUNT = 36
const FROM = -135
const TO = 135

export default function Gauge(p: RendererProps) {
  const theme = useTheme()
  const look = lookOf(theme.palette.mode)
  const raw = p.props.value === null || p.props.value === '' ? NaN : Number(p.props.value)
  const known = Number.isFinite(raw)
  const max = Number(p.props.max) > 0 ? Number(p.props.max) : 1
  const share = known ? Math.max(0, Math.min(1, raw / max)) : 0
  const limit = Number.isFinite(Number(p.props.limit)) && p.props.limit !== null && p.props.limit !== undefined ? Number(p.props.limit) / max : undefined
  const state: State = stateOf(p.props.state) ?? (!known ? 'noNews' : limit !== undefined && share >= limit ? 'slow' : 'fine')
  const color = colorOf(look, state)
  const size = typeof p.props.size === 'number' && p.props.size > 40 ? p.props.size : 148
  const label = String(p.props.label ?? '')
  const caption = p.props.caption ? String(p.props.caption) : ''
  const text = p.props.text ? String(p.props.text) : known ? say(raw, unitOf(p.props.unit ?? 'share')) : '–'
  const lit = Math.round(share * COUNT)
  const mid = size / 2
  const ring = segments(mid, mid, mid - 13, COUNT, FROM, TO, 1.6)
  const on = ring.slice(0, known ? Math.max(lit, raw > 0 ? 1 : 0) : 0).join('')
  const tick = limit === undefined ? undefined : segments(mid, mid, mid - 3, 1, FROM + (TO - FROM) * limit - 1.4, FROM + (TO - FROM) * limit + 1.4, 0)[0]
  return (
    <Box role="meter" aria-label={label} aria-valuemin={0} aria-valuemax={max} aria-valuenow={known ? raw : undefined}
      aria-valuetext={[text, state === 'fine' ? '' : stateWord[state], caption].filter(Boolean).join(', ')}
      sx={{ display: 'flex', flexDirection: 'column', alignItems: 'center', minWidth: 0, textAlign: 'center', ...(p.props.sx as object) }}>
      <Box sx={{ position: 'relative', width: size, height: size * 0.88 }}>
        <svg width={size} height={size} aria-hidden fill="none" style={{ position: 'absolute', inset: 0 }}>
          <path d={ring.join('')} stroke={alpha(color, look.glow ? 0.16 : 0.2)} strokeWidth={9} />
          {look.glow > 0 && <path d={on} stroke={color} strokeWidth={17} opacity={0.13} />}
          <path d={on} stroke={color} strokeWidth={9} />
          <path d={segments(mid, mid, mid - 23, 1, FROM, TO, 0)[0].replace(/ 0 0 1 /, ' 0 1 1 ')} stroke={alpha(color, 0.35)} strokeWidth={1} />
          {tick && <path d={tick} stroke={theme.palette.text.primary} strokeWidth={6} />}
        </svg>
        <Box sx={{ position: 'absolute', inset: 0, top: size * 0.06, display: 'flex', flexDirection: 'column', alignItems: 'center', justifyContent: 'center' }}>
          <Box sx={{ fontSize: size * 0.19, fontWeight: 500, lineHeight: 1.1, fontVariantNumeric: 'tabular-nums' }}>{text}</Box>
          <Box sx={{ fontSize: 11, fontWeight: 600, letterSpacing: '0.14em', textTransform: 'uppercase', color: 'text.secondary', mt: 0.5 }}>{label}</Box>
        </Box>
      </Box>
      <Box sx={{ fontSize: 12, color: 'text.secondary', minHeight: 18 }}>
        {state !== 'fine' && <Box component="span" sx={{ color, fontWeight: 600 }}>{stateWord[state]}{caption ? '. ' : ''}</Box>}
        {caption}
      </Box>
    </Box>
  )
}
