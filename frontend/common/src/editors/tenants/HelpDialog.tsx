import { useEffect, useState } from 'react'
import {
  Alert,
  Button,
  Checkbox,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  FormControlLabel,
  FormGroup,
  FormLabel,
  MenuItem,
  Stack,
  TextField,
  Typography,
} from '@mui/material'
import { Tenants, type HelpRole, type TenantSummary } from '../../services/Tenants.ts'
import type { UserSummary } from '../../services/Users.ts'

const lengths = [1, 3, 7, 14] // days; the server allows no more than 14

// Lets an account into a tenant for a while to look for the cause of a
// defect (forge 77b-4): it reads how the tenant runs, holds the app roles
// ticked, and leaves by itself. The tenant's Owners are told.
function HelpDialog({ tenant, users, onClose, onStarted }: { tenant: TenantSummary; users: UserSummary[]; onClose: () => void; onStarted: () => void }) {
  const [roles, setRoles] = useState<HelpRole[]>([])
  const [user, setUser] = useState('')
  const [days, setDays] = useState(3)
  const [given, setGiven] = useState<string[]>([])
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string>()
  useEffect(() => {
    Tenants.helping(tenant.id).then((r) => setRoles(r.roles), (err: unknown) => setError((err as Error).message))
  }, [tenant.id])
  const start = async () => {
    setBusy(true)
    setError(undefined)
    try {
      await Tenants.help({ tenantId: tenant.id, userId: user, roleIds: given, hours: days * 24 })
      onStarted()
      onClose()
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setBusy(false)
    }
  }
  return (
    <Dialog open onClose={onClose} fullWidth maxWidth="sm">
      <DialogTitle>Help {tenant.name}</DialogTitle>
      <DialogContent>
        <Stack spacing={2}>
          <Typography variant="body2" color="text.secondary">
            The account sees who is in the tenant, its apps, graphs and data model, its logs and its background jobs. It opens no records, documents or chats, and changes
            nothing, unless you give it a role in an app below. The tenant's Owners are told who, what and until when.
          </Typography>
          {error && <Alert severity="error">{error}</Alert>}
          <TextField select autoFocus size="small" label="Account" value={user} onChange={(e) => setUser(e.target.value)}>
            {users.filter((u) => !u.disabled).map((u) => (
              <MenuItem key={u.id} value={u.id}>
                {u.displayName} ({u.username})
              </MenuItem>
            ))}
          </TextField>
          <TextField select size="small" label="For" value={days} onChange={(e) => setDays(Number(e.target.value))}>
            {lengths.map((d) => (
              <MenuItem key={d} value={d}>
                {d === 1 ? '1 day' : `${d} days`}
              </MenuItem>
            ))}
          </TextField>
          {roles.length > 0 && (
            <FormGroup>
              <FormLabel>Roles in the tenant's apps, if the problem is in what they hold</FormLabel>
              {roles.map((r) => (
                <FormControlLabel
                  key={r.id}
                  control={<Checkbox size="small" checked={given.includes(r.id)} onChange={(_, on) => setGiven((g) => (on ? [...g, r.id] : g.filter((id) => id !== r.id)))} />}
                  label={`${r.app}: ${r.name}`}
                  title={r.description}
                />
              ))}
            </FormGroup>
          )}
        </Stack>
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose}>Cancel</Button>
        <Button variant="contained" disabled={!user || busy} onClick={() => void start()}>
          Start helping
        </Button>
      </DialogActions>
    </Dialog>
  )
}

export default HelpDialog
