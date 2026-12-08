// The browser's form factor (forge 87a-1): phone, tablet or desktop, from
// the window's width and whether its pointer is coarse (a finger). A UI
// session sends it on ui.open and again (ui.client) when it changes, so
// server-driven pages and app manifests' phone sections can follow it;
// renderers read it with useFormFactor to draw compactly.

import { useSyncExternalStore } from 'react'
import { formFactorOf, type FormFactor } from './formFactorRule.ts'

export { formFactorOf, type FormFactor }

function measure(): FormFactor {
  if (typeof window === 'undefined') return 'desktop'
  const coarse = typeof window.matchMedia === 'function' && window.matchMedia('(pointer: coarse)').matches
  return formFactorOf(window.innerWidth, coarse)
}

let current: FormFactor = measure()
const listeners = new Set<() => void>()

if (typeof window !== 'undefined') {
  window.addEventListener('resize', () => {
    const next = measure()
    if (next === current) return
    current = next
    for (const l of listeners) l()
  })
}

// formFactor is the window's form factor now.
export function formFactor(): FormFactor {
  return current
}

// onFormFactor calls listener whenever the form factor changes.
export function onFormFactor(listener: () => void): () => void {
  listeners.add(listener)
  return () => {
    listeners.delete(listener)
  }
}

// useFormFactor is the window's form factor, rendering again when it
// changes.
export function useFormFactor(): FormFactor {
  return useSyncExternalStore(onFormFactor, formFactor, () => 'desktop' as FormFactor)
}
