// Structured form conditions for the public form page (forge 45b): the
// same rules as forms/Condition.go and frontend/common/src/forms/conditions.ts,
// written as plain script for a page without the workbench. All three are
// tested against features/forms/testdata/conditions.json; change them
// together. The server's evaluation at submit is the one that counts.
function holds(c, answers) {
  if (!c) return true
  var all = c.all || [], any = c.any || [], i
  for (i = 0; i < all.length; i++) if (!clauseHolds(all[i], answers)) return false
  if (any.length === 0) return true
  for (i = 0; i < any.length; i++) if (clauseHolds(any[i], answers)) return true
  return false
}
function clauseHolds(cl, answers) {
  var a = answers[cl.field]
  switch (cl.op) {
    case 'empty': return isEmpty(a)
    case 'notEmpty': return !isEmpty(a)
    case 'eq': return equal(a, cl.value)
    case 'ne': return !equal(a, cl.value)
    case 'in':
      if (!Array.isArray(cl.value)) return false
      for (var i = 0; i < cl.value.length; i++) if (equal(a, cl.value[i])) return true
      return false
    case 'gt': case 'lt':
      var x = num(a), y = num(cl.value)
      if (x === undefined || y === undefined) return false
      return cl.op === 'gt' ? x > y : x < y
  }
  return false
}
function isEmpty(v) {
  if (v === undefined || v === null || v === '') return true
  if (Array.isArray(v)) return v.length === 0
  return typeof v === 'object' && Object.keys(v).length === 0
}
function equal(a, b) {
  if (a === undefined) return false
  if (Array.isArray(a) && !Array.isArray(b)) {
    for (var i = 0; i < a.length; i++) if (same(a[i], b)) return true
    return false
  }
  return same(a, b)
}
function same(x, y) {
  var xn = num(x), yn = num(y)
  if (xn !== undefined && yn !== undefined) return xn === yn
  return JSON.stringify(x) === JSON.stringify(y)
}
var decimal = /^[+-]?(\d+\.?\d*|\.\d+)([eE][+-]?\d+)?$/
function num(v) {
  if (typeof v === 'number') return v
  if (typeof v === 'string' && decimal.test(v)) return Number(v)
  return undefined
}
