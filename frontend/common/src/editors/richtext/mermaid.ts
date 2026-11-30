// Mermaid diagrams in the rich-text editor (forge 35f-2): a code block
// whose language is mermaid shows its diagram below it, drawn in the
// browser by mermaid (MIT, loaded on first use) with strict security, so
// a diagram's text cannot run script. The text stays the document's: the
// diagram is a decoration, never saved.

import { Extension } from '@tiptap/core'
import { Plugin, PluginKey } from '@tiptap/pm/state'
import { Decoration, DecorationSet } from '@tiptap/pm/view'
import type { Node as PmNode } from '@tiptap/pm/model'

export const isMermaid = (language: unknown): boolean => typeof language === 'string' && language.trim().toLowerCase() === 'mermaid'

const key = new PluginKey<DecorationSet>('mermaid')
const drawn = new Map<string, Promise<string>>() // diagram text → SVG or an error's text
let next = 0

type MermaidApi = typeof import('mermaid').default
let loading: Promise<MermaidApi> | undefined

function load(): Promise<MermaidApi> {
  return (loading ??= import('mermaid').then((m) => {
    const dark = typeof window !== 'undefined' && window.matchMedia?.('(prefers-color-scheme: dark)').matches
    m.default.initialize({ startOnLoad: false, securityLevel: 'strict', theme: dark ? 'dark' : 'default' })
    return m.default
  }))
}

function draw(text: string): Promise<string> {
  let p = drawn.get(text)
  if (!p) {
    p = load()
      .then((m) => m.render(`mermaid-${++next}`, text))
      .then((r) => r.svg)
      .catch((e: unknown) => `<pre class="mermaid-error">${String((e as Error)?.message ?? e).replace(/[<>&]/g, (c) => ({ '<': '&lt;', '>': '&gt;', '&': '&amp;' })[c]!)}</pre>`)
    drawn.set(text, p)
    if (drawn.size > 100) drawn.delete(drawn.keys().next().value!)
  }
  return p
}

function decorations(doc: PmNode): DecorationSet {
  const decos: Decoration[] = []
  doc.descendants((node, pos) => {
    if (node.type.name === 'codeBlock' && isMermaid(node.attrs.language) && node.textContent.trim()) {
      const text = node.textContent
      decos.push(Decoration.widget(pos + node.nodeSize, () => {
        const box = document.createElement('div')
        box.className = 'mermaid-diagram'
        box.contentEditable = 'false'
        box.style.cssText = 'display:flex;justify-content:center;padding:8px 0;overflow-x:auto'
        void draw(text).then((svg) => { box.innerHTML = svg })
        return box
      }, { side: 1, key: `mermaid:${text}`, ignoreSelection: true }))
      return false
    }
    return true
  })
  return DecorationSet.create(doc, decos)
}

export const Mermaid = Extension.create({
  name: 'mermaid',
  addProseMirrorPlugins() {
    return [new Plugin<DecorationSet>({
      key,
      state: {
        init: (_, state) => decorations(state.doc),
        apply: (tr, set) => (tr.docChanged ? decorations(tr.doc) : set),
      },
      props: { decorations: (state) => key.getState(state) },
    })]
  },
})
