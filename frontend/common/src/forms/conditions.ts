// Structured form conditions (forge 45a): the browser's twin of
// backend/features/forms/Condition.go, used by the Form view and the public
// form page to show a field only when its condition holds. Both are tested
// against backend/features/forms/testdata/conditions.json; change them
// together. The server's evaluation at submit is the one that counts.

export interface Clause {
  field: string
  op: string
  value?: unknown
}

export interface Condition {
  all?: Clause[]
  any?: Clause[]
}

export type Answers = Record<string, unknown>

/** holds evaluates a condition over the answers so far; none holds. */
export function holds(c: Condition | null | undefined, answers: Answers): boolean {
  if (!c) return true
  for (const cl of c.all ?? []) if (!clauseHolds(cl, answers)) return false
  const any = c.any ?? []
  return any.length === 0 || any.some((cl) => clauseHolds(cl, answers))
}

function clauseHolds(cl: Clause, answers: Answers): boolean {
  const a = answers[cl.field]
  switch (cl.op) {
    case 'empty':
      return isEmpty(a)
    case 'notEmpty':
      return !isEmpty(a)
    case 'eq':
      return equal(a, cl.value)
    case 'ne':
      return !equal(a, cl.value)
    case 'in':
      return Array.isArray(cl.value) && cl.value.some((v) => equal(a, v))
    case 'gt':
    case 'lt': {
      const x = num(a)
      const y = num(cl.value)
      if (x === undefined || y === undefined) return false
      return cl.op === 'gt' ? x > y : x < y
    }
  }
  return false
}

function isEmpty(v: unknown): boolean {
  if (v === undefined || v === null || v === '') return true
  if (Array.isArray(v)) return v.length === 0
  return typeof v === 'object' && Object.keys(v as object).length === 0
}

// equal: a list answer (a multi-choice field) equals a value it contains.
function equal(a: unknown, b: unknown): boolean {
  if (a === undefined) return false
  if (Array.isArray(a) && !Array.isArray(b)) return a.some((v) => same(v, b))
  return same(a, b)
}

function same(x: unknown, y: unknown): boolean {
  const xn = num(x)
  const yn = num(y)
  if (xn !== undefined && yn !== undefined) return xn === yn
  return JSON.stringify(x) === JSON.stringify(y)
}

// decimal is the number syntax both sides accept in a string.
const decimal = /^[+-]?(\d+\.?\d*|\.\d+)([eE][+-]?\d+)?$/

// num reads a number, or a string holding one (decimals travel as strings).
function num(v: unknown): number | undefined {
  if (typeof v === 'number') return v
  if (typeof v === 'string' && decimal.test(v)) return Number(v)
  return undefined
}
