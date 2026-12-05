// node --test src/**/*.test.ts (yarn test in frontend/common)
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { holds, type Answers, type Condition } from './conditions.ts'

interface Case {
  name: string
  condition: Condition | null
  answers: Answers
  holds: boolean
}

// The table Go's forms.Condition is tested against too.
const table = new URL('../../../../backend/features/forms/testdata/conditions.json', import.meta.url)

test('conditions agree with the server over the shared table', () => {
  const cases = JSON.parse(readFileSync(table, 'utf8')) as Case[]
  for (const c of cases) assert.equal(holds(c.condition, c.answers), c.holds, c.name)
})

// The public form page's plain-script copy (forge 45b) agrees too.
const pageScript = new URL('../../../../backend/features/forms/public/static/conditions.js', import.meta.url)

test("the public page's conditions agree over the shared table", () => {
  const pageHolds = new Function(readFileSync(pageScript, 'utf8') + '\nreturn holds')() as typeof holds
  const cases = JSON.parse(readFileSync(table, 'utf8')) as Case[]
  for (const c of cases) assert.equal(pageHolds(c.condition, c.answers), c.holds, c.name)
})
