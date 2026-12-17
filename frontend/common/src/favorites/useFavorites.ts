// The favorites of the workspace this tab shows, live, and changing them
// (forge 89b). Each change is one workspace.favorite command, so windows
// changing them at once keep each other's changes.

import { useMemo } from 'react'
import { live } from '../live/index.ts'
import { useWorkspace } from '../workspace/workspaceStore.ts'
import { readFavorites, type Favorite } from './favorites.ts'

export function useFavorites() {
  const { current } = useWorkspace()
  const stored = current?.favorites
  const list = useMemo(() => readFavorites(stored), [stored])
  const change = async (args: Record<string, unknown>) => {
    if (!current) throw new Error('the workspace is not loaded yet')
    await live.command('workspace.favorite', current.id, args)
  }
  return {
    list,
    workspace: current,
    has: (f: Favorite) => list.some((x) => x.link === f.link),
    add: (f: Favorite) => change({ action: 'add', link: f.link, title: f.title, ...(f.icon ? { icon: f.icon } : {}) }),
    remove: (f: Favorite) => change({ action: 'remove', link: f.link }),
    move: (f: Favorite, position: number) => change({ action: 'move', link: f.link, position }),
  }
}
