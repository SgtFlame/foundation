// mui.busDiagram's and mui.collapse's renderers (forge 23e-5b), in their own
// contributions so the shared renderer list is left alone
import { lazy } from 'react'
import { extensions } from '../../../../workbench/extensions/index.ts'
import { renderers } from '../../../points.ts'

extensions.contribute(renderers, { id: 'mui.busDiagram', source: 'ui', component: lazy(() => import('./BusDiagram.tsx')) })
extensions.contribute(renderers, { id: 'mui.collapse', source: 'ui', component: lazy(() => import('./Collapse.tsx')) })
