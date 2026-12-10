// variableText: the pure logic of mui.variableInput (forge 50b-1), a text
// field whose value may hold {{ expressions }} over a workflow's data
// ($json, $trigger, $node["Name"].json, $vars). Kept apart from React so
// node --test can check it.

export interface Variable {
  path: string
  label?: string
  group?: string
  sample?: unknown
}

export interface Token {
  kind: 'text' | 'expr'
  text: string // for expr: the expression without its braces, trimmed
  start: number
  end: number
}

// tokenize splits a value into plain text and {{ expressions }}; an
// unclosed {{ stays text
export function tokenize(value: string): Token[] {
  const out: Token[] = []
  let i = 0
  while (i < value.length) {
    const open = value.indexOf('{{', i)
    if (open < 0) break
    const close = value.indexOf('}}', open + 2)
    if (close < 0) break
    if (open > i) out.push({ kind: 'text', text: value.slice(i, open), start: i, end: open })
    out.push({ kind: 'expr', text: value.slice(open + 2, close).trim(), start: open, end: close + 2 })
    i = close + 2
  }
  if (i < value.length) out.push({ kind: 'text', text: value.slice(i), start: i, end: value.length })
  return out
}

// expressionsIn gives the distinct expressions a value holds, in order
export function expressionsIn(value: string): string[] {
  const seen: string[] = []
  for (const t of tokenize(value)) if (t.kind === 'expr' && t.text && !seen.includes(t.text)) seen.push(t.text)
  return seen
}

// insideExpression is the expression the caret is in, if any: inserting
// there replaces it rather than nesting braces
export function insideExpression(value: string, caret: number): Token | undefined {
  return tokenize(value).find((t) => t.kind === 'expr' && caret > t.start && caret < t.end)
}

// insertVariable puts {{ path }} at the caret (or over the selection, or
// in place of the expression the caret is in) and gives the new value and
// where the caret goes
export function insertVariable(value: string, start: number, end: number, path: string): { value: string; caret: number } {
  const inside = start === end ? insideExpression(value, start) : undefined
  if (inside) {
    start = inside.start
    end = inside.end
  }
  const piece = `{{ ${path} }}`
  return { value: value.slice(0, start) + piece + value.slice(end), caret: start + piece.length }
}

// groupVariables keeps the variables' order, grouped by group in the order
// each group first appears ("" for ungrouped, which comes first)
export function groupVariables(vars: Variable[]): { group: string; items: Variable[] }[] {
  const groups: { group: string; items: Variable[] }[] = []
  for (const v of vars) {
    const g = v.group ?? ''
    let entry = groups.find((x) => x.group === g)
    if (!entry) {
      entry = { group: g, items: [] }
      if (g === '') groups.unshift(entry)
      else groups.push(entry)
    }
    entry.items.push(v)
  }
  return groups
}

// filterVariables narrows by what is typed in the menu's search box,
// matching the path, label or group
export function filterVariables(vars: Variable[], query: string): Variable[] {
  const q = query.trim().toLowerCase()
  if (!q) return vars
  return vars.filter((v) => v.path.toLowerCase().includes(q) || !!v.label?.toLowerCase().includes(q) || !!v.group?.toLowerCase().includes(q))
}

// sampleText shows a sample value in one short line
export function sampleText(v: unknown, max = 40): string {
  if (v === undefined) return ''
  const s = typeof v === 'string' ? v : JSON.stringify(v)
  if (s === undefined) return ''
  return s.length > max ? s.slice(0, max - 1) + '…' : s
}
