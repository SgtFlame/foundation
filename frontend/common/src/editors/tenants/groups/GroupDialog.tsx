import { useState } from 'react'
import { Alert, Button, Checkbox, Dialog, DialogActions, DialogContent, DialogTitle, FormControlLabel, IconButton, MenuItem, Stack, TextField, Tooltip, Typography } from '@mui/material'
import AddIcon from '@mui/icons-material/Add'
import ArrowUpwardIcon from '@mui/icons-material/ArrowUpward'
import DeleteIcon from '@mui/icons-material/Delete'
import { Groups, type Group } from '../../../services/Groups.ts'

interface Row {
  key: number
  id?: string
  from?: string // the role it is a copy of
  name: string
  people: number
}

const usual: Row[] = ['Manager', 'Member', 'Reader'].map((name, key) => ({ key, name, people: 0 }))

// Makes a group, or changes one's name, description and roles, and which
// role every new member of the tenant is given. A new group may start as a
// copy of one of groups, with what its roles give and, if asked, its people.
function GroupDialog({ tenantId, group, groups = [], onClose, onSaved }: { tenantId: string; group?: Group; groups?: Group[]; onClose: () => void; onSaved: (g: Group) => void }) {
  const [name, setName] = useState(group?.name ?? '')
  const [description, setDescription] = useState(group?.description ?? '')
  const [roles, setRoles] = useState<Row[]>(() => (group ? group.roles.map((r, key) => ({ key, ...r })) : usual))
  const [join, setJoin] = useState<number>(() => (group ? roles.findIndex((r) => r.id === group.joinRoleId) : -1))
  const [source, setSource] = useState<Group>()
  const [withPeople, setWithPeople] = useState(false)
  const [error, setError] = useState<string>()
  const [busy, setBusy] = useState(false)
  const names = roles.map((r) => r.name.trim())
  const valid = !!name.trim() && names.length > 0 && names.every(Boolean) && new Set(names.map((n) => n.toLowerCase())).size === names.length
  const coming = source?.roles.filter((r) => roles.some((x) => x.from === r.id)).reduce((sum, r) => sum + r.people, 0) ?? 0
  const joining = roles.find((r) => r.key === join)

  const startFrom = (g: Group | undefined) => {
    setSource(g)
    setRoles(g ? g.roles.map((r, key) => ({ key, from: r.id, name: r.name, people: 0 })) : usual)
    setJoin(-1)
    setWithPeople(false)
    // what was typed stays
    setDescription((d) => (d === (source?.description ?? '') ? (g?.description ?? '') : d))
  }

  const save = async () => {
    setBusy(true)
    setError(undefined)
    try {
      const r = await Groups.save({
        tenantId,
        groupId: group?.id,
        name: name.trim(),
        description: description.trim(),
        roles: roles.map((x) => ({ id: x.id, from: x.from, name: x.name.trim() })),
        join: joining?.name.trim() ?? '',
        revision: group?.revision ?? 0,
        clone: source?.id,
        clonePeople: withPeople && coming > 0,
      })
      onSaved(r.group)
    } catch (err) {
      setError((err as Error).message)
      setBusy(false)
    }
  }

  return (
    <Dialog open onClose={onClose} fullWidth maxWidth="xs">
      <DialogTitle>{group ? `Edit ${group.name}` : 'New group'}</DialogTitle>
      <DialogContent>
        <Stack spacing={2} sx={{ pt: 1 }}>
          {!group && groups.length > 0 && (
            <TextField
              select
              size="small"
              label="Start from"
              value={source?.id ?? ''}
              onChange={(e) => startFrom(groups.find((g) => g.id === e.target.value))}
              slotProps={{ select: { displayEmpty: true }, inputLabel: { shrink: true } }}
              helperText={source ? `Copies the roles of ${source.name} and what each can use. Later changes to one do not change the other.` : undefined}
            >
              <MenuItem value="">An empty group</MenuItem>
              {groups.map((g) => (
                <MenuItem key={g.id} value={g.id}>
                  A copy of {g.name}
                </MenuItem>
              ))}
            </TextField>
          )}
          {coming > 0 && (
            <FormControlLabel
              control={<Checkbox size="small" checked={withPeople} onChange={(e) => setWithPeople(e.target.checked)} />}
              label={`Also add its ${coming === 1 ? 'member' : `${coming} members`}, in the same roles`}
            />
          )}
          <TextField autoFocus size="small" label="Name" value={name} onChange={(e) => setName(e.target.value)} />
          <TextField size="small" label="Description" value={description} onChange={(e) => setDescription(e.target.value)} multiline maxRows={4} />
          <Typography variant="body2" color="text.secondary">
            Each person in the group has one of these roles. What a role can use is chosen on the group's Access tab.
          </Typography>
          {roles.map((r, i) => (
            <Stack key={r.key} direction="row" spacing={0.5} sx={{ alignItems: 'center' }}>
              <TextField
                size="small"
                fullWidth
                label={`Role ${i + 1}`}
                value={r.name}
                onChange={(e) => setRoles((all) => all.map((x) => (x.key === r.key ? { ...x, name: e.target.value } : x)))}
              />
              <Tooltip title="Move up">
                <span>
                  <IconButton size="small" aria-label={`Move ${r.name || `role ${i + 1}`} up`} disabled={i === 0} onClick={() => setRoles((all) => all.map((x, k) => (k === i - 1 ? all[i] : k === i ? all[i - 1] : x)))}>
                    <ArrowUpwardIcon fontSize="small" />
                  </IconButton>
                </span>
              </Tooltip>
              <Tooltip title={r.people ? `Held by ${r.people}: give them another role first` : 'Remove this role'}>
                <span>
                  <IconButton size="small" aria-label={`Remove ${r.name || `role ${i + 1}`}`} disabled={r.people > 0 || roles.length === 1} onClick={() => setRoles((all) => all.filter((x) => x.key !== r.key))}>
                    <DeleteIcon fontSize="small" />
                  </IconButton>
                </span>
              </Tooltip>
            </Stack>
          ))}
          <Button size="small" startIcon={<AddIcon />} sx={{ alignSelf: 'flex-start' }} onClick={() => setRoles((all) => [...all, { key: Math.max(...all.map((x) => x.key)) + 1, name: '', people: 0 }])}>
            Add role
          </Button>
          <TextField
            select
            size="small"
            label="New members of the tenant"
            value={joining ? join : -1}
            onChange={(e) => setJoin(Number(e.target.value))}
            helperText="Applies to people added from now on. Add those already here on the group's People tab."
          >
            <MenuItem value={-1}>Are not added</MenuItem>
            {roles
              .filter((r) => r.name.trim())
              .map((r) => (
                <MenuItem key={r.key} value={r.key}>
                  Join as {r.name}
                </MenuItem>
              ))}
          </TextField>
          {error && <Alert severity="error">{error}</Alert>}
        </Stack>
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose}>Cancel</Button>
        <Button variant="contained" disabled={!valid || busy} onClick={() => void save()}>
          {group ? 'Save' : 'Create'}
        </Button>
      </DialogActions>
    </Dialog>
  )
}

export default GroupDialog
