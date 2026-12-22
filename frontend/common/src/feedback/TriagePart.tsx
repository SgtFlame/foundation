// The triage agent's parts of the task panel (forge 68n-3): what it says a
// post repeats, Check for duplicates, and for the space's owner the agent's
// switch, the tags of the topics it reads and what else it should know.

import { useState } from 'react'
import { Alert, Button, Checkbox, CircularProgress, Collapse, FormControlLabel, Link, Stack, Switch, TextField, Typography } from '@mui/material'
import ContentPasteSearchIcon from '@mui/icons-material/ContentPasteSearch'
import { statusLabels, type FeedbackDuplicate, type FeedbackProposal, type FeedbackTriage } from './feedback.ts'

export function Duplicates({ proposal, linked, also, setAlso, busy, onLink, onOpenTask, onOpenPost }: {
  proposal: FeedbackProposal
  linked: string[] // the ids of the tasks the post is already
  also: string[]
  setAlso: (ids: string[]) => void
  busy: boolean
  onLink: (task: string) => void
  onOpenTask: (task: string) => void
  onOpenPost: (d: FeedbackDuplicate) => void
}) {
  const shown = proposal.duplicates.filter((d) => d.where === 'topic' || !linked.includes(d.id))
  if (!shown.length) return null
  const done = shown.find((d) => d.where === 'task' && d.same && d.status === 'done')
  return (
    <Stack spacing={1} data-feedback-duplicates>
      <Typography variant="subtitle2">Reported before</Typography>
      {done && <Alert severity="info">{done.ref} is done. Reply that it is fixed, or make a new task if it came back.</Alert>}
      {shown.map((d) => (
        <Stack key={`${d.where}/${d.tenant ?? ''}/${d.id}`} direction="row" spacing={1} sx={{ alignItems: 'flex-start' }}>
          <Stack sx={{ flex: 1, minWidth: 0 }}>
            <Typography variant="body2" component="div" sx={{ overflowWrap: 'anywhere' }}>
              {d.same ? 'The same as ' : 'Related to '}
              {d.where === 'topic' || d.mine
                ? <Link component="button" type="button" variant="body2" sx={{ textAlign: 'left', verticalAlign: 'baseline' }} onClick={() => (d.where === 'topic' ? onOpenPost(d) : onOpenTask(d.id))}>{nameOf(d)}</Link>
                : nameOf(d)}
              {d.where === 'task' && ` (${(statusLabels[d.status] ?? d.status).toLowerCase()}${d.mine ? '' : ', in another member’s Tasks'})`}
            </Typography>
            {d.why && <Typography variant="caption" color="text.secondary">{d.why}</Typography>}
            {d.where === 'topic' && linked.length === 0 && (
              <FormControlLabel label={<Typography variant="body2">Link that post to the task too</Typography>}
                control={<Checkbox size="small" checked={also.includes(d.id)} onChange={(e) => setAlso(e.target.checked ? [...also, d.id] : also.filter((i) => i !== d.id))} />} />
            )}
          </Stack>
          {d.where === 'task' && d.mine && (
            <Button size="small" variant={d.same && d.status !== 'done' ? 'contained' : 'text'} disabled={busy} aria-label={`Link ${d.ref}`} onClick={() => onLink(d.id)}>Link</Button>
          )}
        </Stack>
      ))}
    </Stack>
  )
}

const nameOf = (d: FeedbackDuplicate) => (d.where === 'task' ? `${d.ref} ${d.title}` : d.title)

export function TriageFoot({ triage, spaceName, checked, busy, onCheck, onSave }: {
  triage: FeedbackTriage
  spaceName: string
  checked: boolean // the agent has just answered and found nothing
  busy: string
  onCheck: () => void
  onSave: (t: { on: boolean; tags: string[]; instructions: string }) => void
}) {
  const [open, setOpen] = useState(false)
  const [on, setOn] = useState(triage.on)
  const [tags, setTags] = useState(triage.tags.join(', '))
  const [instructions, setInstructions] = useState(triage.instructions)
  if (!triage.on && !triage.mayChange) return null
  return (
    <Stack spacing={1}>
      <Stack direction="row" spacing={1} useFlexGap sx={{ alignItems: 'center', flexWrap: 'wrap' }}>
        {triage.on && (
          <Button size="small" startIcon={busy === 'check' ? <CircularProgress size={16} color="inherit" /> : <ContentPasteSearchIcon />} disabled={!!busy} onClick={onCheck}>
            {busy === 'check' ? 'Checking…' : 'Check for duplicates'}
          </Button>
        )}
        {triage.mayChange && <Button size="small" color="inherit" aria-expanded={open} onClick={() => setOpen(!open)}>Triage agent…</Button>}
        {checked && !busy && <Typography variant="body2" color="text.secondary">Nothing like it was reported before.</Typography>}
      </Stack>
      <Collapse in={open} unmountOnExit>
        <Stack spacing={1.5} data-feedback-agent>
          <FormControlLabel control={<Switch checked={on} onChange={(e) => setOn(e.target.checked)} />} label={`Propose a task for each new topic in ${spaceName || 'this space'}`} />
          <Typography variant="caption" color="text.secondary">
            An AI agent reads each new forum topic once, and says what it repeats. It makes nothing itself, and reads only this space and the titles on its feedback board.
          </Typography>
          <TextField label="Topics tagged" value={tags} onChange={(e) => setTags(e.target.value)} size="small" fullWidth helperText="Separated by commas" />
          <TextField label="What it should know" placeholder="Such as what the parts of your product are called" value={instructions} onChange={(e) => setInstructions(e.target.value)} size="small" fullWidth multiline minRows={2} />
          <Button size="small" variant="outlined" sx={{ alignSelf: 'flex-start' }} disabled={!!busy}
            onClick={() => { onSave({ on, tags: tags.split(','), instructions }); setOpen(false) }}>Save</Button>
        </Stack>
      </Collapse>
    </Stack>
  )
}
