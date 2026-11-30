import { test } from 'node:test'
import assert from 'node:assert/strict'
import { aiMessage, modeOf, pageOfPath } from './aiActions.ts'

test('an action names the page and quotes the selection', () => {
  assert.equal(aiMessage({ action: 'rewrite', text: 'One.\nTwo.' }, '42'), 'Rewrite this passage of page 42 so it reads better, keeping its meaning:\n\n> One.\n> Two.')
  assert.equal(aiMessage({ action: 'ask', text: '', instruction: 'Add a conclusion' }), 'Add a conclusion\n\n(About the open document.)')
  assert.match(aiMessage({ action: 'table', text: 'a, b' }, '7'), /^Turn this passage of page 7 into a table/)
})

test('the writing actions (35f-1) say what they do with the passage', () => {
  assert.match(aiMessage({ action: 'continue', text: 'The keep fell.' }, '7'), /^Continue page 7 after this passage.*\n\n> The keep fell\.$/s)
  assert.match(aiMessage({ action: 'voice', text: 'x' }), /in my voice, as the writing project's style profile/)
  assert.match(aiMessage({ action: 'critique', text: 'x' }, '7'), /as comments on the lines.*without changing the text/)
  assert.match(aiMessage({ action: 'tighten', text: 'x' }), /fewer words/)
  assert.match(aiMessage({ action: 'expand', text: 'x' }), /^Expand this passage/)
})

test('a page is known by its file\'s place', () => {
  assert.equal(pageOfPath(['handbook', 'pages', '120332870357660047']), '120332870357660047')
  assert.equal(pageOfPath(['handbook', 'notes', 'x']), undefined)
})

test('the technical actions (35f-2) ask the Technical writer', () => {
  assert.equal(modeOf('steps'), 'docsTechWriter')
  assert.equal(modeOf('rewrite'), 'docsWriter')
  assert.match(aiMessage({ action: 'glossary', text: '' }, '7'), /^Check page 7 against the project's glossary/)
  assert.match(aiMessage({ action: 'releaseNotes', text: 'x' }), /New, Changed and Fixed/)
})

test('the fantasy actions (35f-3) ask the Fantasy writer', () => {
  assert.equal(modeOf('continuity'), 'docsFantasyWriter')
  assert.match(aiMessage({ action: 'continuity', text: '' }, '9'), /^Check the continuity of page 9 .*docs\.checkContinuity/)
  assert.match(aiMessage({ action: 'bible', text: 'Sela arrived.' }), /chronicle\.proposeEntry:\n\n> Sela arrived\.$/)
})

test('the sci-fi actions (35f-4) ask the Sci-fi writer', () => {
  assert.equal(modeOf('plausible'), 'docsSciFiWriter')
  assert.match(aiMessage({ action: 'plausible', text: 'A week to Proxima.' }, '3'), /science\.travelTime.*\n\n> A week to Proxima\.$/s)
  assert.match(aiMessage({ action: 'timeline', text: '' }, '3'), /^Check the timeline of page 3/)
})

test('the poetry actions (35f-5) ask the Poetry writer', () => {
  assert.equal(modeOf('scan'), 'docsPoetryWriter')
  assert.match(aiMessage({ action: 'scan', text: '' }, '5'), /^Scan page 5 with prosody\.scan/)
  assert.match(aiMessage({ action: 'checkForm', text: '' }, '5'), /prosody\.checkForm/)
  assert.match(aiMessage({ action: 'alternatives', text: 'A line.' }), /keep its meter and rhyme.*\n\n> A line\.$/s)
})
