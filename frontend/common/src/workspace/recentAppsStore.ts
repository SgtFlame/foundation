// Remembers which apps are used in the workspace this tab shows (forge 89h,
// workspace.used), for the top of the menu's Apps section.

import { live } from '../live/index.ts'
import { log } from '../logging/Logger.ts'
import { workbenchContext } from '../workbench/context/WorkbenchContextStore.ts'
import { appLinkOf, readRecent } from './recentApps.ts'
import { workspaces } from './workspaceStore.ts'

const recentLog = log.In('workspace').Tags('recent')

// An entry of the Apps section was used; link is its favorite's link
export function recordUse(link: string) {
  const current = workspaces.get().current
  if (!current || readRecent(current.recent)[0] === link) return
  live.command('workspace.used', current.id, { link }).catch((err) => recentLog.fromError(err).With('link', link).warn('cannot remember the app was used'))
}

// Records an app each time one of its tabs comes to the front, however it
// was opened. A tab still in front when the workspace changes is not a new
// use of it.
export function followUsedApps(): () => void {
  let last: string | undefined
  const look = () => {
    if (!workspaces.get().current) return // a deep link's tab waits for it
    const { focused, editors } = workbenchContext.getState()
    if (focused === last) return
    last = focused
    const link = appLinkOf(editors.find((e) => e.tab === focused)?.kind)
    if (link) recordUse(link)
  }
  look()
  const stops = [workbenchContext.subscribe(look), workspaces.subscribe(look)]
  return () => stops.forEach((stop) => stop())
}
