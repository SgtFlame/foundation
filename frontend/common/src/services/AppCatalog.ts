// Client for the application catalog (backend/features/apps/rest/
// appcataloghandlers, forge 88a): offering, installing and uninstalling.
// The lists are live: useQuery<{ apps: TenantApp[] }>('apps.tenant',
// { tenant }) and useQuery<{ apps: AppOffer[] }>('apps.offers').

import { http, type ResponseStatus } from './http/client.ts'

export type AppKind = 'app' | 'demo' | 'bundle' | 'library' | 'tenant'
export type Audience = 'none' | 'all' | 'selected'

export interface TenantApp {
  app: string
  name: string
  description: string
  icon?: string
  kind: AppKind
  state: 'installed' | 'available' | 'notOffered'
  offered: boolean
  offeredAll: boolean
  offeredWith?: string // the bundle offered to the tenant that holds it
  contains: string[] // a bundle's apps, by name
  included: boolean // comes with the server or other apps
  installs: string[] // what installing it would install too
  neededBy: string[] // the installed apps that need it
  update: boolean
  version: number
  grants: number // role grants uninstalling it removes
}

export interface AppOffer {
  app: string
  name: string
  description: string
  icon?: string
  kind: AppKind
  audience: Audience
  tenants: string[]
}

// Bundles before the applications they hold; otherwise the order stands
export const bundlesFirst = (a: { kind: AppKind }, b: { kind: AppKind }) => Number(b.kind === 'bundle') - Number(a.kind === 'bundle')

export const AppCatalog = {
  async setOffer(app: string, audience: Audience, tenants: string[] = []): Promise<ResponseStatus> {
    return (await http.post<ResponseStatus>('/apps/catalog/set-offer', { app, audience, tenants })).data
  },

  async offerTenant(app: string, tenantId: string, offered: boolean): Promise<ResponseStatus> {
    return (await http.post<ResponseStatus>('/apps/catalog/offer-tenant', { app, tenantId, offered })).data
  },

  async install(app: string, tenantId: string, update = false): Promise<ResponseStatus & { installed: string[] }> {
    return (await http.post<ResponseStatus & { installed: string[] }>('/apps/catalog/install', { app, tenantId, update })).data
  },

  async uninstall(app: string, tenantId: string, withApps = false): Promise<ResponseStatus & { uninstalled: string[] }> {
    return (await http.post<ResponseStatus & { uninstalled: string[] }>('/apps/catalog/uninstall', { app, tenantId, withApps })).data
  },
}
