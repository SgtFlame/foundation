// Guides in the browser (forge 170k): anchors, and a step's until
// (170k-2); the player (170k-3) later. window.axiomGuides gives walks
// and the Lesson editor's Pick the same functions.

export { formatAnchor, parseAnchor, uiAnchor, zoneRect, type Anchor } from './anchors.ts'
export { layoutIds, layoutModel, registerLayout } from './layouts.ts'
export { holds, mark, type Until } from './until.ts'
export { findTab, findTabset, list, resolve, reveal, REVEAL, type Rect, type Resolved } from './resolve.ts'

import { list, resolve, reveal } from './resolve.ts'
import { holds, mark } from './until.ts'

export const guides = { resolve, reveal, list, holds, mark }

declare global {
  interface Window {
    axiomGuides?: typeof guides
  }
}

if (typeof window !== 'undefined') window.axiomGuides = guides
