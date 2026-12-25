import { createElement, useState } from 'react'
import { Alert, Autocomplete, IconButton, Link, MenuItem, Stack, Table, TableBody, TableCell, TableContainer, TableHead, TableRow, TextField, Tooltip, Typography } from '@mui/material'
import DeleteIcon from '@mui/icons-material/Delete'
import { Groups, type Group } from '../../../services/Groups.ts'
import { useQuery } from '../../../live/useQuery.ts'
import type { EditorRegistry } from '../../../pages/workbench/EditorRegistry.ts'
import { openWorkbenchLink } from '../../../workbench/links.ts'
import { iconComponent } from '../../../ui/renderers/mui/iconMap.ts'
import { suggest } from './suggest.ts'
import type { Apps } from './useApps.ts'
import ListSearchBox from '../../../search/ListSearchBox.tsx'
import { useListSearch } from '../../../search/useListSearch.ts'
import { ListIndex } from '../../../search/listIndex.ts'

interface SpaceAudience {
  id: string
  name: string
  who: string // the group's id, or one of its roles'
  role: string
}

const ranks = ['viewer', 'writer', 'moderator']

interface Addable {
  key: string
  label: string
  hint?: string
  apps: string[]
}

// Found by its name, or by the applications that use it
function matching(all: Addable[], typed: string): Addable[] {
  if (!typed.trim()) return all
  const index = new ListIndex(all.map((a) => ({ id: a.key, title: a.label, text: a.hint })))
  return index.search(typed).flatMap((key) => all.find((a) => a.key === key) ?? [])
}

