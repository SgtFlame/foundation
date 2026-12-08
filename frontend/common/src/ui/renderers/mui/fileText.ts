// fileText is a table's file column cell (forge 45f): an uploaded file's
// name and size ({id, name, size, contentType}, as a file field or a
// form's answer holds it), or several such joined.
export function fileText(v: unknown): string {
  if (Array.isArray(v)) return v.map(fileText).filter(Boolean).join(', ')
  if (v === null || v === undefined) return ''
  if (typeof v !== 'object') return String(v)
  const f = v as { name?: unknown; size?: unknown }
  const name = typeof f.name === 'string' && f.name ? f.name : 'a file'
  return typeof f.size === 'number' ? `${name} (${sizeText(f.size)})` : name
}

// sizeText is a file's size as a person reads it: bytes, KB or MB.
export function sizeText(bytes: number): string {
  if (bytes < 1024) return `${bytes} bytes`
  if (bytes < 1024 * 1024) return `${Math.round(bytes / 1024)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
}
