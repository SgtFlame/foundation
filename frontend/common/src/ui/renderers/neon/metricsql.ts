// MetricsQL in Monaco (forge 72c-2): a tokenizer, completion of metrics (by
// what they say), their labels and values, and a marker where the store
// stopped reading.

import * as monaco from 'monaco-editor'
import type { Metric } from './question.ts'

export const languageId = 'metricsql'

export interface Names {
  metrics: () => Metric[]
  values: (metric: string, label: string) => Promise<{ value: string; name: string }[]>
}

const sources = new Map<string, Names>()

export function provideNames(model: monaco.editor.ITextModel, names: Names): () => void {
  const key = model.uri.toString()
  sources.set(key, names)
  return () => {
    if (sources.get(key) === names) sources.delete(key)
  }
}

const FUNCTIONS: [string, string][] = [
  ['sum', 'All of them together'], ['avg', 'Their average'], ['max', 'The highest'], ['min', 'The lowest'], ['count', 'How many series'], ['topk', 'The k highest: topk(5, …)'],
  ['rate', 'A second, of a counter: rate(…[$every])'], ['increase', 'How much a counter rose: increase(…[$every])'], ['histogram_quantile', 'Of a histogram, by vmrange: histogram_quantile(0.95, …)'],
  ['avg_over_time', 'A gauge averaged over a while'], ['max_over_time', 'The highest over a while'], ['last_over_time', 'The last figure in a while'], ['delta', 'How far a gauge moved'],
  ['label_set', 'Names a line'], ['clamp_max', 'At most'], ['abs', 'Without its sign'], ['default', 'In place of nothing: … default 0'],
]

let registered = false

export function registerMetricsQL() {
  if (registered) return
  registered = true
  monaco.languages.register({ id: languageId })
  monaco.languages.setLanguageConfiguration(languageId, {
    comments: { lineComment: '#' },
    brackets: [['{', '}'], ['(', ')'], ['[', ']']],
    autoClosingPairs: [{ open: '{', close: '}' }, { open: '(', close: ')' }, { open: '[', close: ']' }, { open: '"', close: '"', notIn: ['string'] }],
  })
  monaco.languages.setMonarchTokensProvider(languageId, {
    keywords: ['by', 'without', 'on', 'ignoring', 'group_left', 'group_right', 'offset', 'and', 'or', 'unless', 'default', 'if', 'ifnot', 'keep_metric_names', 'limit'],
    tokenizer: {
      root: [
        [/#.*$/, 'comment'],
        [/"/, 'string', '@text'],
        [/\$[a-z]+/, 'variable.predefined'],
        [/axiom_\w+/, 'type'],
        [/[A-Za-z_]\w*(?=\s*\()/, { cases: { '@keywords': 'keyword', '@default': 'function' } }],
        [/[A-Za-z_]\w*(?=\s*(=|!|=~))/, 'variable'],
        [/[A-Za-z_]\w*/, { cases: { '@keywords': 'keyword', '@default': 'identifier' } }],
        [/\d+(\.\d+)?([a-zA-Z]+)?/, 'number'],
        [/[{}()[\]]/, '@brackets'],
        [/=~|!~|!=|==|[-+*/%^<>=]/, 'operator'],
      ],
      text: [[/[^\\"]+/, 'string'], [/\\./, 'string.escape'], [/"/, 'string', '@pop']],
    },
  })
  monaco.languages.registerCompletionItemProvider(languageId, {
    triggerCharacters: ['{', ',', '=', '"', '(', '_', '$'],
    async provideCompletionItems(model, position) {
      const names = sources.get(model.uri.toString())
      if (!names) return { suggestions: [] }
      const before = model.getValueInRange({ startLineNumber: 1, startColumn: 1, endLineNumber: position.lineNumber, endColumn: position.column })
      const items = await fits(before, names)
      return {
        suggestions: items.map(({ back, ...item }, i) => ({
          ...item, range: new monaco.Range(position.lineNumber, position.column - back, position.lineNumber, position.column), sortText: String(i).padStart(4, '0'),
        })),
      }
    },
  })
}

type Item = Omit<monaco.languages.CompletionItem, 'range'> & { back: number } // characters before the cursor it takes the place of

const Kind = monaco.languages.CompletionItemKind
const base = (name: string) => name.replace(/_(bucket|count|sum)$/, '')

async function fits(before: string, names: Names): Promise<Item[]> {
  const word = /\$?\w*$/.exec(before)![0]
  const all = names.metrics()
  const known = (name: string) => all.find((m) => m.name === name || m.name === base(name))
  const inside = /(axiom_\w+)\s*\{([^}]*)$/.exec(before)
  if (inside) {
    const metric = known(inside[1])
    const value = /(\w+)\s*(?:=~|!~|!=|=)\s*("?[^",]*)$/.exec(inside[2])
    if (value && metric) {
      return (await names.values(metric.name, value[1])).map((v) => ({
        label: v.name === v.value ? v.value : { label: v.name, description: v.value }, filterText: JSON.stringify(v.value) + v.name, kind: Kind.Value, insertText: JSON.stringify(v.value), back: value[2].length,
      }))
    }
    return (metric?.labels ?? []).map((l) => ({ label: l, kind: Kind.Field, insertText: `${l}=`, back: word.length }))
  }
  if (/\b(by|without)\s*\([^)]*$/.test(before)) {
    const used = [...before.matchAll(/axiom_\w+/g)].map((m) => known(m[0]))
    const labels = [...new Set(used.flatMap((m) => m?.labels ?? []))]
    return [...labels, 'vmrange'].map((l) => ({ label: l, kind: Kind.Field, insertText: l, back: word.length }))
  }
  if (/\[[^\]]*$/.test(before)) {
    return ['$every', '$range', '5m', '1h', '1d'].map((l) => ({ label: l, documentation: l === '$every' ? 'The stretch between two points' : l === '$range' ? 'All the time shown' : undefined, kind: Kind.Constant, insertText: l, back: word.length }))
  }
  return [
    ...all.map((m) => ({ label: { label: m.name, description: m.kind }, detail: m.help, filterText: `${m.name} ${m.help}`, kind: Kind.Variable, insertText: m.kind === 'histogram' ? `${m.name}_bucket` : m.name, back: word.length })),
    ...FUNCTIONS.map(([f, what]) => ({ label: f, detail: what, kind: Kind.Function, insertText: f === 'default' ? 'default ' : `${f}(`, back: word.length })),
  ]
}

export function markProblem(model: monaco.editor.ITextModel, problem?: { message: string; position?: number }) {
  if (!problem) return monaco.editor.setModelMarkers(model, languageId, [])
  const size = model.getValueLength()
  const at = problem.position ?? 0
  const from = model.getPositionAt(Math.min(at, Math.max(0, size - 1)))
  const to = model.getPositionAt(problem.position === undefined ? size : Math.min(size, at + 1))
  monaco.editor.setModelMarkers(model, languageId, [{ severity: monaco.MarkerSeverity.Error, message: problem.message, startLineNumber: from.lineNumber, startColumn: from.column, endLineNumber: to.lineNumber, endColumn: to.column }])
}
