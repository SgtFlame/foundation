// The emoji picker: every emoji by kind, the ones picked last on top, and
// a search by name or meaning. EmojiButton opens it from a smiley (a
// reaction, a message box) and EmojiField from a field holding one emoji.

import { useEffect, useMemo, useRef, useState, type KeyboardEvent, type ReactNode } from 'react'
import { Box, ButtonBase, FormControl, IconButton, InputAdornment, InputLabel, OutlinedInput, Popover, TextField, Tooltip, Typography } from '@mui/material'
import AddReactionOutlinedIcon from '@mui/icons-material/AddReactionOutlined'
import ClearIcon from '@mui/icons-material/Clear'
import SearchIcon from '@mui/icons-material/Search'
import SentimentSatisfiedAltIcon from '@mui/icons-material/SentimentSatisfiedAlt'
import { useVirtualizer } from '@tanstack/react-virtual'
import { emojiGroups, loadEmoji, loadedEmoji, pickedEmoji, recentEmoji, searchEmoji, warmEmoji, type Emoji } from './emoji.ts'

const COLUMNS = 9
const CELL = 36
const HEADER = 28

type Row = { title: string; group: number } | { cells: Emoji[]; first: number }

// The rows drawn: a header over each kind's emoji, or the search's alone
function rowsOf(sections: { title: string; group: number; list: Emoji[] }[]): { rows: Row[]; flat: Emoji[] } {
  const rows: Row[] = []
  const flat: Emoji[] = []
  for (const s of sections) {
    if (s.list.length === 0) continue
    if (s.title) rows.push({ title: s.title, group: s.group })
    for (let i = 0; i < s.list.length; i += COLUMNS) {
      const cells = s.list.slice(i, i + COLUMNS)
      rows.push({ cells, first: flat.length })
      flat.push(...cells)
    }
  }
  return { rows, flat }
}

const RECENT_GROUP = -1

