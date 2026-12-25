import assert from 'node:assert/strict'
import { test } from 'node:test'
import { headingLine, linkedFile } from './links.ts'

test('a relative link leads to a file of the Volume', () => {
  const at = ['managed', 'axiom-docs', 'crm', 'getting-started']
  assert.equal(linkedFile(at, 'mail.md'), 'managed/axiom-docs/crm/mail.md')
  assert.equal(linkedFile(at, '../crm.md#stages'), 'managed/axiom-docs/crm.md')
  assert.equal(linkedFile(at, './a%20b.doc.json'), 'managed/axiom-docs/crm/a b.doc.json')
  for (const href of ['https://x.example/a.md', 'mailto:a@b.md', 'workbench:markdown/1', '/a.md', '#here', 'picture.png', '%E0.md', '../../../../up.md'])
    assert.equal(linkedFile(at, href), undefined, href)
})

test('an anchor leads to its heading', () => {
  const text = '# CRM: Reference\n\n```\n## Who may do what\n```\n\n## Who may do what?\n'
  assert.equal(headingLine(text, 'crm-reference'), 1)
  assert.equal(headingLine(text, 'who-may-do-what'), 7)
  assert.equal(headingLine(text, 'nothing'), undefined)
})
