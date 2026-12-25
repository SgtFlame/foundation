import { useState } from 'react'
import { Alert, Button, CircularProgress, Dialog, DialogActions, DialogContent, DialogTitle, IconButton, List, ListItemButton, ListItemText, Stack, Tab, Tabs, Tooltip, Typography } from '@mui/material'
import ArrowBackIcon from '@mui/icons-material/ArrowBack'
import DeleteIcon from '@mui/icons-material/Delete'
import EditIcon from '@mui/icons-material/Edit'
import GroupAddIcon from '@mui/icons-material/GroupAdd'
import type { Person } from '../../../components/share/grants.ts'
import { useQuery } from '../../../live/useQuery.ts'
import { Groups, type Group } from '../../../services/Groups.ts'
import type { TenantSummary } from '../../../services/Tenants.ts'
import type { EditorRegistry } from '../../../pages/workbench/EditorRegistry.ts'
import { permissions } from '../../../session/permissions.ts'
import GroupAccessGrid from './GroupAccessGrid.tsx'
import GroupDialog from './GroupDialog.tsx'
import GroupMembers from './GroupMembers.tsx'
import PersonAccess from './PersonAccess.tsx'
import { useApps } from './useApps.ts'
import { usePeople } from './usePeople.ts'
import ListSearchBox from '../../../search/ListSearchBox.tsx'
import { useListSearch } from '../../../search/useListSearch.ts'

function summary(g: Group, join: string | undefined): string {
  const n = g.roles.reduce((sum, r) => sum + r.people, 0)
  const apps = new Set(g.access.map((a) => a.app).filter(Boolean)).size
  return [g.description, `${n} ${n === 1 ? 'member' : 'members'}`, `${apps} ${apps === 1 ? 'application' : 'applications'}`, join && `new members join as ${join}`].filter(Boolean).join(' · ')
}

// A tenant's groups (forge 88d): the list, then one group with who is in
// it and what each of its roles gives. Live, as every list of the tenant.
// registry is given for the tenant signed in to, whose spaces open.
function GroupsTab({ tenant, registry }: { tenant: TenantSummary; registry?: EditorRegistry }) {
  const { data, error, loading } = useQuery<{ groups: Group[] }>('groups.list', { tenant: tenant.id })
  const people = usePeople(tenant.id, data)
  const apps = useApps(tenant.id)
  const [open, setOpen] = useState<string>()
  const [tab, setTab] = useState<'members' | 'access'>('members')
  const [editing, setEditing] = useState<'new' | Group>()
  const [deleting, setDeleting] = useState(false)
  const [person, setPerson] = useState<Person>()
  const [failed, setFailed] = useState<string>()
  const { shown, needed, box } = useListSearch(data?.groups ?? [], (g) => ({ id: g.id, title: g.name, text: `${g.description ?? ''} ${g.roles.map((r) => r.name).join(' ')}` }))
  const group = data?.groups.find((g) => g.id === open)

  const run = async (op: () => Promise<unknown>) => {
    setFailed(undefined)
    try {
      await op()
      void permissions.load() // your own access may have changed
    } catch (err) {
      setFailed((err as Error).message)
    }
  }

  return (
    <Stack spacing={1} sx={{ minWidth: 0 }}>
      {(failed || error) && (
        <Alert severity="error" onClose={failed ? () => setFailed(undefined) : undefined}>
          {failed ?? error?.message}
        </Alert>
      )}
      {loading && <CircularProgress size={24} aria-label="Loading" />}
      {data && !group && (
        <>
          <Stack direction="row" spacing={1} sx={{ alignItems: 'center' }}>
            <Typography variant="body2" color="text.secondary" sx={{ flex: 1 }}>
              A group gives the people in it their applications and roles.
            </Typography>
            <Button size="small" variant="contained" startIcon={<GroupAddIcon />} onClick={() => setEditing('new')}>
              New group
            </Button>
          </Stack>
          {needed && <ListSearchBox {...box} label="Search groups" />}
          <List dense disablePadding aria-label={`Groups of ${tenant.name}`}>
            {shown.map((g) => (
              <ListItemButton key={g.id} divider onClick={() => setOpen(g.id)}>
                <ListItemText primary={g.name} secondary={summary(g, g.roles.find((r) => r.id === g.joinRoleId)?.name)} />
              </ListItemButton>
            ))}
          </List>
          {data.groups.length === 0 && (
            <Typography variant="body2" color="text.secondary">
              There are no groups yet.
            </Typography>
          )}
        </>
      )}
      {group && (
        <>
          <Stack direction="row" spacing={1} sx={{ alignItems: 'center' }}>
            <Tooltip title="All groups">
              <IconButton size="small" aria-label="All groups" onClick={() => setOpen(undefined)}>
                <ArrowBackIcon fontSize="small" />
              </IconButton>
            </Tooltip>
            <Stack sx={{ flex: 1, minWidth: 0 }}>
              <Typography variant="subtitle1" component="h3">
                {group.name}
              </Typography>
              <Typography variant="body2" color="text.secondary">
                {summary(group, group.roles.find((r) => r.id === group.joinRoleId)?.name)}
              </Typography>
            </Stack>
            <Tooltip title="Name, roles and new members">
              <IconButton size="small" aria-label={`Edit ${group.name}`} onClick={() => setEditing(group)}>
                <EditIcon fontSize="small" />
              </IconButton>
            </Tooltip>
            <Tooltip title="Delete the group">
              <IconButton size="small" aria-label={`Delete ${group.name}`} onClick={() => setDeleting(true)}>
                <DeleteIcon fontSize="small" />
              </IconButton>
            </Tooltip>
          </Stack>
          <Tabs value={tab} onChange={(_, v: typeof tab) => setTab(v)} aria-label={group.name}>
            <Tab value="members" label="People" />
            <Tab value="access" label="Access" />
          </Tabs>
          {tab === 'members' ? (
            <GroupMembers key={group.id} tenantId={tenant.id} group={group} people={people} onPerson={setPerson} run={run} />
          ) : (
            <GroupAccessGrid key={group.id} tenantId={tenant.id} group={group} apps={apps} registry={registry} run={run} />
          )}
        </>
      )}
      {editing && (
        <GroupDialog
          tenantId={tenant.id}
          group={editing === 'new' ? undefined : editing}
          groups={data?.groups}
          onClose={() => setEditing(undefined)}
          onSaved={(g) => {
            if (editing === 'new') {
              setOpen(g.id)
              setTab('access')
            }
            setEditing(undefined)
          }}
        />
      )}
      {person && <PersonAccess person={person} tenants={[tenant]} onClose={() => setPerson(undefined)} />}
      <Dialog open={deleting && !!group} onClose={() => setDeleting(false)}>
        <DialogTitle>Delete {group?.name}?</DialogTitle>
        <DialogContent>
          <Typography variant="body2">The people in it lose what it gave them, unless another group or a role of their own gives it too.</Typography>
        </DialogContent>
        <DialogActions>
          <Button onClick={() => setDeleting(false)}>Cancel</Button>
          <Button
            color="error"
            variant="contained"
            onClick={() => {
              setDeleting(false)
              if (group) void run(() => Groups.delete(tenant.id, group.id))
            }}
          >
            Delete
          </Button>
        </DialogActions>
      </Dialog>
    </Stack>
  )
}

export default GroupsTab
