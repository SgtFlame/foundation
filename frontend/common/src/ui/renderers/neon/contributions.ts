// The monitoring pages' renderers (forge 72c-1): thin luminous lines on the
// theme's own background
import { lazy } from 'react'
import { extensions } from '../../../workbench/extensions/index.ts'
import { renderers } from '../../points.ts'

extensions.contribute(renderers, { id: 'mui.panel', source: 'ui', component: lazy(() => import('./Panel.tsx')) })
extensions.contribute(renderers, { id: 'mui.gauge', source: 'ui', component: lazy(() => import('./Gauge.tsx')) })
extensions.contribute(renderers, { id: 'mui.busMap', source: 'ui', component: lazy(() => import('./BusMap.tsx')) })
extensions.contribute(renderers, { id: 'chart.states', source: 'ui', component: lazy(() => import('./States.tsx')) })
extensions.contribute(renderers, { id: 'chart.timeSeries', source: 'ui', component: lazy(() => import('./TimeSeries.tsx')) })
extensions.contribute(renderers, { id: 'figures.question', source: 'ui', component: lazy(() => import('./Question.tsx')) })
