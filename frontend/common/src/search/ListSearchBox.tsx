// The search field over a list (forge 89i): typing narrows and orders the
// list at once; the sparkle also finds items by what they mean.

import type { KeyboardEvent, Ref } from 'react'
import { CircularProgress, IconButton, InputAdornment, TextField, Tooltip } from '@mui/material'
import type { SxProps, Theme } from '@mui/material'
import AutoAwesomeIcon from '@mui/icons-material/AutoAwesome'
import CloseIcon from '@mui/icons-material/Close'
import SearchIcon from '@mui/icons-material/Search'
import type { SearchBox } from './useListSearch.ts'

interface Props extends SearchBox {
  label?: string // its accessible name and placeholder, such as Search agents
  autoFocus?: boolean
  inputRef?: Ref<HTMLInputElement>
  note?: string // said under the field, such as how much was searched
  onKeyDown?: (e: KeyboardEvent) => void
  sx?: SxProps<Theme>
}

export default function ListSearchBox({ query, onQuery, meaning, found, label = 'Search', autoFocus, inputRef, note, onKeyDown, sx }: Props) {
  const problem = meaning.problem && `Search by meaning is unavailable: ${meaning.problem}`
  const empty = query.trim() !== '' && found === 0 ? (meaning.busy ? 'Searching by meaning…' : 'Nothing found') : undefined
  return (
    <TextField size="small" fullWidth placeholder={label} value={query} autoFocus={autoFocus} inputRef={inputRef}
      sx={[{ boxSizing: 'border-box' }, ...(Array.isArray(sx) ? sx : [sx])]}
      onChange={(e) => onQuery(e.target.value)}
      onKeyDown={(e) => {
        // Escape empties the search before it closes what the list is in
        if (e.key === 'Escape' && query) {
          e.stopPropagation()
          onQuery('')
          return
        }
        onKeyDown?.(e)
      }}
      helperText={problem || empty || note}
      slotProps={{
        htmlInput: { 'aria-label': label, autoComplete: 'off', spellCheck: false },
        formHelperText: { role: 'status', sx: { mx: 0 } },
        input: {
          startAdornment: (
            <InputAdornment position="start">
              <SearchIcon fontSize="small" />
            </InputAdornment>
          ),
          endAdornment: (
            <InputAdornment position="end">
              {query && (
                <IconButton size="small" aria-label="Clear the search" onClick={() => onQuery('')}>
                  <CloseIcon fontSize="small" />
                </IconButton>
              )}
              {meaning.allowed && (
                <Tooltip title={meaning.on ? 'Also searching by meaning. Click for keywords only' : 'Also search by meaning (uses AI)'}>
                  <IconButton size="small" aria-label="Search by meaning" aria-pressed={meaning.on} color={meaning.on ? 'primary' : 'default'} onClick={meaning.toggle}>
                    {meaning.busy ? <CircularProgress size={16} /> : <AutoAwesomeIcon sx={{ fontSize: 16, opacity: meaning.on ? 1 : 0.5 }} />}
                  </IconButton>
                </Tooltip>
              )}
            </InputAdornment>
          ),
        },
      }} />
  )
}
