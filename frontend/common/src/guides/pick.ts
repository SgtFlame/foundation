// Pick (forge 170k-6): the Lesson editor's way to fill a step's anchor by
// clicking the place in the workbench. While picking, the anchored element
// under the pointer is outlined; the next click is taken (not passed on)
// and gives its anchor, a tab button gives tab:<kind>, Escape gives none.

import { TabNode } from 'flexlayout-react'
import { layoutModel } from './layouts.ts'

// anchorAt names the anchor of an element: its data-guide, else the main
// layout's tab whose button it is
export function anchorAt(el: Element | null): { anchor: string; element: Element } | undefined {
  if (!el) return undefined
  const marked = el.closest('[data-guide]')
  if (marked) return { anchor: marked.getAttribute('data-guide')!, element: marked }
  const button = el.closest('[data-layout-path]')
  const path = button?.getAttribute('data-layout-path')
  const model = layoutModel()
  if (!button || !path || !model) return undefined
  const content = path.replace(/\/tb(\d+)$/, '/t$1')
  let hit: TabNode | undefined
  model.visitNodes((n) => {
    if (!hit && n instanceof TabNode && n.getPath() === content) hit = n
  })
  return hit ? { anchor: `tab:${hit.getComponent() ?? hit.getId()}`, element: button } : undefined
}

let cancelCurrent: (() => void) | undefined

// pickAnchor waits for the author to click an anchored place
export function pickAnchor(): Promise<string | undefined> {
  cancelCurrent?.()
  return new Promise((resolve) => {
    const box = document.createElement('div')
    Object.assign(box.style, { position: 'fixed', pointerEvents: 'none', border: '2px solid #f9a825', borderRadius: '4px', zIndex: '2147483646', display: 'none' })
    const label = document.createElement('div')
    Object.assign(label.style, { position: 'fixed', pointerEvents: 'none', background: '#f9a825', color: '#000', font: '12px monospace', padding: '1px 4px', zIndex: '2147483647', display: 'none' })
    document.body.append(box, label)
    const style = document.createElement('style')
    style.textContent = '* { cursor: crosshair !important; }'
    document.head.append(style)
    const ignore = (t: EventTarget | null) => t instanceof Element && !!t.closest('[data-guide-recorder="ignore"]')
    const move = (e: PointerEvent) => {
      const a = ignore(e.target) ? undefined : anchorAt(e.target as Element)
      if (!a) {
        box.style.display = label.style.display = 'none'
        return
      }
      const r = a.element.getBoundingClientRect()
      Object.assign(box.style, { display: 'block', left: `${r.left - 2}px`, top: `${r.top - 2}px`, width: `${r.width}px`, height: `${r.height}px` })
      Object.assign(label.style, { display: 'block', left: `${r.left}px`, top: `${Math.max(0, r.top - 18)}px` })
      label.textContent = a.anchor
    }
    const finish = (v: string | undefined) => {
      document.removeEventListener('pointermove', move, true)
      document.removeEventListener('click', click, true)
      document.removeEventListener('pointerdown', swallow, true)
      document.removeEventListener('keydown', key, true)
      box.remove()
      label.remove()
      style.remove()
      cancelCurrent = undefined
      resolve(v)
    }
    const swallow = (e: Event) => {
      if (ignore(e.target)) return
      e.preventDefault()
      e.stopPropagation()
    }
    const click = (e: MouseEvent) => {
      if (ignore(e.target)) return
      swallow(e)
      finish(anchorAt(e.target as Element)?.anchor)
    }
    const key = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault()
        finish(undefined)
      }
    }
    cancelCurrent = () => finish(undefined)
    document.addEventListener('pointermove', move, true)
    document.addEventListener('pointerdown', swallow, true)
    document.addEventListener('click', click, true)
    document.addEventListener('keydown', key, true)
  })
}
