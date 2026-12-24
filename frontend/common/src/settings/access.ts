// What the user may change in Settings (documentation/Configuration.md ›
// Changed in forge 89f): a section is drawn at a scope with only the fields
// that take values there and that the user may set there, and a scope
// without any such field is not offered.

import type { Scope } from '../services/Config.ts'
import { permissions, tenantOf, useCan, userIdOf, type Can } from '../session/permissions.ts'
import { useSession, type SessionState } from '../session/session.ts'
import type { ConfigurationContribution } from './points.ts'
import { changeable, type Schema } from './schema.ts'

// The resource of a section at a scope, as configservice checks it
function configResource(session: SessionState, scope: Scope, section: string): string {
  const at = scope === 'app' ? 'app' : scope === 'tenant' ? tenantOf(session) : `user:${userIdOf(session) ?? '0'}`
  return `${at}/config:${section}`
}

// The part of a section's schema the user may change at a scope; undefined
// when there is none. Plain settings need config.write; secrets need
// secret.write on the app at the app scope (an Application Administrator)
// and config.writeSecrets elsewhere, as configservice checks.
function changeableHere(can: Can, session: SessionState, section: ConfigurationContribution, scope: Scope): Schema | undefined {
  const at = configResource(session, scope, section.id)
  const plain = can('config.write', at)
  const secrets = scope === 'app' ? can('secret.write', 'app') : can('config.writeSecrets', at)
  return changeable(section.schema as Schema, section.scopes, scope, { plain, secrets })
}

// schemaOf gives that part for a section at a scope; loaded is false until
// what the user may do is known
export function useChangeable() {
  const session = useSession()
  const can = useCan()
  return {
    loaded: permissions.get() !== undefined,
    schemaOf: (section: ConfigurationContribution, scope: Scope) => changeableHere(can, session, section, scope),
  }
}
