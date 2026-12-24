import assert from 'node:assert/strict'
import { test } from 'node:test'
import type { DebugRoundResponse, ModelCall } from '../../services/Conversation.ts'
import { messageText, partsOf, promptCalls, promptOf, saySize, toolSize, totalParts } from './view.ts'

const call = (id: string, more: Partial<ModelCall> = {}): ModelCall =>
  ({ id, time: '', feature: 'chat', provider: 'gemini', model: 'm', inputTokens: 100, cachedTokens: 0, outputTokens: 5, thinkingTokens: 0, embedTokens: 0, costMicros: 1, latencyMs: 1, status: 200, ...more })

const reply = { seq: 1, nodeId: 'reply', nodeType: 'chat.reply', startedAt: '', durationMs: 1 }
const debug = (calls: ModelCall[], inputs: Record<string, unknown>): DebugRoundResponse =>
  ({
    round: { id: 'r', toolCalls: [{ callId: 'a', step: 1, name: 'kb.search', args: { query: 'x' }, status: 'done', result: { found: 1 } }] },
    calls,
    runs: [{ id: 'run', graphId: 'personal', trace: [{ ...reply, inputs, outputs: { reply: 'Hi' } }] }],
  }) as unknown as DebugRoundResponse

test('input tokens are shared out by size', () => {
  const c = call('1', { toolBytes: 900, systemBytes: 50, messageBytes: 50, toolCount: 3 })
  assert.deepEqual(partsOf(c).map((p) => [p.id, p.tokens]), [['tools', 90], ['system', 5], ['messages', 5], ['results', 0]])
  assert.equal(totalParts([c, c])[0].tokens, 180)
  assert.deepEqual(partsOf(call('2')), [], 'a call from before sizes were kept')
  assert.deepEqual(totalParts([call('2')]), [])
})

test('embeddings are not calls with a prompt', () => {
  assert.deepEqual(promptCalls([call('1'), call('2', { feature: 'embed-query', inputTokens: 0, outputTokens: 0, embedTokens: 9 })]).map((c) => c.id), ['1'])
})

test('without a capture the prompt comes from the trace, with the tool calls made before', () => {
  const calls = [call('1', { runId: 'run', nodeId: 'reply' }), call('2', { runId: 'run', nodeId: 'reply' })]
  const d = debug(calls, {
    system: 'Be brief',
    messages: [{ Role: 'user', Content: 'Hello', ToolCalls: null, Results: null }],
    tools: [{ name: 'kb.search', description: 'Searches', input: {} }, { name: 'tasks.create', deferred: true }],
  })
  const first = promptOf(calls[0], d)
  assert.equal(first?.system, 'Be brief')
  assert.deepEqual(first?.messages, [{ role: 'user', content: 'Hello' }])
  assert.deepEqual([first?.tools.length, first?.waiting, first?.reply], [1, 1, undefined])
  const second = promptOf(calls[1], d)
  assert.deepEqual(second?.messages.map((m) => m.role), ['user', 'assistant', 'tool'])
  assert.equal(second?.reply, 'Hi')
  assert.equal(messageText(second!.messages[1]), '→ kb.search {"query":"x"}')
})

test('a round from before 15k is found by its Stream reply, a long value by its start', () => {
  const old = call('1')
  const p = promptOf(old, debug([old], { system: { $truncated: 9000, preview: 'Start' }, messages: [] }))
  assert.equal(p?.system, 'Start…')
  assert.equal(p?.cut, true)
  assert.equal(promptOf(call('2', { feature: 'chat-title' }), debug([old], { system: 'x' })), undefined)
})

test('a capture is the exact call', () => {
  const c = call('1', { capture: { system: 'S', messages: [], tools: [{ name: 'a', description: 'é', parameters: {} }], reply: 'R' } })
  const p = promptOf(c, {})
  assert.deepEqual([p?.from, p?.system, p?.reply], ['capture', 'S', 'R'])
  assert.equal(toolSize(p!.tools[0]), 5)
})

test('sizes read well', () => {
  assert.deepEqual([12, 1400, 13_111, 2_500_000].map(saySize), ['12 B', '1.4 KB', '13 KB', '2.5 MB'])
})
