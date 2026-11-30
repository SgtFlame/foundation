// The @ member menu of mui.textField (forge 30e): which mention the caret is
// typing, and the text after one is picked. Pure, so `yarn test` covers it.

export interface Mentionable {
  value: string
  label?: string
}

export interface MentionQuery {
  // where the @ is, and what has been typed after it
  start: number
  query: string
}

// The mention being typed before the caret: an @ at the start or after
// whitespace, followed by letters, digits or dots, with nothing else between
// it and the caret
export function mentionQuery(text: string, caret: number): MentionQuery | undefined {
  const before = text.slice(0, caret)
  const m = /(^|\s)@([\p{L}\p{N}._-]*)$/u.exec(before)
  if (!m) return undefined
  return { start: before.length - m[2].length - 1, query: m[2] }
}

// The options whose label or value contains the query, as typed (any case)
export function mentionOptions(options: Mentionable[], query: string, limit = 8): Mentionable[] {
  const q = query.toLowerCase()
  return options.filter((o) => q === '' || (o.label ?? o.value).toLowerCase().includes(q) || o.value.toLowerCase().includes(q)).slice(0, limit)
}

// The text with the typed @query replaced by @<value> and a space, and where
// the caret goes
export function pickMention(text: string, caret: number, q: MentionQuery, value: string): { text: string; caret: number } {
  const inserted = `@${value} `
  return { text: text.slice(0, q.start) + inserted + text.slice(caret), caret: q.start + inserted.length }
}
