// A step's narration in the browser (forge 170k-6, the Lesson editor):
// Axiom's narration markup, segments of marked spans as the server's
// ssml.Narration keeps them, edited by text offsets so marks follow the
// words they were put on. check finds the problems ssml.Check finds (both
// read backend/features/text/ssml/testdata/checks.json). Pure, with no
// imports, so yarn test runs it.

export type Emphasis = 'reduced' | 'moderate' | 'strong'

export interface Span {
  text?: string
  breakMs?: number
  emphasis?: Emphasis | string
  rate?: number
  pitch?: number
  volume?: number
  sayAs?: string
  alias?: string
  phoneme?: string
}

export interface Segment {
  id: string
  style?: string
  spans: Span[]
}

export interface Narration {
  segments: Segment[]
}

export interface Problem {
  path: string
  message: string
}

export const emphases: Emphasis[] = ['reduced', 'moderate', 'strong']
export const sayAs = ['digits', 'characters', 'date', 'time', 'telephone', 'cardinal', 'ordinal']
export const pauses = [250, 500, 750, 1000, 1500, 2000]
export const maxBreakMs = 5000
export const maxSegmentChars = 2000
export const maxSegments = 100
export const minPercent = -50
export const maxPercent = 100

// The marks a span may carry beside its text
export type Mark = Omit<Span, 'text' | 'breakMs'>
const markKeys: (keyof Mark)[] = ['emphasis', 'rate', 'pitch', 'volume', 'sayAs', 'alias', 'phoneme']

const idRe = /^[A-Za-z0-9_-]{1,64}$/
const styleRe = /^[a-z][a-z-]{0,39}$/

export const plainText = (s: Segment) => s.spans.map((sp) => sp.text ?? '').join('')

// check gives ssml.Check's problems, in its order and at its paths.
export function check(n: Narration): Problem[] {
  const ps: Problem[] = []
  const add = (path: string, message: string) => ps.push({ path, message })
  if (n.segments.length > maxSegments) add('segments', `a narration has at most ${maxSegments} segments`)
  const seen = new Set<string>()
  n.segments.forEach((s, i) => {
    const p = `segments.${i}`
    if (!idRe.test(s.id)) add(`${p}.id`, "a segment's id is 1 to 64 letters, digits, - or _")
    else if (seen.has(s.id)) add(`${p}.id`, `the id ${s.id} is used twice`)
    seen.add(s.id)
    if (s.style && !styleRe.test(s.style)) add(`${p}.style`, `"${s.style}" is not a speaking style`)
    const text = plainText(s)
    if (text.trim() === '') add(`${p}.spans`, 'a segment says something')
    const chars = [...text].length
    if (chars > maxSegmentChars) add(`${p}.spans`, `a segment says at most ${maxSegmentChars} characters (this has ${chars}): split it`)
    s.spans.forEach((sp, j) => {
      const q = `${p}.spans.${j}`
      if (sp.breakMs) {
        if (sp.breakMs < 0 || sp.breakMs > maxBreakMs) add(`${q}.breakMs`, `a pause is 1 to ${maxBreakMs} ms`)
        if (sp.text || sp.emphasis || sp.sayAs || sp.alias || sp.phoneme) add(q, 'a pause holds no text or marks')
        return
      }
      if (sp.emphasis && !emphases.includes(sp.emphasis as Emphasis)) add(`${q}.emphasis`, `emphasis is ${emphases.join(', ')}`)
      if (sp.sayAs && !sayAs.includes(sp.sayAs)) add(`${q}.sayAs`, `say-as is ${sayAs.join(', ')}`)
      for (const f of ['rate', 'pitch', 'volume'] as const) {
        const v = sp[f] ?? 0
        if (v < minPercent || v > maxPercent) add(`${q}.${f}`, `${f} is ${minPercent}% to +${maxPercent}%`)
      }
      if (sp.alias && sp.phoneme) add(q, 'a span is said as an alias or a phoneme, not both')
      if ((sp.alias || sp.phoneme) && sp.sayAs) add(q, 'a pronounced span takes no say-as')
    })
  })
  return ps
}

