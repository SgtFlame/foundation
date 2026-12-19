### Forge 170k-2: guides as definitions

Built `features/guides`: the `guide` family on the `def` stream (projector `guides.guide`), its thirteen commands with inverses (`guide.publish` irreversible), `guides.Check` and the Go anchor parser, the queries `guide.list`, `guide.describe` and `guide.check` (with `global: true` reading the global tenant), the `guide` resource type (`read`, `write`, `publish`) and `wiring/guides.go`, which checks an until's command against installed apps. In the browser, `src/guides/until.ts` (`holds`, `mark`) on `window.axiomGuides`.

Later parts: the player (170k-3) watches `holds` for each step and plays `published.content`; narration clips (170k-5) hang off a step's narration segments; the Lesson editor (170k-6) sends only `guide.*` ops; a guide that names a new command or mark must still pass `guide.check`.
