// imageSrc is a src an image may show: a data: image, an https address or
// this server's own path, never javascript: or another scheme (forge 45e-2).
export function imageSrc(v: unknown): string | undefined {
  const s = typeof v === 'string' ? v.trim() : ''
  if (/^data:image\/(png|jpeg|gif|webp|svg\+xml);base64,[A-Za-z0-9+/=]+$/.test(s) || /^https:\/\//.test(s) || /^\/(?!\/)/.test(s)) return s
  return undefined
}