const isPause = (sp: Span) => !!sp.breakMs

// sameMarks: two text spans carry the same marks
function sameMarks(a: Span, b: Span): boolean {
  return markKeys.every((k) => (a[k] ?? undefined) === (b[k] ?? undefined))
}

function clean(sp: Span): Span {
  const out: Span = {}
  for (const [k, v] of Object.entries(sp)) if (v !== undefined && v !== '' && v !== 0) (out as Record<string, unknown>)[k] = v
  return out
}

// normalize drops empty text spans and joins neighbours with the same marks
// (an alias or phoneme names its own words, so those are never joined)
export function normalize(spans: Span[]): Span[] {
  const out: Span[] = []
  for (const raw of spans) {
    const sp = clean(raw)
    if (!isPause(sp) && !sp.text) continue
    const last = out[out.length - 1]
    if (last && !isPause(last) && !isPause(sp) && sameMarks(last, sp) && !sp.alias && !sp.phoneme) {
      out[out.length - 1] = { ...last, text: (last.text ?? '') + (sp.text ?? '') }
      continue
    }
    out.push(sp)
  }
  return out
}

// split cuts the spans at a text offset, so a span starts there
function split(spans: Span[], at: number): Span[] {
  const out: Span[] = []
  let pos = 0
  for (const sp of spans) {
    const len = sp.text?.length ?? 0
    if (!isPause(sp) && at > pos && at < pos + len) {
      out.push({ ...sp, text: sp.text!.slice(0, at - pos) }, { ...sp, text: sp.text!.slice(at - pos) })
    } else out.push(sp)
    pos += len
  }
  return out
}

// within: the text spans wholly between start and end, by index
function within(spans: Span[], start: number, end: number): Set<number> {
  const out = new Set<number>()
  let pos = 0
  spans.forEach((sp, i) => {
    const len = sp.text?.length ?? 0
    if (!isPause(sp) && len > 0 && pos >= start && pos + len <= end) out.add(i)
    pos += len
  })
  return out
}

// applyMark puts marks on the text between start and end (offsets in the
// segment's plain text); a mark given undefined is taken off.
export function applyMark(seg: Segment, start: number, end: number, mark: Mark): Segment {
  if (end <= start) return seg
  const spans = split(split(seg.spans, start), end)
  const hit = within(spans, start, end)
  const next = spans.map((sp, i) => {
    if (!hit.has(i)) return sp
    const out: Span = { ...sp }
    for (const k of markKeys) if (k in mark) (out as Record<string, unknown>)[k] = mark[k]
    // a pronounced span takes no say-as, and one way of saying it
    if (mark.alias) delete out.phoneme
    if (mark.phoneme) delete out.alias
    if (mark.alias || mark.phoneme) delete out.sayAs
    if (mark.sayAs) {
      delete out.alias
      delete out.phoneme
    }
    return out
  })
  return { ...seg, spans: normalize(next) }
}

// clearMarks takes every mark off the text between start and end
export function clearMarks(seg: Segment, start: number, end: number): Segment {
  const none: Mark = {}
  for (const k of markKeys) (none as Record<string, unknown>)[k] = undefined
  return applyMark(seg, start, end, none)
}

// marksAt are the marks on the text at an offset (the span it falls in)
export function marksAt(seg: Segment, at: number): Mark {
  let pos = 0
  for (const sp of seg.spans) {
    const len = sp.text?.length ?? 0
    if (!isPause(sp) && at >= pos && at < pos + len) {
      const out: Mark = {}
      for (const k of markKeys) if (sp[k] !== undefined) (out as Record<string, unknown>)[k] = sp[k]
      return out
    }
    pos += len
  }
  return {}
}

