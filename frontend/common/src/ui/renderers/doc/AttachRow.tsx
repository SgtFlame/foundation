// The files being attached to a message, and the paper clip (forge 68v-2),
// for chat.composer and chat.attach.

import { useRef } from 'react'
import { Box, IconButton, LinearProgress, Stack, Tooltip, Typography } from '@mui/material'
import AttachFileIcon from '@mui/icons-material/AttachFile'
import CloseIcon from '@mui/icons-material/Close'
import DescriptionIcon from '@mui/icons-material/Description'
import RefreshIcon from '@mui/icons-material/Refresh'
import { useCompact } from '../../compact.ts'
import { ACCEPT, sizeText } from './attachments.ts'
import type { Attachments } from './useAttachments.ts'

export function AttachButton({ attachments, disabled }: { attachments: Attachments; disabled?: boolean }) {
  const picker = useRef<HTMLInputElement>(null)
  const compact = useCompact()
  return (
    <>
      <input ref={picker} type="file" multiple hidden accept={ACCEPT} aria-label="Files to attach"
        onChange={(e) => { attachments.add(Array.from(e.target.files ?? [])); e.target.value = '' }} />
      <Tooltip title="Attach files">
        <span>
          <IconButton aria-label="Attach files" disabled={disabled} onClick={() => picker.current?.click()} sx={compact ? { width: 44, height: 44 } : undefined}>
            <AttachFileIcon />
          </IconButton>
        </span>
      </Tooltip>
    </>
  )
}

export function AttachRow({ attachments }: { attachments: Attachments }) {
  const compact = useCompact()
  const { items, refused, over } = attachments
  if (items.length === 0 && !refused && !over) return null
  const button = compact ? { width: 44, height: 44 } : undefined
  return (
    <Stack spacing={0.5}>
      {over && (
        <Box sx={{ border: 1, borderStyle: 'dashed', borderColor: 'primary.main', borderRadius: 1, p: 1, textAlign: 'center' }}>
          <Typography variant="body2" color="primary">Drop to attach</Typography>
        </Box>
      )}
      <Stack direction="row" sx={{ flexWrap: 'wrap', gap: 1 }}>
        {items.map((a) => (
          <Stack key={a.key} direction="row" spacing={1} aria-label={a.file.name}
            sx={{ alignItems: 'center', border: 1, borderColor: a.error ? 'error.main' : 'divider', borderRadius: 1, p: 0.5, maxWidth: 320 }}>
            {a.preview
              ? <Box component="img" src={a.preview} alt="" sx={{ width: 40, height: 40, objectFit: 'cover', borderRadius: 0.5, flexShrink: 0 }} />
              : <DescriptionIcon color="action" />}
            <Box sx={{ minWidth: 0, flex: 1 }}>
              <Typography variant="body2" noWrap>{a.file.name}</Typography>
              {a.error
                ? <Typography variant="caption" color="error" component="div" role="alert">{a.error}</Typography>
                : a.ref
                  ? <Typography variant="caption" color="text.secondary" component="div">{sizeText(a.ref.size)}</Typography>
                  : <LinearProgress aria-label={`Uploading ${a.file.name}`} variant={a.progress > 0 && a.progress < 1 ? 'determinate' : 'indeterminate'} value={a.progress * 100} sx={{ my: 0.75, minWidth: 96 }} />}
            </Box>
            {a.error && (
              <Tooltip title="Try again">
                <IconButton size="small" aria-label={`Try ${a.file.name} again`} onClick={() => attachments.retry(a)} sx={button}><RefreshIcon fontSize="small" /></IconButton>
              </Tooltip>
            )}
            <Tooltip title="Remove">
              <IconButton size="small" aria-label={`Remove ${a.file.name}`} onClick={() => attachments.remove(a.key)} sx={button}><CloseIcon fontSize="small" /></IconButton>
            </Tooltip>
          </Stack>
        ))}
      </Stack>
      {refused && <Typography variant="caption" color="error" role="alert">{refused}</Typography>}
    </Stack>
  )
}
