// The files of Nexus messages (forge 68v): one place for their addresses.
// A guest's client has routes of its own, and a tab of another tenant (a
// global space) names it, since a message's files are kept with it.

import { API_BASE, http } from './http/client.ts'
import type { FileRef, UploadFileResponse } from './Records.ts'
import { filePath } from './messageFilePath.ts'

let guest = false

export const MessageFiles = {
  // The guest client says so once, at start
  configure(options: { guest: boolean }) {
    guest = options.guest
  },
  url(tenant: string | undefined, message: string, file: string): string {
    return API_BASE + filePath(guest, tenant, message, file)
  },
  // Uploads a file for a message in channel; the message then posted holds
  // the reference it gives. progress is told from 0 to 1.
  async upload(tenant: string | undefined, channel: string, file: File, progress?: (done: number) => void): Promise<FileRef> {
    const form = new FormData()
    form.append('channel', channel)
    form.append('file', file)
    const response = await http.post<UploadFileResponse>(filePath(guest, tenant, 'upload'), form, {
      headers: { 'Content-Type': 'multipart/form-data' },
      onUploadProgress: (e) => progress?.(e.total ? e.loaded / e.total : 0),
    })
    return response.data.file!
  },
}
