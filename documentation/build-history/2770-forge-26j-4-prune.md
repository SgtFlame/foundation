## Forge 26j-4, later: links of people who left are removed (2026-11-29)

Nexus's hourly `onPruneIdentities` trigger deletes outside chat links whose person is no longer in the tenant. Nexus's test stack can tick a schedule trigger (`stack.tick`, through `installs.Running` and `jobs.Runner.Enqueue`), a pattern for testing other `live.onSchedule` triggers.
