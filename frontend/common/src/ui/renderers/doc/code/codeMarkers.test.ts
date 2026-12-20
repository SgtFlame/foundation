import { test } from 'node:test'
import assert from 'node:assert/strict'
import { toMarkers } from './codeMarkers.ts'

test('findings become markers with Monaco severities', () => {
  const got = toMarkers([
    { line: 3, column: 5, endLine: 3, endColumn: 9, severity: 'error', message: 'bad', code: 'SC1000' },
    { line: 4, severity: 'info', message: 'note' },
    { line: 5, severity: 'odd', message: 'x' },
  ])
  assert.deepEqual(got[0], { startLineNumber: 3, startColumn: 5, endLineNumber: 3, endColumn: 9, severity: 8, message: 'bad', code: 'SC1000' })
  assert.equal(got[1].severity, 2)
  assert.equal(got[1].startColumn, 1)
  assert.equal(got[1].endColumn, 1)
  assert.equal(got[2].severity, 4)
})

test('findings without a line, and junk, are dropped', () => {
  assert.deepEqual(toMarkers(undefined), [])
  assert.deepEqual(toMarkers([null, 3, { message: 'no line' }]), [])
})

test('an end before the start is moved to it', () => {
  const [m] = toMarkers([{ line: 5, column: 7, endLine: 2, endColumn: 1 }], 'shellcheck')
  assert.equal(m.endLineNumber, 5)
  assert.equal(m.endColumn, 7)
  assert.equal(m.source, 'shellcheck')
})
