import { useSyncExternalStore } from 'react'
import type { EditorRegistry } from '../../pages/workbench/EditorRegistry.ts'
import { UsersObject } from './UsersObject.ts'

// Who to invite, asked for from elsewhere in Axiom, such as an app's list of
// people waiting (forge 88h)
export interface InviteAsk {
  email: string
  name: string
  preset?: string // the kind of tenant to start from, when there is one of that id
  onInvited?: () => void | Promise<void> // the invitation was made
}

let ask: InviteAsk | undefined
const listeners = new Set<() => void>()

function set(next: InviteAsk | undefined) {
  ask = next
  for (const l of listeners) l()
}

/**
 * Opens Users with its Invite someone dialog filled in. Nothing is made or
 * sent until the person presses Invite there, and only who may invite people
 * can.
 */
export function askToInvite(registry: Pick<EditorRegistry, 'edit'>, who: InviteAsk) {
  set(who)
  registry.edit(new UsersObject())
}

// The Users editor's: what was asked, until it is answered or put away
export const inviteAsk = {
  use: () =>
    useSyncExternalStore(
      (l) => {
        listeners.add(l)
        return () => listeners.delete(l)
      },
      () => ask,
    ),
  done: () => set(undefined),
}
