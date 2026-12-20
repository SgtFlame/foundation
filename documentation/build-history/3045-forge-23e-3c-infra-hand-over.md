### Forge 23e-3c: handing a configuration to another server (2026-12-20)

`cli infra export <dir>` writes a configuration version as an export's files, and `cli infra import` takes `--connection ACCOUNT=NAME`, `--containers SITE=a,b,c` and `--plan` to read another server's export: the account gets this server's connection, containers made by hand get profiles and placements named after them, and the plan of the committed version must have nothing to do ([Infrastructure.md](../Infrastructure.md) › *Built in forge 23e-3c*). Later parts: a hand-over is checked by its plan, never applied.
