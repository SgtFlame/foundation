### Forge 72b-1: NATS, stream by stream (2026-12-22)

`features/monitoring` (`Push`, `WatchNATS`), `features/monitoring/natsmon` (the collector, the names, `monitoring.nats`), `ctl.NewLease` over KV `ctl_leases`, `serve --vmetrics-url`, `wiring.Env.Control` ([Monitoring.md](../Monitoring.md)). `Projections.Follow` and `FollowNew` take an `about` after the name. Later parts: describe each stream, bucket and consumer; do the control plane's one-place work under a `ctl` lease; read NATS's detail from `mon_nats` through the query, never by asking the system account again.
