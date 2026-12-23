import { useEffect } from 'react'
import { drawn } from './vitals.ts'

// Put beside lazy content inside its Suspense: it is mounted together with
// that content, which is when the tab being opened can be seen (forge 72e-2)
export default function Drawn({ id, app }: { id: string; app?: string }) {
  useEffect(() => drawn(id, app), [id, app])
  return null
}
