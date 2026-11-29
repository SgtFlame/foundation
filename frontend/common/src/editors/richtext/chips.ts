// Smart chips (forge 35b-4): inline atoms {kind, entity, id, label, date}
// for a person (user), a date, or a record (a docs page, a CRM contact, a
// task) whose title the editor shows live. The derived Markdown writes a
// record's chip as a workbench: link with its title, so the model can follow
// it, a person's as @name and a date as its text; the server's twin is
// backend/features/text/prosemirror/Chips.go, so keep the two in step.
// Typing @ offers chips (atQuery, chipChoices).
//
// Pure, so `yarn test` runs it without a browser.

export type ChipKind = 'user' | 'date' | 'record'

export interface ChipAttrs {
  kind: ChipKind
  entity?: string
  id?: string
  label?: string
  date?: string // a date chip's day, YYYY-MM-DD
}

// What the @ menu offers: a person, a record (a page, a contact), or a date
export interface ChipChoice extends ChipAttrs {
  icon?: string
  detail?: string // a second line, such as a record's type
}

const enc = (s: string) => encodeURIComponent(s).replace(/%3A/gi, ':').replace(/%40/g, '@')

// The workbench: link a record's chip opens; undefined for any other chip
export function chipHref(a: ChipAttrs): string | undefined {
  if (a.kind !== 'record' || !a.entity || !a.id) return undefined
  return `workbench:${enc(a.entity)}/${enc(a.id)}`
}

// A chip as plain text
export function chipText(a: ChipAttrs): string {
  if (a.kind === 'user') return `@${a.label || a.id || ''}`
  if (a.kind === 'date') return a.label || a.date || ''
  return a.label || a.id || ''
}

const special = /[\\`*_{}[\]()#+\-.!|<>~]/g

// A chip in the derived Markdown
export function chipMarkdown(a: ChipAttrs): string {
  const href = chipHref(a)
  if (href) return `[${(a.label || 'Untitled').replace(/[[\]]/g, (c) => `\\${c}`)}](${href})`
  return chipText(a).replace(special, (c) => `\\${c}`)
}

// The @ the caret is after in a textblock's text before it, with what was
// typed since (letters, digits, spaces, - and :, up to 30), or null
export function atQuery(before: string): string | null {
  const m = /(?:^|\s)@([\p{L}\p{N} :-]{0,30})$/u.exec(before)
  if (!m || m[1].startsWith(' ') || m[1].endsWith('  ')) return null
  return m[1]
}

const day = (d: Date) => `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
const plusDays = (d: Date, n: number) => new Date(d.getFullYear(), d.getMonth(), d.getDate() + n)

// The label of a date chip: Mon, Dec 1, 2026
export function dateLabel(iso: string): string {
  const [y, m, d] = iso.split('-').map(Number)
  if (!y || !m || !d) return iso
  return new Date(y, m - 1, d).toLocaleDateString('en-US', { weekday: 'short', month: 'short', day: 'numeric', year: 'numeric' })
}

// The dates @ offers: a date typed as YYYY-MM-DD, today, tomorrow and next
// Monday, each day once
export function dateChoices(today: Date, query: string): ChipChoice[] {
  const nextMonday = plusDays(today, ((8 - today.getDay()) % 7) || 7)
  const out: ChipChoice[] = [
    { kind: 'date', date: day(today), label: dateLabel(day(today)), detail: 'Today', icon: 'event' },
    { kind: 'date', date: day(plusDays(today, 1)), label: dateLabel(day(plusDays(today, 1))), detail: 'Tomorrow', icon: 'event' },
    { kind: 'date', date: day(nextMonday), label: dateLabel(day(nextMonday)), detail: 'Next Monday', icon: 'event' },
  ]
  const typed = /^(\d{4})-(\d{2})-(\d{2})$/.exec(query.trim())
  if (typed) {
    const d = new Date(Number(typed[1]), Number(typed[2]) - 1, Number(typed[3]))
    if (!Number.isNaN(d.getTime()) && day(d) === typed[0]) out.unshift({ kind: 'date', date: typed[0], label: dateLabel(typed[0]), detail: 'Date', icon: 'event' })
  }
  return out.filter((c, i) => out.findIndex((o) => o.date === c.date) === i) // tomorrow may be next Monday
}

// What @query offers, best first: people, then records, then dates, those
// whose label starts with the query before those containing it; at most
// limit
export function chipChoices(query: string, people: ChipChoice[], records: ChipChoice[], today: Date, limit = 8): ChipChoice[] {
  const q = query.trim().toLowerCase()
  const dates = dateChoices(today, query)
  const all = [...people, ...records, ...dates]
  if (!q) return all.slice(0, limit)
  const words = (c: ChipChoice) => [c.label ?? '', c.detail ?? ''].join(' ').toLowerCase()
  const starts = all.filter((c) => (c.label ?? '').toLowerCase().startsWith(q) || (c.kind === 'date' && (c.detail ?? '').toLowerCase().startsWith(q)) || (c.date && c.date === query.trim()))
  const has = all.filter((c) => !starts.includes(c) && words(c).includes(q))
  return [...starts, ...has].slice(0, limit)
}
