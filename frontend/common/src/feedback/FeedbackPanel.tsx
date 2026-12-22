// The panel that makes a post a task or links it to one (forge 68n-1): the
// tasks the post became, a form for a new one on the space's feedback board
// (made on the first press) or another project, and the tasks that look
// like it. Mounted once by the workbench and opened with openFeedback.

import { useCallback, useEffect, useRef, useState } from 'react'
import {
  Alert, Button, Checkbox, Chip, CircularProgress, Dialog, DialogActions, DialogContent, DialogTitle, Divider, FormControlLabel, IconButton,
  Link, MenuItem, Stack, TextField, ToggleButton, ToggleButtonGroup, Tooltip, Typography,
} from '@mui/material'
import LinkOffIcon from '@mui/icons-material/LinkOff'
import type { EditorRegistry } from '../pages/workbench/EditorRegistry.ts'
import { useFormFactor } from '../ui/formFactor.ts'
import { CrmPanel } from './CrmPanel.tsx'
import { openWorkbenchLink } from '../workbench/links.ts'
import {
  Feedback, holdFeedbackPanel, openFeedback, statusColors, statusLabels, useFeedbackPost,
  type FeedbackKind, type FeedbackPost, type FeedbackStatus, type FeedbackView,
} from './feedback.ts'

const NEW_BOARD = '#new' // no project's id
const kinds: { id: FeedbackKind; label: string }[] = [{ id: 'bug', label: 'Bug' }, { id: 'idea', label: 'Idea' }, { id: 'question', label: 'Question' }]
const priorities = ['none', 'low', 'medium', 'high', 'urgent']

export default function FeedbackPanel({ registry }: { registry: EditorRegistry }) {
  useEffect(() => holdFeedbackPanel(), [])
  const post = useFeedbackPost()
  if (!post) return null
  const key = `${post.tenant ?? ''}/${post.message}`
  return post.into === 'crm' ? <CrmPanel key={key} post={post} registry={registry} /> : <Panel key={key} post={post} registry={registry} />
}

