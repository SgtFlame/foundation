// Asks the main menu to show a side view (forge 16c: RAG Search's link opens
// the Context view), at a place inside it when given. The menu listens; with
// none mounted it is a no-op.
type Listener = (id: string, at?: string) => void

const listeners = new Set<Listener>()

export function openSideView(id: string, at?: string) {
  listeners.forEach((l) => l(id, at))
}

export function onOpenSideView(listener: Listener): () => void {
  listeners.add(listener)
  return () => listeners.delete(listener)
}
