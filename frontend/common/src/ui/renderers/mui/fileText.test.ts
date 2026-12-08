import { test } from 'node:test'
import assert from 'node:assert/strict'
import { fileText, sizeText } from './fileText.ts'

test('a file shows its name and size', () => {
  assert.equal(fileText({ id: 'f1', name: 'brief.pdf', size: 674, contentType: 'application/pdf' }), 'brief.pdf (674 bytes)')
  assert.equal(fileText({ id: 'f2', name: 'deck.pptx', size: 2_500_000 }), 'deck.pptx (2.4 MB)')
  assert.equal(fileText([{ name: 'a.pdf', size: 2048 }, { name: 'b.png' }]), 'a.pdf (2 KB), b.png')
})

test('nothing shows nothing, and a plain value shows as text', () => {
  assert.equal(fileText(undefined), '')
  assert.equal(fileText(null), '')
  assert.equal(fileText('ref'), 'ref')
  assert.equal(fileText({}), 'a file')
  assert.equal(sizeText(1023), '1023 bytes')
})
