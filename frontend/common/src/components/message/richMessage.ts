// The formatting editor's document: what a message may hold and no more,
// written back as Markdown by messageDoc (forge 68z-1).

import { InputRule, Mark, markInputRule, Node, type Extensions } from '@tiptap/core'
import StarterKit from '@tiptap/starter-kit'
import Link from '@tiptap/extension-link'
import { safeHref } from '../markdown/links.ts'
import { EmojiShortcodes } from '../../editors/richtext/emojiTyping.tsx'

// A table or a picture stays the Markdown it is
const kept = (name: string, inline: boolean) => Node.create({
  name,
  group: inline ? 'inline' : 'block',
  inline,
  atom: true,
  addAttributes: () => ({ markdown: { default: '' } }),
  // Never read from pasted HTML
  renderHTML: ({ node }) => [inline ? 'code' : 'pre', { 'data-kept': '' }, String(node.attrs.markdown)],
  renderText: ({ node }) => String(node.attrs.markdown),
})

// StarterKit's code may be nothing else as well; Markdown's may be bold
const Code = Mark.create({
  name: 'code',
  excludes: '',
  code: true,
  exitable: true,
  parseHTML: () => [{ tag: 'code' }],
  renderHTML: () => ['code', 0],
  addCommands() {
    return { toggleCode: () => ({ commands }) => commands.toggleMark(this.name) }
  },
  addKeyboardShortcuts() {
    return { 'Mod-e': () => this.editor.commands.toggleMark(this.name) }
  },
  addInputRules() {
    return [markInputRule({ find: /(?:^|[^`])(`([^`]+)`)$/, type: this.type })]
  },
})

const MessageLink = Link.extend({
  // [words](address) becomes a link as its ) is typed
  addInputRules() {
    return [
      new InputRule({
        find: /\[([^[\]]+)\]\((\S+?)\)$/,
        handler: ({ state, range, match }) => {
          const href = safeHref(match[2])
          if (!href) return null
          state.tr.replaceWith(range.from, range.to, state.schema.text(match[1], [this.type.create({ href })])).removeStoredMark(this.type)
        },
      }),
    ]
  },
})

export const messageExtensions = (): Extensions => [
  StarterKit.configure({ code: false }),
  Code,
  MessageLink.configure({
    openOnClick: false,
    autolink: true,
    defaultProtocol: 'https',
    isAllowedUri: (url) => safeHref(url) !== undefined,
    HTMLAttributes: { rel: 'noopener noreferrer nofollow', target: null },
  }),
  EmojiShortcodes,
  kept('keptBlock', false),
  kept('keptInline', true),
]
