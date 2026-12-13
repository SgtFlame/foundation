import LibraryBooksIcon from '@mui/icons-material/LibraryBooks'
import { lazy } from 'react'
import { VolumesObject } from './VolumesObject.ts'
import { extensions } from '../../workbench/extensions/index.ts'
import { commands, editors } from '../../workbench/points.ts'

extensions.contribute(editors, {
  id: 'volumes',
  source: 'kb',
  name: 'Volumes',
  component: lazy(() => import('./VolumesEditor.tsx')),
})

extensions.contribute(commands, {
  id: 'open-volumes',
  source: 'kb',
  order: 400,
  title: 'Volumes',
  icon: LibraryBooksIcon,
  section: 'Knowledge',
  // Every tenant has its own Volumes (forge 68s-1)
  run: ({ registry }) => registry.edit(new VolumesObject('volumes')),
})
