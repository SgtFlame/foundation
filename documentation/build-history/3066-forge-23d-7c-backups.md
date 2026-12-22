## Forge 23d-7c: backups as records

Built 2026-12-22 (`ControlPlane.md` › *Backups*, `Infrastructure.md` › *Copies in a second region*). A host's daemon reports its backups and their settings in its facts, and the control plane keeps them as `infraBackup` and `infraBackupSettings` records of the `infrastructure` app. A run's events are kept on the host until NATS takes them, so a script may stop NATS; a request that reaches a starting daemon twice runs once. `infra.compute@1` has `storage.setCopies` (Azure). The icon `backup` is in the icon map.
