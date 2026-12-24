import { useCallback, useState } from 'react'
import { Button, Snackbar } from '@mui/material'
import { untitled } from '../../components/chat/chatHistory.ts'
import { log } from '../../logging/index.ts'
import { Conversations } from '../../services/Conversation.ts'

interface Said {
  message: string
  undo?: () => Promise<void>
}

// Deletes one of the person's chats and offers to take it back (forge
// 15n), from the chat itself and from the history. toast is to be drawn by
// who uses it.
export function useDeleteChat() {
  const [said, setSaid] = useState<Said>()
  const [shown, setShown] = useState(false) // apart from said, whose words stay while it fades
  const say = useCallback((s: Said) => {
    setSaid(s)
    setShown(true)
  }, [])

  const failed = useCallback(
    (err: unknown, conversationId: string, what: string) => {
      log.In('chat').fromError(err).With('conversationId', conversationId).warn('cannot %s the chat', what)
      say({ message: `Cannot ${what} the chat: ${err instanceof Error ? err.message : String(err)}` })
    },
    [say],
  )

  // onUndone runs once the chat is back
  const remove = useCallback(
    async (chat: { id: string; title?: string }, onUndone?: () => void) => {
      try {
        await Conversations.remove({ conversationId: chat.id })
      } catch (err) {
        failed(err, chat.id, 'delete')
        return
      }
      say({
        message: `Deleted “${chat.title || untitled}”`,
        undo: async () => {
          setShown(false)
          try {
            await Conversations.restore({ conversationId: chat.id })
            onUndone?.()
          } catch (err) {
            failed(err, chat.id, 'restore')
          }
        },
      })
    },
    [failed, say],
  )

  const undo = said?.undo
  const toast = (
    <Snackbar
      anchorOrigin={{ vertical: 'bottom', horizontal: 'center' }}
      open={shown}
      autoHideDuration={8000}
      onClose={(_, reason) => reason !== 'clickaway' && setShown(false)}
      message={said?.message}
      sx={{ bottom: 'calc(140px + env(safe-area-inset-bottom)) !important' }} // above the message box, which stays usable
      action={undo && <Button size="small" color="inherit" onClick={() => void undo()}>Undo</Button>}
    />
  )
  return { remove, toast }
}
