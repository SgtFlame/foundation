import { test } from 'node:test'
import assert from 'node:assert/strict'
import { dockOf, stepsFrom, type Observation, type TabPlace } from './recording.ts'

test('a click takes what it caused as its until', () => {
  const obs: Observation[] = [
    { kind: 'click', anchor: 'editors:open-chat', label: 'Chat', at: 0 },
    { kind: 'tabOpened', tab: 'chat', at: 400 },
    { kind: 'click', anchor: 'ui:lessons.addLesson', label: 'Add *lesson*', at: 2000 },
    { kind: 'command', command: 'nexus.lesson.add', args: { channel: 'c1', title: 'Hi', id: '123456789012345' }, at: 2300 },
    { kind: 'click', anchor: 'forge:prefab/preview', at: 5000 },
  ]
  assert.deepEqual(stepsFrom(obs), [
    { do: 'click', anchor: 'editors:open-chat', say: 'Click **Chat**', until: { kind: 'tabOpen', tab: 'chat' } },
    { do: 'click', anchor: 'ui:lessons.addLesson', say: 'Click **Add lesson**', until: { kind: 'command', command: 'nexus.lesson.add', args: { channel: 'c1', title: 'Hi' } } },
    { do: 'click', anchor: 'forge:prefab/preview', say: 'Click here', until: { kind: 'next' } },
  ])
})

test('what follows too late is not a click\'s until', () => {
  const s = stepsFrom([
    { kind: 'click', anchor: 'a', at: 0 },
    { kind: 'tabOpened', tab: 'chat', at: 9000 },
  ])
  assert.deepEqual(s, [{ do: 'click', anchor: 'a', say: 'Click here', until: { kind: 'next' } }])
})

test('typing is one type step, its focusing click dropped, a save its until', () => {
  const s = stepsFrom([
    { kind: 'click', anchor: 'ui:lessons.title', at: 0 },
    { kind: 'field', anchor: 'ui:lessons.title', value: 'Wel', at: 100 },
    { kind: 'field', anchor: 'ui:lessons.title', value: 'Welcome', label: 'Title', at: 300 },
  ])
  assert.deepEqual(s, [{ do: 'type', anchor: 'ui:lessons.title', text: 'Welcome', say: 'Type “Welcome” in **Title**', until: { kind: 'field', anchor: 'ui:lessons.title', value: 'Welcome' } }])
  const saved = stepsFrom([
    { kind: 'field', anchor: 'f', value: 'x', at: 0 },
    { kind: 'command', command: 'app.setInfo', args: { name: 'x' }, at: 900 },
  ])
  assert.deepEqual(saved[0].until, { kind: 'command', command: 'app.setInfo', args: { name: 'x' } })
})

test('docks and maximizes are steps of their own', () => {
  assert.deepEqual(stepsFrom([{ kind: 'docked', tab: 'chat', tabset: 'dashboard', side: 'right', at: 0 }, { kind: 'maximized', tabset: 'chat', at: 10 }]), [
    { do: 'dock', anchor: 'tab:chat', to: 'dock:dashboard:right', say: 'Drag this tab to the right edge', until: { kind: 'tabDocked', tab: 'chat', tabset: 'dashboard', side: 'right' } },
    { do: 'maximize', anchor: 'maximize:chat', say: 'Maximize these tabs', until: { kind: 'maximized', tabset: 'chat' } },
  ])
})

test('dockOf tells a move beside, into, or none', () => {
  const before: TabPlace[] = [
    { kind: 'dashboard', tabset: 'ts1', rect: { x: 0, y: 0, width: 1000, height: 800 } },
    { kind: 'chat', tabset: 'ts1', rect: { x: 0, y: 0, width: 1000, height: 800 } },
  ]
  const beside: TabPlace[] = [
    { kind: 'dashboard', tabset: 'ts1', rect: { x: 0, y: 0, width: 500, height: 800 } },
    { kind: 'chat', tabset: 'ts2', rect: { x: 504, y: 0, width: 496, height: 800 } },
  ]
  assert.deepEqual(dockOf('chat', before, beside), { tabset: 'dashboard', side: 'right' })
  assert.deepEqual(dockOf('chat', beside, before), { tabset: 'dashboard', side: 'center' })
  assert.equal(dockOf('dashboard', before, before), undefined)
  const below: TabPlace[] = [beside[0], { kind: 'chat', tabset: 'ts3', rect: { x: 0, y: 805, width: 500, height: 200 } }]
  assert.deepEqual(dockOf('chat', beside, below), { tabset: 'dashboard', side: 'bottom' })
})
