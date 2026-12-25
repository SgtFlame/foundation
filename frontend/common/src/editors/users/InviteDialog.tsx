import { useEffect, useMemo, useState } from 'react'
import {
  Alert, Autocomplete, Box, Button, Checkbox, Chip, CircularProgress, Dialog, DialogActions, DialogContent, DialogTitle, FormControlLabel,
  IconButton, InputAdornment, List, ListItem, ListItemIcon, ListItemText, MenuItem, Stack, TextField, ToggleButton, ToggleButtonGroup, Typography,
} from '@mui/material'
import ArrowDownwardIcon from '@mui/icons-material/ArrowDownward'
import ArrowUpwardIcon from '@mui/icons-material/ArrowUpward'
import DeleteIcon from '@mui/icons-material/DeleteOutlined'
import SearchIcon from '@mui/icons-material/Search'
import { Invitations, type InvitePlan, type OptionsResponse, type Pin } from '../../services/Invitations.ts'
import type { InviteAsk } from './askToInvite.ts'
import { iconOf, useMenuSections } from '../../pages/workbench/menuEntries.ts'
import { appOfPin, broughtBy, changed, choiceOf, choose, movePin, noPlan, pinOffers, planOf, type AppChoice } from './invitePlan.ts'
import { searchGrouped } from '../../search/searchComponents.ts'

const kindOfPin = (p: Pin) => (appOfPin(p) === undefined ? 'Axiom' : 'Applications')

type SetPlan = (plan: InvitePlan) => void

// Each application of the catalog: installed, available or not there
function AppsList({ options, plan, onChange }: { options: OptionsResponse; plan: InvitePlan; onChange: SetPlan }) {
  const [find, setFind] = useState('')
  const words = find.trim().toLowerCase()
  const brought = broughtBy(plan, options.apps)
  const shown = options.apps.filter((a) => `${a.name} ${a.description}`.toLowerCase().includes(words))
  return (
    <Box>
      <Stack direction="row" spacing={1} sx={{ alignItems: 'center' }}>
        <Typography variant="subtitle2" component="h3" sx={{ flex: 1 }}>Applications</Typography>
        <TextField
          size="small"
          placeholder="Find"
          value={find}
          onChange={(e) => setFind(e.target.value)}
          slotProps={{ htmlInput: { 'aria-label': 'Find an application' }, input: { startAdornment: <InputAdornment position="start"><SearchIcon fontSize="small" /></InputAdornment> } }}
        />
      </Stack>
      <Typography variant="body2" color="text.secondary">
        Installed ones are ready when they arrive. Available ones wait in their Applications list, to install when they want.
      </Typography>
      <List dense aria-label="Applications" sx={{ maxHeight: 320, overflow: 'auto' }}>
        {shown.map((a) => {
          const Icon = iconOf(a.icon)
          const from = brought.get(a.app)
          return (
            <ListItem key={a.app} disableGutters sx={{ gap: 1, flexWrap: { xs: 'wrap', sm: 'nowrap' } }}>
              <ListItemIcon sx={{ minWidth: 28 }}><Icon fontSize="small" /></ListItemIcon>
              <ListItemText
                primary={
                  <Stack component="span" direction="row" spacing={1} sx={{ alignItems: 'center' }}>
                    <span>{a.name}</span>
                    {a.kind === 'bundle' && <Chip size="small" variant="outlined" label="Bundle" component="span" />}
                    {from && <Chip size="small" color="primary" variant="outlined" label={`Comes with ${from}`} component="span" />}
                  </Stack>
                }
                secondary={a.description}
                slotProps={{ secondary: { sx: { display: '-webkit-box', WebkitLineClamp: 2, WebkitBoxOrient: 'vertical', overflow: 'hidden' } } }}
              />
              <ToggleButtonGroup
                exclusive
                size="small"
                aria-label={a.name}
                value={from ? 'install' : choiceOf(plan, a)}
                onChange={(_, v: AppChoice | null) => v && onChange(choose(plan, options.apps, a.app, v))}
                sx={{ flexShrink: 0, '& .MuiToggleButton-root': { textTransform: 'none', py: 0.25 } }}
              >
                <ToggleButton value="install">Installed</ToggleButton>
                <ToggleButton value="offer" disabled={!!from}>Available</ToggleButton>
                <ToggleButton value="none" disabled={!!from || a.offeredAll} title={a.offeredAll && !from ? 'Offered to every tenant' : undefined}>Not there</ToggleButton>
              </ToggleButtonGroup>
            </ListItem>
          )
        })}
        {shown.length === 0 && <Typography variant="body2" color="text.secondary">No application matches.</Typography>}
      </List>
    </Box>
  )
}

