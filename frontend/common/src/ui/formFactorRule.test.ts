import { test } from 'node:test'
import assert from 'node:assert/strict'
import { formFactorOf } from './formFactorRule.ts'

test('a narrow window is a phone, whatever its pointer', () => {
  assert.equal(formFactorOf(390, true), 'phone')
  assert.equal(formFactorOf(500, false), 'phone')
})

test('a touch window up to 1024 is a tablet; a mouse window is a desktop', () => {
  assert.equal(formFactorOf(820, true), 'tablet')
  assert.equal(formFactorOf(820, false), 'desktop')
  assert.equal(formFactorOf(1280, true), 'desktop')
})
