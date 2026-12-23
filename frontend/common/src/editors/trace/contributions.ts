import { lazy } from 'react'
import { TraceObject } from './TraceObject.ts'
import { extensions } from '../../workbench/extensions/index.ts'
import { editors, subjectOpeners } from '../../workbench/points.ts'

extensions.contribute(editors, {
  id: 'trace',
  source: 'trace',
  name: 'Request',
  component: lazy(() => import('./TraceEditor.tsx')),
})

// workbench:trace/<trace>?at=<Unix seconds>: a request step by step
extensions.contribute(subjectOpeners, {
  id: 'trace',
  source: 'trace',
  open: (registry, id, at) => registry.edit(new TraceObject(id, Number(at.at) || undefined)),
})
