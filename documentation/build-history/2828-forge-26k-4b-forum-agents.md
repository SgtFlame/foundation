### Forge 26k-4b: agents in forums

Built 2026-12-05 ([Nexus.md](Nexus.md) › *Changed in forge 26k-4b*): a listening agent in a forum hears only new topics, answers one nobody has answered under it, and is offered `nexus.similarTopics` to point to an earlier topic; `nexus.readChannel` reads one topic with `topic`. Later parts: a tool an agent should use to find topics reads them through `nexus.similarTopics` or the records' search, so access and row rules decide; a test needing the records' search sets `dataDeps.Search` as `nexus_test.go` does.
