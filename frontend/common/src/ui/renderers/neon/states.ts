import type { State } from './look.ts'

const bad: Record<State, number> = { fine: 1, slow: 2, noNews: 3, down: 4 }

// Fewer moments than there are, each the worst of those it stands for, so
// that a short trouble is never lost
export function mergeStates(all: (State | undefined)[], count: number): (State | undefined)[] {
  if (all.length <= count) return all
  return Array.from({ length: count }, (_, i) => {
    let worst: State | undefined
    for (const s of all.slice(Math.floor((i * all.length) / count), Math.max(Math.floor(((i + 1) * all.length) / count), Math.floor((i * all.length) / count) + 1))) {
      if (s && (!worst || bad[s] > bad[worst])) worst = s
    }
    return worst
  })
}
