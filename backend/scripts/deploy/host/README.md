# Host scripts

What runs on the first deployment's VM (forge 23d-4, `documentation/Infrastructure.md`). `host-seed.sh` copies this folder to the VM over SSH and runs `host.sh` there as root. Nothing here keeps a secret on a persistent disk: Vault's recovery keys go to Key Vault, and the WireGuard key, the TLS key and the server's SecretID are handed out at run time by `axiom-unlock`.

The VM ends up with LXD and a bridge at `10.10.0.1/24`, four containers at fixed addresses (`vault` 10.10.0.10, `nats` 10.10.0.11, `postgres` 10.10.0.12, `axiom` 10.10.0.20), nginx as the front door, and WireGuard at `10.99.0.1/24`.

## Scripts

### `host.sh`

Run as root on the VM, by `host-seed.sh`. It has two subcommands, and running either again changes nothing.

```sh
sudo ./host.sh vault-init [options]   # initialize Vault; prints {"recoveryKeys": [...]} once, on stdout
sudo ./host.sh setup [options] < in   # everything else
```

`setup` reads `{"recoveryKeys": [...], "admin": NAME, "password": PASSWORD}` from stdin. Options:

| Option | Default | Meaning |
|---|---|---|
| `--seed DIR` | this folder | The copied scripts and packages |
| `--domain NAME` | | The hosted app, such as `axiom.example.com` |
| `--acme-email EMAIL` | | Let's Encrypt's address |
| `--tenant ID`, `--client-id ID` | | The directory and the unlock identity's client id |
| `--principal-id ID` | | The identity's object id |
| `--key-vault NAME` | | The Key Vault that auto-unseals Vault |
| `--unseal-key NAME` | `vault-unseal` | The key's name |
| `--wg-peer KEY=ADDRESS` | | Repeatable: a WireGuard peer and its address in `10.99.0.0/24` |
| `--server-package NAME` | `forge-server` | The server package the `axiom` container runs |
| `--ui-package NAME` | `axiom-ui` | The web UI package nginx serves |
| `--image IMAGE` | `ubuntu:24.04` | The container image |

### `lib.sh` (sourced, not run)

Shared by `host.sh` and the other host scripts: the bridge and container addresses, `ensure_*` and `sync_*` functions that check before they act, and the helpers that pass secrets through stdin and file descriptors. Vault's token is passed to `curl` through a header file.

### `axiom-unlock`

Run by systemd at boot and every five minutes (through the timer below). It logs in to Vault as the VM's user-assigned identity (the token comes from the instance metadata service, so the host keeps no credential), then:

- brings up `wg0` at `10.99.0.1/24`, with its private key on stdin and the peers in `/etc/axiom/wg-peers`;
- puts the TLS certificate and key for `$DOMAIN` on tmpfs (`/run/axiom/tls`), asking Let's Encrypt when Vault has none or it ends within 30 days, and writes the HTTPS site for nginx;
- gives the server a single-use, wrapped SecretID while it is sealed.

Its settings, which hold no secret, are in `/etc/axiom/unlock.env` (`DOMAIN`, `ACME_EMAIL`, `CLIENT_ID`), written by `host.sh`. You do not run it by hand; to run it now:

```sh
sudo systemctl start axiom-unlock.service
journalctl -u axiom-unlock.service
```

### `axiom-unlock.service`

The systemd unit for `axiom-unlock`: a oneshot, after the network, LXD, and nginx, with a ten-minute start timeout.

### `axiom-unlock.timer`

Runs the service 30 seconds after boot and then every five minutes.

```sh
sudo systemctl enable --now axiom-unlock.timer
systemctl list-timers axiom-unlock.timer
```
