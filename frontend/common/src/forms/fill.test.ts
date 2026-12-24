// node --test src/**/*.test.ts (yarn test in frontend/common)
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { initial, missing, nextText, problemsOf, shown, stepOf, steps, type FillField } from './fill.ts'

const ed = (id: string, type = 'text') => ({ id, name: id, type })
const fields: FillField[] = [
  { id: 'h', kind: 'heading', label: 'About you', page: 'p1' },
  { id: 'role', kind: 'enum', required: true, page: 'p1', editor: ed('role', 'enum') },
  { id: 'team', kind: 'number', required: true, page: 'p1', editor: ed('team', 'number'), condition: { all: [{ field: 'role', op: 'eq', value: 'buyer' }] } },
  { id: 'note', kind: 'longText', page: 'p2', editor: ed('note', 'longText') },
  { id: 'extra', kind: 'text', page: 'gone', editor: ed('extra') },
]

test('a field shows only while its condition holds over the answers above it', () => {
  assert.deepEqual([...shown(fields, { role: 'seller', team: 4 }).ids], ['h', 'role', 'note', 'extra'])
  const s = shown(fields, { role: 'buyer', team: 4, note: '' })
  assert.ok(s.ids.has('team'))
  // answers of hidden or empty fields and of layout items are not sent
  assert.deepEqual(s.answers, { role: 'buyer', team: 4 })
  assert.deepEqual(shown(fields, { role: 'seller', team: 4 }).answers, { role: 'seller' })
})

test('required fields are checked only while shown', () => {
  assert.deepEqual(missing(fields, {}), ['role'])
  assert.deepEqual(missing(fields, { role: 'seller' }), [])
  assert.deepEqual(missing(fields, { role: 'buyer' }), ['team'])
})

test('steps follow the pages, unknown pages last, empty ones left out', () => {
  const g = steps({ pages: [{ id: 'p0', title: 'Empty' }, { id: 'p1', title: 'One' }, { id: 'p2' }], fields })
  assert.deepEqual(g.map((x) => [x.title, x.fields.map((f) => f.id)]), [['One', ['h', 'role', 'team']], [undefined, ['note']], [undefined, ['extra']]])
  assert.equal(stepOf(g, 'note'), 1)
  assert.equal(stepOf(g, 'nope'), -1)
  assert.equal(steps({ pages: [], fields }).length, 1)
})

test('defaults under given values; problems by field', () => {
  const f: FillField[] = [{ id: 'a', kind: 'text', default: 'x', editor: ed('a') }, { id: 'b', kind: 'heading', default: 'y' }]
  assert.deepEqual(initial(f, undefined), { a: 'x' })
  assert.deepEqual(initial(f, { a: 'z' }), { a: 'z' })
  const p = problemsOf([{ path: 'answers.a', message: 'A is required' }, { path: 'args.values.b.x', message: 'bad' }, { path: 'args.form', message: 'not open' }, { path: 'answers.a', message: 'second' }])
  assert.deepEqual(p, { byField: { a: 'A is required', b: 'bad' }, error: 'not open' })
})

test('the page after the confirmation: a link in the app, what the public page does in a preview', () => {
  const next = { url: 'https://trafnoai.com', site: 'trafnoai.com', seconds: 5 }
  const say = (seconds: number, draft: boolean) => { const t = nextText({ ...next, seconds }, draft); return t.before + next.site + t.after }
  assert.equal(say(5, false), 'Continue to trafnoai.com.')
  assert.equal(say(5, true), 'The public page then goes to trafnoai.com after 5 seconds.')
  assert.equal(say(1, true), 'The public page then goes to trafnoai.com after 1 second.')
  assert.equal(say(0, true), 'The public page then goes to trafnoai.com at once.')
})
