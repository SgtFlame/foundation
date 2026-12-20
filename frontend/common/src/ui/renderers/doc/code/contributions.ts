import { lazy } from 'react'
import { extensions } from '../../../../workbench/extensions/index.ts'
import { renderers } from '../../../points.ts'

// doc.code (forge 23e-4b): Monaco over a record's text field
extensions.contribute(renderers, { id: 'doc.code', source: 'ui', component: lazy(() => import('./DocCode.tsx')) })
