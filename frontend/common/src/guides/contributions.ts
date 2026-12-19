// Guides in the workbench (forge 170k-3): a workbench:guide/<id> link plays
// a guide (?global=1 for Axiom's own, ?draft=1 for its draft, ?workspace=1
// in a lesson workspace of its own; ?lesson=<id> through a guided lesson
// naming it, forge 170k-7).

import { extensions } from '../workbench/extensions/index.ts'
import { subjectOpeners } from '../workbench/points.ts'
import { loadGuide } from './player/load.ts'
import { playGuide } from './player/run.ts'

extensions.contribute(subjectOpeners, {
  id: 'guide',
  source: 'guides',
  open: async (_registry, id, at) => {
    const ref = { id, global: at.global === '1', draft: at.draft === '1', lesson: at.lesson || undefined }
    const guide = await loadGuide(ref)
    await playGuide(guide, { id, source: ref, workspace: at.workspace === '1' })
  },
})
