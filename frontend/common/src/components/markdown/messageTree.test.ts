import assert from 'node:assert/strict'
import { test } from 'node:test'
import { safeHref } from './links.ts'
import { messageTree, type Inline } from './messageTree.ts'

const line = (text: string): Inline[] => {
  const [p, ...more] = messageTree(text)
  assert.equal(more.length, 0, text)
  assert.equal(p.t, 'p', text)
  return (p as { c: Inline[] }).c
}

test('bold, italics, code and links', () => {
  assert.deepEqual(line('a **bold** and *slanted* or _slanted_ `x := 1` ~~no~~'), [
    'a ', { t: 'b', c: ['bold'] }, ' and ', { t: 'i', c: ['slanted'] }, ' or ', { t: 'i', c: ['slanted'] }, ' ', { t: 'code', text: 'x := 1' }, ' ', { t: 's', c: ['no'] },
  ])
  assert.deepEqual(line('***both***'), [{ t: 'i', c: [{ t: 'b', c: ['both'] }] }])
  assert.deepEqual(line('see [the **notes**](https://example.com/a_(b)).'), ['see ', { t: 'a', href: 'https://example.com/a_(b)', c: ['the ', { t: 'b', c: ['notes'] }] }, '.'])
  assert.deepEqual(line('at https://example.com/a_b_c.'), ['at ', { t: 'a', href: 'https://example.com/a_b_c', c: ['https://example.com/a_b_c'] }, '.'])
  assert.deepEqual(line('<https://example.com>'), [{ t: 'a', href: 'https://example.com', c: ['https://example.com'] }])
  assert.deepEqual(line('`` a`b ``'), [{ t: 'code', text: 'a`b' }])
})

test('what is not Markdown stays as typed', () => {
  for (const s of ['2 * 3 * 4', 'snake_case_name', '[1]', 'a [ ] b', '&amp; &lt;', '<b>x</b>', '<script>alert(1)</script>', '<img src=x onerror=alert(1)>', '**open', '@ana_lima hi', '    indented', '#notaheading'])
    assert.deepEqual(line(s), [s.trim()], s)
  assert.deepEqual(line('\\*not\\*'), ['*not*'])
})

test('only safe addresses are links', () => {
  for (const bad of ['javascript:alert(1)', 'JavaScript:alert(1)', 'data:text/html,x', 'vbscript:x', 'file:///etc/passwd', '//evil.example', '/relative', 'java&#115;cript:x', 'https://'])
    assert.equal(line(`[x](${bad})`).some((c) => typeof c === 'object' && (c.t === 'a' || c.t === 'img')), false, bad)
  for (const bad of ['java\nscript:alert(1)', '\u0001javascript:alert(1)', 'java\tscript:x', '']) assert.equal(safeHref(bad), undefined)
  for (const good of ['https://a.example', 'http://a.example/x', 'mailto:a@b.example', 'tel:+1555', 'workbench:nexusChannel/1?message=2']) assert.equal(safeHref(good), good)
  assert.deepEqual(line('<javascript:alert(1)>'), ['<javascript:alert(1)>'])
  assert.deepEqual(line('![cat](https://a.example/c.png)'), [{ t: 'img', src: 'https://a.example/c.png', alt: 'cat' }])
})

test('a new line is a new line', () => {
  assert.deepEqual(line('one\ntwo'), ['one', { t: 'br' }, 'two'])
  assert.deepEqual(line('one  \ntwo'), ['one', { t: 'br' }, 'two'])
  assert.deepEqual(messageTree('one\n\ntwo').length, 2)
  assert.deepEqual(messageTree('text\n---'), [{ t: 'p', c: ['text'] }, { t: 'hr' }])
})

test('code in three backticks', () => {
  assert.deepEqual(messageTree('see\n```go\nfunc main() {\n\n\tx := "**"\n}\n```\nok'), [
    { t: 'p', c: ['see'] }, { t: 'code', lang: 'go', text: 'func main() {\n\n\tx := "**"\n}' }, { t: 'p', c: ['ok'] },
  ])
  assert.deepEqual(messageTree('> ```\n> a\n> b\n> ```'), [{ t: 'quote', b: [{ t: 'code', lang: '', text: 'a\nb' }] }])
  assert.deepEqual(messageTree('```\nnever closed'), [{ t: 'code', lang: '', text: 'never closed' }])
})

test('lists, quotes, headings and tables', () => {
  assert.deepEqual(messageTree('- a\n- [x] b\n  - c'), [
    { t: 'ul', items: [{ b: [{ t: 'p', c: ['a'] }] }, { checked: true, b: [{ t: 'p', c: ['b'] }, { t: 'ul', items: [{ b: [{ t: 'p', c: ['c'] }] }] }] }] },
  ])
  assert.deepEqual(messageTree('3. a\n4. b'), [{ t: 'ol', start: 3, items: [{ b: [{ t: 'p', c: ['a'] }] }, { b: [{ t: 'p', c: ['b'] }] }] }])
  assert.deepEqual(messageTree('> a\n> b'), [{ t: 'quote', b: [{ t: 'p', c: ['a', { t: 'br' }, 'b'] }] }])
  assert.deepEqual(messageTree('## Title'), [{ t: 'h', level: 2, c: ['Title'] }])
  assert.deepEqual(messageTree('| a | b |\n|---|---|\n| 1 |  |'), [{ t: 'table', head: [['a'], ['b']], rows: [[['1'], []]] }])
})
