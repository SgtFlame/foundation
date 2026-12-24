import { useRef, useState } from 'react'
import { TextField } from '@mui/material'
import { maxTitle } from '../../services/Conversation.ts'

// A chat's name being changed in place (forge 15m): Enter or leaving the
// field keeps it, Escape leaves it as it was. onDone gets the new name, or
// undefined when nothing changed.
function RenameField({ title, onDone }: { title: string; onDone: (title: string | undefined) => void }) {
  const [text, setText] = useState(title)
  const ended = useRef(false) // Enter also blurs the field as it goes
  const end = (next: string | undefined) => {
    if (ended.current) return
    ended.current = true
    const name = next?.trim()
    onDone(name && name !== title ? name : undefined)
  }
  return (
    <TextField
      size="small"
      variant="standard"
      autoFocus
      fullWidth
      value={text}
      onChange={(e) => setText(e.target.value)}
      onFocus={(e) => e.target.select()}
      onBlur={() => end(text)}
      onClick={(e) => e.stopPropagation()}
      onKeyDown={(e) => {
        e.stopPropagation()
        if (e.key === 'Enter' && !e.nativeEvent.isComposing) end(text)
        if (e.key === 'Escape') end(undefined)
      }}
      slotProps={{ htmlInput: { 'aria-label': 'Chat name', maxLength: maxTitle } }}
      sx={{ minWidth: 160 }}
    />
  )
}

export default RenameField
