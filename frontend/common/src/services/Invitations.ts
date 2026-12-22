// Client for inviting people to a tenant of their own (backend/features/
// identity/rest/invitationhandlers, forge 88g).

import { http, type ResponseStatus } from './http/client.ts'
import type { SessionResponse } from './Identity.ts'
import type { AppKind } from './AppCatalog.ts'

export { ServiceError } from './http/client.ts'

// Wire DTOs mirroring backend/features/identity/rest/invitationdto

export interface Pin {
  link: string // a favorite's: command:<id>, view:<id>[/<place>] or workbench:…
  title: string
  icon?: string
}

export interface InvitePlan {
  install: string[]
  offer: string[]
  pins: Pin[]
}

export interface InvitePreset extends InvitePlan {
  id: string
  title: string
  description: string
  firstStep?: string
}

export interface InviteApp {
  app: string
  name: string
  description: string
  icon?: string
  kind: AppKind
  requires: string[] // a bundle's applications
  offeredAll: boolean // offered to every tenant already
}

export interface OptionsResponse extends ResponseStatus {
  presets: InvitePreset[]
  apps: InviteApp[]
  mail: boolean // the deployment can send the email
}

export interface CreateRequest extends InvitePlan {
  email: string
  name: string
  tenantName: string
  preset: string // '' for none
  note: string
  mail: boolean
}

export type InvitationStatus = 'settingUp' | 'failed' | 'invited' | 'accepted' | 'expired' | 'cancelled'

export interface Invitation {
  id: string
  email: string
  name: string
  tenantId: string
  tenantName: string
  userId: string
  preset?: string
  invitedBy: string
  status: InvitationStatus
  step?: string
  error?: string
  plan: InvitePlan
  createdAt: string
  expiresAt: string
  mailedAt?: string
  mailError?: string
  acceptedAt?: string
}

export interface LookResponse extends ResponseStatus {
  email?: string
  name?: string
  tenantName?: string
  invitedBy?: string
  firstStep?: string
  ready: boolean
  username?: string // they have an account: ask for its password
}

export interface AcceptRequest {
  token: string
  username?: string
  displayName?: string
  password: string
}

export const Invitations = {
  async options(): Promise<OptionsResponse> {
    return (await http.post<OptionsResponse>('/identity/invitations/options', {})).data
  },

  async create(request: CreateRequest): Promise<ResponseStatus & { id: string }> {
    return (await http.post<ResponseStatus & { id: string }>('/identity/invitations/create', request)).data
  },

  async list(): Promise<ResponseStatus & { invitations: Invitation[] }> {
    return (await http.post<ResponseStatus & { invitations: Invitation[] }>('/identity/invitations/list', {})).data
  },

  // The link opens the person's tenant, so it is never captured
  async link(id: string): Promise<ResponseStatus & { url: string }> {
    return (await http.post<ResponseStatus & { url: string }>('/identity/invitations/link', { id }, { capture: false })).data
  },

  async send(id: string): Promise<ResponseStatus> {
    return (await http.post<ResponseStatus>('/identity/invitations/send', { id })).data
  },

  async retry(id: string): Promise<ResponseStatus> {
    return (await http.post<ResponseStatus>('/identity/invitations/retry', { id })).data
  },

  async cancel(id: string): Promise<ResponseStatus & { tenantKept: boolean }> {
    return (await http.post<ResponseStatus & { tenantKept: boolean }>('/identity/invitations/cancel', { id })).data
  },

  // The two an invited person's browser calls, signed out
  async look(token: string): Promise<LookResponse> {
    return (await http.post<LookResponse>('/identity/invitation/look', { token }, { capture: false, noRefresh: true })).data
  },

  async accept(request: AcceptRequest): Promise<SessionResponse> {
    return (await http.post<SessionResponse>('/identity/invitation/accept', request, { capture: false, noRefresh: true })).data
  },
}