// What each of a group's roles gives: a row per application, a column per
// role of the group. A cell is saved when it is chosen. The Messaging
// spaces that name the group follow, read only: a space is changed on its
// own Access page (forge 88e).
function GroupAccessGrid({ tenantId, group, apps, registry, run }: { tenantId: string; group: Group; apps: Apps; registry?: EditorRegistry; run: (op: () => Promise<unknown>) => Promise<void> }) {
  // Apps added with nothing suggested stay here until a cell is chosen
  const [added, setAdded] = useState<string[]>([])
  const audiences = useQuery<{ spaces: SpaceAudience[] }>('nexus.groupSpaces', { tenant: tenantId, who: [group.id, ...group.roles.map((r) => r.id)] }).data?.spaces ?? []
  const spaces = audiences.filter((s, i) => audiences.findIndex((x) => x.id === s.id) === i)
  // The higher of what the space gives the whole group and this role of it
  const inSpace = (space: string, roleId: string) =>
    ranks[Math.max(-1, ...audiences.filter((s) => s.id === space && (s.who === group.id || s.who === roleId)).map((s) => ranks.indexOf(s.role)))]
  const rows = ['', ...new Set([...group.access.map((a) => a.app).filter(Boolean), ...added])].sort((a, b) => (a && b ? apps.nameOf(a).localeCompare(apps.nameOf(b)) : a ? 1 : -1))
  const { shown, needed, box } = useListSearch(rows, (app) => ({ id: app || 'tenant', title: app ? apps.nameOf(app) : 'This tenant', keywords: app, text: apps.roles.get(app)?.usedBy.join(' ') }))
  const cell = (roleId: string, app: string) => group.access.find((a) => a.roleId === roleId && a.app === app)
  const offered = (app: string) => (apps.roles.get(app)?.choices ?? []).filter((c) => !c.everyone)

  const addable: Addable[] = [
    ...apps.bundles.map((b) => ({ key: `bundle:${b.name}`, label: b.name, hint: `Bundle: ${b.apps.map(apps.nameOf).join(', ')}`, apps: b.apps.filter((a) => !rows.includes(a)) })),
    ...[...apps.roles.values()]
      .filter((r) => r.app && !rows.includes(r.app) && r.choices.some((c) => !c.everyone))
      .map((r) => ({ key: r.app, label: r.name, hint: r.usedBy.length ? `Used by ${r.usedBy.join(', ')}` : undefined, apps: [r.app] })),
  ].filter((a) => a.apps.length > 0)

  const add = (picked: string[]) => {
    const cells = picked.flatMap((app) =>
      group.roles.flatMap((r) => {
        const c = suggest(r.name, offered(app))
        return c ? [{ roleId: r.id, app, appRole: c.appRole }] : []
      }),
    )
    setAdded((a) => [...a, ...picked])
    if (cells.length) void run(() => Groups.setAccess(tenantId, group.id, cells))
  }
  const set = (roleId: string, app: string, value: string) =>
    void run(() => Groups.setAccess(tenantId, group.id, [{ roleId, app, appRole: app ? value : '', tenantRoleId: !app && value ? value : undefined }]))

  return (
    <Stack spacing={1}>
      <Typography variant="body2" color="text.secondary">
        What each role in {group.name} can use. Access adds up: someone in several groups gets what each of them gives.
      </Typography>
      {needed && <ListSearchBox {...box} label="Search applications" sx={{ maxWidth: 420 }} />}
      <TableContainer>
        <Table size="small" aria-label={`Access of ${group.name}`}>
          <TableHead>
            <TableRow>
              <TableCell>Application</TableCell>
              {group.roles.map((r) => (
                <TableCell key={r.id} sx={{ minWidth: 150 }}>
                  {r.name}
                  <Typography variant="caption" color="text.secondary" sx={{ ml: 0.5 }}>
                    ({r.people})
                  </Typography>
                </TableCell>
              ))}
              <TableCell sx={{ width: 40 }} />
            </TableRow>
          </TableHead>
          <TableBody>
            {shown.map((app) => {
              const info = apps.roles.get(app)
              const name = app ? apps.nameOf(app) : 'This tenant'
              const missing = !!app && apps.ready && !info
              return (
                <TableRow key={app || 'tenant'}>
                  <TableCell>
                    <Stack direction="row" spacing={1} sx={{ alignItems: 'center' }}>
                      {createElement(iconComponent(app ? info?.icon : 'groups'), { fontSize: 'small' })}
                      <Stack>
                        <span>{name}</span>
                        <Typography variant="caption" color="text.secondary">
                          {missing ? 'Not installed: gives nothing until it is' : app ? (info?.usedBy.length ? `Used by ${info.usedBy.join(', ')}` : '') : "Everything in it, as one of the tenant's roles"}
                        </Typography>
                      </Stack>
                    </Stack>
                  </TableCell>
                  {group.roles.map((r) => {
                    const a = cell(r.id, app)
                    const value = a ? (app ? a.appRole : a.tenantRoleId) : ''
                    const choices = offered(app)
                    const known = !value || choices.some((c) => (app ? c.appRole : c.tenantRoleId) === value)
                    return (
                      <TableCell key={r.id}>
                        <TextField
                          select
                          fullWidth
                          size="small"
                          variant="standard"
                          value={value}
                          onChange={(e) => set(r.id, app, e.target.value)}
                          slotProps={{ select: { displayEmpty: true, inputProps: { 'aria-label': `${name} for ${r.name}` } } }}
                        >
                          <MenuItem value="">
                            <em>None</em>
                          </MenuItem>
                          {!known && <MenuItem value={value}>{apps.roleName(app, a?.appRole ?? '', a?.tenantRoleId ?? '') ?? value}</MenuItem>}
                          {choices.map((c) => (
                            <MenuItem key={app ? c.appRole : c.tenantRoleId} value={app ? c.appRole : c.tenantRoleId} title={c.description}>
                              {c.name}
                            </MenuItem>
                          ))}
                        </TextField>
                      </TableCell>
                    )
                  })}
                  <TableCell padding="none">
                    {app && (
                      <Tooltip title="Take this application away from the group">
                        <IconButton
                          size="small"
                          aria-label={`Remove ${name} from ${group.name}`}
                          onClick={() => {
                            setAdded((all) => all.filter((x) => x !== app))
                            const cells = group.access.filter((a) => a.app === app).map((a) => ({ roleId: a.roleId, app, appRole: '' }))
                            if (cells.length) void run(() => Groups.setAccess(tenantId, group.id, cells))
                          }}
                        >
                          <DeleteIcon fontSize="small" />
                        </IconButton>
                      </Tooltip>
                    )}
                  </TableCell>
                </TableRow>
              )
            })}
            {spaces.map((s) => (
              <TableRow key={s.id}>
                <TableCell>
                  <Stack direction="row" spacing={1} sx={{ alignItems: 'center' }}>
                    {createElement(iconComponent('forum'), { fontSize: 'small' })}
                    <Stack sx={{ alignItems: 'flex-start' }}>
                      {registry ? (
                        <Link component="button" variant="body2" underline="hover" onClick={() => void openWorkbenchLink(registry, `workbench:nexusSpace/${s.id}`)}>
                          {s.name}
                        </Link>
                      ) : (
                        <span>{s.name}</span>
                      )}
                      <Typography variant="caption" color="text.secondary">
                        Messaging space: its owner changes this on its Access page
                      </Typography>
                    </Stack>
                  </Stack>
                </TableCell>
                {group.roles.map((r) => {
                  const role = inSpace(s.id, r.id)
                  return <TableCell key={r.id}>{role ? role[0].toUpperCase() + role.slice(1) : 'None'}</TableCell>
                })}
                <TableCell />
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </TableContainer>
      <Autocomplete
        key={rows.join()}
        size="small"
        options={addable}
        getOptionLabel={(a) => a.label}
        filterOptions={(all, { inputValue }) => matching(all, inputValue)}
        isOptionEqualToValue={(a, b) => a.key === b.key}
        renderOption={({ key: _, ...props }, a) => (
          <li key={a.key} {...props}>
            <Stack>
              <span>{a.label}</span>
              {a.hint && (
                <Typography variant="caption" color="text.secondary">
                  {a.hint}
                </Typography>
              )}
            </Stack>
          </li>
        )}
        value={null}
        onChange={(_, a) => a && add(a.apps)}
        noOptionsText="No other installed application has roles to give"
        renderInput={(params) => <TextField {...params} label="Add an application" />}
        sx={{ maxWidth: 400 }}
      />
      {apps.ready && !apps.roles.size && <Alert severity="info">No roles can be given here yet.</Alert>}
    </Stack>
  )
}

export default GroupAccessGrid
