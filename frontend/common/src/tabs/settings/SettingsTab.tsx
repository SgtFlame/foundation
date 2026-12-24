// The Settings border tab (documentation/Configuration.md): a search
// box and scope selector, a category tree from every section's category, and
// the forms of the selected category's sections.

import { useState } from 'react'
import {
  Box,
  Button,
  InputAdornment,
  List,
  ListItemButton,
  ListItemText,
  Stack,
  TextField,
  ToggleButton,
  ToggleButtonGroup,
  Tooltip,
  Typography,
} from '@mui/material'
import SearchIcon from '@mui/icons-material/Search'
import type { Scope } from '../../services/Config.ts'
import { useChangeable } from '../../settings/access.ts'
import { configuration, type ConfigurationContribution } from '../../settings/points.ts'
import { leaves, type Schema } from '../../settings/schema.ts'
import { currentRegistry } from '../../workbench/currentRegistry.ts'
import { useContributions } from '../../workbench/extensions/index.ts'
import SectionPanel from './SectionPanel.tsx'

interface Category {
  name: string
  path: string // the category path joined with '/'
  depth: number
}

// Every category path and its ancestors, depth first in first-seen order
function categories(sections: readonly ConfigurationContribution[]): Category[] {
  const seen = new Map<string, Category>()
  for (const s of sections) {
    s.category.forEach((name, i) => {
      const path = s.category.slice(0, i + 1).join('/')
      if (!seen.has(path)) seen.set(path, { name, path, depth: i })
    })
  }
  const all = [...seen.values()]
  const ordered: Category[] = []
  const visit = (parent: string, depth: number) => {
    for (const c of all.filter((c) => c.depth === depth && (depth === 0 || c.path.startsWith(parent + '/')))) {
      ordered.push(c)
      visit(c.path, depth + 1)
    }
  }
  visit('', 0)
  return ordered
}

// Whether a section, as much of it as is shown, has the words searched for
function matches(section: ConfigurationContribution, shown: Schema, query: string): boolean {
  const q = query.toLowerCase()
  const texts = [section.id, section.title, section.description ?? '']
  for (const leaf of leaves(shown)) {
    texts.push(leaf.path, leaf.schema.title ?? '', leaf.schema.description ?? '')
  }
  return texts.some((t) => t.toLowerCase().includes(q))
}

const scopes: { value: Scope; label: string; help: string }[] = [
  { value: 'app', label: 'App', help: 'Everyone, in every tenant' },
  { value: 'tenant', label: 'Tenant', help: 'Everyone in this tenant' },
  { value: 'user', label: 'User', help: 'Only you' },
]

function SettingsTab() {
  const all = useContributions(configuration)
  const { loaded, schemaOf } = useChangeable()
  const [selected, setSelected] = useState<string>()
  const [query, setQuery] = useState('')
  const [chosen, setScope] = useState<Scope>()
  // Only what the user may change, at the scopes where there is any: the
  // others would be forms nobody here can save
  const at = (s: Scope) => all.flatMap((section) => {
    const shown = schemaOf(section, s)
    return shown ? [{ section, shown }] : []
  })
  const offered = scopes.map((o) => ({ ...o, sections: at(o.value) })).filter((o) => o.sections.length > 0)
  // Start at the app scope for its administrators, else at your own
  const current = offered.find((o) => o.value === chosen) ?? offered.find((o) => o.value === 'app') ?? offered.find((o) => o.value === 'user') ?? offered[0]
  const scope: Scope = current?.value ?? 'user'
  const sections = current?.sections ?? []
  const tree = categories(sections.map((s) => s.section))

  const category = tree.find((c) => c.path === selected)?.path ?? tree[0]?.path
  const found = (list: typeof sections) => list.filter((s) => matches(s.section, s.shown, query))
  const shown = query
    ? found(sections)
    : sections.filter(({ section }) => {
        const path = section.category.join('/')
        return category !== undefined && (path === category || path.startsWith(category + '/'))
      })
  // A search that finds nothing here says where it does
  const elsewhere = query && shown.length === 0 ? offered.filter((o) => found(o.sections).length > 0) : []

  return (
    <Stack sx={{ height: '100%' }}>
      <Stack direction="row" spacing={1} sx={{ p: 1, borderBottom: 1, borderColor: 'divider', alignItems: 'center' }}>
        <TextField
          size="small"
          fullWidth
          placeholder="Search settings"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          slotProps={{ input: { startAdornment: <InputAdornment position="start"><SearchIcon fontSize="small" /></InputAdornment> } }}
        />
        {offered.length > 1 && (
          <ToggleButtonGroup size="small" exclusive value={scope} onChange={(_e, v: Scope | null) => v && setScope(v)} aria-label="Scope">
            {offered.map((o) => (
              <Tooltip key={o.value} title={o.help} describeChild>
                <ToggleButton value={o.value}>{o.label}</ToggleButton>
              </Tooltip>
            ))}
          </ToggleButtonGroup>
        )}
      </Stack>
      <Stack direction="row" sx={{ flex: 1, minHeight: 0 }}>
        <List dense sx={{ width: 150, flexShrink: 0, overflow: 'auto', borderRight: 1, borderColor: 'divider', py: 0 }}>
          {tree.map((c) => (
            <ListItemButton
              key={c.path}
              selected={!query && c.path === category}
              onClick={() => {
                setSelected(c.path)
                setQuery('')
              }}
              sx={{ pl: 1.5 + c.depth * 1.5 }}
            >
              <ListItemText primary={c.name} />
            </ListItemButton>
          ))}
        </List>
        <Box sx={{ flex: 1, overflow: 'auto', p: 1.5 }}>
          {loaded && all.length > 0 && offered.length === 0 && (
            <Typography variant="body2" sx={{ color: 'text.secondary' }}>
              There are no settings you may change.
            </Typography>
          )}
          {all.length === 0 && (
            <Typography variant="body2" sx={{ color: 'text.secondary' }}>
              No settings sections yet. Is the server running?
            </Typography>
          )}
          {query && shown.length === 0 && (
            <Typography variant="body2" sx={{ color: 'text.secondary' }}>
              No settings match “{query}”{offered.length > 1 && current ? ` at ${current.label}` : ''}.
            </Typography>
          )}
          {elsewhere.map((o) => (
            <Button key={o.value} size="small" onClick={() => setScope(o.value)}>
              Show it at {o.label}
            </Button>
          ))}
          {shown.map((s) => (
            <SectionPanel key={`${s.section.id}|${scope}`} section={s.section} shown={s.shown} scope={scope} open={(object) => currentRegistry()?.edit(object)} />
          ))}
        </Box>
      </Stack>
    </Stack>
  )
}

export default SettingsTab
