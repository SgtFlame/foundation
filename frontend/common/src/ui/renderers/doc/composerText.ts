// chat.composer's text logic (forge 26d-2), kept free of React so it is
// tested with node --test: which token the caret is in, the suggestions
// for it, completing it, and the mentions a sent text holds.

export interface Mentionable {
  id: string // a user id, or agent:<id>
  name: string // what follows @, without spaces: ana, support-agent
  label?: string // the shown name: Ana Lima
  kind?: string // user, agent
}

const text = (v: unknown) => (typeof v === 'string' && v ? v : undefined)

// mentionables reads the mentions prop
export function mentionables(v: unknown): Mentionable[] {
  if (!Array.isArray(v)) return []
  return v
    .map((x) => x as Record<string, unknown>)
    .filter((x) => x && (typeof x.id === 'string' || typeof x.id === 'number') && typeof x.name === 'string')
    .map((x) => ({ id: String(x.id), name: String(x.name).replace(/\s+/g, ''), label: text(x.label), kind: text(x.kind) }))
}

// Token is the word the caret ends, @ana, with where it starts.
export interface Token {
  query: string
  start: number // index of @
  end: number // the caret
}

// tokenAt finds the mention the caret is at the end of: @
// at the start of the text or after a space, then word characters.
export function tokenAt(text: string, caret: number): Token | undefined {
  const before = text.slice(0, caret)
  const m = /(?:^|\s)@([\w.-]*)$/.exec(before)
  if (!m) return undefined
  return { query: m[1], start: caret - m[1].length - 1, end: caret }
}

// suggestMentions lists what completes a token, best first, at most limit.
export function suggestMentions(people: readonly Mentionable[], query: string, limit = 8): Mentionable[] {
  const q = query.toLowerCase()
  const scored = people
    .map((p) => {
      const name = p.name.toLowerCase()
      const label = (p.label ?? '').toLowerCase()
      const score = name.startsWith(q) ? 0 : label.startsWith(q) ? 1 : name.includes(q) || label.includes(q) ? 2 : -1
      return { p, score }
    })
    .filter((s) => s.score >= 0)
  scored.sort((a, b) => a.score - b.score || a.p.name.localeCompare(b.p.name))
  return scored.slice(0, limit).map((s) => s.p)
}

// complete replaces the token with what was chosen, followed by a space,
// and gives the new text and caret.
export function complete(text: string, token: Token, insert: string): { text: string; caret: number } {
  const next = text.slice(0, token.start) + insert + ' ' + text.slice(token.end).replace(/^ /, '')
  return { text: next, caret: token.start + insert.length + 1 }
}

// mentionsIn are the ids of the people a text mentions by @name, once
// each, in order; a name nobody has is plain text.
export function mentionsIn(text: string, people: readonly Mentionable[]): string[] {
  const byName = new Map(people.map((p) => [p.name.toLowerCase(), p.id]))
  const out: string[] = []
  for (const m of text.matchAll(/(^|\s)@([\w.-]+)/g)) {
    const name = m[2].replace(/[.-]+$/, '').toLowerCase()
    const id = byName.get(name)
    if (id && !out.includes(id)) out.push(id)
  }
  return out
}

// mentionedPeople is who of people the text mentions that may be away:
// users, not agents, but for those in except, with their shown names
// (forge 26l-3d: the away banner over the composer).
export function mentionedPeople(text: string, people: readonly Mentionable[], except: readonly string[] = []): { user: string; name?: string }[] {
  const byId = new Map(people.map((p) => [p.id, p]))
  return mentionsIn(text, people)
    .filter((id) => !id.startsWith('agent:') && byId.get(id)?.kind !== 'agent' && !except.includes(id))
    .map((id) => ({ user: id, name: byId.get(id)?.label ?? byId.get(id)?.name }))
}

// Throttle says whether a typing signal is due: at most one per interval
// while typing goes on.
export function typingDue(last: number, now: number, interval = 3000): boolean {
  return now - last >= interval
}
