# Seed scripts

The seed (forge 22o, `documentation/Infrastructure.md`) is the one step of Infrastructure as Code run by hand. On the machine Axiom is to use, or in a new LXD VM on this machine, it installs and initializes LXD, launches the first NATS instance and the server instance, installs the first-party packages from the apt repository on a channel, starts the first `serve` with the control plane, makes its first administrator, and commits a first configuration describing what it made, marked applied. Every later change is a version applied by blueprints.

Run again, it changes nothing. The administrator's password is read from stdin and passed on stdin, never on a command line or to the terminal.

## Scripts

### `seed.sh`

```sh
# on a machine you have (on premise, or one you operate)
scripts/infra/seed/seed.sh --adopt --site lab --repo https://repo.example/axiom \
  --repo-key key.asc --admin tony < password.txt

# in a new LXD VM on this machine
scripts/infra/seed/seed.sh --provider lxd --name axiom-seed --site lab \
  --repo https://repo.example/axiom --repo-key key.asc --admin tony < password.txt
```

Choose one mode: `--adopt` (use this machine) or `--provider lxd` (make an LXD VM, named by `--name`). It is the only provider accepted: `azure`, `digitalocean` and `fly` are refused, since their hosts come from their own parts (22l to 22n), and you run `--adopt` on the host they make.

| Option | Default | Meaning |
|---|---|---|
| `--site ID` | | The site's id: lower case, digits and dashes |
| `--site-name NAME` | | Its display name |
| `--repo URL` | | The apt repository's URL |
| `--repo-key FILE` | | The repository's ASCII-armoured public key |
| `--channel NAME` | `stable` | The repository suite |
| `--package NAME` | `axiom-server` | The server package (`forge-server` for Forge) |
| `--server-bin NAME` | `foundation` | The server's binary name |
| `--import-cmd "CMD"` | `<server-bin> infra import` | The command that imports the first configuration (`forge infra-import` for Forge) |
| `--admin NAME` | | The first administrator; the password is stdin's first line |
| `--image IMAGE` | `ubuntu:24.04` | The LXD image |

### `lib.sh` (sourced, not run)

Sourced by `seed.sh`. Each step checks before it acts: `log` and `die`, `on NAME CMD...` (runs a command in an LXD instance with stdin passed through), `ensure_snap` (installs a snap unless installed), and the other `ensure_*` steps. It sets `shopt -s inherit_errexit` so a failure inside `$(…)` stops the script.
