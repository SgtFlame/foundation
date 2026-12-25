import assert from 'node:assert/strict'
import { test } from 'node:test'
import { appLinkOf, byTitle, readRecent, splitRecent } from './recentApps.ts'

const entries = ['Tasks', 'billing', 'Mail', 'Forms', 'Calendar', 'Docs', 'CRM', 'Spaces'].map((title) => ({ link: `command:${title.toLowerCase()}`, title })).sort(byTitle)
const titles = (es: { title: string }[]) => es.map((e) => e.title)
const links = (...names: string[]) => names.map((n) => `command:${n}`)

test('apps are listed by name, whatever their case', () => {
  assert.deepEqual(titles(entries), ['billing', 'Calendar', 'CRM', 'Docs', 'Forms', 'Mail', 'Spaces', 'Tasks'])
})

test('the last five used are above the line, each part by name', () => {
  const s = splitRecent(entries, links('tasks', 'mail', 'crm', 'docs', 'billing', 'forms'), new Set())
  assert.deepEqual(titles(s.recent), ['billing', 'CRM', 'Docs', 'Mail', 'Tasks'])
  assert.deepEqual(titles(s.rest), ['Calendar', 'Forms', 'Spaces'])
})

test('a favorite, or an app no longer there, leaves its place to the next', () => {
  const s = splitRecent(entries, links('tasks', 'gone', 'mail', 'crm', 'docs', 'billing', 'forms'), new Set(links('tasks')))
  assert.deepEqual(titles(s.recent), ['billing', 'CRM', 'Docs', 'Forms', 'Mail'])
  assert.deepEqual(titles(s.rest), ['Calendar', 'Spaces', 'Tasks'])
})

test('with nothing used, every app is in the one list', () => {
  const s = splitRecent(entries, [], new Set())
  assert.equal(s.recent.length, 0)
  assert.equal(s.rest.length, entries.length)
})

test('stored links that are not text are dropped', () => {
  assert.deepEqual(readRecent(undefined), [])
  assert.deepEqual(readRecent(['command:a', 3, null]), ['command:a'])
})

test('any tab of an app is a use of it', () => {
  assert.equal(appLinkOf('app:messaging:channel'), 'command:open-app-messaging')
  assert.equal(appLinkOf('chat'), undefined)
  assert.equal(appLinkOf(undefined), undefined)
})
