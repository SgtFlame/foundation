import { lazy } from 'react'
import { extensions } from '../../workbench/extensions/index.ts'
import { editors, subjectOpeners } from '../../workbench/points.ts'
import { openMarkdownAt } from './openMarkdown.ts'

extensions.contribute(editors, {
  id: 'markdown',
  source: 'kb',
  name: 'Markdown',
  component: lazy(() => import('./MarkdownEditor.tsx')),
})

// workbench:volumeFile/<path>?line=<n>: a Volume's file by its path from the
// knowledge base root (forge 170j-8: an app's Documentation link)
extensions.contribute(subjectOpeners, {
  id: 'volumeFile',
  source: 'kb',
  open: (registry, path, at) => {
    const line = Number(at.line)
    return openMarkdownAt(registry, path, line > 0 ? [line, line] : undefined)
  },
})
