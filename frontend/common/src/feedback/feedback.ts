// Posts that become work (forge 68n-1, documentation/Nexus.md): what the
// panel reads and sends, the nexus.feedback.* calls, in the caller's own
// tenant with the post's named beside it; and which post the panel is open
// for. The panel is mounted once by the workbench: a guest has no tenant of
// their own to put work in, so the guest client has none, and the buttons
// that open it draw nothing there.

import { useSyncExternalStore } from 'react'
import { live } from '../live/LiveConnection.ts'

export type FeedbackStatus = 'open' | 'doing' | 'done' | 'closed'
export type FeedbackKind = '' | 'bug' | 'idea' | 'question'

export interface FeedbackTask {
  id: string
  title: string
  ref: string
  kind: FeedbackKind
  status: FeedbackStatus
  project: string
  reports: number
}

export interface FeedbackLink {
  item: string
  entity: string
  title: string
  ref: string
  kind: FeedbackKind
  status: FeedbackStatus
  mine: boolean
}

export interface FeedbackBoard {
  project: string
  name: string
  mayAdd: boolean
  mayChange: boolean
}

export interface FeedbackView {
  tasks: boolean
  space: string
  spaceName: string
  title: string
  kind: FeedbackKind
  board: FeedbackBoard | null
  projects: { id: string; name: string; purpose: string }[]
  links: FeedbackLink[]
  similar: FeedbackTask[]
}

export interface FeedbackPost {
  message: string
  tenant?: string // the post's, when its page is in another than one's own
}

// ask makes a call that ends with one event and gives its data
async function ask<T>(call: string, post: FeedbackPost, args: object = {}, signal?: AbortSignal): Promise<T> {
  let out: T | undefined
  await live.call(`nexus.feedback.${call}`, { ...args, message: post.message, tenant: post.tenant }, (_, data) => { out = data as T }, signal)
  return out as T
}

export const Feedback = {
  look: (post: FeedbackPost, words: string, signal?: AbortSignal) => ask<FeedbackView>('look', post, { words }, signal),
  makeTask: (post: FeedbackPost, task: { project: string; title: string; kind: FeedbackKind; priority: string }) => ask<FeedbackTask>('makeTask', post, task),
  linkTask: (post: FeedbackPost, item: string) => ask<FeedbackTask>('linkTask', post, { item }),
  unlink: (post: FeedbackPost, item: string) => ask<{ item: string }>('unlink', post, { item }),
  board: (post: FeedbackPost, project = '') => ask<FeedbackBoard>('board', post, { project }),
}

export const statusLabels: Record<FeedbackStatus, string> = { open: 'Open', doing: 'In progress', done: 'Done', closed: 'Closed' }
export const statusColors: Record<FeedbackStatus, 'info' | 'warning' | 'success' | 'default'> = { open: 'info', doing: 'warning', done: 'success', closed: 'default' }

// Which post the panel is open for, and whether a panel is mounted
let post: FeedbackPost | undefined
let hosts = 0
const listeners = new Set<() => void>()
const tell = () => listeners.forEach((l) => l())
const subscribe = (l: () => void) => {
  listeners.add(l)
  return () => { listeners.delete(l) }
}

export function openFeedback(p: FeedbackPost | undefined) {
  post = p
  tell()
}

// holdFeedbackPanel marks a panel mounted until the returned function runs
export function holdFeedbackPanel(): () => void {
  hosts++
  tell()
  return () => {
    hosts--
    tell()
  }
}

export const useFeedbackPost = () => useSyncExternalStore(subscribe, () => post)
export const useFeedbackPanel = () => useSyncExternalStore(subscribe, () => hosts > 0)
