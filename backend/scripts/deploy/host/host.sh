#!/usr/bin/env bash
# The host seed (forge 23d-4, documentation/Infrastructure.md): runs as
# root on the first deployment's VM, copied there and started over SSH by
# host-seed.sh from the bootstrap Axiom's machine. Run again, it changes
# nothing.
#
#   host.sh vault-init [options]       initialize Vault: prints {"recoveryKeys": [...]} once
#   host.sh setup [options] < secrets  everything else; stdin is
#                                      {"recoveryKeys": [...], "admin": NAME, "password": PASSWORD}
#
# It installs LXD with a bridge (10.10.0.1/24) and four containers at fixed
# addresses: vault (10.10.0.10, HashiCorp Vault, auto-unsealed by the Key
# Vault key through the VM's user-assigned identity), nats (10.10.0.11,
# nats-server with JetStream), postgres (10.10.0.12, PostgreSQL with C
# collation) and axiom (10.10.0.20, the server package's serve, unsealed
# from Vault). On the host: nginx, the front door (the web UI package's
# files and the server behind /api and /hooks), WireGuard (10.99.0.1/24),
# and axiom-unlock, which at boot and every five minutes logs in to Vault
# as the VM's identity and hands out what is kept only there: the
# WireGuard key (wg set … private-key /dev/stdin), the TLS key (onto
# tmpfs, Let's Encrypt asked when it is missing or old) and the server's
# single-use SecretID. No secret is written to a persistent disk, put on a
# command line or printed but Vault's recovery keys, once, on stdout.
#
# Options: --seed DIR (the copied scripts and packages, default the
# script's folder), --domain NAME (the hosted app, e.g. axiom.trafnoai.com),
# --acme-email EMAIL, --tenant ID and --client-id ID (the directory and the
# identity's client id), --principal-id ID (the identity's object id),
# --key-vault NAME, --unseal-key NAME, --wg-peer KEY=ADDRESS (repeatable: a
# WireGuard peer's public key and its address in 10.99.0.0/24),
# --server-package NAME (default forge-server), --ui-package NAME (default
# axiom-ui), --image IMAGE (default ubuntu:24.04).
set -euo pipefail
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=lib.sh
source "$here/lib.sh"

cmd=${1:-}
[[ "$cmd" == vault-init || "$cmd" == setup ]] || die "usage: host.sh vault-init|setup [options]"
shift
seed=$here domain="" acme_email="" tenant="" client_id="" principal_id="" key_vault="" unseal_key=vault-unseal
server_package=forge-server ui_package=axiom-ui image=ubuntu:24.04 peers=()
while [[ $# -gt 0 ]]; do
  case "$1" in
    --seed) seed=$2; shift 2 ;;
    --domain) domain=$2; shift 2 ;;
    --acme-email) acme_email=$2; shift 2 ;;
    --tenant) tenant=$2; shift 2 ;;
    --client-id) client_id=$2; shift 2 ;;
    --principal-id) principal_id=$2; shift 2 ;;
    --key-vault) key_vault=$2; shift 2 ;;
    --unseal-key) unseal_key=$2; shift 2 ;;
    --wg-peer) peers+=("$2"); shift 2 ;;
    --server-package) server_package=$2; shift 2 ;;
    --ui-package) ui_package=$2; shift 2 ;;
    --image) image=$2; shift 2 ;;
    *) die "unknown option $1" ;;
  esac
done

# setup's secrets are read first, then stdin is closed: lxc exec, apt-get
# and snap below would otherwise read (and lose) what is left of it.
input=""
if [[ "$cmd" == setup ]]; then
  input=$(cat)
fi
exec </dev/null
[[ $(id -u) == 0 || -n "${HOST_NOT_ROOT:-}" ]] || die "run as root"
uuid='^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'
[[ "$tenant" =~ $uuid && "$client_id" =~ $uuid ]] || die "--tenant and --client-id are the directory's and the identity's ids"
[[ "$key_vault" =~ ^[a-zA-Z][a-zA-Z0-9-]{1,22}[a-zA-Z0-9]$ ]] || die "--key-vault names the Key Vault"
export VAULT_ADDR=http://$VAULT_IP:8200

# Every step needs LXD, the bridge and the vault container.
ensure_apt jq curl python3 nginx wireguard-tools certbot
ensure_snap lxd
ensure_lxd_init "$(printf 'storage_pools:\n- name: default\n  driver: dir\nnetworks:\n- name: lxdbr0\n  type: bridge\n  config: {ipv4.address: %s/24, ipv4.nat: "true", ipv6.address: none}\nprofiles:\n- name: default\n  devices:\n    root: {path: /, pool: default, type: disk}\n    eth0: {name: eth0, network: lxdbr0, type: nic}' "$BRIDGE_IP")"
ensure_container vault "$VAULT_IP" "$image"
setup_vault "$tenant" "$client_id" "$key_vault" "$unseal_key"

if [[ "$cmd" == vault-init ]]; then
  vault_init
  exit 0
fi

