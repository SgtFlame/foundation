// Narration clips in the browser (forge 170k-5): a step's clips read once
// through the guide.clip call (a segment without a current clip has none,
// and the player shows captions for it), kept as blob URLs for the run,
// and an author's recording kept through guide.record.

import { live } from '../../live/LiveConnection.ts'
import type { GuideRef } from './load.ts'
import type { Durations, GuideStep } from './machine.ts'

export interface StepClips {
  // the clips in segment order; a segment without one is skipped
  urls: string[]
  durations: Durations
}

const cache = new Map<string, Promise<{ url?: string; ms?: number }>>()

function call<T>(name: string, args: unknown, tenant?: string): Promise<T> {
  return new Promise((resolve, reject) => {
    let result: T | undefined
    live
      .call(
        name,
        args,
        (event, data) => {
          if (event === 'result') result = data as T
        },
        undefined,
        tenant,
      )
      .then(() => (result === undefined ? reject(new Error(`${name} gave no result`)) : resolve(result)), reject)
  })
}

function blobURL(data: string, contentType: string): string {
  const bin = atob(data)
  const bytes = new Uint8Array(bin.length)
  for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i)
  return URL.createObjectURL(new Blob([bytes], { type: contentType }))
}

interface ClipResult {
  found: boolean
  contentType?: string
  durationMs?: number
  data?: string
}

function segmentClip(ref: GuideRef, step: string, segment: string): Promise<{ url?: string; ms?: number }> {
  const key = ref.lesson
    ? ['l', ref.tenant ?? '', ref.lesson, step, segment].join('/')
    : [ref.global ? 'g' : 't', ref.draft ? 'd' : 'p', ref.id, step, segment].join('/')
  let p = cache.get(key)
  if (!p) {
    const args = ref.lesson
      ? { lesson: ref.lesson, step, segment }
      : { id: ref.id, global: !!ref.global, published: !ref.draft, step, segment }
    p = call<ClipResult>('guide.clip', args, ref.lesson ? ref.tenant : undefined)
      .then((r) => (r.found && r.data ? { url: blobURL(r.data, r.contentType || 'audio/mpeg'), ms: r.durationMs } : {}))
      .catch(() => ({}))
    // a draft's clips change as the author edits: read them again next time
    if (!ref.draft) cache.set(key, p)
  }
  return p
}

// guideClips loads a step's clips of the guide ref names.
export function guideClips(ref: GuideRef): (step: GuideStep) => Promise<StepClips> {
  return async (step) => {
    const segs = step.narration?.segments ?? []
    const got = await Promise.all(segs.map((s) => segmentClip(ref, step.id, s.id)))
    const out: StepClips = { urls: [], durations: {} }
    got.forEach((c, i) => {
      if (!c.url) return
      out.urls.push(c.url)
      if (c.ms) out.durations[segs[i].id] = c.ms
    })
    return out
  }
}

// recordClip keeps the author's recording of a segment (the Lesson
// editor's microphone, 170k-6): it replaces the spoken clip and is never
// spoken over.
export async function recordClip(ref: { id: string }, step: string, segment: string, audio: Blob, durationMs: number): Promise<void> {
  const buf = new Uint8Array(await audio.arrayBuffer())
  let bin = ''
  for (let i = 0; i < buf.length; i += 0x8000) bin += String.fromCharCode(...buf.subarray(i, i + 0x8000))
  await call('guide.record', { id: ref.id, step, segment, contentType: audio.type || 'audio/webm', durationMs, data: btoa(bin) })
}
