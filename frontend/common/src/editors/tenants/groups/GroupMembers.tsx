import { useState } from 'react'
import { Autocomplete, Button, IconButton, List, ListItem, ListItemIcon, ListItemText, MenuItem, Stack, TextField, Tooltip, Typography } from '@mui/material'
import PersonRemoveIcon from '@mui/icons-material/PersonRemove'
import SmartToyOutlined from '@mui/icons-material/SmartToyOutlined'
import { granteeRequest, type Person } from '../../../components/share/grants.ts'
import { useQuery } from '../../../live/useQuery.ts'
import { Groups, type Group, type GroupMember } from '../../../services/Groups.ts'
import ListSearchBox from '../../../search/ListSearchBox.tsx'
import { useListSearch } from '../../../search/useListSearch.ts'

const idOf = (m: GroupMember) => (m.agentId !== '0' ? `agent:${m.agentId}` : m.userId)

// Who is in a group, each with their one role there
function GroupMembers({ tenantId, group, people, onPerson, run }: { tenantId: string; group: Group; people: Person[]; onPerson: (p: Person) => void; run: (op: () => Promise<unknown>) => Promise<void> }) {
  const members = useQuery<{ members: GroupMember[] }>('groups.members', { tenant: tenantId, group: group.id }).data?.members
  const [adding, setAdding] = useState<Person[]>([])
  const [picked, setPicked] = useState('')
  const as = group.roles.find((r) => r.id === picked) ?? group.roles.find((r) => /member/i.test(r.name)) ?? group.roles[0]
  const nameOf = (m: GroupMember) => people.find((p) => p.id === idOf(m))?.name ?? m.name ?? (m.agentId !== '0' ? `Agent ${m.agentId}` : `User ${m.userId}`)
  const set = (id: string, roleId?: string) => Groups.setMembers(tenantId, group.id, [{ ...granteeRequest(id), roleId }])
  const sorted = [...(members ?? [])].sort((a, b) => nameOf(a).localeCompare(nameOf(b)))
  const { shown, needed, box } = useListSearch(sorted, (m) => ({ id: idOf(m), title: nameOf(m), text: group.roles.find((r) => r.id === m.roleId)?.name }))
  const others = people.filter((p) => !p.guest && !members?.some((m) => idOf(m) === p.id))

  return (
    <Stack spacing={1}>
      <Stack direction="row" spacing={1} sx={{ alignItems: 'flex-start' }}>
        <Autocomplete
          multiple
          size="small"
          options={others}
          value={adding}
          onChange={(_, v) => setAdding(v)}
          getOptionLabel={(p) => p.name}
          isOptionEqualToValue={(a, b) => a.id === b.id}
          noOptionsText="Everyone is in the group"
          renderInput={(params) => <TextField {...params} label="Add people or agents" />}
          sx={{ flex: 1, minWidth: 220 }}
        />
        <TextField select size="small" label="As" value={as?.id ?? ''} onChange={(e) => setPicked(e.target.value)} sx={{ width: 150 }}>
          {group.roles.map((r) => (
            <MenuItem key={r.id} value={r.id}>
              {r.name}
            </MenuItem>
          ))}
        </TextField>
        <Button
          variant="contained"
          disabled={!adding.length || !as}
          onClick={() =>
            void run(async () => {
              await Groups.setMembers(tenantId, group.id, adding.map((p) => ({ ...granteeRequest(p.id), roleId: as.id })))
              setAdding([])
              setPicked('') // a Manager once is not a Manager for whoever comes next
            })
          }
        >
          Add
        </Button>
      </Stack>
      {needed && <ListSearchBox {...box} label="Search members" />}
      <List dense disablePadding aria-label={`Members of ${group.name}`}>
        {shown.map((m) => {
          const name = nameOf(m)
          return (
            <ListItem key={idOf(m)} divider disableGutters sx={{ gap: 1 }}>
              {m.agentId !== '0' && (
                <ListItemIcon sx={{ minWidth: 32 }} aria-label="Agent">
                  <SmartToyOutlined fontSize="small" />
                </ListItemIcon>
              )}
              <ListItemText primary={name} />
              <Button size="small" aria-label={`Access of ${name}`} onClick={() => onPerson({ id: idOf(m), name, agent: m.agentId !== '0' })}>
                Access
              </Button>
              <TextField
                select
                size="small"
                value={m.roleId}
                onChange={(e) => void run(() => set(idOf(m), e.target.value))}
                slotProps={{ select: { inputProps: { 'aria-label': `Role of ${name}` } } }}
                sx={{ width: 150 }}
              >
                {group.roles.map((r) => (
                  <MenuItem key={r.id} value={r.id}>
                    {r.name}
                  </MenuItem>
                ))}
              </TextField>
              <Tooltip title="Take out of the group">
                <IconButton size="small" aria-label={`Take ${name} out of ${group.name}`} onClick={() => void run(() => set(idOf(m)))}>
                  <PersonRemoveIcon fontSize="small" />
                </IconButton>
              </Tooltip>
            </ListItem>
          )
        })}
      </List>
      {members?.length === 0 && (
        <Typography variant="body2" color="text.secondary">
          Nobody is in this group yet.
        </Typography>
      )}
    </Stack>
  )
}

export default GroupMembers
