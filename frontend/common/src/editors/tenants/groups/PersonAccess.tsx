import { createElement, useState } from 'react'
import { Alert, Button, CircularProgress, Dialog, DialogActions, DialogContent, DialogTitle, IconButton, List, ListItem, ListItemIcon, ListItemText, MenuItem, Stack, TextField, Tooltip, Typography } from '@mui/material'
import DeleteIcon from '@mui/icons-material/Delete'
import PersonRemoveIcon from '@mui/icons-material/PersonRemove'
import { granteeRequest, type Person } from '../../../components/share/grants.ts'
import { useQuery } from '../../../live/useQuery.ts'
import { Authz } from '../../../services/Authz.ts'
import { Groups, type Group, type Held, type InGroup } from '../../../services/Groups.ts'
import type { Tenant } from '../../../services/Identity.ts'
import { permissions, useCan } from '../../../session/permissions.ts'
import { iconComponent } from '../../../ui/renderers/mui/iconMap.ts'
import { useApps } from './useApps.ts'

function given(h: Held): string {
  if (h.everyone) return 'every member has it'
  return h.groupId !== '0' ? `through ${h.group}, as ${h.groupRole}` : 'given directly'
}

// A person's groups in one tenant, changed here as on the group's own
// page, and every role they hold there with what gives it
function InTenant({ person, tenant }: { person: Person; tenant: Tenant }) {
  const can = useCan()
  const agent = person.id.startsWith('agent:')
  const who = agent ? { agent: person.id.slice('agent:'.length) } : { user: person.id }
  const { data, error, loading } = useQuery<{ groups: InGroup[]; holds: Held[] }>('groups.person', { tenant: tenant.id, ...who })
  const groups = useQuery<{ groups: Group[] }>('groups.list', { tenant: tenant.id }).data?.groups ?? []
  const apps = useApps(tenant.id)
  const [group, setGroup] = useState('')
  const [role, setRole] = useState('')
  const [failed, setFailed] = useState<string>()
  const mayRevoke = can('grant.write', `tenant:${tenant.id}`)
  const others = groups.filter((g) => !data?.groups.some((x) => x.groupId === g.id))
  const adding = others.find((g) => g.id === group)

  const run = async (op: () => Promise<unknown>) => {
    setFailed(undefined)
    try {
      await op()
      void permissions.load()
    } catch (err) {
      setFailed((err as Error).message)
    }
  }
  const set = (groupId: string, roleId?: string) => Groups.setMembers(tenant.id, groupId, [{ ...granteeRequest(person.id), roleId }])
  const held = [...new Set(data?.holds.map((h) => h.app) ?? [])].sort((a, b) => (a && b ? apps.nameOf(a).localeCompare(apps.nameOf(b)) : a ? 1 : -1))

  return (
    <Stack spacing={1}>
      {(failed || error) && (
        <Alert severity="error" onClose={failed ? () => setFailed(undefined) : undefined}>
          {failed ?? error?.message}
        </Alert>
      )}
      {loading && <CircularProgress size={24} aria-label="Loading" />}
      {data && (
        <>
          <Typography variant="subtitle2" component="h3">
            Groups
          </Typography>
          <List dense disablePadding aria-label={`Groups of ${person.name}`}>
            {data.groups.map((g) => (
              <ListItem key={g.groupId} disableGutters sx={{ gap: 1 }}>
                <ListItemText primary={g.group} />
                <TextField
                  select
                  size="small"
                  value={g.roleId}
                  onChange={(e) => void run(() => set(g.groupId, e.target.value))}
                  slotProps={{ select: { inputProps: { 'aria-label': `Role in ${g.group}` } } }}
                  sx={{ width: 150 }}
                >
                  {(groups.find((x) => x.id === g.groupId)?.roles ?? [{ id: g.roleId, name: g.role }]).map((r) => (
                    <MenuItem key={r.id} value={r.id}>
                      {r.name}
                    </MenuItem>
                  ))}
                </TextField>
                <Tooltip title="Take out of the group">
                  <IconButton size="small" aria-label={`Take out of ${g.group}`} onClick={() => void run(() => set(g.groupId))}>
                    <PersonRemoveIcon fontSize="small" />
                  </IconButton>
                </Tooltip>
              </ListItem>
            ))}
            {data.groups.length === 0 && (
              <Typography variant="body2" color="text.secondary">
                In no group.
              </Typography>
            )}
          </List>
          {others.length > 0 && (
            <Stack direction="row" spacing={1}>
              <TextField select size="small" label="Add to a group" value={adding?.id ?? ''} onChange={(e) => { setGroup(e.target.value); setRole('') }} sx={{ flex: 1 }}>
                {others.map((g) => (
                  <MenuItem key={g.id} value={g.id}>
                    {g.name}
                  </MenuItem>
                ))}
              </TextField>
              <TextField select size="small" label="As" value={adding ? role : ''} disabled={!adding} onChange={(e) => setRole(e.target.value)} sx={{ width: 150 }}>
                {(adding?.roles ?? []).map((r) => (
                  <MenuItem key={r.id} value={r.id}>
                    {r.name}
                  </MenuItem>
                ))}
              </TextField>
              <Button
                variant="contained"
                disabled={!adding || !role}
                onClick={() =>
                  void run(async () => {
                    if (adding) await set(adding.id, role)
                    setGroup('')
                  })
                }
              >
                Add
              </Button>
            </Stack>
          )}
          <Typography variant="subtitle2" component="h3" sx={{ pt: 1 }}>
            What they can use
          </Typography>
          <List dense disablePadding aria-label={`Access of ${person.name}`}>
            {held.map((app) => (
              <ListItem key={app || 'tenant'} disableGutters alignItems="flex-start">
                <ListItemIcon sx={{ minWidth: 32 }}>{createElement(iconComponent(app ? apps.roles.get(app)?.icon : 'groups'), { fontSize: 'small' })}</ListItemIcon>
                <ListItemText
                  primary={app ? apps.nameOf(app) : tenant.name}
                  slotProps={{ secondary: { component: 'div' } }}
                  secondary={data.holds
                    .filter((h) => h.app === app)
                    .map((h, i) => (
                      <Stack key={i} direction="row" sx={{ alignItems: 'center', minHeight: 24 }}>
                        <span>
                          {h.name} · {given(h)}
                        </span>
                        {h.grantId !== '0' && mayRevoke && (
                          <Tooltip title="Take this role away">
                            <IconButton size="small" aria-label={`Revoke ${h.name}`} onClick={() => void run(() => Authz.revoke(h.grantId))} sx={{ p: 0.25, ml: 0.5 }}>
                              <DeleteIcon sx={{ fontSize: 16 }} />
                            </IconButton>
                          </Tooltip>
                        )}
                      </Stack>
                    ))}
                />
              </ListItem>
            ))}
            {held.length === 0 && (
              <Typography variant="body2" color="text.secondary">
                No roles here.
              </Typography>
            )}
          </List>
        </>
      )}
    </Stack>
  )
}

