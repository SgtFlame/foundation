// The Form view's logic (forge 45c, form.fill): which fields show, the
// answers a submission sends, the steps and the required check. A field's
// condition reads only the answers kept above it, as the server's
// forms.Prepare does; the server's check at submit is the one that counts.
// Tested by fill.test.ts; type imports only from the rest of common.

import { holds, type Answers, type Condition } from './conditions.ts'

export interface FillPage {
  id: string
  title?: string
}

export interface FillField {
  id: string
  page?: string
  kind: string
  label?: string
  help?: string
  required?: boolean
  condition?: Condition | null
  default?: unknown
  // the records field its input is drawn as; none for layout items
  editor?: { id: string; name: string; type: string; required?: boolean; [k: string]: unknown }
}

export interface FillView {
  mode: '' | 'form' | 'entity'
  form?: string
  entity?: string
  title: string
  description?: string
  pages: FillPage[]
  fields: FillField[]
  // the text of the button that sends it; Send when left out
  submitText?: string
  confirmation?: string
  // where the public page goes after the confirmation
  next?: { url: string; site: string; seconds: number }
  // the editors' preview
  draft?: boolean
  problem?: string
}

const layout = new Set(['heading', 'paragraph', 'pageBreak'])

/** isLayout tells a field that holds no answer. */
export function isLayout(f: FillField): boolean {
  return layout.has(f.kind) || !f.editor
}

export function isEmpty(v: unknown): boolean {
  if (v === undefined || v === null || v === '') return true
  if (Array.isArray(v)) return v.length === 0
  return false
}

/** shown walks the fields in order and gives the ids of those whose
 * condition holds over the answers kept above them, and those answers. */
export function shown(fields: FillField[], values: Answers): { ids: Set<string>; answers: Answers } {
  const ids = new Set<string>()
  const answers: Answers = {}
  for (const f of fields) {
    if (!holds(f.condition ?? null, answers)) continue
    ids.add(f.id)
    if (!isLayout(f) && !isEmpty(values[f.id])) answers[f.id] = values[f.id]
  }
  return { ids, answers }
}

/** steps groups the fields by page, in the pages' order, fields of no
 * known page last; a step with no field is left out. */
export function steps(view: Pick<FillView, 'pages' | 'fields'>): { title?: string; fields: FillField[] }[] {
  const at = new Map(view.pages.map((p, i) => [p.id, i]))
  const groups: { title?: string; fields: FillField[] }[] = view.pages.map((p) => ({ title: p.title, fields: [] }))
  const rest: FillField[] = []
  for (const f of view.fields) {
    const i = f.page !== undefined ? at.get(f.page) : undefined
    if (i === undefined) rest.push(f)
    else groups[i].fields.push(f)
  }
  if (rest.length) groups.push({ fields: rest })
  return groups.filter((g) => g.fields.length > 0)
}

/** missing gives the ids of the required fields shown and not answered. */
export function missing(fields: FillField[], values: Answers): string[] {
  const { ids } = shown(fields, values)
  return fields.filter((f) => ids.has(f.id) && !isLayout(f) && f.required && isEmpty(values[f.id])).map((f) => f.id)
}

/** initial is the answers a form starts from: each field's default, then
 * the values given. */
export function initial(fields: FillField[], values: Answers | undefined): Answers {
  const out: Answers = {}
  for (const f of fields) if (!isLayout(f) && f.default !== undefined && f.default !== null) out[f.id] = f.default
  return { ...out, ...(values ?? {}) }
}

/** problemsOf turns a command's problems ([{path, message}]) into field
 * id → message, for paths answers.<id> (form.submit) and values.<id>
 * (record.create); the first other message is the error. */
export function problemsOf(problems: { path?: string; message?: string }[] | undefined): { byField: Record<string, string>; error: string } {
  const byField: Record<string, string> = {}
  let error = ''
  for (const p of problems ?? []) {
    const m = /^(?:args\.)?(?:answers|values)\.([^.]+)/.exec(p.path ?? '')
    if (m) byField[m[1]] ??= p.message ?? ''
    else if (!error) error = p.message ?? ''
  }
  return { byField, error }
}

/** nextText is what stands around the link to the page after the
 * confirmation. The app never leaves by itself, so it only offers the link;
 * a preview tells what the public page does. */
export function nextText(next: NonNullable<FillView['next']>, draft: boolean): { before: string; after: string } {
  if (!draft) return { before: 'Continue to ', after: '.' }
  const wait = next.seconds === 0 ? 'at once' : `after ${next.seconds} second${next.seconds === 1 ? '' : 's'}`
  return { before: 'The public page then goes to ', after: ` ${wait}.` }
}

/** stepOf is the step holding a field, or -1. */
export function stepOf(groups: { fields: FillField[] }[], id: string): number {
  return groups.findIndex((g) => g.fields.some((f) => f.id === id))
}
