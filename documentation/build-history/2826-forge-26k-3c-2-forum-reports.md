### Forge 26k-3c-2: forum reports

Built 2026-12-05 ([Nexus.md](Nexus.md) › *Changed in forge 26k-3c-2*): `nexus.message.report` keeps a `nexusReport` read by its reporter and the moderators it copies (`mods`), told by `onReport`; `nexus.report.resolve` removes the post through a `nexusModAction` or dismisses the report, with every open report of the post. Later parts: a record only some people should see can copy their ids into a list field its row rule reads (`mods`), as reports do.
