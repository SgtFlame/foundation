// One crosshair for every chart of a page (forge 72c-1): the time the
// pointer is at in one of them is marked in all.

type Listener = (at: number | null) => void

const pages = new Map<string, Set<Listener>>()

export function follow(page: string, l: Listener): () => void {
  let all = pages.get(page)
  if (!all) pages.set(page, (all = new Set()))
  all.add(l)
  return () => {
    all.delete(l)
    if (all.size === 0) pages.delete(page)
  }
}

export function point(page: string, at: number | null) {
  pages.get(page)?.forEach((l) => l(at))
}
