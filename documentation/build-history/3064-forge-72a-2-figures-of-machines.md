### Forge 72a-2: figures of machines and services (2026-12-22)

`features/metrics` (declaring, the catalog, `Pusher`), `features/controlplane/collect` (the collectors `axiomd` runs), `lxd.Client.Metrics`, `shipMetrics` in `axiomd.json` ([Monitoring.md](../Monitoring.md)). New dependency: `github.com/VictoriaMetrics/metrics` (MIT). Later parts: measure only through `features/metrics`, with a label from its list; add a machine's figure as a collector that finds its own subject.
