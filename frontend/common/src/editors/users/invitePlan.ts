// What an invitation sets up (forge 88g) in pure functions, tested by node
// --test: a preset's plan, and the inviter's changes to it.

import type { InviteApp, InvitePlan, InvitePreset, Pin } from '../../services/Invitations.ts'

// What a tenant gets of an application: installed when they arrive, in their
// Applications list to install themselves, or not there
export type AppChoice = 'install' | 'offer' | 'none'

const appPrefix = 'command:open-app-'

export const noPlan: InvitePlan = { install: [], offer: [], pins: [] }

export function appLink(app: string): string {
  return appPrefix + app
}

// The application a pin opens, or undefined for the workbench's own entries
export function appOfPin(p: Pin): string | undefined {
  return p.link.startsWith(appPrefix) ? p.link.slice(appPrefix.length) : undefined
}

export function planOf(preset: InvitePreset | undefined): InvitePlan {
  return preset ? { install: [...preset.install], offer: [...preset.offer], pins: preset.pins.map((p) => ({ ...p })) } : noPlan
}

export function choiceOf(plan: InvitePlan, app: InviteApp): AppChoice {
  if (plan.install.includes(app.app)) return 'install'
  return app.offeredAll || plan.offer.includes(app.app) ? 'offer' : 'none'
}

// The applications the plan's bundles bring, by id, with the bundle's name
export function broughtBy(plan: InvitePlan, apps: readonly InviteApp[]): Map<string, string> {
  const out = new Map<string, string>()
  for (const a of apps) if (a.kind === 'bundle' && plan.install.includes(a.app)) for (const id of a.requires) if (!out.has(id)) out.set(id, a.name)
  return out
}

// Whether the tenant ever has the application: a pin to any other never shows
function reaches(plan: InvitePlan, apps: readonly InviteApp[], id: string): boolean {
  const app = apps.find((a) => a.app === id)
  if (broughtBy(plan, apps).has(id)) return true
  if (app && choiceOf(plan, app) !== 'none') return true
  return apps.some((a) => a.kind === 'bundle' && a.requires.includes(id) && choiceOf(plan, a) !== 'none')
}

// The plan with one application's choice changed. Pins to applications the
// tenant no longer has go with it.
export function choose(plan: InvitePlan, apps: readonly InviteApp[], app: string, choice: AppChoice): InvitePlan {
  const next = {
    install: plan.install.filter((a) => a !== app),
    offer: plan.offer.filter((a) => a !== app),
    pins: plan.pins,
  }
  if (choice !== 'none') next[choice].push(app)
  next.pins = plan.pins.filter((p) => {
    const id = appOfPin(p)
    return id === undefined || !reaches(plan, apps, id) || reaches(next, apps, id)
  })
  return next
}

// The pins that can still be added: the tenant's applications by name, then
// the workbench's own entries
export function pinOffers(plan: InvitePlan, apps: readonly InviteApp[], entries: readonly Pin[]): Pin[] {
  const own = apps.filter((a) => a.kind !== 'bundle' && reaches(plan, apps, a.app)).map((a) => ({ link: appLink(a.app), title: a.name }))
  const there = new Set(plan.pins.map((p) => p.link))
  return [...own, ...entries.filter((e) => appOfPin(e) === undefined)].filter((p) => !there.has(p.link))
}

export function movePin(plan: InvitePlan, at: number, by: -1 | 1): InvitePlan {
  const to = at + by
  if (to < 0 || to >= plan.pins.length) return plan
  const pins = [...plan.pins]
  pins.splice(to, 0, ...pins.splice(at, 1))
  return { ...plan, pins }
}

// Whether the inviter changed what the preset gives; the order counts only
// for pins
export function changed(plan: InvitePlan, preset: InvitePreset | undefined): boolean {
  const from = planOf(preset)
  const set = (a: string[]) => [...a].sort().join('\n')
  return (
    set(plan.install) !== set(from.install) ||
    set(plan.offer) !== set(from.offer) ||
    plan.pins.map((p) => p.link).join('\n') !== from.pins.map((p) => p.link).join('\n')
  )
}
