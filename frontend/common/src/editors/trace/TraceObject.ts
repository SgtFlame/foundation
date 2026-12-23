import type { EditableObject } from '../../pages/workbench/EditorRegistry.ts'

// One request step by step (forge 72e-1), by its trace: a tab each
export class TraceObject implements EditableObject {
  readonly kind = 'trace'
  readonly id: string
  readonly name: string
  readonly helpText = 'Where the time of one request went, step by step'
  readonly around?: number // about when it was, in Unix seconds, to find it sooner

  constructor(trace: string, around?: number) {
    this.id = trace
    this.name = `Request ${trace.slice(0, 8)}`
    if (around && around > 0) this.around = Math.round(around)
  }
}
