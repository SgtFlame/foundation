// The workbench's editor registry, for a component outside an editor (a
// person's card opened from the account menu or a presence avatar) that
// opens one. Set by the workbench once it is made.

import type { EditorRegistry } from '../pages/workbench/EditorRegistry.ts'

let current: EditorRegistry | undefined

export function setCurrentRegistry(r: EditorRegistry) {
  current = r
}

export function currentRegistry(): EditorRegistry | undefined {
  return current
}
