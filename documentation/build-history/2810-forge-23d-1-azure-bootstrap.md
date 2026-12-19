### Forge 23d-1: the Azure bootstrap

Built 2026-12-04 ([Infrastructure.md](Infrastructure.md) › *Built in forge 23d-1*). It adds `backend/scripts/deploy/azure-bootstrap.sh`, which makes what an Azure subscription needs before Axiom can make hosts there: the core group, a Key Vault holding Vault's unseal key, the hosts' identity, a budget, a passphrase SSH key and a service principal. It hands the subscription to a running serve as an `infra.azure` connection through `cli infra connect`, which reads the secret from stdin. `infra/deploycheck` runs the script twice against a fake `az`. The seed no longer passes the administrator's password to `jq` as an argument.

What later parts must do: read what the bootstrap made from `azure.env` in its state folder, never ask Azure again for it. Never pass a secret as an argument, not even to a local tool such as `jq`; pipe it on stdin. The `core` resource group kind (`azure.GroupCore`) holds what a location needs before any host.

Since forge 23e (2026-12-19) these deploy scripts and `deploycheck` live in forge, not Foundation ([Infrastructure.md](Infrastructure.md) › *Built in forge 23d-1*).
