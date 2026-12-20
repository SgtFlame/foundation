// mui.collapse (forge 23e-5b): children folded behind a summary line; open
// or closed is the reader's own, kept here. Closed, nothing below is drawn.

import { useState } from 'react'
import { Box, ButtonBase, Typography } from '@mui/material'
import ExpandMoreIcon from '@mui/icons-material/ExpandMore'
import ChevronRightIcon from '@mui/icons-material/ChevronRight'
import type { RendererProps } from '../../../points.ts'

export default function Collapse(p: RendererProps) {
  const [open, setOpen] = useState(p.props.open === true)
  const toggle = () => {
    setOpen(!open)
    if (p.handles('toggle')) p.emit('toggle', { open: !open })
  }
  return (
    <Box sx={p.props.sx as object}>
      <ButtonBase onClick={toggle} aria-expanded={open} sx={{ display: 'flex', alignItems: 'center', gap: 0.5, borderRadius: 1, px: 0.5, color: 'text.secondary' }}>
        {open ? <ExpandMoreIcon fontSize="small" /> : <ChevronRightIcon fontSize="small" />}
        <Typography variant="body2">{p.props.summary === undefined ? '' : String(p.props.summary)}</Typography>
      </ButtonBase>
      {open && (
        <Box sx={{ mt: 1 }}>
          {p.props.text !== undefined && String(p.props.text) !== '' && (
            <Box component="pre" sx={{ m: 0, p: 1.5, borderRadius: 1, bgcolor: 'action.hover', fontFamily: 'monospace', fontSize: 13, lineHeight: 1.5, overflow: 'auto', maxHeight: 360, whiteSpace: 'pre' }}>
              {String(p.props.text)}
            </Box>
          )}
          {p.children}
        </Box>
      )}
    </Box>
  )
}