export function EmojiPicker({ onPick }: { onPick: (char: string) => void }) {
  const [list, setList] = useState(loadedEmoji())
  const [failed, setFailed] = useState(false)
  const [query, setQuery] = useState('')
  const [active, setActive] = useState(0)
  const [recent] = useState(recentEmoji)
  const scroller = useRef<HTMLDivElement>(null)
  useEffect(() => {
    let alive = true
    loadEmoji().then((l) => alive && setList(l), () => alive && setFailed(true))
    return () => {
      alive = false
    }
  }, [])
  const { rows, flat } = useMemo(() => {
    if (query.trim()) return rowsOf([{ title: '', group: 0, list: searchEmoji(query, 90, list) }])
    const byChar = new Map(list.map((e) => [e.char, e]))
    return rowsOf([
      { title: 'Recent', group: RECENT_GROUP, list: recent.flatMap((c) => byChar.get(c) ?? []) },
      ...emojiGroups.map((g, i) => ({ title: g.title, group: i, list: list.filter((e) => e.group === i) })),
    ])
  }, [query, list, recent])
  const rowsRef = useRef(rows)
  useEffect(() => {
    rowsRef.current = rows
  }, [rows])
  const virtual = useVirtualizer({
    count: rows.length,
    getScrollElement: () => scroller.current,
    estimateSize: (i) => ('cells' in rows[i] ? CELL : HEADER),
    overscan: 4,
  })
  // Sizes are kept by index, and a search changes which rows are headers
  useEffect(() => virtual.measure(), [rows, virtual])

  const pick = (e: Emoji | undefined) => {
    if (!e) return
    pickedEmoji(e.char)
    onPick(e.char)
  }
  const move = (to: number) => {
    const next = Math.max(0, Math.min(flat.length - 1, to))
    setActive(next)
    virtual.scrollToIndex(rows.findIndex((r) => 'cells' in r && next < r.first + r.cells.length))
  }
  // Up and down keep the column across kinds, whose last rows are short
  const moveRow = (by: 1 | -1) => {
    const lines = rows.filter((r) => 'cells' in r)
    const at = lines.findIndex((r) => active < r.first + r.cells.length)
    const to = lines[at + by]
    if (to) move(to.first + Math.min(active - lines[at].first, to.cells.length - 1))
  }
  const onKeyDown = (e: KeyboardEvent) => {
    if (e.key === 'ArrowDown') moveRow(1)
    else if (e.key === 'ArrowUp') moveRow(-1)
    else if (e.key === 'ArrowRight') move(active + 1)
    else if (e.key === 'ArrowLeft') move(active - 1)
    else if (e.key === 'Enter') pick(flat[active])
    else return
    e.preventDefault()
  }
  const shown = flat[active]
  return (
    <Box sx={{ width: COLUMNS * CELL + 24, maxWidth: '100%', display: 'flex', flexDirection: 'column' }} data-emoji-picker>
      <Box sx={{ p: 1, pb: 0.5 }}>
        <TextField autoFocus fullWidth size="small" placeholder="Search emoji" value={query} onKeyDown={onKeyDown}
          onChange={(e) => { setQuery(e.target.value); setActive(0); scroller.current?.scrollTo({ top: 0 }) }}
          slotProps={{ htmlInput: { 'aria-label': 'Search emoji' }, input: { startAdornment: <InputAdornment position="start"><SearchIcon fontSize="small" /></InputAdornment> } }} />
      </Box>
      <Box sx={{ display: 'flex', justifyContent: 'space-between', px: 1 }}>
        {emojiGroups.map((g, i) => (
          <Tooltip key={g.title} title={g.title}>
            <ButtonBase aria-label={g.title} sx={{ width: 34, height: 32, borderRadius: 1, fontSize: 17, '&:hover': { bgcolor: 'action.hover' } }}
              onClick={() => {
                setQuery('')
                // The rows are the search's until the next render
                requestAnimationFrame(() => {
                  const at = rowsRef.current.findIndex((r) => 'title' in r && r.group === i)
                  if (at < 0) return
                  virtual.scrollToIndex(at, { align: 'start' })
                  const next = rowsRef.current[at + 1]
                  if (next && 'cells' in next) setActive(next.first)
                })
              }}>
              {g.icon}
            </ButtonBase>
          </Tooltip>
        ))}
      </Box>
      <Box ref={scroller} role="listbox" aria-label="Emoji" sx={{ height: 280, overflowY: 'auto', overflowX: 'hidden', px: 1 }}>
        {failed && <Typography variant="body2" color="error" sx={{ p: 1 }}>The emoji did not load. Close this and try again.</Typography>}
        {!failed && list.length > 0 && flat.length === 0 && <Typography variant="body2" color="text.secondary" sx={{ p: 1 }}>No emoji is called that</Typography>}
        <Box style={{ height: virtual.getTotalSize(), position: 'relative' }}>
          {virtual.getVirtualItems().map((v) => {
            const row = rows[v.index]
            return (
              <div key={v.key} style={{ position: 'absolute', top: 0, left: 0, right: 0, height: v.size, transform: `translateY(${v.start}px)`, display: 'flex', alignItems: 'center' }}>
                {'cells' in row
                  ? row.cells.map((e, c) => (
                      <ButtonBase key={e.char} role="option" aria-selected={row.first + c === active} aria-label={e.names[0].replaceAll('_', ' ')} title={`:${e.names[0]}:`}
                        onClick={() => pick(e)} onMouseEnter={() => setActive(row.first + c)}
                        sx={{ width: CELL, height: CELL, flexShrink: 0, borderRadius: 1, fontSize: 22, bgcolor: row.first + c === active ? 'action.selected' : undefined }}>
                        {e.char}
                      </ButtonBase>
                    ))
                  : <Typography variant="caption" color="text.secondary" sx={{ fontWeight: 600 }}>{row.title}</Typography>}
              </div>
            )
          })}
        </Box>
      </Box>
      <Box sx={{ display: 'flex', alignItems: 'center', gap: 1, height: 40, px: 1.5, borderTop: 1, borderColor: 'divider' }}>
        {shown && <Box component="span" sx={{ fontSize: 22 }}>{shown.char}</Box>}
        {shown && <Typography variant="body2" color="text.secondary" noWrap>{`:${shown.names[0]}:`}</Typography>}
      </Box>
    </Box>
  )
}

