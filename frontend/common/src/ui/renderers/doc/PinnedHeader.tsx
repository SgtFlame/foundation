// doc.pinnedHeader (forge 68r-1): a space's or channel's document drawn in
// full above its transcript, collapsing to one line pinned at the top once
// the transcript beside it scrolls, or by Collapse. The pinned line shows
// the title, the first line and Updated while the reader has not seen the
// latest version; a click expands it again (on a phone, as a full-screen
// sheet). Its children are the document; its actions slot holds buttons
// such as Edit. Events: expand when it opens (a page marks the document
// seen there) and collapse.

import { useEffect, useRef, useState, type ReactNode } from 'react'
import { Box, Button, Chip, Dialog, DialogContent, DialogTitle, IconButton, Typography } from '@mui/material'
import ExpandLessIcon from '@mui/icons-material/ExpandLess'
import ExpandMoreIcon from '@mui/icons-material/ExpandMore'
import CloseIcon from '@mui/icons-material/Close'
import type { RendererProps } from '../../points.ts'
import { useCompact } from '../../compact.ts'

const str = (v: unknown) => (v === undefined || v === null ? '' : String(v))

export default function PinnedHeader(p: RendererProps) {
  const title = str(p.props.title)
  const summary = str(p.props.summary).split('\n').find((l) => l.trim() !== '') ?? ''
  const updated = p.props.updated === true
  const compact = useCompact()
  const maxHeight = typeof p.props.maxHeight === 'number' ? p.props.maxHeight : 360
  // Open at first when asked, or while it has changed since the reader saw it
  const [open, setOpen] = useState(() => !compact && (p.props.open === true || updated))
  const emit = useRef(p.emit)
  emit.current = p.emit
  const handles = useRef(p.handles)
  handles.current = p.handles
  const box = useRef<HTMLDivElement>(null)
  // An open document was shown: tell the page once, so it can be marked seen
  const told = useRef(false)

  const expand = () => {
    told.current = true
    setOpen(true)
    if (handles.current('expand')) emit.current('expand', {})
  }
  const collapse = () => {
    setOpen(false)
    if (handles.current('collapse')) emit.current('collapse', {})
  }
  useEffect(() => {
    if (open && !told.current && handles.current('expand')) {
      told.current = true
      emit.current('expand', {})
    }
  }, [open])

  // The transcript beside it scrolling folds it to its pinned line, as the
  // document scrolling off would
  useEffect(() => {
    const own = box.current
    const parent = own?.parentElement
    if (!own || !parent || compact) return
    const since = Date.now()
    const onScroll = (e: Event) => {
      const t = e.target as Node | null
      if (!t || own.contains(t) || Date.now() - since < 800) return
      setOpen((was) => {
        if (was && handles.current('collapse')) emit.current('collapse', {})
        return false
      })
    }
    parent.addEventListener('scroll', onScroll, true)
    return () => parent.removeEventListener('scroll', onScroll, true)
  }, [compact])

  if (p.props.empty === true && p.children.length === 0) return null
  const actions: ReactNode = p.slot('actions')
  const line = (
    <Box role="button" tabIndex={0} aria-expanded={open} aria-label={`${title}: show the document`} data-pinned-line
      onClick={expand} onKeyDown={(e) => (e.key === 'Enter' || e.key === ' ') && (e.preventDefault(), expand())}
      sx={{ display: 'flex', alignItems: 'center', gap: 1, px: 1.5, minHeight: compact ? 44 : 36, cursor: 'pointer', borderBottom: 1, borderColor: 'divider',
        bgcolor: 'background.paper', '&:hover': { bgcolor: 'action.hover' }, '&:focus-visible': { outline: 2, outlineColor: 'primary.main', outlineOffset: -2 } }}>
      <Typography variant="subtitle2" noWrap sx={{ flexShrink: 0, maxWidth: '45%' }}>{title}</Typography>
      <Typography variant="body2" color="text.secondary" noWrap sx={{ flex: 1, minWidth: 0 }}>{summary}</Typography>
      {updated && <Chip size="small" color="primary" label="Updated" sx={{ flexShrink: 0 }} />}
      <ExpandMoreIcon fontSize="small" sx={{ color: 'text.secondary', flexShrink: 0 }} />
    </Box>
  )
  if (compact) {
    return (
      <Box ref={box} data-pinned-header sx={{ position: 'sticky', top: 0, zIndex: 3, flexShrink: 0 }}>
        {line}
        <Dialog fullScreen open={open} onClose={collapse} aria-label={title}>
          <DialogTitle sx={{ display: 'flex', alignItems: 'center', gap: 1, pr: 1 }}>
            <Box sx={{ flex: 1, minWidth: 0 }}>{title}</Box>
            {actions}
            <IconButton aria-label="Close" onClick={collapse} sx={{ width: 44, height: 44 }}><CloseIcon /></IconButton>
          </DialogTitle>
          <DialogContent dividers>{p.children}</DialogContent>
        </Dialog>
      </Box>
    )
  }
  return (
    <Box ref={box} data-pinned-header data-open={open} sx={{ position: 'sticky', top: 0, zIndex: 3, flexShrink: 0, bgcolor: 'background.paper' }}>
      {open ? (
        <Box sx={{ borderBottom: 1, borderColor: 'divider' }}>
          <Box sx={{ display: 'flex', alignItems: 'center', gap: 1, px: 1.5, pt: 1 }}>
            <Typography variant="subtitle1" sx={{ flex: 1, minWidth: 0 }} noWrap>{title}</Typography>
            {updated && <Chip size="small" color="primary" label="Updated" />}
            {actions}
            <Button size="small" startIcon={<ExpandLessIcon />} onClick={collapse}>Collapse</Button>
          </Box>
          <Box sx={{ px: 1.5, pb: 1, maxHeight, overflow: 'auto' }}>{p.children}</Box>
        </Box>
      ) : line}
    </Box>
  )
}
