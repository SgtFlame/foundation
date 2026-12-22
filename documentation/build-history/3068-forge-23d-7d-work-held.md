### Forge 23d-7d: a restored server's work held (2026-12-22)

`features/hold` with `serve --hold-work`, the workbench's banner and *Release* dialog, `jobs.Held` with what fell due, `Runner.mend` for delayed jobs whose schedule a killed NATS lost, and the last drill's fields on `infraBackupSettings` ([ControlPlane.md](../ControlPlane.md) › *Work held after a restore*, [Jobs.md](../Jobs.md)). Later parts: work outside jobs and connectors waits for `wiring.Env.Work`.
