import ManageSearchIcon from '@mui/icons-material/ManageSearch'
import { lazy } from 'react'
import { LogsObject, logsOn } from './LogsObject.ts'
import { defaultRange } from './view.ts'
import { extensions } from '../../workbench/extensions/index.ts'
import { commands, editors, subjectOpeners } from '../../workbench/points.ts'
import { canIn } from '../../session/permissions.ts'

extensions.contribute(editors, {
  id: 'logs',
  source: 'logs',
  name: 'Log Explorer',
  component: lazy(() => import('./LogsEditor.tsx')),
})

extensions.contribute(commands, {
  id: 'open-logs',
  source: 'logs',
  order: 500,
  title: 'Log Explorer',
  icon: ManageSearchIcon,
  section: 'Administration',
  when: (ctx) => canIn(ctx, 'logs.read'),
  run: ({ registry }) => registry.edit(new LogsObject('explorer')),
})

// workbench:logs/explorer?query=<LogsQL>&from=<Unix seconds>&to=<…>: the
// stored records of a query, over a stretch of time or the last hour. A
// monitoring chart's Show logs (forge 72c-1).
extensions.contribute(subjectOpeners, {
  id: 'logs',
  source: 'logs',
  open: (registry, _id, at) => {
    const [from, to] = [Number(at.from), Number(at.to)]
    const range = from > 0 && to > from ? { start: new Date(from * 1000).toISOString(), end: new Date(to * 1000).toISOString() } : defaultRange
    registry.edit(at.query ? logsOn({ query: at.query, range }) : new LogsObject('explorer'))
  },
})
