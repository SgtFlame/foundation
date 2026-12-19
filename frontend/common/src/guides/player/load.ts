// Reading a guide from the server once, to play it (forge 170k-3): its
// last published version, or its draft for its authors' Preview.

import { live } from '../../live/LiveConnection.ts'
import type { GuideContent } from './machine.ts'

export interface GuideRef {
  id: string
  global?: boolean
  draft?: boolean
  // lesson: a guided lesson naming the guide (forge 170k-7); its readers,
  // guests too, read the published guide through it, in tenant (the
  // lesson's, a guest's frames name it)
  lesson?: string
  tenant?: string
}

export function loadGuide(ref: GuideRef): Promise<GuideContent> {
  return new Promise((resolve, reject) => {
    let stop: (() => void) | undefined
    let done = false
    const finish = (fn: () => void) => {
      if (done) return
      done = true
      fn()
      queueMicrotask(() => stop?.())
    }
    const query = ref.lesson ? 'guide.lesson' : 'guide.describe'
    const params = ref.lesson ? { lesson: ref.lesson } : { id: ref.id, global: !!ref.global, published: !ref.draft }
    stop = live.subscribe(
      query,
      params,
      {
        onSnapshot: (data) =>
          finish(() => {
            const g = data as GuideContent | null
            if (!g || !Array.isArray(g.steps)) reject(new Error(ref.draft ? `there is no guide ${ref.id}` : `guide ${ref.id} has no published version`))
            else resolve(g)
          }),
        onChange: () => undefined,
        onError: (err) => finish(() => reject(err)),
      },
      ref.lesson ? ref.tenant : undefined,
    )
    if (done) stop()
  })
}
