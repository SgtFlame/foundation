// Which field a handler asked to put the cursor in (the focus action, forge
// 099-051): its editor may not be on the page yet, so the request waits for
// it for a while. One request at a time, the last one.

const waitMs = 10_000

let wanted: { key: string; until: number } | undefined
const editors = new Map<string, Set<() => void>>()

export const fieldKey = (entity: string, id: string, field: string) => `${entity}/${id}/${field}`

export function focusField(key: string, now = Date.now()) {
  const shown = editors.get(key)
  if (shown?.size) {
    wanted = undefined
    // The one shown last, when two tabs show it
    ;[...shown].at(-1)!()
  } else wanted = { key, until: now + waitMs }
}

// onFocusField has focus called when the field is asked for, at once if it
// already was. Called once the editor can be typed in; gives its removal.
export function onFocusField(key: string, focus: () => void, now = Date.now()): () => void {
  const shown = editors.get(key) ?? new Set()
  shown.add(focus)
  editors.set(key, shown)
  if (wanted?.key === key) {
    const inTime = now < wanted.until
    wanted = undefined
    if (inTime) focus()
  }
  return () => {
    shown.delete(focus)
    if (!shown.size && editors.get(key) === shown) editors.delete(key)
  }
}
