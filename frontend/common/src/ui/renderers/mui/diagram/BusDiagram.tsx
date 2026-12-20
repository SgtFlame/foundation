// mui.busDiagram (forge 23e-5b): a frame (a machine) holding boxes on one
// line (the bridge its containers share), each tinted by its tone, with a
// progress bar along its foot, pulsing while active. It keeps nothing: the
// server's nodes are drawn as they come (busDiagramLogic.ts).

import { Box, ButtonBase, LinearProgress, Typography, alpha, useTheme, type Theme } from '@mui/material'
import { keyframes } from '@emotion/react'
import type { RendererProps } from '../../../points.ts'
import { NamedIcon } from '../icons.tsx'
import { nodesOf, paletteOf, spokenOf, toneOf, type Tone } from './busDiagramLogic.ts'

const pulse = keyframes`
  0% { box-shadow: 0 0 0 0 var(--bus-glow); }
  70% { box-shadow: 0 0 0 8px transparent; }
  100% { box-shadow: 0 0 0 0 transparent; }
`

function colorOf(theme: Theme, tone: Tone): string {
  const p = paletteOf(tone)
  return p === 'grey' ? theme.palette.text.secondary : theme.palette[p].main
}

const STEM = 18

export default function BusDiagram(p: RendererProps) {
  const theme = useTheme()
  const nodes = nodesOf(p.props.nodes)
  const frameTone = toneOf(p.props.tone)
  const frame = colorOf(theme, frameTone)
  const selected = p.props.selected === undefined ? '' : String(p.props.selected)
  const height = typeof p.props.height === 'number' ? p.props.height : undefined
  const select = (id: string) => p.handles('select') && p.emit('select', { id })
  const reduced = typeof window !== 'undefined' && window.matchMedia?.('(prefers-reduced-motion: reduce)').matches
  return (
    <Box role="group" aria-label={p.props.label ? String(p.props.label) : 'Diagram'}
      sx={{
        border: 2, borderColor: frameTone === 'default' ? 'divider' : frame, borderRadius: 2, p: 2, minHeight: height, display: 'flex', flexDirection: 'column',
        bgcolor: alpha(frame, theme.palette.mode === 'dark' ? 0.06 : 0.03), ['--bus-glow' as string]: alpha(frame, 0.5),
        animation: p.props.active && !reduced ? `${pulse} 1.6s ease-out infinite` : undefined, ...(p.props.sx as object),
      }}>
      <Box sx={{ display: 'flex', alignItems: 'baseline', gap: 1, flexWrap: 'wrap' }}>
        <Typography variant="subtitle1" sx={{ fontWeight: 600 }}>{p.props.title ? String(p.props.title) : ''}</Typography>
        {p.props.caption ? <Typography variant="body2" color="text.secondary">{String(p.props.caption)}</Typography> : null}
      </Box>
      <Box sx={{ flex: 1, minHeight: 24 }} />
      {nodes.length > 0 && (
        <Box>
          <Box sx={{ display: 'flex', gap: 2, flexWrap: 'wrap', justifyContent: 'space-around', alignItems: 'flex-end' }}>
            {nodes.map((n) => {
              const c = colorOf(theme, n.tone)
              const on = n.id === selected
              return (
                <Box key={n.id} sx={{ display: 'flex', flexDirection: 'column', alignItems: 'center', minWidth: 120, flex: '1 1 120px', maxWidth: 200 }}>
                  <ButtonBase onClick={() => select(n.id)} aria-label={spokenOf(n)} aria-pressed={on} disabled={!p.handles('select')}
                    sx={{
                      width: '100%', display: 'block', textAlign: 'left', borderRadius: 1.5, border: on ? 3 : 2, borderColor: n.tone === 'default' ? 'divider' : c,
                      bgcolor: alpha(c, n.tone === 'default' ? 0.04 : 0.14), overflow: 'hidden', ['--bus-glow' as string]: alpha(c, 0.6),
                      animation: n.active && !reduced ? `${pulse} 1.4s ease-out infinite` : undefined, transition: 'background-color 300ms, border-color 300ms',
                    }}>
                    <Box sx={{ px: 1.5, pt: 1, pb: n.progress === undefined ? 1 : 0.75 }}>
                      <Box sx={{ display: 'flex', alignItems: 'center', gap: 0.75, color: c }}>
                        {n.icon && <NamedIcon name={n.icon} fontSize="small" />}
                        <Typography variant="body2" sx={{ fontWeight: 600, color: 'text.primary' }} noWrap>{n.label}</Typography>
                      </Box>
                      <Typography variant="caption" sx={{ color: c, display: 'block', minHeight: '1.5em' }} noWrap>{n.caption}</Typography>
                    </Box>
                    {n.progress !== undefined && (
                      <LinearProgress variant="determinate" value={n.progress} aria-hidden
                        sx={{ height: 4, bgcolor: alpha(c, 0.15), '& .MuiLinearProgress-bar': { bgcolor: c, transition: 'transform 600ms ease' } }} />
                    )}
                  </ButtonBase>
                  <Box sx={{ width: 2, height: STEM, bgcolor: n.tone === 'default' ? 'divider' : c }} />
                </Box>
              )
            })}
          </Box>
          <Box sx={{ height: 3, borderRadius: 2, bgcolor: 'divider' }} />
          {p.props.line ? <Typography variant="caption" color="text.secondary" sx={{ display: 'block', mt: 0.5 }}>{String(p.props.line)}</Typography> : null}
        </Box>
      )}
    </Box>
  )
}
