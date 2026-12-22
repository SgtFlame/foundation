// The panel that adds a post to the CRM (forge 68n-2): a note on its
// author's contact, found by their email, with a deal it concerns and words
// of one's own; or, for someone the CRM does not know, the contact it would
// make, saved only on a press. Mounted by FeedbackPanel.

import { useEffect, useRef, useState } from 'react'
import {
  Alert, Button, CircularProgress, Dialog, DialogActions, DialogContent, DialogTitle, FormControlLabel, Link, MenuItem, Radio, RadioGroup, Stack, TextField, Typography,
} from '@mui/material'
import type { EditorRegistry } from '../pages/workbench/EditorRegistry.ts'
import { useFormFactor } from '../ui/formFactor.ts'
import { openWorkbenchLink } from '../workbench/links.ts'
import { Feedback, openFeedback, type CrmContact, type CrmView, type FeedbackPost } from './feedback.ts'

const about = (c: CrmContact) => [c.title, c.company?.name, c.email].filter(Boolean).join(' · ')

export function CrmPanel({ post, registry }: { post: FeedbackPost; registry: EditorRegistry }) {
  const compact = useFormFactor() === 'phone'
  const [view, setView] = useState<CrmView>()
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const [chosen, setChosen] = useState('')
  const [deal, setDeal] = useState('')
  const [name, setName] = useState('')
  const [note, setNote] = useState('')
  const filled = useRef(false)

  const show = (v: CrmView) => {
    setView(v)
    if (filled.current) return
    filled.current = true
    setChosen(v.contacts.find((c) => c.mayChange)?.id ?? '')
    setName(v.poster.name)
  }
  useEffect(() => {
    const stop = new AbortController()
    Feedback.crmLook(post, stop.signal).then(show, (e: Error) => { if (!stop.signal.aborted) setError(e.message) })
    return () => stop.abort()
  }, [post])

  const close = () => openFeedback(undefined)
  const add = async () => {
    setBusy(true)
    setError('')
    try {
      await Feedback.addToCrm(post, { contact: chosen, deal, note, name })
      show(await Feedback.crmLook(post))
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setBusy(false)
    }
  }
  const open = (contact: string) => {
    void openWorkbenchLink(registry, `workbench:crmContact/${contact}`)
    close()
  }

  const contact = view?.contacts.find((c) => c.id === chosen)
  const unknown = !!view?.crm && !view.note && view.contacts.length === 0
  const may = unknown ? !!view.poster.email && !!name.trim() : !!contact?.mayChange
  return (
    <Dialog open onClose={() => !busy && close()} fullWidth maxWidth="sm" fullScreen={compact} data-feedback-crm={post.message}>
      <DialogTitle>{view?.note ? 'In the CRM' : 'Add to CRM'}</DialogTitle>
      <DialogContent>
        <Stack spacing={2} sx={{ pt: 1 }}>
          {error && <Alert severity="error" onClose={() => setError('')}>{error}</Alert>}
          {!view && !error && <CircularProgress size={24} />}
          {view && !view.crm && <Alert severity="info">Install the CRM in your own workspace to add posts to it.</Alert>}
          {view?.note && (
            <Typography variant="body2">
              This post is a note on{' '}
              {view.note.contact
                ? <Link component="button" type="button" variant="body2" onClick={() => open(view.note!.contact!.id)}>{view.note.contact.name}</Link>
                : 'a contact you cannot see'}.
            </Typography>
          )}
          {unknown && !view.poster.email && (
            <Alert severity="info">{view.poster.name || 'Whoever wrote this'} has no email address here, so they cannot be found in the CRM or added to it.</Alert>
          )}
          {unknown && view.poster.email && (
            <>
              <Typography variant="body2">Your CRM does not know this person yet. This is what it would save:</Typography>
              <TextField label="Name" value={name} onChange={(e) => setName(e.target.value)} size="small" fullWidth />
              <TextField label="Email" value={view.poster.email} size="small" fullWidth slotProps={{ input: { readOnly: true } }}
                helperText="Adding them does not sign them up for marketing email." />
            </>
          )}
          {view && !view.note && view.contacts.length > 0 && (
            <RadioGroup aria-label="Contact" value={chosen} onChange={(e) => { setChosen(e.target.value); setDeal('') }}>
              {view.contacts.map((c) => (
                <FormControlLabel key={c.id} value={c.id} disabled={!c.mayChange} control={<Radio size="small" />}
                  label={
                    <Stack>
                      <Typography variant="body2">{c.name}</Typography>
                      <Typography variant="caption" color="text.secondary">{c.mayChange ? about(c) : 'A colleague’s contact: ask them to add this'}</Typography>
                    </Stack>
                  } />
              ))}
            </RadioGroup>
          )}
          {contact && !view?.note && contact.deals.length > 0 && (
            <TextField select label="Deal" value={deal} onChange={(e) => setDeal(e.target.value)} size="small" fullWidth>
              <MenuItem value="">None</MenuItem>
              {contact.deals.map((d) => <MenuItem key={d.id} value={d.id}>{d.name}</MenuItem>)}
            </TextField>
          )}
          {view?.crm && !view.note && may && (
            <>
              <Typography variant="body2" color="text.secondary" sx={{ borderLeft: 3, borderColor: 'divider', pl: 1.5, overflowWrap: 'anywhere' }}>
                {view.excerpt || view.title}
              </Typography>
              <TextField label="Your note" value={note} onChange={(e) => setNote(e.target.value)} size="small" fullWidth multiline minRows={2} />
            </>
          )}
        </Stack>
      </DialogContent>
      <DialogActions>
        <Button onClick={close} disabled={busy}>{view?.note ? 'Close' : 'Cancel'}</Button>
        {view?.crm && !view.note && (
          <Button variant="contained" onClick={() => void add()} disabled={busy || !may} startIcon={busy ? <CircularProgress size={16} color="inherit" /> : undefined}>
            {unknown ? 'Add contact and note' : 'Add note'}
          </Button>
        )}
      </DialogActions>
    </Dialog>
  )
}
