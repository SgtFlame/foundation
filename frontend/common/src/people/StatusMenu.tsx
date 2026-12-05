// The signed-in person's status in the account menu (forge 26l-3a):
// Available, Do not disturb for a while, a status of their own and an
// away message, each sent as one of the people app's commands for them.

import { useEffect, useState } from 'react'
import {
  Alert, Button, Dialog, DialogActions, DialogContent, DialogTitle, Divider, FormControlLabel, ListItemIcon, ListItemText, ListSubheader,
  MenuItem, Stack, Switch, TextField, Typography, Autocomplete,
} from '@mui/material'
import DoNotDisturbOnIcon from '@mui/icons-material/DoNotDisturbOn'
import CheckCircleIcon from '@mui/icons-material/CheckCircle'
import EditIcon from '@mui/icons-material/Edit'
import FlightTakeoffIcon from '@mui/icons-material/FlightTakeoff'
import { custom, dnd, lastsLabels, away as awayArgs, awayProblem, type Lasts } from './status.ts'
import { sendPeople, useAvailability, useMe, useMyProfile, type Profile } from './usePeople.ts'
import { StatusDot } from './StatusDot.tsx'
import { useViewerZone } from '../time/zone.ts'
import { dayKey } from '../time/format.ts'
import { Tenants, type Member } from '../services/Tenants.ts'
import { newRecordId } from '../services/Records.ts'
import { useSession } from '../session/session.ts'
import { log } from '../logging/Logger.ts'

const statusLog = log.In('people').Tags('status')

// statusMenuItems are the account menu's first items: the person's state
// and the ways to change it. Returned as an array, since MUI menus take
// their items as direct children.
export function useStatusMenu(close: () => void) {
  const me = useMe()
  const { profile } = useMyProfile()
  const mine = useAvailability(me ? [me] : [])[me]
  const viewer = useViewerZone()
  const zone = profile?.zone || viewer
  const [dialog, setDialog] = useState<'status' | 'away' | undefined>()
  const [error, setError] = useState('')

  const send = (command: string, args: unknown) => {
    close()
    sendPeople(command, me, args).catch((err: Error) => {
      statusLog.fromError(err).warn('the status was not set')
      setError(err.message)
    })
  }
  const pause = (lasts: Lasts) => send('people.status.set', dnd(lasts, Date.now(), zone, profile?.workingHours))

  const items = !me
    ? []
    : [
        <ListSubheader key="state" sx={{ lineHeight: 2.5, display: 'flex', alignItems: 'center', gap: 1 }}>
          {mine && <StatusDot state={mine.state} />}
          <span>{mine?.label ?? 'Status'}</span>
        </ListSubheader>,
        profile?.status && (
          <MenuItem key="clear" onClick={() => send('people.status.clear', {})}>
            <ListItemIcon><CheckCircleIcon fontSize="small" color="success" /></ListItemIcon>
            <ListItemText primary="Available" secondary="Clear your status" />
          </MenuItem>
        ),
        ...(['30m', '1h', 'tomorrow'] as Lasts[]).map((l) => (
          <MenuItem key={`dnd-${l}`} onClick={() => pause(l)}>
            <ListItemIcon><DoNotDisturbOnIcon fontSize="small" color="error" /></ListItemIcon>
            <ListItemText>Do not disturb · {lastsLabels[l].toLowerCase()}</ListItemText>
          </MenuItem>
        )),
        <MenuItem key="status" onClick={() => { close(); setDialog('status') }}>
          <ListItemIcon><EditIcon fontSize="small" /></ListItemIcon>
          <ListItemText>Set a status…</ListItemText>
        </MenuItem>,
        <MenuItem key="away" onClick={() => { close(); setDialog('away') }}>
          <ListItemIcon><FlightTakeoffIcon fontSize="small" /></ListItemIcon>
          <ListItemText>Set an away message…</ListItemText>
        </MenuItem>,
        <Divider key="status-end" />,
      ].filter(Boolean)

  const dialogs = (
    <>
      {dialog === 'status' && <StatusDialog profile={profile ?? null} zone={zone} onClose={() => setDialog(undefined)} />}
      {dialog === 'away' && <AwayDialog zone={zone} onClose={() => setDialog(undefined)} />}
      {error && (
        <Dialog open onClose={() => setError('')}>
          <DialogContent><Alert severity="error">{error}</Alert></DialogContent>
          <DialogActions><Button onClick={() => setError('')}>Close</Button></DialogActions>
        </Dialog>
      )}
    </>
  )
  return { items, dialogs }
}

const statusLasts: Lasts[] = ['never', '30m', '1h', '4h', 'today', 'week']