[[ "$principal_id" =~ $uuid ]] || die "--principal-id is the identity's object id"
[[ "$domain" =~ ^([a-z0-9-]+\.)+[a-z]{2,}$ ]] || die "--domain is the hosted app's name, e.g. axiom.trafnoai.com"
for p in "${peers[@]}"; do
  [[ "$p" =~ ^[A-Za-z0-9+/]{42}[AEIMQUYcgkosw480]=\=10\.99\.0\.([2-9]|[1-9][0-9]|1[0-9][0-9]|2[0-4][0-9]|25[0-4])$ ]] || die "--wg-peer $p is not KEY=10.99.0.N (a WireGuard public key, N from 2)"
done
server_deb=$(one_deb "$seed/packages" "$server_package")
ui_deb=$(one_deb "$seed/packages" "$ui_package")

# The root token, for this run only: made from the recovery keys on stdin
# (read at the top)
# and revoked when the script ends however it ends.
admin=$(jq -r '.admin // empty' <<<"$input")
[[ "$admin" =~ ^[A-Za-z0-9._-]+$ ]] || die "stdin names no administrator"
VAULT_TOKEN=$(root_token "$input")
export VAULT_TOKEN
trap 'revoke_token' EXIT

# Vault's mount, policy and AppRole for the server, its bootstrap secrets,
# and the host's own login.
role_id=$(FOUNDATION_VAULT_MOUNT=foundation "$seed/secrets/init.sh" | sed -n 's/^role ID: //p')
[[ -n "$role_id" ]] || die "secrets/init.sh gave no role ID"
ensure_vault_secret server/postgres-password random_secret
ensure_vault_secret host/wireguard-key "wg genkey"
ensure_host_login "$tenant" "$principal_id"

# PostgreSQL: the two databases with C collation, the axiom role's password
# from Vault (through psql's stdin).
ensure_container postgres "$POSTGRES_IP" "$image"
ensure_packages postgres postgresql
pg_conf=$(on postgres sh -c 'ls -d /etc/postgresql/*/main | tail -1')
if sync_file postgres "$pg_conf/conf.d/axiom.conf" 0644 <<<"listen_addresses = 'localhost,$POSTGRES_IP'"$'\n'"password_encryption = 'scram-sha-256'"; then
  restart=1
else
  restart=0
fi
# pg_hba.conf whole: Ubuntu's own entries plus the server's. (Appending to
# the file once lost it: lxc exec in the push's arguments read the pipe.)
if sync_file postgres "$pg_conf/pg_hba.conf" 0644 <<HBA; then
local   all             postgres                                peer
local   all             all                                     peer
host    all             all             127.0.0.1/32            scram-sha-256
host    all             all             ::1/128                 scram-sha-256
local   replication     all                                     peer
host    replication     all             127.0.0.1/32            scram-sha-256
host    replication     all             ::1/128                 scram-sha-256
host    axiom,axiom_app axiom           $AXIOM_IP/32            scram-sha-256
HBA
  restart=1
fi
if (( restart )) || ! on postgres runuser -u postgres -- pg_isready -q; then
  on postgres systemctl restart postgresql
fi
# systemctl returns before the cluster (postgresql@<version>-main) is up.
for (( i = 0; ; i++ )); do
  on postgres runuser -u postgres -- pg_isready -q && break
  (( i < 60 )) || die "PostgreSQL did not start (lxc exec postgres -- journalctl -u 'postgresql@*')"
  sleep 1
done
ensure_pg_role
for db in axiom axiom_app; do
  if [[ -z $(on postgres runuser -u postgres -- psql -tAc "SELECT 1 FROM pg_database WHERE datname = '$db'") ]]; then
    log "making the database $db"
    on postgres runuser -u postgres -- createdb -T template0 -E UTF8 --locale C -O axiom "$db"
  fi
done

# NATS with JetStream, reached only on the bridge.
ensure_container nats "$NATS_IP" "$image"
# NATS's own package, not Ubuntu's 2.10: the server needs 2.12 or later
# (atomic batches, message schedules). Keep it at go.mod's nats-server.
nats_version=2.15.2
nats_sha256=f5987971cac644da0e462b2c2b45df305d13a288c2a810cca7a72b242a57ceae
nats_deb=/var/cache/axiom/nats-server-v$nats_version-amd64.deb
if [[ ! -f "$nats_deb" ]] || ! sha256sum -c --status <<<"$nats_sha256  $nats_deb"; then
  log "downloading nats-server $nats_version"
  mkdir -p /var/cache/axiom
  curl -fsSL -o "$nats_deb.new" "https://github.com/nats-io/nats-server/releases/download/v$nats_version/nats-server-v$nats_version-amd64.deb"
  sha256sum -c --status <<<"$nats_sha256  $nats_deb.new" || die "nats-server $nats_version's package does not match its checksum"
  mv "$nats_deb.new" "$nats_deb"
fi
ensure_deb nats "$nats_deb"
if sync_file nats /etc/nats-server.conf 0644 <<CONF; then
listen: "$NATS_IP:4222"
jetstream {
  store_dir: "/var/lib/nats-server"
}
CONF
  on nats systemctl restart nats-server 2>/dev/null || true
