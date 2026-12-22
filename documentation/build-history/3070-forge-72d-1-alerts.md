### Forge 72d-1: alerts

Built 2026-12-22 (`documentation/Monitoring.md` › *Built in forge 72d-1*). `features/monitoring/alerts`: rules, alerts and quiet times as records of the `infrastructure` app, 23 built-in rules shipped as data, an evaluator held by one process at a time, notifications and mail with a backup contact, and the live query `monitoring.preview`. `monitoring.range` gives the rules' limits and marks urgent alerts, and Health reads its limits from the rules. An event a page sends before its tree has come now waits for it (`UiSession`), so a link opens the page it names. Forge holds the pages.

`Projections.Settle` now asks twice before it takes *nothing pending* for *folded*: a consumer counts an event as pending a moment after its stream holds it, so a read right after a commit could miss it.
