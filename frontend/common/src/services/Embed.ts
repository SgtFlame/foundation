// Client for the backend Embed REST handlers (backend/features/ai/rest/embedhandlers)

import { http, type ResponseStatus } from './http/client.ts'

export { ServiceError } from './http/client.ts'

// Wire DTOs mirroring backend/features/ai/rest/embeddto. uint64 IDs are
// strings, since a JavaScript number cannot hold every uint64.

// Which side of a search a text is on; providers such as Gemini embed them differently
export type EmbedPurpose = 'document' | 'query'

export interface EmbedRequest {
  texts: string[]
  purpose?: EmbedPurpose // default 'document'
  title?: string
  model?: string
}

export interface EmbedResponse extends ResponseStatus {
  vectors?: number[][] // unit length, one per text
  model?: string
  dimensions?: number
  inputTokens?: number
}

export interface DescribeRequest {
}

export interface DescribeResponse extends ResponseStatus {
  model?: string
  dimensions?: number
  maxBatch?: number
}

// An item of a list the caller holds: its id there and what it says
export interface RankItem {
  id: string
  text: string
}

export interface RankRequest {
  query: string
  items: RankItem[] // at most 1000
  limit?: number // default 10
}

export interface RankMatch {
  id: string
  score: number
}

export interface RankResponse extends ResponseStatus {
  matches?: RankMatch[] // best first
}

export const Embed = {
  async embed(request: EmbedRequest): Promise<EmbedResponse> {
    const response = await http.post<EmbedResponse>('/ai/embed', request)
    return response.data
  },

  async describe(request: DescribeRequest = {}): Promise<DescribeResponse> {
    const response = await http.post<DescribeResponse>('/ai/embed/describe', request)
    return response.data
  },

  // The items closest in meaning to the query (forge 89i)
  async rank(request: RankRequest, signal?: AbortSignal): Promise<RankResponse> {
    const response = await http.post<RankResponse>('/ai/embed/rank', request, { signal })
    return response.data
  },
}
