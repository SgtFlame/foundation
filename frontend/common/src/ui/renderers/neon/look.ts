// The monitoring pages' look (forge 72c-1): thin luminous lines on the
// theme's own background. Its colours by what they mean, and its shapes.
// Pure, tested by look.test.ts. Glow belongs to the dark theme alone, and
// no state is told by colour alone: whoever draws one says it in words or
// by shape too.

export type Mode = 'light' | 'dark'
export type State = 'fine' | 'slow' | 'down' | 'noNews'

export interface Look {
  frame: string // the lines, and what is fine
  attention: string // amber: needs attention
  down: string // red, for down alone
  quiet: string // nothing heard
  ground: string // under a box that covers lines
  glow: number // how much light the lines give, 0 on the light theme
}

const looks: Record<Mode, Look> = {
  dark: { frame: '#27c4e0', attention: '#ffb02e', down: '#ff5a5f', quiet: '#8a97a3', ground: '#030708', glow: 1 },
  light: { frame: '#0a7f99', attention: '#a86200', down: '#d32f2f', quiet: '#66727c', ground: '#ffffff', glow: 0 },
}

export function lookOf(mode: string | undefined): Look {
  return looks[mode === 'dark' ? 'dark' : 'light']
}

export function stateOf(v: unknown): State | undefined {
  return v === 'fine' || v === 'slow' || v === 'down' || v === 'noNews' ? v : undefined
}

// A diagram's tone as a state
export function stateOfTone(tone: unknown, word?: unknown): State {
  if (tone === 'error') return 'down'
  if (tone === 'warning') return 'slow'
  return word === 'No news' ? 'noNews' : 'fine'
}

export function colorOf(look: Look, state: State | undefined): string {
  return state === 'down' ? look.down : state === 'slow' ? look.attention : state === 'noNews' ? look.quiet : look.frame
}

export const stateWord: Record<State, string> = { fine: 'Fine', slow: 'Attention', down: 'Down', noNews: 'No news' }

// Lines of charts, in a fixed order that is never cycled: checked for
// contrast and colour blindness, neighbours against each other, on the dark
// and light backgrounds. More lines than these are drawn quietly, in grey.
const lines: Record<Mode, readonly string[]> = {
  dark: ['#0fa3c2', '#d95926', '#9085e9', '#c98500', '#3987e5', '#d55181', '#008300'],
  light: ['#0089ab', '#eb6834', '#6250d6', '#c98500', '#2a78d6', '#e87ba4', '#008300'],
}

export function lineColors(mode: string | undefined): readonly string[] {
  return lines[mode === 'dark' ? 'dark' : 'light']
}

export function lineColor(mode: string | undefined, i: number, count: number): string {
  const all = lineColors(mode)
  return count <= all.length || i < all.length - 1 ? all[Math.min(i, all.length - 1)] : lookOf(mode).quiet
}

// The outline of a box whose top left and bottom right corners are cut,
// open between two points of its top edge where a title is set into it
export function outline(w: number, h: number, cut: number, gap?: [number, number]): string {
  const o = 0.5 // on the pixels' middle, so a line of 1 is sharp
  const r = w - o
  const b = h - o
  const c = Math.max(0, Math.min(cut, w / 2, h / 2))
  if (!gap || gap[1] <= gap[0] || gap[1] > w - 8) return `M${c} ${o}H${r}V${b - c}L${r - c} ${b}H${o}V${c}Z`
  return `M${gap[1]} ${o}H${r}V${b - c}L${r - c} ${b}H${o}V${c}L${c} ${o}H${Math.max(c, gap[0])}`
}

// The brighter pieces at its two cut corners
export function brackets(w: number, h: number, cut: number, arm: number): string {
  const r = w - 0.5
  const b = h - 0.5
  const c = Math.max(0, Math.min(cut, w / 2, h / 2))
  const x = Math.min(arm, w / 3)
  const y = Math.min(arm, h / 3)
  return `M0.5 ${c + y}V${c}L${c} 0.5H${c + x * 0.35}M${r} ${b - c - y}V${b - c}L${r - c} ${b}H${r - c - x}`
}

// A ring's segments: count arcs from start to end (degrees, 0 at the top)
export function segments(cx: number, cy: number, r: number, count: number, start: number, end: number, space: number): string[] {
  const at = (deg: number) => {
    const a = ((deg - 90) * Math.PI) / 180
    return `${(cx + r * Math.cos(a)).toFixed(2)} ${(cy + r * Math.sin(a)).toFixed(2)}`
  }
  const each = (end - start) / count
  return Array.from({ length: count }, (_, i) => `M${at(start + i * each + space / 2)}A${r} ${r} 0 0 1 ${at(start + (i + 1) * each - space / 2)}`)
}
