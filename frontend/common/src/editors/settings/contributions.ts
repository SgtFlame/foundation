import { lazy } from 'react'
import { extensions } from '../../workbench/extensions/index.ts'
import { editors } from '../../workbench/points.ts'

// Opened by the pencils of the Settings tab
extensions.contribute(editors, {
  id: 'settings',
  source: 'settings',
  name: 'Settings',
  restorable: true,
  component: lazy(() => import('./SettingsEditor.tsx')),
})
