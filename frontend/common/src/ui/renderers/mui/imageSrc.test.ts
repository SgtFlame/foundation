import { test } from 'node:test'
import assert from 'node:assert/strict'
import { imageSrc } from './imageSrc.ts'

test('imageSrc keeps data images, https and own paths only', () => {
  assert.equal(imageSrc('data:image/svg+xml;base64,PHN2Zz4='), 'data:image/svg+xml;base64,PHN2Zz4=')
  assert.equal(imageSrc(' https://example.com/a.png '), 'https://example.com/a.png')
  assert.equal(imageSrc('/api/v1/records/files/x'), '/api/v1/records/files/x')
  for (const bad of ['javascript:alert(1)', '//evil.example/a.png', 'http://example.com/a.png', 'data:text/html;base64,PGI+', 'data:image/svg+xml,<svg onload=x>', '', 3, undefined]) {
    assert.equal(imageSrc(bad), undefined, String(bad))
  }
})
