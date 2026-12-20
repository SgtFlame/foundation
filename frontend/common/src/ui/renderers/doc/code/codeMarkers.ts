// doc.code's markers (forge 23e-4b): the pure part, turning the prop's
// findings into Monaco's marker data. Monaco's MarkerSeverity values are
// fixed (Hint 1, Info 2, Warning 4, Error 8), so this needs no import.

export interface CodeMarker {
  line?: number
  column?: number
  endLine?: number
  endColumn?: number
  severity?: string
  message?: string
  code?: string
}

export interface MarkerData {
  startLineNumber: number
  startColumn: number
  endLineNumber: number
  endColumn: number
  severity: number
  message: string
  code?: string
  source?: string
}

const severities: Record<string, number> = { hint: 1, info: 2, warning: 4, error: 8 }

const pos = (v: unknown, d: number) => (typeof v === 'number' && Number.isFinite(v) && v >= 1 ? Math.floor(v) : d)

// Findings as markers: a finding without a line is dropped, one without an
// end ends where it starts (Monaco then underlines the word there), and an
// end before the start is moved to it
export function toMarkers(list: unknown, source = ''): MarkerData[] {
  if (!Array.isArray(list)) return []
  const out: MarkerData[] = []
  for (const raw of list) {
    if (!raw || typeof raw !== 'object') continue
    const m = raw as CodeMarker
    const line = pos(m.line, 0)
    if (!line) continue
    const column = pos(m.column, 1)
    let endLine = pos(m.endLine, line)
    let endColumn = pos(m.endColumn, column)
    if (endLine < line || (endLine === line && endColumn < column)) {
      endLine = line
      endColumn = column
    }
    out.push({
      startLineNumber: line,
      startColumn: column,
      endLineNumber: endLine,
      endColumn,
      severity: severities[(m.severity ?? '').toLowerCase()] ?? severities.warning,
      message: String(m.message ?? ''),
      ...(m.code ? { code: String(m.code) } : {}),
      ...(source ? { source } : {}),
    })
  }
  return out
}
