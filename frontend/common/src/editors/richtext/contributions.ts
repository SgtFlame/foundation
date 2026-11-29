import { lazy } from 'react'
import { extensions } from '../../workbench/extensions/index.ts'
import { editors } from '../../workbench/points.ts'
import { chatCommands } from '../chat/points.ts'
import { aiMessage, fantasyMode } from './aiActions.ts'

extensions.contribute(editors, {
  id: 'richtext',
  source: 'kb',
  name: 'Document',
  component: lazy(() => import('./RichTextEditor.tsx')),
})

// /continuity: checks the open chapter against its story bible in the 🐉
// Fantasy writer (forge 35f-3), as the Check continuity action does
extensions.contribute(chatCommands, {
  id: 'continuity',
  source: 'docs',
  order: 400,
  description: 'Check the open chapter against its story bible, as comments on what contradicts it',
  run: (_arg, ctx) => ctx.send(aiMessage({ action: 'continuity', text: '' }), fantasyMode),
})
