// A kept arrangement keeps where tabs are, never what they are
// (forge 099-067).
import assert from 'node:assert/strict'
import { test } from 'node:test'
import { Model, TabNode, type IJsonRowNode } from 'flexlayout-react'
import { arranged } from './arranged.ts'

const server = (name: string): IJsonRowNode =>
  ({
    type: 'row',
    children: [
      { type: 'tabset', weight: 60, children: [{ type: 'tab', id: 'main', name: 'Messages' }] },
      { type: 'tabset', weight: 40, children: [{ type: 'tab', id: 't1', name, closable: true }] },
    ],
  }) as unknown as IJsonRowNode

const modelOf = (layout: IJsonRowNode) => Model.fromJson({ global: { tabEnableClose: false }, borders: [], layout })
const tabOf = (m: Model, id: string) => m.getNodeById(id) as TabNode

test('a tab the server lets close closes', () => {
  const m = modelOf(arranged(server('A lesson')))
  assert.equal(tabOf(m, 't1').isEnableClose(), true)
  assert.equal(tabOf(m, 'main').isEnableClose(), false)
})

test('it still closes, under its name now, in an arrangement kept earlier', () => {
  const first = modelOf(arranged(server('A lesson')))
  const kept = JSON.parse(JSON.stringify(first.toJson().layout)) as IJsonRowNode
  kept.children![0]!.weight = 30
  const m = modelOf(arranged(server('A lesson, renamed'), kept))
  assert.equal(tabOf(m, 't1').isEnableClose(), true)
  assert.equal(tabOf(m, 't1').getName(), 'A lesson, renamed')
  assert.equal(tabOf(m, 'main').isEnableClose(), false)
  assert.equal((m.toJson().layout.children![0] as { weight?: number }).weight, 30)
})
