// Removing what a guided lesson made (forge 170k-3): each command a
// learner may send in a lesson that makes something has a remover, the
// command that takes it back. What has none is kept and listed as kept.

import { live } from '../../live/LiveConnection.ts'
import type { Made } from '../frames.ts'

export interface Removal {
  command: string
  target: string
  args: Record<string, unknown>
}

export type Remover = (made: Made) => Removal | undefined

const removers = new Map<string, Remover>([
  ['record.create', (m) => (m.target && typeof m.args?.entity === 'string' ? { command: 'record.delete', target: m.target, args: { entity: m.args.entity } } : undefined)],
  ['nexus.lessonSection.add', (m) => (m.target ? { command: 'nexus.lessonSection.remove', target: m.target, args: {} } : undefined)],
  ['nexus.lesson.add', (m) => (m.target ? { command: 'nexus.lesson.remove', target: m.target, args: {} } : undefined)],
])

// registerRemover adds how to take back what a command makes; an app's
// client registers its own beside its guide names
export function registerRemover(command: string, remover: Remover): () => void {
  removers.set(command, remover)
  return () => {
    if (removers.get(command) === remover) removers.delete(command)
  }
}

export function removalOf(made: Made): Removal | undefined {
  return removers.get(made.command)?.(made)
}

// shown is what the end of a lesson lists: what it made, never the
// workbench's own bookkeeping (workspace layout saves)
export function shown(made: readonly Made[]): Made[] {
  return made.filter((m) => !m.command.startsWith('workspace.') && !m.command.startsWith('activity.'))
}

// removeMade takes back, newest first, what has a remover; it gives how
// many it removed and what it could not
export async function removeMade(made: readonly Made[]): Promise<{ removed: number; failed: string[] }> {
  let removed = 0
  const failed: string[] = []
  for (const m of [...made].reverse()) {
    const r = removalOf(m)
    if (!r) continue
    try {
      await live.command(r.command, r.target, r.args)
      removed++
    } catch (err) {
      failed.push(`${m.command} ${m.target}: ${(err as Error).message}`)
    }
  }
  return { removed, failed }
}
