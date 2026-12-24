import assert from 'node:assert/strict'
import { test } from 'node:test'
import { changeable, rebase, type Schema } from './schema.ts'

const providers: Schema = {
  type: 'object',
  properties: {
    gemini: { type: 'object', properties: { apiKey: { type: 'secret' } } },
    azure: { type: 'object', properties: { apiKey: { type: 'secret' }, baseURL: { type: 'string', scopes: ['app', 'tenant'] } } },
  },
}
const all = ['app', 'tenant', 'user'] as const

test('only what takes values at the scope and may be set there is kept', () => {
  const names = (s: Schema | undefined) => Object.entries(s?.properties ?? {}).flatMap(([k, v]) => Object.keys(v.properties ?? {}).map((p) => `${k}.${p}`))
  assert.deepEqual(names(changeable(providers, all, 'app', { plain: true, secrets: true })), ['gemini.apiKey', 'azure.apiKey', 'azure.baseURL'])
  assert.deepEqual(names(changeable(providers, all, 'user', { plain: true, secrets: true })), ['gemini.apiKey', 'azure.apiKey'])
  assert.deepEqual(names(changeable(providers, all, 'app', { plain: true, secrets: false })), ['azure.baseURL'])
  assert.equal(changeable(providers, all, 'user', { plain: true, secrets: false }), undefined)
  assert.equal(changeable(providers, ['app'], 'tenant', { plain: true, secrets: true })?.properties?.gemini, undefined)
})

const models: Schema = {
  type: 'object',
  properties: {
    size: { type: 'integer' },
    models: { type: 'array', key: 'id', items: { type: 'object', properties: { id: { type: 'string' }, price: { type: 'number' } } } },
  },
}
const [a, b, c] = ['a', 'b', 'c'].map((id) => ({ id, price: 1 }))
const base = { size: 1, models: [a, b, c] }

test('changes move onto what was saved elsewhere', () => {
  const dearer = { ...a, price: 2 }
  const d = { id: 'd', price: 1 }
  // b removed and c moved here; a changed and d added there
  assert.deepEqual(rebase(models, base, { size: 1, models: [c, a] }, { size: 1, models: [dearer, b, c, d] }), { size: 1, models: [c, dearer, d] })
  // another setting changed there
  assert.deepEqual(rebase(models, base, { size: 1, models: [a, c] }, { size: 5, models: [a, b, c] }), { size: 5, models: [a, c] })
  // c removed there
  assert.deepEqual(rebase(models, base, { size: 1, models: [b, a, c] }, { size: 1, models: [a, b] }), { size: 1, models: [b, a] })
})

test('the same thing changed in both places is a conflict', () => {
  assert.equal(rebase(models, base, { ...base, size: 2 }, { ...base, size: 3 }), undefined)
  assert.equal(rebase(models, base, { size: 1, models: [a, c] }, { size: 1, models: [a, { ...b, price: 9 }, c] }), undefined)
  assert.equal(rebase(models, base, { size: 1, models: [{ ...a, price: 3 }, b, c] }, { size: 1, models: [{ ...a, price: 9 }, b, c] }), undefined)
})
