// The flex-layouts anchors may name (forge 170k-1): the workbench's is
// main; a nested layout (an editor's, an app's layout.flex) registers its
// model under its own id while it is shown. Anchors read the model, never
// the DOM's look, so they survive restyling.

import type { Model } from 'flexlayout-react'
import { MAIN_LAYOUT } from './anchors.ts'

const layouts = new Map<string, () => Model | undefined>()

// registerLayout makes a layout reachable as layout:<id>/…; the function
// returned removes it (only if it is still the one registered).
export function registerLayout(id: string, model: () => Model | undefined): () => void {
  layouts.set(id, model)
  return () => {
    if (layouts.get(id) === model) layouts.delete(id)
  }
}

export function layoutModel(id: string = MAIN_LAYOUT): Model | undefined {
  return layouts.get(id)?.()
}

export function layoutIds(): string[] {
  return [...layouts.keys()]
}