// The favorites their main menu starts with
function PinsList({ options, plan, onChange }: { options: OptionsResponse; plan: InvitePlan; onChange: SetPlan }) {
  const sections = useMenuSections()
  // What only this deployment's administrators open is no use to them
  const entries: Pin[] = sections.filter((s) => s.id !== 'Administration').flatMap((s) => s.entries.map((e) => ({ link: e.link, title: e.title })))
  const icons = new Map(sections.flatMap((s) => s.entries.map((e) => [e.link, e.icon])))
  const offers = pinOffers(plan, options.apps, entries)
  return (
    <Box>
      <Typography variant="subtitle2" component="h3">Pinned in their menu</Typography>
      <Typography variant="body2" color="text.secondary">Their favorites, in this order. A pin to an application that is only available appears once they install it.</Typography>
      <List dense aria-label="Pins">
        {plan.pins.map((p, i) => {
          const app = appOfPin(p)
          const Icon = (app === undefined && icons.get(p.link)) || iconOf(p.icon ?? options.apps.find((a) => a.app === app)?.icon)
          return (
            <ListItem
              key={p.link}
              disableGutters
              sx={{ py: 0 }}
              secondaryAction={
                <>
                  <IconButton size="small" aria-label={`Move ${p.title} up`} disabled={i === 0} onClick={() => onChange(movePin(plan, i, -1))}><ArrowUpwardIcon fontSize="small" /></IconButton>
                  <IconButton size="small" aria-label={`Move ${p.title} down`} disabled={i === plan.pins.length - 1} onClick={() => onChange(movePin(plan, i, 1))}><ArrowDownwardIcon fontSize="small" /></IconButton>
                  <IconButton size="small" edge="end" aria-label={`Remove ${p.title}`} onClick={() => onChange({ ...plan, pins: plan.pins.filter((x) => x !== p) })}><DeleteIcon fontSize="small" /></IconButton>
                </>
              }
            >
              <ListItemIcon sx={{ minWidth: 28 }}><Icon fontSize="small" /></ListItemIcon>
              <ListItemText primary={p.title} slotProps={{ primary: { noWrap: true } }} />
            </ListItem>
          )
        })}
      </List>
      <Autocomplete<Pin>
        key={plan.pins.length} // empty again after each one added
        size="small"
        options={offers}
        value={null}
        blurOnSelect
        getOptionLabel={(p) => p.title}
        getOptionKey={(p) => p.link}
        groupBy={kindOfPin}
        filterOptions={searchGrouped(kindOfPin)}
        onChange={(_, p) => p && onChange({ ...plan, pins: [...plan.pins, p] })}
        renderInput={(params) => <TextField {...params} label="Add a pin" />}
      />
    </Box>
  )
}