fi
# Our own unit, over the package's if it has one.
if sync_file nats /etc/systemd/system/nats-server.service 0644 <<UNIT; then
[Unit]
Description=NATS with JetStream (forge 23d-4)
After=network-online.target

[Service]
ExecStart=/usr/bin/nats-server -c /etc/nats-server.conf
ExecReload=/bin/kill -HUP \$MAINPID
Restart=on-failure
StateDirectory=nats-server

[Install]
WantedBy=multi-user.target
UNIT
  on nats systemctl daemon-reload
  on nats systemctl restart nats-server
fi
ensure_unit nats nats-server

# The server: its package and its unit, which starts sealed and waits for
# axiom-unlock.
ensure_container axiom "$AXIOM_IP" "$image"
# shellcheck disable=SC2016 # ${Version} is dpkg-query's
running=$(on axiom dpkg-query -W -f='${Version}' "$server_package" 2>/dev/null || true)
ensure_deb axiom "$server_deb"
# A new release restarts the server (it comes back sealed; wait_serve below
# has axiom-unlock unseal it).
if [[ -n "$running" && "$running" != $(dpkg-deb -f "$server_deb" Version) ]]; then
  log "restarting axiom-serve on $server_package $(dpkg-deb -f "$server_deb" Version)"
  on axiom systemctl restart axiom-serve
fi
if sync_file axiom /etc/systemd/system/axiom-serve.service 0644 <<UNIT; then
[Unit]
Description=Axiom serve (forge 23d-4), unsealed from Vault by the host's axiom-unlock
After=network-online.target
Wants=network-online.target

[Service]
ExecStart=/usr/bin/foundation serve --control-plane --addr $AXIOM_IP:8080 --data-dir /var/lib/axiom --kb-root /var/lib/axiom/kb --vault-addr http://$VAULT_IP:8200 --vault-role-id $role_id --nats-url nats://$NATS_IP:4222 --db postgres://axiom@$POSTGRES_IP:5432/axiom?sslmode=disable --app-db postgres://axiom@$POSTGRES_IP:5432/axiom_app?sslmode=disable --log-format json
Restart=on-failure
RestartSec=5
StateDirectory=axiom
CacheDirectory=axiom
Environment=LANCEDB_C_CACHE_DIR=/var/cache/axiom

[Install]
WantedBy=multi-user.target
UNIT
  on axiom systemctl daemon-reload
  on axiom systemctl restart axiom-serve
fi
ensure_unit axiom axiom-serve

# The front door: the web UI's files and nginx (HTTP until axiom-unlock has
# the certificate; it then writes the HTTPS site).
ensure_host_deb "$ui_deb"
mkdir -p /var/www/acme /etc/axiom
if sync_host_file /etc/nginx/sites-available/axiom 0644 < <(nginx_http "$domain"); then
  ln -sf /etc/nginx/sites-available/axiom /etc/nginx/sites-enabled/axiom
  rm -f /etc/nginx/sites-enabled/default
  nginx -t 2>/dev/null && systemctl reload nginx
fi

# WireGuard's peers (public keys only; the private key stays in Vault).
{
  for p in "${peers[@]}"; do
    printf '%s %s\n' "${p%=*}" "${p##*=}"
  done
} | sync_host_file /etc/axiom/wg-peers 0644 || true

# axiom-unlock, its settings (no secret) and its timer.
install_if_changed "$seed/axiom-unlock" /usr/local/sbin/axiom-unlock 0755 || true
install_if_changed "$seed/lib.sh" /usr/local/lib/axiom/lib.sh 0644 || true
sync_host_file /etc/axiom/unlock.env 0644 <<ENV || true
DOMAIN=$domain
ACME_EMAIL=$acme_email
CLIENT_ID=$client_id
ENV
for unit in axiom-unlock.service axiom-unlock.timer; do
  if install_if_changed "$seed/$unit" "/etc/systemd/system/$unit" 0644; then
    systemctl daemon-reload
  fi
done
systemctl enable --now axiom-unlock.timer >/dev/null 2>&1
systemctl start axiom-unlock.service || log "axiom-unlock failed this time; its timer tries again (journalctl -u axiom-unlock)"

# The hosted Axiom's first administrator (user 1, made Owner of the root
# tenant when serve starts again), the password through jq's stdin.
url=http://$AXIOM_IP:8080
wait_serve "$url"
if [[ $(curl -fsS "$url/api/v1/identity/status" | jq -r '.singleUser') == true ]]; then
  log "making the administrator $admin"
  jq -c '{tenantName: "Default", username: .admin, displayName: .admin, password: .password}' <<<"$input" |
    curl -fsS -o /dev/null -X POST -H 'Content-Type: application/json' --data-binary @- "$url/api/v1/identity/setup"
  on axiom systemctl restart axiom-serve
  sleep 2
  systemctl start axiom-unlock.service || true
  wait_serve "$url"
fi
unset input

jq -n --arg wg "$(wg show wg0 public-key 2>/dev/null || true)" '{wireguardPublicKey: $wg}'
log "done"
