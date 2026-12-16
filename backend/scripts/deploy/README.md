# Deploy scripts

Scripts that take a hosted Axiom from an Azure subscription to a running VM (forge 23d-1 to 23d-4, `documentation/Infrastructure.md`). They run in two places: `azure-bootstrap.sh` and `host-seed.sh` on the bootstrap Axiom's machine (a Codespace), and `host/` on the VM, copied there by `host-seed.sh`. Every script checks before it acts, so a second run changes nothing. A password is the first line of stdin, or asked at the terminal; it never goes on a command line.

## Scripts

### `lib.sh` (sourced, not run)

Shared by `azure-bootstrap.sh`: `ensure_provider` (registers a resource provider unless registered), `ensure_group` (makes a resource group unless it exists), and the other `ensure_*` checks for the Key Vault, identity, budget and service principal.

### `azure-bootstrap.sh`

Run once from the bootstrap Axiom's machine. It signs in to Azure (a device code, once), registers the providers, makes the core resource group `<prefix>-core-<location>` with a Key Vault (RBAC, purge protection) and the RSA key Vault auto-unseals with, the identity hosts reach it with, a monthly budget with alerts, a passphrase-protected SSH key, and the service principal `<prefix>-bootstrap`. Its secret goes straight from `az` to the bootstrap Axiom's connection through a pipe. Run again, it changes nothing.

```sh
scripts/deploy/azure-bootstrap.sh --admin tony --alert-email me@example.com < password.txt
```

| Option | Default | Meaning |
|---|---|---|
| `--admin NAME` | | The bootstrap Axiom's administrator (password on stdin's first line) |
| `--alert-email EMAIL` | | Budget alerts go here |
| `--server URL` | `http://localhost:8080` | The bootstrap Axiom |
| `--subscription ID` | the only one | The Azure subscription |
| `--location NAME` | `westus2` | Azure region |
| `--prefix NAME` | `axiom` | Prefix of every resource name |
| `--key-vault NAME` | `<prefix>-<8 hex of the subscription>` | The Key Vault |
| `--connection NAME` | `Azure` | The `infra.azure` connection's name |
| `--connect-cmd "CMD"` | `foundation infra connect` | Command that makes the connection (`forge infra-connect` for Forge) |
| `--budget USD` / `--no-budget` | 100 | Monthly budget |
| `--state DIR` | `/workspaces/.axiom-bootstrap` or `~/.axiom-bootstrap` | Holds the SSH key and `azure.env` (no secret) |
| `--rotate` | | Make a new service principal secret |
| `--ports LIST` | `22/tcp,80/tcp,443/tcp,51820/udp` | Inbound ports of the hosts' security group |
| `--disk-type TYPE` | `StandardSSD_LRS` | Host disk type |
| `--disk-size GB` | `128` | Host disk size |
| `--dns-zone NAME` | | Repeatable: makes an Azure DNS zone and prints its name servers |

### `host-seed.sh`

The host seed's driver, run from the bootstrap Axiom's machine after `azure-bootstrap.sh` and the infra deploy have made the VM. It points the app's DNS name at the VM, gets the release's packages (from GitHub with `gh`, or a local folder), copies `host/` and the packages to the VM over SSH (the key's passphrase is asked once, by `ssh-add`), and runs `host/host.sh` there: `vault-init` first, whose recovery keys go into Key Vault, then `setup`.

```sh
scripts/deploy/host-seed.sh --admin tony --domain axiom.example.com --release v0.1.0 < password.txt
```

| Option | Default | Meaning |
|---|---|---|
| `--admin NAME` | | The hosted Axiom's first administrator |
| `--domain NAME` | | The hosted app's name, such as `axiom.example.com` |
| `--zone NAME` | the domain without its first label | The Azure DNS zone; `--no-dns` skips DNS |
| `--host NAME` | `<location>-main-1` | The VM |
| `--release TAG` | | The release whose packages to fetch |
| `--repo OWNER/NAME` | `SgtFlame/forge` | Where the release comes from |
| `--packages DIR` | | Use packages already in a folder instead of a release |
| `--acme-email EMAIL` | | Let's Encrypt's notices |
| `--wg-peer KEY=10.99.0.N` | | Repeatable: a WireGuard peer's public key and address |
| `--state DIR` | as above | Holds `azure.env` |

### `host/` (run on the VM)

See [`host/README.md`](host/README.md): `host.sh` (run as root by `host-seed.sh`), its `lib.sh`, and the `axiom-unlock` service and timer that hand secrets out from Vault at boot and every five minutes.