// insertPause puts a pause at a text offset
export function insertPause(seg: Segment, at: number, ms: number): Segment {
  const spans = split(seg.spans, at)
  let pos = 0
  let i = 0
  for (; i < spans.length; i++) {
    if (pos >= at && !isPause(spans[i])) break
    pos += spans[i].text?.length ?? 0
  }
  spans.splice(i, 0, { breakMs: ms })
  return { ...seg, spans: normalize(spans) }
}

// removeSpan takes one span out (a pause's chip)
export function removeSpan(seg: Segment, index: number): Segment {
  return { ...seg, spans: normalize(seg.spans.filter((_, i) => i !== index)) }
}

// replaceText replaces the text between start and end with insert; what is
// inserted takes the marks of the text before it (or after it, at the
// start), and pauses inside the replaced text go with it.
export function replaceText(seg: Segment, start: number, end: number, insert: string): Segment {
  const spans = split(split(seg.spans, start), end)
  const out: Span[] = []
  let pos = 0
  let placed = insert === ''
  let lastText = -1
  for (const sp of spans) {
    const len = sp.text?.length ?? 0
    const pause = isPause(sp)
    // a pause strictly inside the replaced text goes; one at its edges stays
    if (pause ? pos > start && pos < end : len > 0 && pos >= start && pos + len <= end) {
      pos += len
      continue
    }
    if (!placed && !pause && pos >= end) {
      if (lastText >= 0 && pos === start) out[lastText] = { ...out[lastText], text: out[lastText].text + insert }
      else out.push({ ...sp, text: insert })
      placed = true
    }
    out.push(sp)
    if (!pause) lastText = out.length - 1
    pos += len
  }
  if (!placed) {
    if (lastText >= 0) out[lastText] = { ...out[lastText], text: out[lastText].text + insert }
    else out.push({ text: insert })
  }
  return { ...seg, spans: normalize(out) }
}

// setText changes a segment's text to text, keeping the marks of what did
// not change (the common start and end of the two)
export function setText(seg: Segment, text: string): Segment {
  const old = plainText(seg)
  if (old === text) return seg
  let a = 0
  while (a < old.length && a < text.length && old[a] === text[a]) a++
  let b = 0
  while (b < old.length - a && b < text.length - a && old[old.length - 1 - b] === text[text.length - 1 - b]) b++
  return replaceText(seg, a, old.length - b, text.slice(a, text.length - b))
}

// sentences splits text after each sentence's end, as ssml.Sentences does
export function sentences(text: string): string[] {
  const t = text.split(/\s+/).filter(Boolean).join(' ')
  if (!t) return []
  const out: string[] = []
  const re = /([.!?…]+["')\]]*)\s+/g
  let last = 0
  for (let m = re.exec(t); m; m = re.exec(t)) {
    out.push(t.slice(last, m.index + m[1].length).trim())
    last = m.index + m[0].length
  }
  const rest = t.slice(last).trim()
  if (rest) out.push(rest)
  return out
}

// newSegmentId is an id no segment of n has (s1, s2…)
export function newSegmentId(n: Narration): string {
  const taken = new Set(n.segments.map((s) => s.id))
  for (let i = n.segments.length + 1; ; i++) if (!taken.has(`s${i}`)) return `s${i}`
}

// fromText is a narration of plain text, a segment per sentence (ids s1…)
export function fromText(text: string): Narration {
  return { segments: sentences(text).map((t, i) => ({ id: `s${i + 1}`, spans: [{ text: t }] })) }
}

// estimateMs is how long a segment takes to say before it has a clip: about
// 15 characters a second, its pauses and rate
export function estimateMs(seg: Segment): number {
  let ms = 0
  for (const sp of seg.spans) {
    if (sp.breakMs) ms += sp.breakMs
    else {
      const chars = (sp.alias ?? sp.text ?? '').length
      ms += (chars / 15) * 1000 * (100 / (100 + (sp.rate ?? 0)))
    }
  }
  return Math.max(400, Math.round(ms))
}
