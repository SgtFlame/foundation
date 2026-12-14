// When useUserNames reads the tenant's people again (forge 099-016): the
// list is read once per page, so a person added since, such as a guest a
// client's approver was just invited as, is named by id until it is. Ids
// the list does not name are asked for once each, and never after a read
// the person may not make.

export function idsToAsk(known: ReadonlyMap<string, string>, ids: readonly string[], asked: ReadonlySet<string>, denied: boolean): string[] {
  if (denied) return []
  const out: string[] = []
  for (const id of ids) if (id && !known.has(id) && !asked.has(id) && !out.includes(id)) out.push(id)
  return out
}
