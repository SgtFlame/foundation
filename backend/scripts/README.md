# Backend scripts

The shell and Python scripts that build, run, package, secure and deploy Foundation's backend (`backend/`, Go module `github.com/SgtFlame/foundation/backend`). Every script is run from anywhere; each one finds the backend folder itself. Each subdirectory has its own README with the usage of every script in it.

Each script's header comment at the top of the file is its full description; some also print it with `--help` or `-h`.

## The groups

**Build and run.** `build.sh` builds the CLI (`out/cli`) and the control plane daemon (`out/axiomd`), and runs the tests and vet through one entry point. `serve.sh` builds and runs `out/cli serve`, rebuilding it whenever Go sources change. `victorialogs.sh` runs a development VictoriaLogs for the server's logs, and `victoriametrics.sh` a VictoriaMetrics for its metrics. `setEnv.example.sh` is the template for `setEnv.sh`, the gitignored local environment (Gemini key, optional settings) that `serve.sh` sources.

**Packaging and releases.** `package.sh` builds the first-party Debian packages (the daemon, the server with its built-in infrastructure scripts (`--scripts`), and the web UI), `repo-key.sh` makes the signing key for the first-party apt repository, and `repo.sh` builds and signs one channel of that repository from packages. These feed the control plane's package and rollout model (forge 20f-1).

**Secrets (Vault).** [`secrets/`](secrets/README.md) prepares HashiCorp Vault for the server, unseals a running server through its AppRole, reads and writes the server's secrets without ever showing their values on a command line, and rotates the database key. `vault-dev.sh` runs a throwaway Vault for development.

**Deployment to Azure and hosts.** [`deploy/`](deploy/README.md) makes what must exist before Axiom can make hosts in an Azure subscription (`azure-bootstrap.sh`), and seeds a hosted VM with LXD containers for Vault, NATS, PostgreSQL and the server, nginx, WireGuard and the unlock timer (`host-seed.sh`, and `host/` on the VM itself). Every script in it checks before it acts, so running it again changes nothing.

**Infrastructure seed and proofs.** [`infra/`](infra/README.md) holds the one step run by hand to bring up the first Axiom on a machine (`seed/seed.sh`, which installs LXD and the first NATS and server instances and commits a first configuration), and a proof that LXD runs inside a Fly Machine (`fly-lxd-proof.sh`).

## Conventions

- Scripts that need a secret read it from stdin or a file descriptor, never from an argument, so it stays out of shell history and `ps`.
- Each script is idempotent where its header says so: a second run reports what exists and changes nothing.
- `setEnv.sh` is gitignored. Copy `setEnv.example.sh` to it and keep keys there, never in the repository.
- Scripts run on Linux with bash; the Azure and host scripts need the Azure CLI, `jq` or `curl` as their headers say.
