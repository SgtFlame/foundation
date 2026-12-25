// chat.composer (forge 26d-2): a Markdown message box for a channel. @
// suggests people and agents from the mentions prop (bound to a query), :gr
// suggests emoji and :grin: becomes 😁, attachments (the clip, a paste, or a drop on the
// channel, forge 68v-2) are uploaded for the channel's messages, or with
// no channel as record files of the entity prop, Enter sends and
// Shift+Enter adds a line; a button opens a formatting editor (MessageBox,
// forge 68z-1). It emits send {text, mentions, files} and,
// while typing, typing {} at most every three seconds. While the text
// mentions someone away or on Do not disturb, the away banner shows over
// the box (forge 26l-3d), but for the people in awayExcept (a direct
// conversation's peer, shown already).

import { useRef, useState } from 'react'
import { IconButton, Stack, Tooltip } from '@mui/material'
import SendIcon from '@mui/icons-material/Send'
import type { RendererProps } from '../../points.ts'
import { MessageBox } from '../../../components/message/MessageBox.tsx'
import { expandShortcodes } from '../../../emoji/emoji.ts'
import { AwayBanner } from '../../../people/AwayBanner.tsx'
import { useCompact } from '../../compact.ts'
import { AttachButton, AttachRow } from './AttachRow.tsx'
import { useAttachments } from './useAttachments.ts'
import { mentionables, mentionedPeople, mentionsIn, typingDue } from './composerText.ts'

const str = (v: unknown) => (typeof v === 'string' ? v : '')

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
  const lastTyping = useRef(0)

  const except = Array.isArray(p.props.awayExcept) ? p.props.awayExcept.map(String) : []
  const away = mentionedPeople(text, people, except)

  const change = (value: string) => {
    setText(value)
    const now = Date.now()
    if (value.trim() && value !== text && typingDue(lastTyping.current, now) && p.handles('typing')) {
      lastTyping.current = now
      p.emit('typing', {})
    }
  }

  const send = () => {
    const trimmed = expandShortcodes(text.trim()) // a pasted :grin: too
    if ((!trimmed && attachments.refs.length === 0) || attachments.waiting || disabled) return
    p.emit('send', { text: trimmed, mentions: mentionsIn(trimmed, people), files: attachments.refs })
    setText('')
    attachments.clear()
    lastTyping.current = 0
  }

  return (
    <Stack ref={zone} data-attach={mayAttach ? '' : undefined} sx={{ position: 'relative', width: '100%' }} spacing={0.5}>
      {away.length > 0 && <AwayBanner people={away} />}
      {mayAttach && <AttachRow attachments={attachments} />}
      <Stack direction="row" spacing={1} sx={{ alignItems: 'flex-end' }}>
        {mayAttach && <AttachButton attachments={attachments} disabled={disabled} />}
        <MessageBox value={text} onChange={change} onSubmit={send} people={people} disabled={disabled} compact={compact}
          label={str(p.props.label) || 'Message'} placeholder={str(p.props.placeholder) || 'Write a message. @ to mention, : for emoji'} />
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
