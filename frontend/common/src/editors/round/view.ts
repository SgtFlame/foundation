// What the Debug round tab shows (forge 15l), worked out from what the
// server kept of the round

import type { DebugRoundResponse, DebugRun, ModelCall } from '../../services/Conversation.ts'
import type { Step } from '../../services/Cognition.ts'
import type { CapturedMessage, CapturedTool } from '../../services/Usage.ts'

export interface Part {
  id: 'tools' | 'system' | 'messages' | 'results'
  label: string
  bytes: number
  tokens: number // its share of the call's input tokens, by size
}

const partLabels: [Part['id'], string][] = [
  ['tools', 'Tools it could use'],
  ['system', 'Instructions and context'],
  ['messages', 'Messages'],
  ['results', 'Tool results'],
]

// What a call's input was made of. The provider counts only the whole
// input, so each part's tokens are its share by size. Empty for a call
// from before the sizes were kept.
export function partsOf(call: ModelCall): Part[] {
  const bytes = { tools: call.toolBytes ?? 0, system: call.systemBytes ?? 0, messages: call.messageBytes ?? 0, results: call.resultBytes ?? 0 }
  const total = bytes.tools + bytes.system + bytes.messages + bytes.results
  if (total === 0) return []
  return partLabels.map(([id, label]) => ({ id, label, bytes: bytes[id], tokens: Math.round((bytes[id] / total) * call.inputTokens) }))
}

// The same parts over every call of the round
export function totalParts(calls: readonly ModelCall[]): Part[] {
  const sums = partLabels.map(([id, label]): Part => ({ id, label, bytes: 0, tokens: 0 }))
  for (const call of calls) {
    partsOf(call).forEach((p, i) => {
      sums[i].bytes += p.bytes
      sums[i].tokens += p.tokens
    })
  }
  return sums.some((p) => p.bytes > 0) ? sums : []
}

// Calls that take a prompt: an embedding has nothing to look into
export const promptCalls = (calls: readonly ModelCall[]) => calls.filter((c) => c.outputTokens > 0 || c.inputTokens > 0 || (c.embedTokens === 0 && !c.feature.startsWith('embed')))

export interface Prompt {
  from: 'capture' | 'trace' // the exact call, or its node's inputs in the run's trace
  system?: string
  messages: CapturedMessage[]
  tools: CapturedTool[]
  waiting: number // tools the call left out, for the model to find
  reply?: string
  cut: boolean // the trace kept only the start of a long value
}

interface Truncated {
  $truncated: number
  preview: string
}

const isCut = (v: unknown): v is Truncated => typeof v === 'object' && v !== null && '$truncated' in v

// The step that made a call. Replies from before 15l name no node: theirs
// is the round's Stream reply.
function stepOf(call: ModelCall, runs: readonly DebugRun[]): Step | undefined {
  if (call.nodeId) return runs.find((r) => r.id === call.runId)?.trace?.find((s) => s.nodeId === call.nodeId)
  if (call.feature !== 'chat') return undefined
  return runs.flatMap((r) => r.trace ?? []).find((s) => s.nodeType === 'chat.reply')
}

interface TracedMessage {
  Role: CapturedMessage['role']
  Content: string
  ToolCalls?: { Name: string; Args?: unknown }[] | null
  Results?: { Name: string; Result?: unknown }[] | null
}

interface TracedSpec {
  name: string
  description?: string
  input?: unknown
  deferred?: boolean
}

// What a call was sent and what came back: the capture when it was kept,
// else what the trace has of its node, to which the round's tool calls
// made before it are added
export function promptOf(call: ModelCall, debug: DebugRoundResponse): Prompt | undefined {
  if (call.capture) {
    const c = call.capture
    return { from: 'capture', system: c.system, messages: c.messages ?? [], tools: c.tools ?? [], waiting: 0, reply: c.reply, cut: false }
  }
  const step = stepOf(call, debug.runs ?? [])
  if (!step) return undefined
  const { system, messages, prompt, tools } = step.inputs ?? {}
  const { reply, text } = step.outputs ?? {}
  if (system === undefined && messages === undefined && prompt === undefined) return undefined
  const out: Prompt = { from: 'trace', messages: [], tools: [], waiting: 0, cut: [system, messages, prompt, tools].some(isCut) }
  const textOf = (v: unknown) => (isCut(v) ? `${v.preview}…` : typeof v === 'string' ? v : undefined)
  out.system = textOf(system)
  if (Array.isArray(messages)) {
    out.messages = (messages as TracedMessage[]).map((m) => ({
      role: m.Role,
      content: m.Content,
      ...(m.ToolCalls?.length ? { toolCalls: m.ToolCalls.map((c) => ({ name: c.Name, args: c.Args })) } : {}),
      ...(m.Results?.length ? { results: m.Results.map((r) => ({ name: r.Name, result: r.Result })) } : {}),
    }))
  } else {
    const only = textOf(messages) ?? textOf(prompt)
    if (only) out.messages = [{ role: 'user', content: only }]
  }
  if (Array.isArray(tools)) {
    const specs = tools as TracedSpec[]
    out.tools = specs.filter((t) => !t.deferred).map((t) => ({ name: t.name, description: t.description ?? '', parameters: t.input }))
    out.waiting = specs.length - out.tools.length
  }
  if (step.nodeType === 'chat.reply') {
    const replies = (debug.calls ?? []).filter((c) => stepOf(c, debug.runs ?? []) === step)
    const nth = replies.indexOf(call) + 1
    const calls = debug.round?.toolCalls ?? []
    for (let n = 1; n < nth; n++) {
      const of = calls.filter((c) => c.step === n)
      if (of.length === 0) continue
      out.messages.push({ role: 'assistant', content: '', toolCalls: of.map((c) => ({ name: c.name, args: c.args })) })
      out.messages.push({ role: 'tool', content: '', results: of.map((c) => ({ name: c.name, result: c.result })) })
    }
    if (nth === replies.length) out.reply = textOf(reply)
  } else {
    out.reply = textOf(text) ?? textOf(reply)
  }
  return out
}

const encoder = new TextEncoder()
const sizeOf = (s: string) => encoder.encode(s).length

// A tool's size as the server counts it
export const toolSize = (t: CapturedTool) => sizeOf(t.name) + sizeOf(t.description) + (t.parameters === undefined ? 0 : sizeOf(JSON.stringify(t.parameters)))

// One message as text, with the calls it made or the results it carries
export function messageText(m: CapturedMessage): string {
  const parts = [m.content]
  for (const c of m.toolCalls ?? []) parts.push(`→ ${c.name} ${JSON.stringify(c.args ?? {})}`)
  for (const r of m.results ?? []) parts.push(`← ${r.name} ${JSON.stringify(r.result ?? null, null, 2)}`)
  return parts.filter(Boolean).join('\n')
}

// "1.4 KB"
export function saySize(bytes: number): string {
  if (bytes < 1000) return `${bytes} B`
  const kb = bytes / 1000
  return kb < 1000 ? `${kb < 10 ? kb.toFixed(1) : Math.round(kb)} KB` : `${(kb / 1000).toFixed(1)} MB`
}
