// Client for a tenant's groups (backend/features/authz/rest/grouphandlers,
// forge 88c). What is read is live: useQuery<{ groups: Group[] }>(
// 'groups.list', { tenant }), and 'groups.members', 'groups.choices' and
// 'groups.person' beside it. Every change names the tenant it is in.

import { http, type ResponseStatus } from './http/client.ts'

// One of a group's own roles, with how many hold it
export interface GroupRole {
  id: string
  name: string
  people: number
}

// What a group role gives: an app's role, or with app empty a tenant role
export interface GroupAccess {
  roleId: string
  app: string
  appRole: string
  tenantRoleId: string
}

export interface Group {
  id: string
  name: string
  description: string
  roles: GroupRole[]
  joinRoleId: string // given to every new member of the tenant; '0' for none
  access: GroupAccess[]
  revision: number
}

// A person, or with agentId other than '0' an agent, whose name is given
export interface GroupMember {
  userId: string
  agentId: string
  roleId: string
  name?: string
}

// A role a group may give
export interface GroupChoice {
  app: string
  appRole: string
  tenantRoleId: string
  name: string
  description: string
  everyone: boolean // every member of the tenant holds it already
}

export interface InGroup {
  groupId: string
  group: string
  roleId: string
  role: string
}

// A role someone holds on the tenant and what gives it: a group, a direct
// grant (grantId), or being a member
export interface Held {
  app: string
  appRole: string
  tenantRoleId: string
  name: string
  groupId: string
  group: string
  groupRole: string
  grantId: string
  everyone: boolean
}

export interface SaveGroup {
  tenantId: string
  groupId?: string
  name: string
  description: string
  roles: { id?: string; name: string; from?: string }[] // all of them, in order; none makes a new group's usual three
  join: string // the name of the role new members are given, or ''
  revision: number
  // For a new group, one of the same tenant to copy: each role gives what
  // the role it is from gives, and with clonePeople is held by the same people
  clone?: string
  clonePeople?: boolean
}

export const Groups = {
  async save(args: SaveGroup): Promise<ResponseStatus & { group: Group }> {
    return (await http.post<ResponseStatus & { group: Group }>('/authz/groups/save', args)).data
  },

  async delete(tenantId: string, groupId: string): Promise<ResponseStatus> {
    return (await http.post<ResponseStatus>('/authz/groups/delete', { tenantId, groupId })).data
  },

  // Adds people and agents, changes their role, or without roleId takes them out
  async setMembers(tenantId: string, groupId: string, members: { userId?: string; agentId?: string; roleId?: string }[]): Promise<ResponseStatus> {
    return (await http.post<ResponseStatus>('/authz/groups/set-members', { tenantId, groupId, members })).data
  },

  // Sets cells of the grid; one with neither appRole nor tenantRoleId gives nothing
  async setAccess(tenantId: string, groupId: string, access: { roleId: string; app: string; appRole: string; tenantRoleId?: string }[]): Promise<ResponseStatus> {
    return (await http.post<ResponseStatus>('/authz/groups/set-access', { tenantId, groupId, access })).data
  },
}
