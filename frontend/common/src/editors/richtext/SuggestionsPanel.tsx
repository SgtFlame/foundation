// The suggestions panel (forge 35b-3): the document's suggestions in
// order, grouped by author (a change's runs, such as a suggested table's
// cells, in one row), each accepted or rejected alone, an author's
// all at once, or everyone's. Someone who may only suggest rejects only
// their own (the room keeps them to suggestions).

import { useEffect, useState } from 'react'
import type { Editor } from '@tiptap/react'
import { Box, Button, IconButton, Stack, Tooltip, Typography } from '@mui/material'
import CheckIcon from '@mui/icons-material/Check'
import CloseIcon from '@mui/icons-material/Close'
import { resolveSuggestions, suggestedMeta, suggestionsOf, type Suggestion } from './suggestions.ts'

export function SuggestionsPanel({ editor, me, suggestOnly, onClose }: { editor: Editor; me: string; suggestOnly: boolean; onClose(): void }) {
  const [, setTick] = useState(0)
  useEffect(() => {
    const bump = () => setTick((t) => t + 1)
    editor.on('transaction', bump)
    return () => {
      editor.off('transaction', bump)
    }
  }, [editor])
  const all = suggestionsOf(editor.state.doc)
  const authors = [...new Map(all.map((s) => [s.author, s.name || `User ${s.author}`])).entries()]
  const resolve = (accept: boolean, which: (s: Suggestion) => boolean) => {
    const tr = resolveSuggestions(editor.state, accept, which)
    if (tr) editor.view.dispatch(tr.setMeta(suggestedMeta, true))
  }
  const mayAccept = !suggestOnly
  const mayReject = (s: Suggestion) => !suggestOnly || s.author === me
  return (
    <Box data-suggestions sx={{ width: 280, flexShrink: 0, borderLeft: 1, borderColor: 'divider', overflow: 'auto', p: 1 }}>
      <Stack sx={{ alignItems: 'center' }} direction="row">
        <Typography variant="subtitle2" sx={{ flex: 1 }}>Suggestions ({all.length})</Typography>
        <IconButton size="small" aria-label="Close suggestions" onClick={onClose}><CloseIcon fontSize="small" /></IconButton>
      </Stack>
      {all.length === 0 && <Typography variant="body2" color="text.secondary">No suggestions.</Typography>}
      {mayAccept && all.length > 0 && (
        <Stack direction="row" spacing={1} sx={{ my: 0.5 }}>
          <Button size="small" onClick={() => resolve(true, () => true)}>Accept all</Button>
          <Button size="small" onClick={() => resolve(false, () => true)}>Reject all</Button>
        </Stack>
      )}
      {authors.map(([author, name]) => (
        <Box key={author} sx={{ mt: 1 }}>
          <Stack sx={{ alignItems: 'center' }} direction="row">
            <Typography variant="caption" sx={{ fontWeight: 600, flex: 1 }}>{author === me ? 'You' : name}</Typography>
            {mayAccept && <Button size="small" sx={{ fontSize: 11 }} onClick={() => resolve(true, (s) => s.author === author)}>Accept</Button>}
            {(mayAccept || author === me) && <Button size="small" sx={{ fontSize: 11 }} onClick={() => resolve(false, (s) => s.author === author)}>Reject</Button>}
          </Stack>
          {rowsOf(all.filter((s) => s.author === author)).map((s) => (
            <Stack key={`${s.kind}-${s.id}-${s.from}`} direction="row" spacing={0.5} data-suggestion-row={s.id}
              sx={{ alignItems: 'center', pl: 1, py: 0.25, cursor: 'pointer', '&:hover': { bgcolor: 'action.hover' } }}
              onClick={() => editor.chain().setTextSelection({ from: s.from, to: s.to }).scrollIntoView().run()}>
              <Typography variant="body2" noWrap sx={{ flex: 1, color: s.kind === 'insertion' ? 'success.main' : 'error.main', textDecoration: s.kind === 'deletion' ? 'line-through' : undefined }}>
                {s.block ? 'Add blocks ' : s.kind === 'insertion' ? 'Add ' : 'Remove '}“{s.text.trim() || ' '}”
              </Typography>
              {mayAccept && (
                <Tooltip title="Accept"><IconButton size="small" aria-label="Accept" onClick={(e) => { e.stopPropagation(); resolve(true, (x) => x.id === s.id && x.kind === s.kind) }}><CheckIcon sx={{ fontSize: 16 }} /></IconButton></Tooltip>
              )}
              {mayReject(s) && (
                <Tooltip title="Reject"><IconButton size="small" aria-label="Reject" onClick={(e) => { e.stopPropagation(); resolve(false, (x) => x.id === s.id && x.kind === s.kind) }}><CloseIcon sx={{ fontSize: 16 }} /></IconButton></Tooltip>
              )}
            </Stack>
          ))}
        </Box>
      ))}
    </Box>
  )
}

// One row per suggestion: the runs of one change (a table's cells, 35b-5)
// joined
function rowsOf(list: Suggestion[]): Suggestion[] {
  const rows = new Map<string, Suggestion>()
  for (const s of list) {
    const key = `${s.kind}:${s.id}`
    const row = rows.get(key)
    if (!row) rows.set(key, { ...s })
    else {
      row.text = `${row.text} ${s.text}`
      row.from = Math.min(row.from, s.from)
      row.to = Math.max(row.to, s.to)
    }
  }
  return [...rows.values()]
}
