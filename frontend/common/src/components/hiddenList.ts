import { measureElement, observeElementOffset, observeElementRect, type Virtualizer } from '@tanstack/react-virtual'

const laidOut = (el: Element | null) => !!el && el.getClientRects().length > 0

type List = Virtualizer<HTMLDivElement, Element>

// Options for a virtual list of measured rows in a workbench tab. A tab in
// the background is display: none, where the list and its rows measure 0 and
// scrollTop reads 0; a list that believed that would shrink, forget where it
// was and come back somewhere else, or blank (forge 099-041). With these it
// keeps what it knew until it is laid out again.
export const keptWhileHidden = {
  measureElement(el: Element, entry: ResizeObserverEntry | undefined, list: List): number {
    // A row that draws nothing is laid out, and is 0
    if (laidOut(el)) return measureElement(el, entry, list)
    return list.measurementsCache[list.indexFromElement(el)]?.size ?? 0
  },
  observeElementRect: (list: List, cb: (rect: { width: number; height: number }) => void) =>
    observeElementRect(list, (rect) => {
      if (laidOut(list.scrollElement)) cb(rect)
    }),
  observeElementOffset: (list: List, cb: (offset: number, isScrolling: boolean) => void) =>
    observeElementOffset(list, (offset, isScrolling) => {
      if (laidOut(list.scrollElement)) cb(offset, isScrolling)
      else cb(list.scrollOffset ?? 0, false)
    }),
}
