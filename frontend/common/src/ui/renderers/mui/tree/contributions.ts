// mui.tree's renderer (forge 35a-4), in its own contributions so the
// shared renderer list is left alone
import { lazy } from 'react'
import { extensions } from '../../../../workbench/extensions/index.ts'
import { renderers } from '../../../points.ts'

extensions.contribute(renderers, { id: 'mui.tree', source: 'ui', component: lazy(() => import('./Tree.tsx')) })
