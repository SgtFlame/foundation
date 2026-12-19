// Reading a guide from the server once, to play it (forge 170k-3): its
// last published version, or its draft for its authors' Preview.

import { live } from '../../live/LiveConnection.ts'
import type { GuideContent } from './machine.ts'

export interface GuideRef {
  id: string
  global?: boolean
  draft?: boolean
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
    stop = live.subscribe(
      'guide.describe',
      { id: ref.id, global: !!ref.global, published: !ref.draft },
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
    )
    if (done) stop()
  })
}
