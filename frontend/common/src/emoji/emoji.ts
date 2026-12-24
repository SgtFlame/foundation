// Emoji by name and by search: what the picker (EmojiPicker.tsx) and
// :shortcode: typing share. The list itself (emojiData.ts) is a chunk of
// its own, loaded the first time an emoji is looked for. Kept free of React so
// yarn test runs it.

export interface Emoji {
  char: string
  group: number // an index of emojiGroups
  names: string[] // :names: without colons, Slack's first
  words: string[] // other words that find it
}

export const emojiGroups = [
  { title: 'Smileys', icon: '😀' },
  { title: 'People', icon: '👋' },
  { title: 'Nature', icon: '🐻' },
  { title: 'Food', icon: '🍎' },
  { title: 'Travel', icon: '🚗' },
  { title: 'Activities', icon: '⚽' },
  { title: 'Objects', icon: '💡' },
  { title: 'Symbols', icon: '❤️' },
  { title: 'Flags', icon: '🏁' },
]

export function parseEmoji(data: string): Emoji[] {
  return data.split('\n').map((line) => {
    const [char, group, names, words] = line.split('|')
    return { char, group: Number(group), names: names.split(' '), words: words ? words.split(' ') : [] }
  })
}

let all: readonly Emoji[] = []
let byName = new Map<string, string>()
let loading: Promise<readonly Emoji[]> | undefined

export function setEmoji(list: readonly Emoji[]) {
  all = list
  byName = new Map(list.flatMap((e) => e.names.map((n) => [n, e.char] as const)))
}

// loadEmoji fetches the list once; a failed fetch is tried again next time.
export function loadEmoji(): Promise<readonly Emoji[]> {
  loading ??= import('./emojiData.ts').then(
    (m) => {
      setEmoji(parseEmoji(m.emojiData))
      return all
    },
    (err: unknown) => {
      loading = undefined
      throw err
    },
  )
  return loading
}

// warmEmoji loads the list ahead of need. Without it typing still works,
// only no name is known yet.
export function warmEmoji() {
  loadEmoji().catch(() => {})
}

// loadedEmoji is the list as far as it is here: empty before loadEmoji.
export const loadedEmoji = () => all

function score(e: Emoji, q: string): number {
  let best = 9
  for (const n of e.names) {
    if (n === q) return 0
    if (n.startsWith(q)) best = Math.min(best, 1)
    else if (n.split(/[_-]/).some((p) => p.startsWith(q))) best = Math.min(best, 2)
    else if (n.includes(q)) best = Math.min(best, 5)
  }
  for (const w of e.words) {
    if (w === q) best = Math.min(best, 3)
    else if (w.startsWith(q)) best = Math.min(best, 4)
  }
  return best
}

// searchEmoji is what a query finds, best first: by name, then by the words
// about it. Every word of the query must match.
export function searchEmoji(query: string, limit = 8, list: readonly Emoji[] = all): Emoji[] {
  const whole = query.trim().toLowerCase().replace(/^:|:$/g, '')
  const parts = whole.split(/\s+/).filter(Boolean)
  if (parts.length === 0) return []
  const found: { e: Emoji; s: number; i: number }[] = []
  list.forEach((e, i) => {
    const s = Math.max(...parts.map((p) => score(e, p)))
    if (s < 9) found.push({ e, s, i })
  })
  found.sort((a, b) => a.s - b.s || a.i - b.i)
  return found.slice(0, limit).map((f) => f.e)
}

// emojiNamed is the emoji of a :name: (without its colons).
export const emojiNamed = (name: string): string | undefined => byName.get(name.toLowerCase())

const NAME = "[\\w+-]+"
// The colon must not follow a letter, a digit, a colon or a slash, so a time (10:30:15), a
// ratio or an address stays as typed
const closed = new RegExp(`(?:^|[^\\w:/]):(${NAME}):$`)
const anywhere = new RegExp(`:(${NAME}):`, 'g')
const open = /(?:^|[^\w:/]):([\w+-]{2,})$/

export interface Replacement {
  from: number // where the :name: starts in the text given
  char: string
}

// inCode is whether the text ends inside `code` or a fenced block.
export function inCode(before: string): boolean {
  if ((before.match(/^\s*```/gm)?.length ?? 0) % 2 === 1) return true
  const line = before.slice(before.lastIndexOf('\n') + 1)
  return (line.match(/`/g)?.length ?? 0) % 2 === 1
}

// closedShortcode is the :name: the text ends with, when it names an emoji.
export function closedShortcode(before: string): Replacement | undefined {
  const m = closed.exec(before)
  const char = m && emojiNamed(m[1])
  if (!char || inCode(before)) return undefined
  return { from: before.length - m[1].length - 2, char }
}

// openShortcode is the :nam being typed at the end of the text, from two
// letters on (":)" and ":D" are left alone), with where it starts.
export function openShortcode(before: string): { from: number; query: string } | undefined {
  const m = open.exec(before)
  if (!m || inCode(before)) return undefined
  return { from: before.length - m[1].length - 1, query: m[1] }
}

// expandShortcodes puts the emoji in place of every :name: in a text, such
// as one that was pasted; code and names nobody knows stay as they are.
export function expandShortcodes(text: string): string {
  return text
    .split(/(```[\s\S]*?(?:```|$)|`[^`\n]*`)/)
    .map((part, i) => {
      if (i % 2 === 1) return part
      let end = -1 // where the last emoji's :name: ended, so :a::b: is two
      return part.replace(anywhere, (whole: string, name: string, at: number) => {
        const char = at === 0 || at === end || !/[\w:/]/.test(part[at - 1]) ? emojiNamed(name) : undefined
        if (char) end = at + whole.length
        return char ?? whole
      })
    })
    .join('')
}

// replaceAt puts an emoji where a shortcode was and gives the new caret.
export function replaceAt(text: string, from: number, to: number, char: string): { text: string; caret: number } {
  return { text: text.slice(0, from) + char + text.slice(to), caret: from + char.length }
}

// The emoji this browser picked last, newest first
const RECENT = 'foundation.emoji.recent'
export const RECENTS = 18

export function recentEmoji(): string[] {
  try {
    const v: unknown = JSON.parse(localStorage.getItem(RECENT) ?? '[]')
    return Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string').slice(0, RECENTS) : []
  } catch {
    return []
  }
}

export function pickedEmoji(char: string) {
  try {
    localStorage.setItem(RECENT, JSON.stringify([char, ...recentEmoji().filter((c) => c !== char)].slice(0, RECENTS)))
  } catch {
    // private windows keep none
  }
}
