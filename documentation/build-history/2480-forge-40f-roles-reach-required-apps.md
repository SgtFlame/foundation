## Forge 40f: app roles reach required apps' types, and app panels

Built 2026-11-28 (`Apps.md` › *Changed in forge 40f*). An app's manifest roles may name actions on the entity types of apps it requires (`Version.Required`, `authz.Role.NamesOn` crossing the `app` fence). `ui.openEditor` passes `app:<appId>:<kind>` through unchanged.

Later work must follow this rule: an app that reads another app's records requires it and names the types in a role. Never give it a service principal.

App panels: a manifest's `panels` place a prefab in another app's host slot (`mail:thread`). Each panel runs as the page `<appId>/panel:<id>` in its own app's context. A host draws its panels with the `app.panels` primitive, and the `app.panels` query lists them. Later work must follow this rule: a view of one app inside another app's page is a panel. Don't make the host app require the other app for it.
