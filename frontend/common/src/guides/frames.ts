// What the live connection's frames say a guide did (forge 170k-3): the
// commands sent since a mark, by this browser or by a server-driven page's
// handler for it (ui.sent, forge 170k-2). Pure over recorded frames, so
// yarn test runs it on recorded sequences.

export interface FrameLike {
  seq: number
  direction: 'in' | 'out'
  type: string
  text?: string
}

// subset tells whether every value of want is in got (objects compared by key)
export function subset(want: unknown, got: unknown): boolean {
  if (want && typeof want === 'object' && !Array.isArray(want)) {
    if (!got || typeof got !== 'object') return false
    return Object.entries(want).every(([k, v]) => subset(v, (got as Record<string, unknown>)[k]))
  }
  return JSON.stringify(want) === JSON.stringify(got)
}

function parse(f: FrameLike): Record<string, unknown> | undefined {
  if (!f.text) return undefined
  try {
    const v = JSON.parse(f.text) as unknown
    return v && typeof v === 'object' ? (v as Record<string, unknown>) : undefined
  } catch {
    return undefined
  }
}

// sentIn tells whether command went out after since: sent by this browser,
// or by a page's handler (a ui.sent frame, whose args are left out when
// long, so only the command is matched then).
export function sentIn(frames: readonly FrameLike[], command: string, args: Record<string, unknown> | undefined, since: number): boolean {
  return frames.some((f) => {
    if (f.seq <= since) return false
    const isSent = f.direction === 'in' && f.type === 'ui.sent'
    const isCommand = f.direction === 'out' && f.type === 'command'
    if (!isSent && !isCommand) return false
    const frame = parse(f)
    if (!frame || frame.command !== command) return false
    if (!args) return true
    if (isSent && frame.args === undefined) return true
    return subset(args, frame.args)
  })
}

// Made is a command a run sent that was accepted, with its target (a new
// record's from its ack).
export interface Made {
  command: string
  target: string
  args?: Record<string, unknown>
}

// madeSince lists the accepted commands sent after since, in order: this
// browser's once acknowledged (a rejected or unanswered one is left out),
// and its pages' handlers' (ui.sent comes only for accepted ones).
export function madeSince(frames: readonly FrameLike[], since: number): Made[] {
  const pending = new Map<string, { made: Made; seq: number }>()
  const out: { made: Made; seq: number }[] = []
  for (const f of frames) {
    if (f.seq <= since) continue
    const frame = parse(f)
    if (!frame) continue
    const args = frame.args && typeof frame.args === 'object' ? (frame.args as Record<string, unknown>) : undefined
    if (f.direction === 'out' && f.type === 'command' && typeof frame.id === 'string' && typeof frame.command === 'string') {
      pending.set(frame.id, { made: { command: frame.command, target: String(frame.target ?? ''), args }, seq: f.seq })
    } else if (f.direction === 'in' && f.type === 'ack' && typeof frame.id === 'string') {
      const p = pending.get(frame.id)
      if (!p) continue
      pending.delete(frame.id)
      if (typeof frame.target === 'string' && frame.target) p.made.target = frame.target
      out.push(p)
    } else if (f.direction === 'in' && f.type === 'ui.sent' && typeof frame.command === 'string') {
      out.push({ made: { command: frame.command, target: String(frame.target ?? ''), args }, seq: f.seq })
    }
  }
  return out.sort((a, b) => a.seq - b.seq).map((o) => o.made)
}
