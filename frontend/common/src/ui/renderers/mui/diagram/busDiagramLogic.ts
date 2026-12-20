// mui.busDiagram's pure part (forge 23e-5b): the props the server sends,
// made safe to draw. Tested by busDiagramLogic.test.ts.

export type Tone = 'default' | 'info' | 'success' | 'warning' | 'error'

export interface BusNode {
  id: string
  label: string
  caption: string
  tone: Tone
  progress?: number // 0 to 100, none when left out
  active: boolean
  icon?: string
}

const TONES: Tone[] = ['default', 'info', 'success', 'warning', 'error']

export function toneOf(v: unknown): Tone {
  return TONES.includes(v as Tone) ? (v as Tone) : 'default'
}

export function progressOf(v: unknown): number | undefined {
  const n = typeof v === 'number' ? v : typeof v === 'string' && v.trim() !== '' ? Number(v) : NaN
  if (!Number.isFinite(n)) return undefined
  return Math.max(0, Math.min(100, n))
}

const text = (v: unknown) => (v === undefined || v === null ? '' : String(v))

// The boxes in order; one without an id is left out, a repeated id kept once
export function nodesOf(v: unknown): BusNode[] {
  if (!Array.isArray(v)) return []
  const seen = new Set<string>()
  const out: BusNode[] = []
  for (const raw of v) {
    if (!raw || typeof raw !== 'object') continue
    const r = raw as Record<string, unknown>
    const id = text(r.id)
    if (id === '' || seen.has(id)) continue
    seen.add(id)
    out.push({
      id,
      label: text(r.label) || id,
      caption: text(r.caption),
      tone: toneOf(r.tone),
      progress: progressOf(r.progress),
      active: r.active === true,
      icon: r.icon ? text(r.icon) : undefined,
    })
  }
  return out
}

// The theme palette entry a tone draws with
export function paletteOf(tone: Tone): 'grey' | 'info' | 'success' | 'warning' | 'error' {
  return tone === 'default' ? 'grey' : tone
}

// What a screen reader hears for a box
export function spokenOf(n: BusNode): string {
  const parts = [n.label]
  if (n.caption) parts.push(n.caption)
  if (n.progress !== undefined) parts.push(`${Math.round(n.progress)}%`)
  return parts.join(', ')
}
