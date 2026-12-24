import type { Scope } from '../../services/Config.ts'
import type { ConfigurationContribution } from '../../settings/points.ts'
import { getAt, itemName, keyOf, schemaAt, type Schema } from '../../settings/schema.ts'

export const scopeNames: Record<Scope, string> = { app: 'App', tenant: 'Tenant', user: 'User' }

// A settings section edited in a tab of its own (forge 89f), or with list
// one item of a list in it, such as a model of the catalog: the one whose
// key is key, or a new one when there is none
export class SettingsObject {
  readonly kind = 'settings'
  readonly id: string
  readonly name: string
  readonly helpText: string
  readonly section: string
  readonly scope: Scope
  readonly list?: string // the list's path in the section
  readonly key?: string

  constructor(section: ConfigurationContribution, scope: Scope, list?: string, item?: unknown) {
    this.section = section.id
    this.scope = scope
    this.list = list
    this.id = `${scope}:${section.id}`
    this.name = section.title
    if (list !== undefined) {
      const schema = schemaAt(section.schema as Schema, list)
      const keyName = keyOf(schema)
      this.key = item === undefined ? undefined : String(getAt(item, keyName))
      this.id += `/${list}/${this.key ?? ''}`
      this.name = item === undefined ? `New in ${schema?.title ?? section.title}` : itemName(item, keyName)
    }
    this.helpText = `Settings › ${[...section.category, section.title].join(' › ')} (${scopeNames[scope]})`
  }
}
