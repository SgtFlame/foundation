// The form factor a UI session's renderers draw for (forge 87a-1): the
// session's, which is the window's unless the session was opened for
// another (the Applications editor's phone preview). Renderers draw
// compactly on a phone (forge 87a-2) with useCompact.

import { createContext, useContext } from 'react'
import type { FormFactor } from './formFactorRule.ts'

export const FormFactorContext = createContext<FormFactor>('desktop')

// useSessionFormFactor is the form factor the tree is drawn for.
export function useSessionFormFactor(): FormFactor {
  return useContext(FormFactorContext)
}

// useCompact is whether the tree is drawn for a phone.
export function useCompact(): boolean {
  return useContext(FormFactorContext) === 'phone'
}

// The least a finger can hit on a phone (forge 87a-2)
export const TOUCH = 44
