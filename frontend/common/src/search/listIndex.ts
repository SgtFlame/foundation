// A keyword index over one list held in the browser (forge 89i,
// documentation/ListSearch.md): BM25 over each item's title, keywords and
// text, made for finding an item while typing. A word also matches the
// start of a longer one, another form of it, a part of it, and, when nothing
// else does, one with a letter wrong, each counting less than the word itself.

export interface SearchDoc {
  id: string
  title: string
  keywords?: string // ids, tags, owners: more telling than prose
  text?: string // descriptions and the rest
}

const k1 = 1.2
const b = 0.75
const weights = { title: 4, keywords: 2, text: 1 }

// words are a text's words in lower case without accents, camelCase and
// punctuation split
export function words(text: string): string[] {
  return text
    .replace(/(\p{Ll}|\p{N})(\p{Lu})/gu, '$1 $2')
    .normalize('NFKD')
    .replace(/\p{M}/gu, '')
    .toLowerCase()
    .split(/[^\p{L}\p{N}]+/u)
    .filter(Boolean)
}

// Whether two words differ by one letter: changed, missing, added, or two
// beside each other swapped
function oneOff(a: string, b: string): boolean {
  if (Math.abs(a.length - b.length) > 1) return false
  let i = 0
  while (i < a.length && a[i] === b[i]) i++
  const rest = (s: string, n: number) => s.slice(i + n)
  return (
    rest(a, 1) === rest(b, 1) || rest(a, 1) === rest(b, 0) || rest(a, 0) === rest(b, 1) ||
    (a[i] === b[i + 1] && a[i + 1] === b[i] && rest(a, 2) === rest(b, 2))
  )
}

// How well a word of an item answers a word that was typed, 0 to 1
function likeness(typed: string, word: string): number {
  if (typed === word) return 1
  if (word.startsWith(typed)) return 0.8
  // roles and role, invoicing and invoice
  let same = 0
  while (same < typed.length && typed[same] === word[same]) same++
  if (same >= 4 && same >= Math.min(typed.length, word.length) - 1 && Math.max(typed.length, word.length) - same <= 4) return 0.7
  // A script written without spaces has whole phrases as words
  if ((typed.length >= 3 || /[^\p{ASCII}]/u.test(typed)) && word.includes(typed)) return 0.4
  return 0
}

interface Entry {
  id: string
  words: Map<string, number> // how often, weighted by where
  length: number
}

export class ListIndex {
  private entries: Entry[]
  private vocabulary: Set<string>
  private average: number

  constructor(docs: readonly SearchDoc[]) {
    this.vocabulary = new Set()
    this.entries = docs.map((d) => {
      const entry: Entry = { id: d.id, words: new Map(), length: 0 }
      for (const part of ['title', 'keywords', 'text'] as const) {
        for (const w of words(d[part] ?? '')) {
          entry.words.set(w, (entry.words.get(w) ?? 0) + weights[part])
          entry.length += weights[part]
          this.vocabulary.add(w)
        }
      }
      return entry
    })
    this.average = this.entries.reduce((n, e) => n + e.length, 0) / (this.entries.length || 1) || 1
  }

  // search is the ids of the items that have every word typed, best first,
  // else of those that have any; items as good as each other keep their order
  search(query: string): string[] {
    const typed = [...new Set(words(query))]
    const scores = new Map<string, { score: number; matched: number }>()
    for (const t of typed) {
      const like = new Map<string, number>()
      for (const w of this.vocabulary) {
        const l = likeness(t, w)
        if (l > 0) like.set(w, l)
      }
      if (like.size === 0 && t.length >= 4) {
        for (const w of this.vocabulary) if (w.length >= 4 && oneOff(t, w)) like.set(w, 0.3)
      }
      const found: { id: string; tf: number; length: number }[] = []
      for (const e of this.entries) {
        let tf = 0
        for (const [w, n] of e.words) tf += n * (like.get(w) ?? 0)
        if (tf > 0) found.push({ id: e.id, tf, length: e.length })
      }
      const idf = Math.log(1 + (this.entries.length - found.length + 0.5) / (found.length + 0.5))
      for (const f of found) {
        const s = scores.get(f.id) ?? { score: 0, matched: 0 }
        s.score += (idf * f.tf * (k1 + 1)) / (f.tf + k1 * (1 - b + (b * f.length) / this.average))
        s.matched++
        scores.set(f.id, s)
      }
    }
    const all = this.entries.flatMap((e) => {
      const s = scores.get(e.id)
      return s ? [{ id: e.id, ...s }] : []
    })
    const whole = all.filter((s) => s.matched === typed.length)
    return (whole.length ? whole : all).sort((x, y) => y.score - x.score).map((s) => s.id)
  }
}

// fuse joins two rankings by Reciprocal Rank Fusion, as the server's
// retrieval does: what both found comes before what only one did
export function fuse(keyword: readonly string[], meaning: readonly string[], k = 60): string[] {
  const scores = new Map<string, number>()
  for (const list of [keyword, meaning]) {
    list.forEach((id, i) => scores.set(id, (scores.get(id) ?? 0) + 1 / (k + i + 1)))
  }
  return [...scores].sort((a, b) => b[1] - a[1]).map(([id]) => id)
}

const near = 0.9 // of the best score, as the server keeps
const mostFound = 10

// closest joins the matches by meaning of a long list's parts, asked about
// in several requests: the scores compare, being of the same query
export function closest(parts: readonly (readonly { id: string; score: number }[])[]): string[] {
  const all = parts.flat().sort((a, b) => b.score - a.score)
  return all.filter((m) => m.score >= all[0].score * near).slice(0, mostFound).map((m) => m.id)
}
