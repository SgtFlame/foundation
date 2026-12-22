### Forge 72a-1: logs from every machine (2026-12-22)

`features/controlplane/gate` (`axiomd gate`, the only way into VictoriaLogs and VictoriaMetrics, over NATS), `features/controlplane/ship` (each daemon ships its machine's journal), `serve --monitor`, `logging.Target.Via`, slow and failed queries logged without their values (`db.queryLog`), `machine` in the Log Explorer, `scripts/victoriametrics.sh` ([Monitoring.md](../Monitoring.md)). No new dependency. Later parts: services on different machines or containers talk over NATS, never HTTP to each other's address.