// StatusDialog sets a status of the person's own: an emoji, a text and
// when it clears; Do not disturb with a text holds notifications too
export function StatusDialog({ profile, zone, onClose }: { profile: Profile | null; zone: string; onClose: () => void }) {
  const me = useMe()
  const current = profile?.status
  const [emoji, setEmoji] = useState(current?.kind === 'custom' ? (current.emoji ?? '') : '')
  const [text, setText] = useState(current?.kind === 'custom' ? (current.text ?? '') : '')
  const [quiet, setQuiet] = useState(current?.kind === 'dnd')
  const [lasts, setLasts] = useState<Lasts>('today')
  const [error, setError] = useState('')
  const save = async () => {
    try {
      const args = custom({ emoji, text, lasts, kind: quiet ? 'dnd' : 'custom' }, Date.now(), zone, profile?.workingHours)
      await sendPeople('people.status.set', me, args)
      onClose()
    } catch (err) {
      setError((err as Error).message)
    }
  }
  return (
    <Dialog open onClose={onClose} fullWidth maxWidth="xs">
      <DialogTitle>Set a status</DialogTitle>
      <DialogContent>
        <Stack spacing={2} sx={{ pt: 1 }}>
          <Stack direction="row" spacing={1}>
            <TextField label="Emoji" value={emoji} onChange={(e) => setEmoji(e.target.value)} sx={{ width: 90 }} slotProps={{ htmlInput: { maxLength: 8 } }} />
            <TextField label="What's happening" value={text} onChange={(e) => setText(e.target.value)} fullWidth autoFocus placeholder="Heads down, In a workshop…" />
          </Stack>
          <TextField select label="Clear after" value={lasts} onChange={(e) => setLasts(e.target.value as Lasts)}>
            {statusLasts.map((l) => <MenuItem key={l} value={l}>{lastsLabels[l]}</MenuItem>)}
          </TextField>
          <FormControlLabel control={<Switch checked={quiet} onChange={(e) => setQuiet(e.target.checked)} />} label="Do not disturb: hold notifications" />
          {error && <Alert severity="error">{error}</Alert>}
        </Stack>
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose}>Cancel</Button>
        <Button variant="contained" onClick={() => void save()} disabled={!quiet && !text.trim() && !emoji.trim()}>Save</Button>
      </DialogActions>
    </Dialog>
  )
}

// useMembers is the tenant's members, for choosing who covers; empty when
// the person may not list them
export function useMembers(): Member[] {
  const { account } = useSession()
  const [members, setMembers] = useState<Member[]>([])
  useEffect(() => {
    if (!account) return
    Tenants.members(account.tenantId)
      .then((r) => setMembers(r.users ?? []))
      .catch(() => setMembers([]))
  }, [account])
  return members
}

// AwayDialog plans a time away: the days (or times), the message others
// see and who covers
export function AwayDialog({ zone, onClose }: { zone: string; onClose: () => void }) {
  const me = useMe()
  const members = useMembers().filter((m) => m.id !== me)
  const today = dayKey(new Date(), zone)
  const [from, setFrom] = useState(today)
  const [to, setTo] = useState(today)
  const [allDay, setAllDay] = useState(true)
  const [fromTime, setFromTime] = useState('09:00')
  const [toTime, setToTime] = useState('17:00')
  const [message, setMessage] = useState('')
  const [cover, setCover] = useState<Member | null>(null)
  const [error, setError] = useState('')
  const form = { from, to, allDay, fromTime, toTime, message, cover: cover?.id }
  const problem = awayProblem(form, zone)
  const save = async () => {
    try {
      await sendPeople('people.away.add', newRecordId(), awayArgs(form, zone))
      onClose()
    } catch (err) {
      setError((err as Error).message)
    }
  }
  return (
    <Dialog open onClose={onClose} fullWidth maxWidth="sm">
      <DialogTitle>Set an away message</DialogTitle>
      <DialogContent>
        <Stack spacing={2} sx={{ pt: 1 }}>
          <FormControlLabel control={<Switch checked={allDay} onChange={(e) => setAllDay(e.target.checked)} />} label="Whole days" />
          <Stack direction="row" spacing={1}>
            <TextField label={allDay ? 'First day' : 'From'} type="date" value={from} onChange={(e) => { setFrom(e.target.value); if (e.target.value > to) setTo(e.target.value) }} slotProps={{ inputLabel: { shrink: true } }} fullWidth />
            {!allDay && <TextField label="At" type="time" value={fromTime} onChange={(e) => setFromTime(e.target.value)} slotProps={{ inputLabel: { shrink: true } }} />}
          </Stack>
          <Stack direction="row" spacing={1}>
            <TextField label={allDay ? 'Last day' : 'Until'} type="date" value={to} onChange={(e) => setTo(e.target.value)} slotProps={{ inputLabel: { shrink: true } }} fullWidth />
            {!allDay && <TextField label="At" type="time" value={toTime} onChange={(e) => setToTime(e.target.value)} slotProps={{ inputLabel: { shrink: true } }} />}
          </Stack>
          <Typography variant="caption" color="text.secondary">In your time zone, {zone}</Typography>
          <TextField label="Message" value={message} onChange={(e) => setMessage(e.target.value)} multiline minRows={2} placeholder="Back on the 3rd; ask Mei for anything urgent" />
          <Autocomplete
            options={members}
            value={cover}
            onChange={(_, v) => setCover(v)}
            getOptionLabel={(m) => m.displayName || m.username}
            isOptionEqualToValue={(a, b) => a.id === b.id}
            renderInput={(p) => <TextField {...p} label="Who covers (optional)" />}
          />
          {(error || (problem && from && to)) && <Alert severity={error ? 'error' : 'warning'}>{error || problem}</Alert>}
        </Stack>
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose}>Cancel</Button>
        <Button variant="contained" onClick={() => void save()} disabled={!!problem}>Save</Button>
      </DialogActions>
    </Dialog>
  )
}
