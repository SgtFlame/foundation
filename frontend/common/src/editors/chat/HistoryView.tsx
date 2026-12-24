import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import {
  Alert, Button, CircularProgress, FormControlLabel, IconButton, InputAdornment, List, ListItem, ListItemButton, ListSubheader, Stack, Switch, TextField, Tooltip, Typography,
} from '@mui/material'
import AddIcon from '@mui/icons-material/Add'
import CallSplitIcon from '@mui/icons-material/CallSplit'
import EditIcon from '@mui/icons-material/Edit'
import SearchIcon from '@mui/icons-material/Search'
import { useChatFocus } from '../../chronicle/chatFocus.ts'
import { historyGroups, untitled } from '../../components/chat/chatHistory.ts'
import RenameField from '../../components/chat/RenameField.tsx'
import { useQuery } from '../../live/index.ts'
import { log } from '../../logging/index.ts'
import { Conversations, type Conversation } from '../../services/Conversation.ts'
import { TimeStamp } from '../../time/TimeStamp.tsx'
import { useMinute, useViewerZone } from '../../time/zone.ts'
import type { SideViewProps } from '../../workbench/points.ts'
import { useWorkspace } from '../../workspace/workspaceStore.ts'
import { openChat, startChat } from './requests.ts'

const historyLog = log.In('chat').Tags('history')
const pageSize = 30

interface Listed {
  key: string // what it is a list of: the workspace, the search
  conversations: Conversation[]
  more: boolean
}

function Row({ conversation: c, open, from, onOpen, onRename }: { conversation: Conversation; open: boolean; from?: string; onOpen: () => void; onRename: (title: string) => void }) {
  const [renaming, setRenaming] = useState(false)
  const title = c.title || untitled
  if (renaming) {
    return (
      <ListItem dense sx={{ px: 2, py: 1 }}>
        <RenameField
          title={c.title ?? ''}
          onDone={(name) => {
            setRenaming(false)
            if (name) onRename(name)
          }}
        />
      </ListItem>
    )
  }
  return (
    <ListItem
      disablePadding
      secondaryAction={
        <Tooltip title="Rename">
          <IconButton edge="end" size="small" aria-label={`Rename ${title}`} onClick={() => setRenaming(true)}>
            <EditIcon sx={{ fontSize: 16 }} />
          </IconButton>
        </Tooltip>
      }
      sx={{
        '& .MuiListItemSecondaryAction-root': { opacity: 0 },
        '&:hover .MuiListItemSecondaryAction-root, &:focus-within .MuiListItemSecondaryAction-root': { opacity: 1 },
        '@media (hover: none)': { '& .MuiListItemSecondaryAction-root': { opacity: 1 } },
      }}
    >
      <ListItemButton dense selected={open} aria-current={open || undefined} onClick={onOpen} sx={{ pl: 2, minHeight: 44 }}>
        <Stack sx={{ minWidth: 0, width: '100%' }}>
          <Typography variant="body2" noWrap title={title}>
            {title}
          </Typography>
          {c.match && (
            <Typography variant="caption" color="text.secondary" sx={{ display: '-webkit-box', WebkitLineClamp: 2, WebkitBoxOrient: 'vertical', overflow: 'hidden', wordBreak: 'break-word' }}>
              {c.match}
            </Typography>
          )}
          <Stack direction="row" spacing={0.5} sx={{ alignItems: 'center', minWidth: 0, color: 'text.secondary' }}>
            <TimeStamp value={c.lastRoundAt} />
            {from && (
              <Typography variant="caption" noWrap sx={{ flexShrink: 2 }}>
                · {from}
              </Typography>
            )}
            {c.branched && (
              <>
                <CallSplitIcon sx={{ fontSize: 14, flexShrink: 0 }} />
                <Typography variant="caption" noWrap>
                  from {c.branched.title || untitled}
                </Typography>
              </>
            )}
          </Stack>
        </Stack>
      </ListItemButton>
    </ListItem>
  )
}

