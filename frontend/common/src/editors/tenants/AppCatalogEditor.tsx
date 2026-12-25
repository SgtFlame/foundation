import { createElement, useCallback, useEffect, useState } from 'react'
import { Alert, Autocomplete, Chip, CircularProgress, MenuItem, Stack, Table, TableBody, TableCell, TableHead, TableRow, TextField, Typography } from '@mui/material'
import { useQuery } from '../../live/useQuery.ts'
import { AppCatalog, bundlesFirst, type AppOffer, type Audience } from '../../services/AppCatalog.ts'
import { Tenants, type TenantSummary } from '../../services/Tenants.ts'
import { iconComponent } from '../../ui/renderers/mui/iconMap.ts'
import ListSearchBox from '../../search/ListSearchBox.tsx'
import { useListSearch } from '../../search/useListSearch.ts'

// Administration › Application catalog (forge 88b): which tenants each
// application is offered to. None by default; withdrawing an offer
// uninstalls nothing. Live, as every list of the catalog.
function AppCatalogEditor() {
  const { data, error, loading } = useQuery<{ apps: AppOffer[] }>('apps.offers')
  const [tenants, setTenants] = useState<TenantSummary[]>([])
  const [failed, setFailed] = useState<string>()
  // Selected with no tenant yet is kept here until one is chosen
  const [choosing, setChoosing] = useState<string[]>([])
  const fail = useCallback((err: unknown) => setFailed((err as Error).message), [])
  useEffect(() => {
    Tenants.list().then((r) => setTenants(r.tenants), fail)
  }, [fail])

  const offer = (app: string, audience: Audience, to: string[] = []) => {
    setFailed(undefined)
    AppCatalog.setOffer(app, audience, to).catch(fail)
  }
  const { shown: apps, box } = useListSearch([...(data?.apps ?? [])].sort(bundlesFirst), (a) => ({ id: a.app, title: a.name, keywords: a.app, text: a.description }))

  return (
    <Stack spacing={1} sx={{ height: '100%', boxSizing: 'border-box', minHeight: 0, p: 2, overflow: 'auto' }}>
      <Typography variant="body2" color="text.secondary">
        Tenants can install only the applications offered to them. Withdrawing an offer leaves the application where it is installed. Offering a bundle also offers the applications in it.
      </Typography>
      <ListSearchBox {...box} label="Search applications" sx={{ maxWidth: 420 }} />
      {(failed || error) && (
        <Alert severity="error" onClose={failed ? () => setFailed(undefined) : undefined}>
          {failed ?? error?.message}
        </Alert>
      )}
      {loading && <CircularProgress size={24} aria-label="Loading" />}
      <Table size="small" aria-label="Applications and who they are offered to">
        <TableHead>
          <TableRow>
            <TableCell>Application</TableCell>
            <TableCell sx={{ width: 200 }}>Offered to</TableCell>
            <TableCell sx={{ width: '40%' }}>Tenants</TableCell>
          </TableRow>
        </TableHead>
        <TableBody>
          {apps.map((a) => {
            const audience: Audience = choosing.includes(a.app) ? 'selected' : a.audience
            return (
              <TableRow key={a.app}>
                <TableCell>
                  <Stack direction="row" spacing={1} sx={{ alignItems: 'center' }}>
                    {createElement(iconComponent(a.icon), { fontSize: 'small' })}
                    <span title={a.description}>{a.name}</span>
                    {a.kind === 'bundle' && <Chip size="small" variant="outlined" label="Bundle" />}
                    {a.kind === 'demo' && <Chip size="small" variant="outlined" label="Demo" />}
                  </Stack>
                </TableCell>
                <TableCell>
                  <TextField
                    select
                    size="small"
                    fullWidth
                    value={audience}
                    slotProps={{ htmlInput: { 'aria-label': `Who ${a.name} is offered to` } }}
                    onChange={(e) => {
                      const next = e.target.value as Audience
                      setChoosing((c) => (next === 'selected' ? [...c, a.app] : c.filter((id) => id !== a.app)))
                      if (next !== 'selected') offer(a.app, next)
                    }}
                  >
                    <MenuItem value="none">No tenants</MenuItem>
                    <MenuItem value="all">All tenants</MenuItem>
                    <MenuItem value="selected">Selected tenants</MenuItem>
                  </TextField>
                </TableCell>
                <TableCell>
                  {audience === 'selected' && (
                    <Autocomplete
                      multiple
                      size="small"
                      options={tenants}
                      getOptionLabel={(t) => t.name}
                      isOptionEqualToValue={(x, y) => x.id === y.id}
                      value={tenants.filter((t) => a.tenants.includes(t.id))}
                      onChange={(_, to) => {
                        setChoosing((c) => c.filter((id) => id !== a.app))
                        offer(a.app, 'selected', to.map((t) => t.id))
                      }}
                      renderInput={(params) => <TextField {...params} label={`Tenants offered ${a.name}`} />}
                    />
                  )}
                </TableCell>
              </TableRow>
            )
          })}
        </TableBody>
      </Table>
    </Stack>
  )
}

export default AppCatalogEditor
