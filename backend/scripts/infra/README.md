# Infrastructure scripts

Scripts for bringing up Axiom's infrastructure by hand, and for proving that a platform can host it. [`seed/`](seed/README.md) holds the seed, the one step run by hand to make a first Axiom; `fly-lxd-proof.sh` is a check run once before choosing a platform for containers-only hosts (forge 22n).

## Scripts

### `fly-lxd-proof.sh`

Proves whether LXD (or Incus) runs well enough inside a Fly Machine to be a containers-only host. It starts one Ubuntu 24.04 Machine in an app of yours, installs Incus from Ubuntu's archive (a Machine has no systemd, so no snap), initializes it, launches one container, and reports `check <name> ok|fail <detail>` lines for cgroup v2, `/dev/kvm`, the kernel, the install, the storage drivers, networking and the container. The Machine is destroyed at the end, whatever happens.

```sh
FLY_API_TOKEN=... scripts/infra/fly-lxd-proof.sh --app my-proof-app
FLY_API_TOKEN=... scripts/infra/fly-lxd-proof.sh --app my-proof-app --region ams --size performance-2x
```

| Option | Default | Meaning |
|---|---|---|
| `--app NAME` | required | The Fly app the Machine is started in |
| `--region CODE` | `ams` | Fly region |
| `--size NAME` | `performance-2x` | Machine size |

Needs `flyctl` (`fly`) on the PATH and `FLY_API_TOKEN` in the environment; flyctl reads the token itself, and the script never prints it. Run `-h` for the header.
