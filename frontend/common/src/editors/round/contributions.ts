import { lazy } from 'react'
import { RoundObject } from './RoundObject.ts'
import { extensions } from '../../workbench/extensions/index.ts'
import { editors, subjectOpeners } from '../../workbench/points.ts'

extensions.contribute(editors, {
  id: 'round',
  source: 'chat',
  name: 'Debug round',
  component: lazy(() => import('./RoundEditor.tsx')),
  restorable: true,
})

// workbench:round/<id>: what a chat round did
extensions.contribute(subjectOpeners, {
  id: 'round',
  source: 'chat',
  open: (registry, id) => registry.edit(new RoundObject(id)),
})
