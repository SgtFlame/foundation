// chat.composer (forge 26d-2): a Markdown message box for a channel. @
// suggests people and agents from the mentions prop (bound to a query), :gr
// suggests emoji and :grin: becomes 😁, attachments (the clip, a paste, or a drop on the
// channel, forge 68v-2) are uploaded for the channel's messages, or with
// no channel as record files of the entity prop, Enter sends and
// Shift+Enter adds a line. It emits send {text, mentions, files} and,
// while typing, typing {} at most every three seconds. While the text
// mentions someone away or on Do not disturb, the away banner shows over
// the box (forge 26l-3d), but for the people in awayExcept (a direct
// conversation's peer, shown already).

import { useRef, useState, type KeyboardEvent } from 'react'
import { IconButton, List, ListItemButton, ListItemText, Paper, Stack, TextField, Tooltip } from '@mui/material'
import SendIcon from '@mui/icons-material/Send'
import SmartToyIcon from '@mui/icons-material/SmartToy'
import type { RendererProps } from '../../points.ts'
import { expandShortcodes, warmEmoji } from '../../../emoji/emoji.ts'
import { EmojiMenu } from '../../../emoji/EmojiMenu.tsx'
import { EmojiButton } from '../../../emoji/EmojiPicker.tsx'
import { useShortcodes } from '../../../emoji/useShortcodes.ts'
import { AwayBanner } from '../../../people/AwayBanner.tsx'
import { useCompact } from '../../compact.ts'
import { AttachButton, AttachRow } from './AttachRow.tsx'
import { useAttachments } from './useAttachments.ts'
import { complete, mentionedPeople, mentionsIn, suggestMentions, tokenAt, typingDue, type Mentionable, type Token } from './composerText.ts'

const str = (v: unknown) => (typeof v === 'string' ? v : '')

function mentionables(v: unknown): Mentionable[] {
  if (!Array.isArray(v)) return []
  return v
    .map((x) => x as Record<string, unknown>)
    .filter((x) => x && (typeof x.id === 'string' || typeof x.id === 'number') && typeof x.name === 'string')
    .map((x) => ({ id: String(x.id), name: String(x.name).replace(/\s+/g, ''), label: str(x.label) || undefined, kind: str(x.kind) || undefined }))
}

