// Restoring a version (forge 35b-4): the room's writer puts an earlier
// document in place of the shared one as one Yjs transaction. y-prosemirror
// updates the fragment to it by difference, so text nobody changed keeps its
// identity and an edit someone makes at the same time lands in the restored
// text rather than being lost; headers, footers and the page setup follow
// it. collabservice.RestoreDoc sends it; content.ts binds it to the schema.
//
// Pure Yjs and ProseMirror, so `yarn test` runs it without a browser.

import { Node, type Schema } from 'prosemirror-model'
import { prosemirrorToYXmlFragment } from 'y-prosemirror'
import type * as Y from 'yjs'

export function restoreDocument(
  schema: Schema,
  doc: Y.Doc,
  body: Y.XmlFragment,
  sub: (name: string) => Y.XmlFragment,
  subs: readonly string[],
  json: Record<string, unknown>,
  setPage: (page: unknown) => void,
): string | undefined {
  const parsed = json.format === 1 && json.doc ? (json.doc as Record<string, unknown>) : json
  if (parsed.type !== 'doc') return 'the version is not a document'
  const { attrs, ...rest } = parsed as { attrs?: Record<string, unknown> }
  let node: Node
  const parts: [string, Node | undefined][] = []
  try {
    node = Node.fromJSON(schema, rest)
    for (const name of subs) {
      const s = attrs?.[name] as { type?: string } | undefined
      parts.push([name, s?.type === 'doc' ? Node.fromJSON(schema, s) : undefined])
    }
  } catch (e) {
    return `the version holds what this editor cannot show: ${(e as Error).message}`
  }
  doc.transact(() => {
    prosemirrorToYXmlFragment(node, body)
    setPage(attrs?.page)
    for (const [name, n] of parts) {
      const frag = sub(name)
      if (n) prosemirrorToYXmlFragment(n, frag)
      else if (frag.length > 0) frag.delete(0, frag.length)
    }
  }, 'restore')
  return undefined
}
