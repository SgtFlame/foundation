// Which addresses a link in someone's text may open: a web page, a mail, a
// phone number, or a place in Axiom; never javascript:, data: or a scheme
// nobody asked about (forge 68z-1).

export function safeHref(href: string): string | undefined {
  const url = href.trim()
  // A browser drops control characters inside a scheme, so "java\nscript:" is one
  // oxlint-disable-next-line no-control-regex
  if (/[\u0000-\u0020\u007f]/.test(url)) return undefined
  return /^(https?:\/\/[^/]|mailto:|tel:|workbench:)/i.test(url) ? url : undefined
}

// openOutside opens a safe address outside Axiom in a tab of its own that
// knows nothing of this one; false when it is no such address
export function openOutside(href: string): boolean {
  const url = safeHref(href)
  if (!url || /^workbench:/i.test(url)) return false
  window.open(url, '_blank', 'noopener,noreferrer')
  return true
}
