// A message file's path under the API (forge 68v), apart so it is tested
// without a browser. A member's tab naming no tenant means their own.
export function filePath(guest: boolean, tenant: string | undefined, ...parts: string[]): string {
  return [guest ? '/guest/files' : '/nexus/files', tenant || 'own', ...parts].map((x, i) => (i === 0 ? x : encodeURIComponent(x))).join('/')
}
