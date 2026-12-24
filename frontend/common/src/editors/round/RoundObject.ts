import type { EditableObject } from '../../pages/workbench/EditorRegistry.ts'

// What one chat round did (forge 15l), by its id: a tab each
export class RoundObject implements EditableObject {
  readonly kind = 'round'
  readonly id: string
  readonly name = 'Debug round'
  readonly helpText = 'Every model call of one chat round, what filled its input, and the steps of its mode'

  constructor(roundId: string) {
    this.id = roundId
  }
}
