// Opens a request step by step from places that have no EditorRegistry, such
// as DevTools: the workbench listens and opens it.

import { TraceObject } from './TraceObject.ts'

type Listener = (trace: TraceObject) => void

const listeners = new Set<Listener>()

export function openTrace(trace: string, around?: number) {
  for (const listener of listeners) listener(new TraceObject(trace, around))
}

// The workbench subscribes; returns a function that unsubscribes
export function onOpenTrace(listener: Listener): () => void {
  listeners.add(listener)
  return () => {
    listeners.delete(listener)
  }
}
