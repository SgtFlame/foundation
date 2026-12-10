// mui.variableInput (forge 50b-1): a text field whose value may hold
// {{ expressions }} over a workflow's data. The { } button opens a menu of
// the variables the page gives (grouped, searchable, each with a sample
// value) and inserts {{ path }} at the caret; the expressions the value
// holds show as chips below it. Typing is kept in the browser and sent,
// debounced, as change {value}, and at once on blur.

import { useEffect, useMemo, useRef, useState } from 'react'
import { Box, Chip, IconButton, InputAdornment, ListSubheader, Menu, MenuItem, ListItemText, TextField, Tooltip } from '@mui/material'
import DataObjectIcon from '@mui/icons-material/DataObject'
import type { RendererProps } from '../../points.ts'
import { expressionsIn, filterVariables, groupVariables, insertVariable, sampleText, type Variable } from './variableText.ts'

const str = (v: unknown) => (v === undefined || v === null ? '' : String(v))

function variablesOf(v: unknown): Variable[] {
  if (!Array.isArray(v)) return []
  return v
    .map((x) => (typeof x === 'string' ? { path: x } : x && typeof x === 'object' ? (x as Variable) : null))
    .filter((x): x is Variable => !!x && typeof x.path === 'string' && x.path !== '')
}

export function VariableInput(p: RendererProps) {
  const server = str(p.props.value)
  const [text, setText] = useState(server)
  const sent = useRef(server)
  useEffect(() => {
    // the server's value wins only when it changed from what it last was
    setText(server)
    sent.current = server
  }, [server])
  const emit = useRef(p.emit)
  emit.current = p.emit
  const send = (value: string) => {
    if (value === sent.current) return
    sent.current = value
    emit.current('change', { value })
  }
  const debounce = typeof p.props.debounce === 'number' ? (p.props.debounce as number) : 400
  useEffect(() => {
    if (text === sent.current) return
    const t = setTimeout(() => send(text), debounce)
    return () => clearTimeout(t)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [text, debounce])

  const input = useRef<HTMLInputElement | HTMLTextAreaElement | null>(null)
  const selection = useRef({ start: 0, end: 0 })
  const [menu, setMenu] = useState<HTMLElement | null>(null)
  const [query, setQuery] = useState('')
  const variables = useMemo(() => variablesOf(p.props.variables), [p.props.variables])
  const groups = groupVariables(filterVariables(variables, query))
  const used = expressionsIn(text)
  const disabled = !!p.props.disabled
  const label = str(p.props.label)

  const remember = () => {
    const el = input.current
    if (el) selection.current = { start: el.selectionStart ?? text.length, end: el.selectionEnd ?? text.length }
  }

  function insert(v: Variable) {
    const { start, end } = selection.current
    const next = insertVariable(text, Math.min(start, text.length), Math.min(end, text.length), v.path)
    setText(next.value)
    send(next.value)
    setMenu(null)
    setQuery('')
    requestAnimationFrame(() => {
      const el = input.current
      if (!el) return
      el.focus()
      el.setSelectionRange(next.caret, next.caret)
    })
  }

  const labelOf = (expr: string) => variables.find((v) => v.path === expr)?.label ?? expr

  return (
    <Box>
      <TextField
        fullWidth size="small" label={label || undefined} value={text} disabled={disabled}
        placeholder={str(p.props.placeholder) || undefined}
        helperText={str(p.props.helperText) || undefined}
        multiline={!!p.props.multiline} minRows={p.props.multiline ? 2 : undefined}
        inputRef={input}
        onChange={(e) => setText(e.target.value)}
        onSelect={remember} onKeyUp={remember} onClick={remember}
        onBlur={() => { remember(); send(text) }}
        slotProps={{
          input: {
            sx: { fontFamily: used.length ? 'monospace' : undefined },
            endAdornment: variables.length > 0 && !disabled ? (
              <InputAdornment position="end">
                <Tooltip title="Insert a value from an earlier step">
                  <IconButton size="small" aria-label="Insert a value" edge="end"
                    onMouseDown={(e) => { e.preventDefault(); remember() }}
                    onClick={(e) => setMenu(e.currentTarget)}>
                    <DataObjectIcon fontSize="small" />
                  </IconButton>
                </Tooltip>
              </InputAdornment>
            ) : undefined,
          },
        }}
      />
      {used.length > 0 && (
        <Box sx={{ display: 'flex', flexWrap: 'wrap', gap: 0.5, mt: 0.5 }}>
          {used.map((e) => <Chip key={e} size="small" variant="outlined" color="primary" label={labelOf(e)} title={`{{ ${e} }}`} />)}
        </Box>
      )}
      <Menu anchorEl={menu} open={!!menu} onClose={() => { setMenu(null); setQuery('') }}
        slotProps={{ paper: { sx: { maxHeight: 360, minWidth: 280 } } }} autoFocus={false}>
        <Box sx={{ px: 1, pb: 1 }} onKeyDown={(e) => e.stopPropagation()}>
          <TextField autoFocus fullWidth size="small" placeholder="Search values" value={query} onChange={(e) => setQuery(e.target.value)} />
        </Box>
        {groups.length === 0 && <MenuItem disabled>No values match</MenuItem>}
        {groups.flatMap((g) => [
          ...(g.group ? [<ListSubheader key={`g:${g.group}`}>{g.group}</ListSubheader>] : []),
          ...g.items.map((v) => (
            <MenuItem key={`${g.group}:${v.path}`} onClick={() => insert(v)} dense>
              <ListItemText primary={v.label ?? v.path} secondary={v.sample !== undefined ? sampleText(v.sample) : v.label ? v.path : undefined}
                slotProps={{ secondary: { sx: { fontFamily: 'monospace' } } }} />
            </MenuItem>
          )),
        ])}
      </Menu>
    </Box>
  )
}

export default VariableInput