// The Chat history side view (forge 15m): the person's chats, the one used
// last first, found by their name or by what was said in them. A click
// opens one in the Chat tab, where it goes on.
function HistoryView({ registry }: SideViewProps) {
  const ws = useWorkspace()
  const focus = useChatFocus()
  const zone = useViewerZone()
  const minute = useMinute()
  const [text, setText] = useState('')
  const [search, setSearch] = useState('')
  const [everywhere, setEverywhere] = useState(false)
  const [listed, setListed] = useState<Listed>()
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string>()
  const changes = useQuery<Record<string, string>>('conversation.changes').data

  useEffect(() => {
    const timer = setTimeout(() => setSearch(text.trim()), 250)
    return () => clearTimeout(timer)
  }, [text])

  const several = ws.workspaces.length > 1
  const all = several && everywhere
  const workspace = ws.current?.id
  const key = JSON.stringify([all ? '' : workspace, search])
  const current = useRef(listed)
  useEffect(() => {
    current.current = listed
  }, [listed])
  const page = useCallback(
    (before?: string) => Conversations.list({ before, limit: pageSize, search: search || undefined, ...(all ? { allWorkspaces: true } : { workspace }) }),
    [all, workspace, search],
  )

  // The list, read again as chats change: as many as are shown
  useEffect(() => {
    if (!ws.loaded) return
    let stale = false
    const read = async () => {
      setLoading(true)
      setError(undefined)
      const shown = current.current?.key === key ? current.current.conversations.length : 0
      const conversations: Conversation[] = []
      let more = true
      while (more && conversations.length < Math.max(shown, 1)) {
        const res = await page(conversations.at(-1)?.id)
        if (stale) return
        conversations.push(...(res.conversations ?? []))
        more = !!res.more
      }
      setListed({ key, conversations, more })
    }
    const timer = setTimeout(() => {
      read()
        .catch((err: unknown) => {
          if (stale) return
          historyLog.fromError(err).warn('cannot list the chats')
          setError(err instanceof Error ? err.message : String(err))
        })
        .finally(() => {
          if (!stale) setLoading(false)
        })
    }, current.current?.key === key ? 300 : 0) // a reply's changes come together
    return () => {
      stale = true
      clearTimeout(timer)
    }
  }, [ws.loaded, key, page, changes])

  const showMore = async () => {
    const from = listed
    if (!from) return
    setLoading(true)
    try {
      const res = await page(from.conversations.at(-1)?.id)
      setListed((now) => {
        if (now !== from) return now
        const have = new Set(from.conversations.map((c) => c.id))
        return { key: from.key, conversations: [...from.conversations, ...(res.conversations ?? []).filter((c) => !have.has(c.id))], more: !!res.more }
      })
    } catch (err) {
      historyLog.fromError(err).warn('cannot list more chats')
      setError(err instanceof Error ? err.message : String(err))
    } finally {
      setLoading(false)
    }
  }

  const rename = async (c: Conversation, title: string) => {
    const named = (value: string | undefined) =>
      setListed((l) => l && { ...l, conversations: l.conversations.map((x) => (x.id === c.id ? { ...x, title: value } : x)) })
    setError(undefined)
    named(title)
    try {
      await Conversations.rename({ conversationId: c.id, title })
    } catch (err) {
      historyLog.fromError(err).With('conversationId', c.id).warn('cannot rename the chat')
      setError(err instanceof Error ? err.message : String(err))
      named(c.title)
    }
  }

  const shown = listed?.key === key ? listed : undefined
  const groups = useMemo(() => historyGroups(shown?.conversations ?? [], { zone, now: new Date(minute) }), [shown, zone, minute])

  return (
    <Stack spacing={0.5} sx={{ pb: 1 }}>
      <Stack direction="row" spacing={0.5} sx={{ px: 1, alignItems: 'center' }}>
        <TextField
          size="small"
          placeholder="Search your chats"
          value={text}
          onChange={(e) => setText(e.target.value)}
          slotProps={{
            input: { startAdornment: <InputAdornment position="start"><SearchIcon fontSize="small" /></InputAdornment> },
            htmlInput: { 'aria-label': 'Search your chats', maxLength: 200 },
          }}
          sx={{ flex: 1 }}
        />
        <Tooltip title="New chat">
          <IconButton size="small" aria-label="New chat" onClick={() => startChat(registry)}>
            <AddIcon fontSize="small" />
          </IconButton>
        </Tooltip>
      </Stack>
      {several && (
        <FormControlLabel
          sx={{ px: 1, ml: 0 }}
          control={<Switch size="small" checked={everywhere} onChange={(_, on) => setEverywhere(on)} />}
          label={<Typography variant="caption">All workspaces</Typography>}
        />
      )}
      {error && <Alert severity="warning" sx={{ mx: 1 }}>{error}</Alert>}
      {groups.map((g) => (
        <List
          key={g.label}
          dense
          disablePadding
          aria-label={g.label}
          subheader={<ListSubheader component="div" disableSticky sx={{ lineHeight: '28px', px: 2, bgcolor: 'transparent' }}>{g.label}</ListSubheader>}
        >
          {g.conversations.map((c) => (
            <Row
              key={c.id}
              conversation={c}
              open={focus?.conversationId === c.id}
              from={all ? ws.workspaces.find((w) => w.id === c.workspace)?.name : undefined}
              onOpen={() => openChat(registry, c.id)}
              onRename={(title) => void rename(c, title)}
            />
          ))}
        </List>
      ))}
      {shown && shown.conversations.length === 0 && (
        <Typography variant="body2" color="text.secondary" sx={{ px: 2, py: 1 }}>
          {search ? 'No chat says that.' : 'Your chats will be listed here.'}
        </Typography>
      )}
      {loading && !shown && <CircularProgress size={16} sx={{ m: 2 }} aria-label="Loading your chats" />}
      {shown?.more && (
        <Button size="small" disabled={loading} onClick={() => void showMore()} sx={{ alignSelf: 'center' }}>
          Show more
        </Button>
      )}
    </Stack>
  )
}

export default HistoryView