function Panel({ post, registry }: { post: FeedbackPost; registry: EditorRegistry }) {
  const compact = useFormFactor() === 'phone'
  const [view, setView] = useState<FeedbackView>()
  const [error, setError] = useState('')
  const [busy, setBusy] = useState('')
  const [title, setTitle] = useState('')
  const [kind, setKind] = useState<FeedbackKind>('')
  const [priority, setPriority] = useState('none')
  const [project, setProject] = useState('')
  const [asBoard, setAsBoard] = useState(false)
  const [words, setWords] = useState('')
  const filled = useRef(false)

  const look = useCallback(async (search: string, signal?: AbortSignal) => {
    const v = await Feedback.look(post, search, signal)
    setView(v)
    if (filled.current) return
    filled.current = true
    setTitle(v.title)
    setKind(v.kind)
    setProject(v.board?.mayAdd ? v.board.project : v.board ? '' : NEW_BOARD)
  }, [post])

  // What is typed to find a task is searched once it rests
  useEffect(() => {
    const stop = new AbortController()
    const t = setTimeout(() => {
      look(words, stop.signal).catch((e: Error) => { if (!stop.signal.aborted) setError(e.message) })
    }, words ? 300 : 0)
    return () => {
      clearTimeout(t)
      stop.abort()
    }
  }, [look, words])

  const run = async (what: string, fn: () => Promise<unknown>) => {
    setBusy(what)
    setError('')
    try {
      await fn()
      await look(words)
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setBusy('')
    }
  }
  const close = () => openFeedback(undefined)
  const create = () => run('create', async () => {
    let to = project
    if (to === NEW_BOARD) {
      to = (await Feedback.board(post)).project
      setProject(to)
    } else if (asBoard && to !== view?.board?.project) {
      await Feedback.board(post, to)
    }
    await Feedback.makeTask(post, { project: to, title, kind, priority })
  })
  const open = (item: string) => {
    void openWorkbenchLink(registry, `workbench:taskItem/${item}`)
    close()
  }

  const mine = view?.links.some((l) => l.mine) ?? false
  const others = view?.projects.filter((p) => p.id !== view.board?.project) ?? []
  const mayChoose = project !== '' && project !== NEW_BOARD && project !== view?.board?.project && (!view?.board || view.board.mayChange)
  return (
    <Dialog open onClose={() => !busy && close()} fullWidth maxWidth="sm" fullScreen={compact} data-feedback={post.message}>
      <DialogTitle>{view?.links.length ? 'Tasks from this post' : 'Make a task'}</DialogTitle>
      <DialogContent>
        <Stack spacing={2} sx={{ pt: 1 }}>
          {error && <Alert severity="error" onClose={() => setError('')}>{error}</Alert>}
          {!view && !error && <CircularProgress size={24} />}
          {view?.links.map((l) => (
            <Row key={`${l.item}/${l.mine}`} refText={l.ref} title={l.title} status={l.status} onOpen={l.mine ? () => open(l.item) : undefined}
              note={l.mine ? '' : 'in another member’s Tasks'}>
              {l.mine && (
                <Tooltip title="Unlink">
                  <span>
                    <IconButton size="small" aria-label={`Unlink ${l.ref}`} disabled={!!busy} onClick={() => void run('unlink', () => Feedback.unlink(post, l.item))}>
                      <LinkOffIcon fontSize="small" />
                    </IconButton>
                  </span>
                </Tooltip>
              )}
            </Row>
          ))}
          {view && !view.tasks && <Alert severity="info">Install Tasks in your own workspace to make tasks from posts.</Alert>}
          {view?.tasks && !mine && (
            <>
              <TextField label="Title" value={title} onChange={(e) => setTitle(e.target.value)} size="small" fullWidth />
              <Stack direction="row" spacing={2} useFlexGap sx={{ flexWrap: 'wrap', alignItems: 'center' }}>
                <ToggleButtonGroup size="small" exclusive value={kind} aria-label="Kind" onChange={(_, v: FeedbackKind | null) => setKind(v ?? '')}>
                  {kinds.map((k) => <ToggleButton key={k.id} value={k.id} sx={{ textTransform: 'none', px: 1.5 }}>{k.label}</ToggleButton>)}
                </ToggleButtonGroup>
                <TextField select label="Priority" value={priority} onChange={(e) => setPriority(e.target.value)} size="small" sx={{ minWidth: 130 }}>
                  {priorities.map((p) => <MenuItem key={p} value={p}>{p[0].toUpperCase() + p.slice(1)}</MenuItem>)}
                </TextField>
              </Stack>
              {view.board && !view.board.mayAdd && (
                <Alert severity="info">You may not add tasks to {view.board.name}. Ask its admin to add you, or choose another project.</Alert>
              )}
              <TextField select label="Board" value={project} onChange={(e) => setProject(e.target.value)} size="small" fullWidth
                helperText={project === NEW_BOARD ? 'Makes a Tasks project for what people report here, apart from your other work' : undefined}>
                {!view.board && <MenuItem value={NEW_BOARD}>New board: {view.spaceName || 'Space'} feedback</MenuItem>}
                {view.board?.mayAdd && <MenuItem value={view.board.project}>{view.board.name}</MenuItem>}
                {others.map((p) => <MenuItem key={p.id} value={p.id}>{p.name}</MenuItem>)}
              </TextField>
              {mayChoose && (
                <FormControlLabel control={<Checkbox size="small" checked={asBoard} onChange={(e) => setAsBoard(e.target.checked)} />}
                  label={`Use it as ${view.spaceName || 'this space'}’s feedback board from now on`} />
              )}
            </>
          )}
          {view?.tasks && (
            <>
              <Divider />
              <TextField label={view?.links.length ? 'Link to another task' : 'Link to a task instead'} placeholder="Search your tasks" value={words} onChange={(e) => setWords(e.target.value)} size="small" fullWidth />
              {view.similar.length === 0 && <Typography variant="body2" color="text.secondary">{words ? 'No task found.' : 'No task looks like this post.'}</Typography>}
              {view.similar.map((t) => (
                <Row key={t.id} refText={t.ref} title={t.title} status={t.status} note={t.reports > 0 ? `${t.reports} ${t.reports === 1 ? 'report' : 'reports'}` : ''} onOpen={() => open(t.id)}>
                  <Button size="small" disabled={!!busy} aria-label={`Link ${t.ref}`} onClick={() => void run('link', () => Feedback.linkTask(post, t.id))}>Link</Button>
                </Row>
              ))}
            </>
          )}
        </Stack>
      </DialogContent>
      <DialogActions>
        <Button onClick={close} disabled={!!busy}>{mine ? 'Close' : 'Cancel'}</Button>
        {view?.tasks && !mine && (
          <Button variant="contained" onClick={() => void create()} disabled={!!busy || !title.trim() || !project}
            startIcon={busy === 'create' ? <CircularProgress size={16} color="inherit" /> : undefined}>
            Create
          </Button>
        )}
      </DialogActions>
    </Dialog>
  )
}

function Row({ refText, title, status, note, onOpen, children }: {
  refText: string
  title: string
  status: FeedbackStatus
  note?: string
  onOpen?: () => void
  children?: React.ReactNode
}) {
  const text = `${refText} ${title}`
  return (
    <Stack direction="row" spacing={1} sx={{ alignItems: 'center' }}>
      <Stack sx={{ flex: 1, minWidth: 0 }}>
        {onOpen
          ? <Link component="button" type="button" variant="body2" underline="hover" onClick={onOpen} noWrap sx={{ textAlign: 'left' }}>{text}</Link>
          : <Typography variant="body2" noWrap>{text}</Typography>}
        {note && <Typography variant="caption" color="text.secondary">{note}</Typography>}
      </Stack>
      <Chip size="small" variant="outlined" label={statusLabels[status] ?? status} color={statusColors[status] ?? 'default'} />
      {children}
    </Stack>
  )
}
