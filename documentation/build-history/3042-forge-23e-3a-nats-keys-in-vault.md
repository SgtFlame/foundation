### forge 23e-3a: the NATS keys in Vault (2026-12-19)

The deployment's NATS keys may live in Vault (`--nats-keys vault:<path>`, `natsauth.VaultKeys`, `natsauth.OpenKeys`), read by serve with its own token after unsealing, so a hosted deployment keeps no NATS seed on a disk ([ControlPlane.md](ControlPlane.md) › *Changed in forge 23e-3a*). Later parts: open a deployment's keys only through `natsauth.OpenKeys` (never `DirKeys` of a flag's value), read creds as data (`Options.CredsData`), and keep any new deployment secret beside them through the `Keys` interface.