export function ChatComposerView(p: RendererProps) {
  const people = mentionables(p.props.mentions)
  const entity = str(p.props.entity)
  const channel = str(p.props.channel)
  const disabled = p.props.disabled === true
  const mayAttach = (entity !== '' || channel !== '') && p.props.attach !== false
  const compact = useCompact()
  const zone = useRef<HTMLDivElement>(null)
  const attachments = useAttachments({ entity, channel, enabled: mayAttach && !disabled, zone })
  const [text, setText] = useState('')
  const [token, setToken] = useState<Token | undefined>()
  const [active, setActive] = useState(0)
  const input = useRef<HTMLTextAreaElement>(null)
  const lastTyping = useRef(0)

  const emoji = useShortcodes({ text, setText, input })

  const mentionList = token ? suggestMentions(people, token.query) : []
  const count = mentionList.length
  const except = Array.isArray(p.props.awayExcept) ? p.props.awayExcept.map(String) : []
  const away = mentionedPeople(text, people, except)

  const follow = (value: string, caret: number) => {
    setText(value)
    setToken(tokenAt(value, caret))
    setActive(0)
  }

  const choose = (i: number) => {
    if (!token) return
    const name = mentionList[i]?.name
    if (!name) return
    const next = complete(text, token, `@${name}`)
    setText(next.text)
    setToken(undefined)
    requestAnimationFrame(() => {
      input.current?.focus()
      input.current?.setSelectionRange(next.caret, next.caret)
    })
  }

  const send = () => {
    const trimmed = expandShortcodes(text.trim()) // a pasted :grin: too
    if ((!trimmed && attachments.refs.length === 0) || attachments.waiting || disabled) return
    p.emit('send', { text: trimmed, mentions: mentionsIn(trimmed, people), files: attachments.refs })
    setText('')
    attachments.clear()
    setToken(undefined)
    emoji.close()
    lastTyping.current = 0
  }

  const onKeyDown = (e: KeyboardEvent) => {
    if (emoji.key(e)) return
    if (count > 0) {
      if (e.key === 'ArrowDown') { e.preventDefault(); setActive((a) => (a + 1) % count); return }
      if (e.key === 'ArrowUp') { e.preventDefault(); setActive((a) => (a + count - 1) % count); return }
      if (e.key === 'Enter' || e.key === 'Tab') { e.preventDefault(); choose(active); return }
      if (e.key === 'Escape') { e.preventDefault(); setToken(undefined); return }
    }
    if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
      e.preventDefault()
      send()
    }
  }

  return (
    <Stack ref={zone} data-attach={mayAttach ? '' : undefined} sx={{ position: 'relative', width: '100%' }} spacing={0.5}>
      {(count > 0 || emoji.items.length > 0) && (
        <Paper elevation={4} sx={{ position: 'absolute', bottom: '100%', left: 0, mb: 0.5, minWidth: 260, maxHeight: 280, overflow: 'auto', zIndex: 2 }}>
          {count === 0 ? <EmojiMenu items={emoji.items} active={emoji.active} onChoose={emoji.choose} /> : <List dense disablePadding aria-label="People">
            {mentionList.map((m, i) => (
              <ListItemButton key={m.id} selected={i === active} onMouseDown={(e) => { e.preventDefault(); choose(i) }}>
                {m.kind === 'agent' && <SmartToyIcon fontSize="small" sx={{ mr: 1, color: 'text.secondary' }} />}
                <ListItemText primary={m.label ?? m.name} secondary={`@${m.name}`} />
              </ListItemButton>
            ))}
          </List>}
        </Paper>
      )}
      {away.length > 0 && <AwayBanner people={away} />}
      {mayAttach && <AttachRow attachments={attachments} />}
      <Stack direction="row" spacing={1} sx={{ alignItems: 'flex-end' }}>
        {mayAttach && <AttachButton attachments={attachments} disabled={disabled} />}
        <TextField
          fullWidth
          multiline
          maxRows={10}
          size="small"
          disabled={disabled}
          placeholder={str(p.props.placeholder) || 'Write a message. @ to mention, : for emoji'}
          value={text}
          inputRef={input}
          onChange={(e) => {
            const el = e.target as HTMLTextAreaElement
            const at = el.selectionStart ?? el.value.length
            if (!emoji.typed(el.value, at)) follow(el.value, at)
            const now = Date.now()
            if (el.value.trim() && typingDue(lastTyping.current, now) && p.handles('typing')) {
              lastTyping.current = now
              p.emit('typing', {})
            }
          }}
          onSelect={(e) => {
            const el = e.target as HTMLTextAreaElement
            const at = el.selectionStart ?? el.value.length
            setToken(tokenAt(el.value, at))
            emoji.moved(el.value, at)
          }}
          onFocus={warmEmoji}
          onBlur={() => {
            setToken(undefined)
            emoji.close()
          }}
          onKeyDown={onKeyDown}
          slotProps={{ htmlInput: { 'aria-label': str(p.props.label) || 'Message' } }}
        />
        {/* A phone's keyboard has its own */}
        {!compact && <EmojiButton disabled={disabled} onPick={emoji.insert} />}
        <Tooltip title="Send (Enter)">
          <span>
            <IconButton color="primary" aria-label="Send" onClick={send} disabled={disabled || attachments.waiting || (!text.trim() && attachments.refs.length === 0)} sx={compact ? { width: 44, height: 44 } : undefined}>
              <SendIcon />
            </IconButton>
          </span>
        </Tooltip>
      </Stack>
    </Stack>
  )
}

export default ChatComposerView