// The picker over what opened it. Presses inside stay inside: React hands
// them to the row or the sheet the button is in otherwise.
function PickerPopover({ anchor, onClose, onPick }: { anchor: HTMLElement | null; onClose: () => void; onPick: (char: string) => void }) {
  return (
    <Popover open={!!anchor} anchorEl={anchor} onClose={onClose} onClick={(e) => e.stopPropagation()} onMouseDown={(e) => e.stopPropagation()} onKeyDown={(e) => e.stopPropagation()}
      anchorOrigin={{ vertical: 'bottom', horizontal: 'left' }} disableRestoreFocus>
      <EmojiPicker onPick={(c) => { onClose(); onPick(c) }} />
    </Popover>
  )
}

export function EmojiButton({ label = 'Emoji', reaction, disabled, size, icon, onPick }: {
  label?: string
  reaction?: boolean // the smiley with a plus, as chat apps draw Add reaction
  disabled?: boolean
  size?: number // its width and height in pixels
  icon?: ReactNode
  onPick: (char: string) => void
}) {
  const [anchor, setAnchor] = useState<HTMLElement | null>(null)
  return (
    <>
      <Tooltip title={label}>
        <span>
          <IconButton size="small" aria-label={label} aria-haspopup="dialog" data-keeps-sheet disabled={disabled} sx={size ? { width: size, height: size } : undefined}
            onPointerEnter={warmEmoji} onClick={(e) => setAnchor(e.currentTarget)}>
            {icon ?? (reaction ? <AddReactionOutlinedIcon fontSize="small" /> : <SentimentSatisfiedAltIcon fontSize="small" />)}
          </IconButton>
        </span>
      </Tooltip>
      <PickerPopover anchor={anchor} onClose={() => setAnchor(null)} onPick={onPick} />
    </>
  )
}

export function EmojiField({ label = 'Emoji', value, placeholder, disabled, onChange }: {
  label?: string
  value: string
  placeholder?: string // shown faintly while there is none
  disabled?: boolean
  onChange: (char: string) => void
}) {
  const [anchor, setAnchor] = useState<HTMLElement | null>(null)
  const box = useRef<HTMLDivElement>(null)
  const open = () => {
    if (!disabled) setAnchor(box.current)
  }
  return (
    <>
      <FormControl size="small" disabled={disabled} sx={{ width: 104, flexShrink: 0 }} data-emoji-field>
        <InputLabel shrink>{label}</InputLabel>
        <OutlinedInput ref={box} notched label={label} readOnly value={value} placeholder={placeholder} onClick={open}
          onKeyDown={(e) => {
            if (e.key === 'Enter' || e.key === ' ' || e.key === 'ArrowDown') {
              e.preventDefault()
              open()
            } else if ((e.key === 'Backspace' || e.key === 'Delete') && value && !disabled) onChange('')
          }}
          onPointerEnter={warmEmoji}
          inputProps={{ 'aria-label': label, 'aria-haspopup': 'dialog', style: { cursor: disabled ? undefined : 'pointer', fontSize: 18 } }}
          sx={{ pr: 0.5 }}
          endAdornment={value && !disabled
            ? <IconButton size="small" aria-label="Remove the emoji" onClick={(e) => { e.stopPropagation(); onChange('') }}><ClearIcon sx={{ fontSize: 16 }} /></IconButton>
            : <SentimentSatisfiedAltIcon fontSize="small" sx={{ color: disabled ? 'action.disabled' : 'action.active', mr: 0.5, pointerEvents: 'none' }} />} />
      </FormControl>
      <PickerPopover anchor={anchor} onClose={() => setAnchor(null)} onPick={onChange} />
    </>
  )
}
