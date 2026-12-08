// TipTap's EditorContent, kept drawing its React node views (forge 62m-1b).
// When React hides and shows the editor again (a Suspense boundary above
// it suspending while a lazy chunk loads), EditorContent's class component
// is unmounted and mounted again without rendering: it makes the editor a
// new store of node views but keeps drawing the old one's, so every React
// node view (smart chips, bound blocks) stays empty. This renders it again
// whenever the editor's store is not the one last drawn.

import { useLayoutEffect, useRef, useState } from 'react'
import { EditorContent, type Editor } from '@tiptap/react'

export function StableEditorContent({ editor }: { editor: Editor | null }) {
  const drawn = useRef<unknown>(undefined)
  const [version, setVersion] = useState(0)
  // No deps: after every commit, and again when React shows it again
  useLayoutEffect(() => {
    const store = (editor as (Editor & { contentComponent?: unknown }) | null)?.contentComponent ?? null
    if (store && store !== drawn.current) {
      drawn.current = store
      setVersion((v) => v + 1)
    }
  })
  return <EditorContent editor={editor} data-views={version} />
}