// Invites someone to a tenant of their own (forge 88g): who, the kind of
// tenant, and what the inviter changes of it. Given who, it starts filled in.
export default function InviteDialog({ who, onClose, onInvited }: { who?: InviteAsk; onClose: () => void; onInvited: () => void }) {
  const [options, setOptions] = useState<OptionsResponse>()
  const [form, setForm] = useState({ email: who?.email ?? '', name: who?.name ?? '', note: '' })
  const [named, setNamed] = useState<string>() // the tenant's name once typed
  const [presetId, setPresetId] = useState('')
  const [plan, setPlan] = useState<InvitePlan>(noPlan)
  const [mail, setMail] = useState(true)
  const [error, setError] = useState<string>()
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    Invitations.options().then(
      (o) => {
        setOptions(o)
        setMail(o.mail)
        const start = o.presets.find((p) => p.id === who?.preset)
        if (start) {
          setPresetId(start.id)
          setPlan(planOf(start))
        }
      },
      (err: Error) => setError(err.message),
    )
  }, [who?.preset])

  const preset = useMemo(() => options?.presets.find((p) => p.id === presetId), [options, presetId])
  const tenantName = named ?? (form.name.trim() ? `${form.name.trim()}'s workspace` : '')
  const field = (name: keyof typeof form) => ({ value: form[name], onChange: (e: { target: { value: string } }) => setForm((f) => ({ ...f, [name]: e.target.value })) })

  const invite = async () => {
    setBusy(true)
    setError(undefined)
    try {
      await Invitations.create({ ...plan, email: form.email.trim(), name: form.name.trim(), tenantName: tenantName.trim(), preset: presetId, note: form.note.trim(), mail })
      onInvited()
    } catch (err) {
      setError((err as Error).message)
      setBusy(false)
    }
  }

  return (
    <Dialog open onClose={busy ? undefined : onClose} fullWidth maxWidth="md" aria-labelledby="invite-title">
      <DialogTitle id="invite-title">Invite someone</DialogTitle>
      <DialogContent>
        <Stack spacing={2.5} sx={{ pt: 1 }}>
          <Typography variant="body2" color="text.secondary">They get a tenant of their own, set up as you choose here, and are its Owner.</Typography>
          <Stack direction={{ xs: 'column', sm: 'row' }} spacing={2}>
            <TextField label="Email" type="email" required autoFocus fullWidth {...field('email')} />
            <TextField label="Name" fullWidth {...field('name')} />
          </Stack>
          <TextField label="Tenant name" required value={tenantName} onChange={(e) => setNamed(e.target.value)} />
          {!options && !error && <CircularProgress size={24} aria-label="Loading" />}
          {options && (
            <>
              <TextField
                select
                label="Kind of tenant"
                value={presetId}
                onChange={(e) => {
                  setPresetId(e.target.value)
                  setPlan(planOf(options.presets.find((p) => p.id === e.target.value)))
                }}
                helperText={
                  preset && changed(plan, preset)
                    ? `${preset.title}, with your changes. Choosing a kind again replaces them.`
                    : (preset?.description ?? 'Fills in the applications and pins below, which you can then change.')
                }
                slotProps={{ select: { displayEmpty: true, renderValue: (v) => options.presets.find((p) => p.id === v)?.title ?? 'None: choose everything yourself' }, inputLabel: { shrink: true } }}
              >
                <MenuItem value="">None: choose everything yourself</MenuItem>
                {options.presets.map((p) => (
                  <MenuItem key={p.id} value={p.id}>
                    <ListItemText primary={p.title} secondary={p.description} slotProps={{ secondary: { sx: { whiteSpace: 'normal' } } }} />
                  </MenuItem>
                ))}
              </TextField>
              {preset && changed(plan, preset) && (
                <Button size="small" sx={{ alignSelf: 'flex-start' }} onClick={() => setPlan(planOf(preset))}>Take back my changes</Button>
              )}
              <AppsList options={options} plan={plan} onChange={setPlan} />
              <PinsList options={options} plan={plan} onChange={setPlan} />
              <TextField label="A note to them" multiline minRows={2} {...field('note')} helperText="Goes in the email, above the link" />
              <Box>
                <FormControlLabel
                  control={<Checkbox checked={mail} disabled={!options.mail} onChange={(e) => setMail(e.target.checked)} />}
                  label="Email them the link once their tenant is ready"
                />
                {!options.mail && (
                  <Typography variant="body2" color="text.secondary">
                    This server has no mail sender yet (Settings › Deployment mail). Invite them, then copy the link and send it yourself.
                  </Typography>
                )}
              </Box>
            </>
          )}
          {error && <Alert severity="error">{error}</Alert>}
        </Stack>
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose} disabled={busy}>Cancel</Button>
        <Button variant="contained" onClick={() => void invite()} disabled={busy || !options || !form.email.trim() || !tenantName.trim()}>Invite</Button>
      </DialogActions>
    </Dialog>
  )
}
