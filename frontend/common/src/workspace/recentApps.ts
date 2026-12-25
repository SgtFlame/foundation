// The Apps section's order (forge 89h) in pure functions, tested by node
// --test: by name, those used last above a line and the rest below it.

// How many of the last used apps are above the line (workspace.ShownRecent)
export const shownRecent = 5

export interface AppEntry {
  link: string
  title: string
}

export function byTitle(a: AppEntry, b: AppEntry): number {
  return a.title.localeCompare(b.title, undefined, { sensitivity: 'base', numeric: true })
}

// A workspace's stored last used links, dropping what is malformed
export function readRecent(items: unknown): string[] {
  return Array.isArray(items) ? items.filter((l): l is string => typeof l === 'string') : []
}

// Entries (already in the menu's order, which each part keeps) split at the
// line. A favorite is at the top of the menu already, so it stays below and
// leaves its place to the next app used.
export function splitRecent<T extends AppEntry>(entries: readonly T[], recent: readonly string[], favorites: ReadonlySet<string>): { recent: T[]; rest: T[] } {
  const shown = new Set(recent.filter((l) => !favorites.has(l) && entries.some((e) => e.link === l)).slice(0, shownRecent))
  return { recent: entries.filter((e) => shown.has(e.link)), rest: entries.filter((e) => !shown.has(e.link)) }
}

// The Apps entry an editor's kind belongs to: any tab of an app
// (app:<appId>:<kind>) is a use of that app
export function appLinkOf(kind: string | undefined): string | undefined {
  const app = /^app:([^:]+):/.exec(kind ?? '')?.[1]
  return app && `command:open-app-${app}`
}
