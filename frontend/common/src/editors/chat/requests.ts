// Messages another editor sends to the chat (forge 35b-5: the rich-text
// editor's AI actions): the chat tab opens and sends each one as the
// person's message, in the mode it names, as if typed there. Requests made
// before the chat tab has mounted wait for it.

import type { EditorRegistry } from '../../pages/workbench/EditorRegistry.ts'
import { ChatObject } from './ChatObject.ts'

export interface ChatRequest {
  text: string
  mode?: string // a chat mode's id; the conversation's when unset
}

type Handler = (r: ChatRequest) => void

const waiting: ChatRequest[] = []
let handler: Handler | undefined

// askChat opens the chat and sends text as the person's message
export function askChat(registry: EditorRegistry, request: ChatRequest) {
  registry.edit(new ChatObject())
  if (handler) handler(request)
  else waiting.push(request)
}

// onChatRequest is the chat tab taking requests, those waiting first;
// it returns the function that stops it
export function onChatRequest(h: Handler): () => void {
  handler = h
  for (const r of waiting.splice(0)) h(r)
  return () => {
    if (handler === h) handler = undefined
  }
}
