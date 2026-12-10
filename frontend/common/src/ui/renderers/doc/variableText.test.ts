// node --test src/**/*.test.ts (yarn test in frontend/common)
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { expressionsIn, filterVariables, groupVariables, insertVariable, insideExpression, sampleText, tokenize } from './variableText.ts'

test('a value splits into text and expressions; an unclosed one stays text', () => {
  assert.deepEqual(tokenize('Hi {{ $json.name }}!'), [
    { kind: 'text', text: 'Hi ', start: 0, end: 3 },
    { kind: 'expr', text: '$json.name', start: 3, end: 19 },
    { kind: 'text', text: '!', start: 19, end: 20 },
  ])
  assert.deepEqual(tokenize('{{ a }}{{b}}').map((t) => t.text), ['a', 'b'])
  assert.deepEqual(tokenize('x {{ open'), [{ kind: 'text', text: 'x {{ open', start: 0, end: 9 }])
  assert.deepEqual(tokenize(''), [])
})

test('expressions are listed once each', () => {
  assert.deepEqual(expressionsIn('{{ a }} and {{a}} and {{ b }}'), ['a', 'b'])
})

test('a variable goes in at the caret, over a selection, or in place of the expression the caret is in', () => {
  assert.deepEqual(insertVariable('Hi !', 3, 3, '$json.name'), { value: 'Hi {{ $json.name }}!', caret: 19 })
  assert.deepEqual(insertVariable('Hi NAME!', 3, 7, '$json.name'), { value: 'Hi {{ $json.name }}!', caret: 19 })
  const v = 'Hi {{ $json.x }}!'
  assert.equal(insideExpression(v, 8)?.text, '$json.x')
  assert.equal(insideExpression(v, 3), undefined) // before the braces
  assert.deepEqual(insertVariable(v, 8, 8, '$json.name'), { value: 'Hi {{ $json.name }}!', caret: 19 })
})

test('variables group in first-seen order, ungrouped first, and filter by path, label or group', () => {
  const vars = [
    { path: '$json.email', group: 'Trigger' },
    { path: '$now', label: 'Now' },
    { path: '$node["Find"].json.id', label: 'Contact id', group: 'Find contact' },
    { path: '$json.name', group: 'Trigger' },
  ]
  assert.deepEqual(groupVariables(vars).map((g) => [g.group, g.items.length]), [['', 1], ['Trigger', 2], ['Find contact', 1]])
  assert.deepEqual(filterVariables(vars, 'contact').map((v) => v.path), ['$node["Find"].json.id'])
  assert.deepEqual(filterVariables(vars, 'NOW').map((v) => v.path), ['$now'])
  assert.equal(filterVariables(vars, ' ').length, 4)
})

test('samples show in one short line', () => {
  assert.equal(sampleText('ana@example.com'), 'ana@example.com')
  assert.equal(sampleText({ a: 1 }), '{"a":1}')
  assert.equal(sampleText('x'.repeat(50), 10), 'xxxxxxxxx…')
  assert.equal(sampleText(undefined), '')
})
