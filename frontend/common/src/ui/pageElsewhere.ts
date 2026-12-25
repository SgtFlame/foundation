// The page of an app tab that belongs to another tenant (forge 099-063: a
// global space's channel, Global spaces itself), or undefined for the
// person's own. The workbench's editors are the kinds of the apps installed
// in the person's own tenant, which may not have the app or another version
// of it, so such a tab opens its page (<appId>/<kind>, as the server names
// an installed app's pages) without one; the server decides who may.
export function pageElsewhere(object: { kind: string; tenant?: string }): string | undefined {
  const [prefix, app, kind] = object.kind.split(':')
  return object.tenant && prefix === 'app' && app && kind ? `${app}/${kind}` : undefined
}
