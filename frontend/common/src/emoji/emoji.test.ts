import { before, test } from 'node:test'
import assert from 'node:assert/strict'
import { closedShortcode, emojiGroups, emojiNamed, expandShortcodes, inCode, loadEmoji, loadedEmoji, openShortcode, replaceAt, searchEmoji } from './emoji.ts'

before(() => loadEmoji())

test('every emoji has a group and a name of its own', () => {
  const names = new Set<string>()
  for (const e of loadedEmoji()) {
    assert.ok(emojiGroups[e.group], `${e.char} is in group ${e.group}`)
    assert.ok(e.names.length > 0 && e.names[0] !== '', e.char)
    for (const n of e.names) {
      assert.ok(!names.has(n), `:${n}: names two`)
      assert.match(n, /^[\w+-]+$/)
      names.add(n)
    }
  }
  assert.ok(loadedEmoji().length > 1800)
  for (let g = 0; g < emojiGroups.length; g++) assert.ok(loadedEmoji().some((e) => e.group === g))
})

test('names are the ones chat apps use', () => {
  for (const [name, char] of [['grin', '😁'], ['thumbsup', '👍'], ['+1', '👍'], ['tada', '🎉'], ['heart', '❤️'], ['white_check_mark', '✅'], ['GRIN', '😁']]) assert.equal(emojiNamed(name), char)
  assert.equal(emojiNamed('nosuch'), undefined)
})

test('search finds by name first, then by meaning', () => {
  assert.equal(searchEmoji('grin')[0].char, '😁')
  assert.equal(searchEmoji('thumbs')[0].char, '👍')
  assert.equal(searchEmoji(':rocket:')[0].char, '🚀')
  assert.ok(searchEmoji('birthday').some((e) => e.char === '🎂'))
  assert.ok(searchEmoji('party', 20).some((e) => e.char === '🥳'))
  assert.ok(searchEmoji('red heart', 10).some((e) => e.char === '❤️'))
  assert.deepEqual(searchEmoji(''), [])
  assert.deepEqual(searchEmoji('zzzz'), [])
})

test('a closed :name: becomes its emoji', () => {
  assert.deepEqual(closedShortcode('nice :grin:'), { from: 5, char: '😁' })
  assert.deepEqual(closedShortcode(':+1:'), { from: 0, char: '👍' })
  assert.deepEqual(closedShortcode('(:tada:'), { from: 1, char: '🎉' })
  assert.deepEqual(closedShortcode('😁:tada:'), { from: 2, char: '🎉' })
  for (const s of ['nice :nosuch:', 'at 10:100:', 'https://a.b/:x:', '`:grin:', '```\n:grin:', ':grin']) assert.equal(closedShortcode(s), undefined, s)
})

test('a name being typed is offered from two letters', () => {
  assert.deepEqual(openShortcode('hi :gr'), { from: 3, query: 'gr' })
  for (const s of ['hi :g', 'hi :)', '10:30', 'http://x', '`:grin']) assert.equal(openShortcode(s), undefined, s)
})

test('code is known by its marks', () => {
  assert.equal(inCode('a `b'), true)
  assert.equal(inCode('a `b` c'), false)
  assert.equal(inCode('```\nx\n```\ny'), false)
})

test('pasted text is expanded, but not its code', () => {
  assert.equal(expandShortcodes(':grin::tada: done :nosuch: at 10:30:15'), '😁🎉 done :nosuch: at 10:30:15')
  assert.equal(expandShortcodes('say `:grin:` for :grin:'), 'say `:grin:` for 😁')
  assert.equal(expandShortcodes('```\n:x:\n```\n:x:'), '```\n:x:\n```\n❌')
})

test('the caret lands after the emoji', () => {
  assert.deepEqual(replaceAt('a :grin: b', 2, 8, '😁'), { text: 'a 😁 b', caret: 4 })
})