// What one person, or agent, may use and why (forge 88d), from a tenant's
// Members, a group's People and Administration › Users
function PersonAccess({ person, tenants, everything, onClose }: { person: Person; tenants: Tenant[]; everything?: boolean; onClose: () => void }) {
  const [chosen, setChosen] = useState(tenants[0]?.id ?? '')
  const tenant = tenants.find((t) => t.id === chosen) ?? tenants[0]
  return (
    <Dialog open onClose={onClose} fullWidth maxWidth="sm">
      <DialogTitle>
        Access of {person.name}
        {tenants.length === 1 ? ` in ${tenants[0].name}` : ''}
      </DialogTitle>
      <DialogContent>
        <Stack spacing={2} sx={{ pt: 1 }}>
          {everything && <Alert severity="info">A Super Administrator can use everything, whatever is listed here.</Alert>}
          {tenants.length > 1 && (
            <TextField select size="small" label="Tenant" value={tenant?.id ?? ''} onChange={(e) => setChosen(e.target.value)}>
              {tenants.map((t) => (
                <MenuItem key={t.id} value={t.id}>
                  {t.name}
                </MenuItem>
              ))}
            </TextField>
          )}
          {tenant ? <InTenant key={tenant.id} person={person} tenant={tenant} /> : <Typography variant="body2">They are in no tenant.</Typography>}
        </Stack>
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose}>Done</Button>
      </DialogActions>
    </Dialog>
  )
}

export default PersonAccess
