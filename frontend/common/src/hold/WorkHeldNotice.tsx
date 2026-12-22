// Tells an administrator that this server was restored from a backup and
// runs none of its work yet (forge 23d-7d, documentation/ControlPlane.md ›
// Work held after a restore), and lets them decide what runs. Everyone else
// is told nothing: the query says held only to those who may release it.
// It cannot be closed, since nothing is sent or synced until then.

import { useState } from 'react'
import { Alert, Box, Button, Checkbox, Dialog, DialogActions, DialogContent, DialogContentText, DialogTitle, FormControlLabel, LinearProgress, List, ListItem, ListItemText, ToggleButton, ToggleButtonGroup, Typography } from '@mui/material'
import { live, useQuery } from '../live/index.ts'
import { log } from '../logging/index.ts'
import { TimeStamp } from '../time/TimeStamp.tsx'
import { choices, decideAll, jobKey, jobTitle, scheduleKey, statusText, undecided, type HoldState, type Listing, type Once, type ReleaseResult, type Verdicts } from './held.ts'

const holdLog = log.In('hold')

async function result<T>(call: string, args: unknown): Promise<T> {
  let out: T | undefined
  await live.call(call, args, (event, data) => {
    if (event === 'result') out = data as T
  })
  if (out === undefined) throw new Error('The server gave no answer.')
  return out
}

function WorkHeldNotice() {
  const { data } = useQuery<HoldState>('work.hold')
  const [open, setOpen] = useState(false)
  if (!data?.held) return null
  return (
    <>
      <Box sx={{ position: 'fixed', bottom: 8, left: 0, right: 0, px: 1, display: 'flex', justifyContent: 'center', zIndex: (t) => t.zIndex.snackbar, pointerEvents: 'none' }}>
        <Alert
          severity="warning"
          variant="filled"
          role="status"
          action={<Button color="inherit" size="small" onClick={() => setOpen(true)}>Review work…</Button>}
          sx={{ pointerEvents: 'auto', boxShadow: 6 }}
        >
          Restored from the backup of <TimeStamp value={data.since} format="dateTime" variant="inherit" color="inherit" />. No jobs, syncs or mail run until you release them.
        </Alert>
      </Box>
      {open && <ReleaseDialog onClose={() => setOpen(false)} />}
    </>
  )
}

function ReleaseDialog({ onClose }: { onClose: () => void }) {
  const [listing, setListing] = useState<Listing>()
  const [verdicts, setVerdicts] = useState<Verdicts>({})
  const [once, setOnce] = useState<Once>({})
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  const act = async (fn: () => Promise<void>) => {
    setBusy(true)
    setError('')
    try {
      await fn()
    } catch (err) {
      holdLog.fromError(err).error('held work')
      setError(err instanceof Error ? err.message : String(err))
    } finally {
      setBusy(false)
    }
  }
  const read = () => act(async () => setListing(await result<Listing>('work.held', {})))
  const release = (l: Listing) => act(async () => {
    const res = await result<ReleaseResult>('work.release', { tenants: choices(l, verdicts, once) })
    if (res.released) return onClose()
    setListing(res.held)
    setError('More work has fallen due since. Decide about it too.')
  })

  const left = listing ? undecided(listing, verdicts) : 0
  const jobs = listing?.tenants.some((t) => t.jobs.length > 0)
  return (
    <Dialog open onClose={busy ? undefined : onClose} maxWidth="md" fullWidth slotProps={{ transition: { onEnter: () => void read() } }}>
      <DialogTitle>Release the work held</DialogTitle>
      <DialogContent>
        <DialogContentText sx={{ mb: 2 }}>
          The server that was lost may have done some of this after the backup was taken. Running it again could send a mail or publish a post twice.
        </DialogContentText>
        {busy && <LinearProgress />}
        {error && <Alert severity="error" sx={{ my: 1 }}>{error}</Alert>}
        {listing && listing.tenants.length === 0 && <Typography>Nothing is waiting. Releasing starts everything at its next time.</Typography>}
        {listing && jobs && (
          <Box sx={{ display: 'flex', gap: 1, mb: 1 }}>
            <Button size="small" onClick={() => setVerdicts(decideAll(listing, 'run'))}>Run all</Button>
            <Button size="small" onClick={() => setVerdicts(decideAll(listing, 'cancel'))}>Cancel all</Button>
          </Box>
        )}
        {listing?.tenants.map((t) => (
          <Box key={t.tenant} component="section" sx={{ mb: 2 }}>
            <Typography variant="subtitle1" component="h3">{t.name}</Typography>
            <List dense disablePadding>
              {t.jobs.map((j) => (
                <ListItem key={j.id} disableGutters sx={{ gap: 1, flexWrap: 'wrap' }}>
                  <ListItemText
                    primary={jobTitle(j)}
                    secondary={<>{j.about && `${j.about}; `}{statusText(j.status)}, due <TimeStamp value={j.at} format="dateTime" variant="inherit" /></>}
                    sx={{ minWidth: 200, overflowWrap: 'anywhere' }}
                  />
                  <ToggleButtonGroup
                    exclusive
                    size="small"
                    aria-label={`What to do with ${jobTitle(j)} ${j.about ?? ''}`}
                    value={verdicts[jobKey(j)] ?? null}
                    onChange={(_, v) => v && setVerdicts((old) => ({ ...old, [jobKey(j)]: v }))}
                  >
                    <ToggleButton value="run">Run</ToggleButton>
                    <ToggleButton value="cancel">Cancel</ToggleButton>
                  </ToggleButtonGroup>
                </ListItem>
              ))}
              {t.schedules.map((s) => (
                <ListItem key={`${s.app}/${s.trigger}`} disableGutters sx={{ gap: 1, flexWrap: 'wrap' }}>
                  <ListItemText
                    primary={`${s.app}: ${s.trigger}`}
                    secondary={`on a schedule, missed ${s.times === 1 ? 'once' : `${s.times} times`}; runs again at its next time`}
                    sx={{ minWidth: 200, overflowWrap: 'anywhere' }}
                  />
                  <FormControlLabel
                    label="Also run now"
                    control={<Checkbox size="small" checked={!!once[scheduleKey(s)]} onChange={(e) => setOnce((old) => ({ ...old, [scheduleKey(s)]: e.target.checked }))} />}
                  />
                </ListItem>
              ))}
            </List>
          </Box>
        ))}
      </DialogContent>
      <DialogActions>
        {left > 0 && <Typography variant="body2" color="text.secondary" sx={{ mr: 'auto', pl: 2 }}>{left} still to decide</Typography>}
        <Button onClick={onClose} disabled={busy}>Not yet</Button>
        <Button variant="contained" disabled={busy || !listing || left > 0} onClick={() => listing && release(listing)}>Release</Button>
      </DialogActions>
    </Dialog>
  )
}

export default WorkHeldNotice
