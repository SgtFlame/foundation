// Page keepers' chips (forge 62m-2c): which of a page's headings a keeper
// owns. A section is owned by its heading's text as it reads on the page,
// trimmed, as docs' prosemirror.FindSection matches it on the server.

// What the editor shows of a page's keeper
export interface KeeperInfo {
  name: string
  // The headings of the sections it owns
  sections: string[]
  // suggest or edit
  mode?: string
}

// Whether a heading's text names a section the keeper owns
export function keptHeading(text: string, sections: readonly string[]): boolean {
  const t = text.trim()
  return t !== '' && sections.some((s) => s.trim() === t)
}

// The chip's label and its tooltip
export function keeperChip(k: KeeperInfo): { label: string; title: string } {
  const name = k.name.trim() || 'Page keeper'
  const how = k.mode === 'edit'
    ? 'it rewrites this section while nobody has changed it since its last run, and suggests once someone has'
    : 'its changes to this section come as suggestions'
  return { label: `🤖 ${name}`, title: `Kept current by ${name}: ${how}` }
}

// A keeper from doc.richText's keeper prop, or none
export function keeperOf(v: unknown): KeeperInfo | undefined {
  if (!v || typeof v !== 'object') return undefined
  const o = v as Record<string, unknown>
  const sections = Array.isArray(o.sections) ? o.sections.filter((s): s is string => typeof s === 'string' && s.trim() !== '') : []
  if (sections.length === 0) return undefined
  return { name: typeof o.name === 'string' ? o.name : '', sections, mode: typeof o.mode === 'string' ? o.mode : undefined }
}
