// Finding a quoted passage in a Markdown text (forge 68t-1), for
// MarkdownText's highlight.

// Where a passage is in a text: its occurrence nearest the line (from 1)
export function findPassage(text: string, passage: string, line?: number): { from: number; to: number } | undefined {
  if (!passage) return undefined
  let best: number | undefined
  let bestDistance = Infinity
  for (let at = text.indexOf(passage); at >= 0; at = text.indexOf(passage, at + 1)) {
    const distance = line ? Math.abs(text.slice(0, at).split('\n').length - line) : 0
    if (distance < bestDistance) {
      best = at
      bestDistance = distance
    }
    if (!line) break
  }
  return best === undefined ? undefined : { from: best, to: best + passage.length }
}
