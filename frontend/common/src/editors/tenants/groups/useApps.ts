import { useMemo } from 'react'
import { useQuery } from '../../../live/useQuery.ts'
import type { TenantApp } from '../../../services/AppCatalog.ts'
import type { GroupChoice } from '../../../services/Groups.ts'

export interface AppRoles {
  app: string // '' for the tenant's own roles
  name: string
  icon?: string
  usedBy: string[] // the installed apps built on it, so Nexus is found as Messaging
  choices: GroupChoice[]
}

export interface Apps {
  ready: boolean
  roles: Map<string, AppRoles>
  bundles: { name: string; apps: string[] }[]
  nameOf: (app: string) => string
  // The name of a role, or its id where its app is not installed
  roleName: (app: string, appRole: string, tenantRoleId: string) => string | undefined
}

// The tenant's applications with the roles groups may give of each, live
export function useApps(tenant: string): Apps {
  const choices = useQuery<{ choices: GroupChoice[] }>('groups.choices', { tenant }).data?.choices
  const apps = useQuery<{ apps: TenantApp[] }>('apps.tenant', { tenant }).data?.apps
  return useMemo(() => {
    const installed = (apps ?? []).filter((a) => a.state === 'installed')
    const roles = new Map<string, AppRoles>()
    for (const c of choices ?? []) {
      const a = installed.find((x) => x.app === c.app)
      const r = roles.get(c.app) ?? { app: c.app, name: c.app ? (a?.name ?? c.app) : 'This tenant', icon: a?.icon, usedBy: [...new Set(a?.neededBy)].filter((n) => n !== a?.name && !installed.some((x) => x.kind === 'bundle' && x.name === n)), choices: [] }
      r.choices.push(c)
      roles.set(c.app, r)
    }
    const usable = [...roles.values()].filter((r) => r.app && r.choices.some((c) => !c.everyone))
    return {
      ready: !!choices,
      roles,
      bundles: installed
        .filter((a) => a.kind === 'bundle')
        .map((b) => ({ name: b.name, apps: usable.filter((r) => b.contains.includes(r.name) || r.usedBy.some((n) => b.contains.includes(n))).map((r) => r.app) }))
        .filter((b) => b.apps.length > 0),
      nameOf: (app) => roles.get(app)?.name ?? (apps ?? []).find((a) => a.app === app)?.name ?? app,
      roleName: (app, appRole, tenantRoleId) => roles.get(app)?.choices.find((c) => (app ? c.appRole === appRole : c.tenantRoleId === tenantRoleId))?.name,
    }
  }, [choices, apps])
}
