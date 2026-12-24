import { useImperativeHandle, useRef, useState, type ReactNode, type Ref } from 'react'
import { IconButton, List, ListItemButton, ListItemText, Paper, Stack, TextField, Tooltip } from '@mui/material'
import SendIcon from '@mui/icons-material/Send'
import StopIcon from '@mui/icons-material/Stop'
import { expandShortcodes, warmEmoji } from '../../emoji/emoji.ts'
import { EmojiMenu } from '../../emoji/EmojiMenu.tsx'
import { useShortcodes } from '../../emoji/useShortcodes.ts'
import type { ChatCommandContribution } from '../../editors/chat/points.ts'

// The message box: Enter sends and Shift+Enter adds a line; "/" lists the
// chat.command contributions; Stop aborts the reply. tools (the level
// toggle, ⚙) sit above it.
function ChatComposer({
  onSend,
  onCommand,
  onStop,
  pending,
  commands,
  tools,
  inputRef,
}: {
  onSend: (text: string) => void
  onCommand: (command: ChatCommandContribution, arg: string) => void
  onStop: () => void
  pending: boolean
  commands: readonly ChatCommandContribution[]
  tools?: ReactNode
  inputRef?: Ref<HTMLTextAreaElement> // the message box, to give it focus back (after the /mode list)
}) {
  const [text, setText] = useState('')
  const box = useRef<HTMLTextAreaElement>(null)
  // The box is the caller's to focus and ours to put the caret in
  useImperativeHandle(inputRef, () => box.current as HTMLTextAreaElement)
  const emoji = useShortcodes({ text, setText, input: box })
  const command = /^\/(\S*)(?:\s+([\s\S]*))?$/.exec(text)
  const matching = command && !text.includes('\n') ? commands.filter((c) => c.id.startsWith(command[1])) : []
  const exact = command ? commands.find((c) => c.id === command[1]) : undefined

  const submit = () => {
    const trimmed = text.trim()
    if (!trimmed) return
    if (command) {
      const run = exact ?? (matching.length === 1 ? matching[0] : undefined)
      if (!run) return
      onCommand(run, command[2] ?? '')
      setText('')
      return
    }
    if (pending) return
    onSend(expandShortcodes(trimmed))
    emoji.close()
    setText('')
  }

  return (
    <Stack sx={{ position: 'relative', p: 1, borderTop: 1, borderColor: 'divider' }} spacing={1}>
      {matching.length > 0 && !exact?.usage && (
        <Paper elevation={4} sx={{ position: 'absolute', bottom: '100%', left: 8, mb: 0.5, minWidth: 280, zIndex: 1 }}>
          <List dense disablePadding>
            {matching.map((c) => (
              <ListItemButton key={c.id} onClick={() => setText(`/${c.id}${c.usage ? ' ' : ''}`)}>
                <ListItemText primary={`/${c.id}${c.usage ? ' ' + c.usage : ''}`} secondary={c.description} />
              </ListItemButton>
            ))}
          </List>
        </Paper>
      )}
      {emoji.items.length > 0 && (
        <Paper elevation={4} sx={{ position: 'absolute', bottom: '100%', left: 8, mb: 0.5, minWidth: 260, maxHeight: 280, overflow: 'auto', zIndex: 1 }}>
          <EmojiMenu items={emoji.items} active={emoji.active} onChoose={emoji.choose} />
        </Paper>
      )}
      {tools && (
        <Stack direction="row" spacing={{ xs: 0.25, sm: 1 }} sx={{ alignItems: 'center', minWidth: 0 }}>
          {tools}
        </Stack>
      )}
      <Stack direction="row" spacing={1} sx={{ alignItems: 'flex-end' }}>
        <TextField
          data-guide="composer"
          fullWidth
          multiline
          maxRows={8}
          size="small"
          placeholder="Message the assistant. / for commands"
          value={text}
          onChange={(e) => {
            if (!emoji.typed(e.target.value, e.target.selectionStart ?? e.target.value.length)) setText(e.target.value)
          }}
          onSelect={(e) => {
            const el = e.target as HTMLTextAreaElement
            emoji.moved(el.value, el.selectionStart ?? el.value.length)
          }}
          onFocus={warmEmoji}
          onBlur={emoji.close}
          onKeyDown={(e) => {
            if (emoji.key(e)) return
            if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
              e.preventDefault()
              submit()
            }
          }}
          inputRef={box}
          slotProps={{ htmlInput: { 'aria-label': 'Message' } }}
        />
        {pending ? (
          <Tooltip title="Stop the reply">
            <IconButton onClick={onStop} color="error" aria-label="Stop the reply">
              <StopIcon />
            </IconButton>
          </Tooltip>
        ) : (
          <Tooltip title="Send (Enter)">
            <span>
              <IconButton data-guide="composer-send" onClick={submit} color="primary" disabled={!text.trim()} aria-label="Send">
                <SendIcon />
              </IconButton>
            </span>
          </Tooltip>
        )}
      </Stack>
    </Stack>
  )
}

export default ChatComposer
