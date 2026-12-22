// An element's size, and whether it can be seen: what is off the screen or
// in a hidden tab is not drawn (forge 72c-1).

import { useCallback, useEffect, useRef, useState } from 'react'

export interface Size {
  w: number
  h: number
}

export function useBox<T extends HTMLElement>(): { ref: (el: T | null) => void; el: React.RefObject<T | null>; size: Size; seen: boolean } {
  const el = useRef<T | null>(null)
  const stop = useRef<() => void>(undefined)
  const [size, setSize] = useState<Size>({ w: 0, h: 0 })
  const [onScreen, setOnScreen] = useState(false)
  const [shown, setShown] = useState(() => typeof document === 'undefined' || !document.hidden)
  const ref = useCallback((next: T | null) => {
    stop.current?.()
    stop.current = undefined
    el.current = next
    if (!next) return
    const resize = new ResizeObserver(() => {
      const w = Math.round(next.clientWidth)
      const h = Math.round(next.clientHeight)
      setSize((s) => (s.w === w && s.h === h ? s : { w, h }))
    })
    const see = new IntersectionObserver((all) => setOnScreen(all[all.length - 1].isIntersecting), { rootMargin: '100px' })
    resize.observe(next)
    see.observe(next)
    stop.current = () => {
      resize.disconnect()
      see.disconnect()
    }
  }, [])
  useEffect(() => {
    const change = () => setShown(!document.hidden)
    document.addEventListener('visibilitychange', change)
    return () => document.removeEventListener('visibilitychange', change)
  }, [])
  return { ref, el, size, seen: onScreen && shown && size.w > 0 }
}

// Whether the person asked for less movement
export function useStill(): boolean {
  const [still, setStill] = useState(() => typeof window !== 'undefined' && !!window.matchMedia?.('(prefers-reduced-motion: reduce)').matches)
  useEffect(() => {
    const q = window.matchMedia?.('(prefers-reduced-motion: reduce)')
    if (!q) return
    const change = () => setStill(q.matches)
    q.addEventListener('change', change)
    return () => q.removeEventListener('change', change)
  }, [])
  return still
}
