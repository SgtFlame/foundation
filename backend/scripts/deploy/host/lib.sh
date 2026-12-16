# shellcheck shell=bash
# Sourced by host.sh and axiom-unlock (forge 23d-4). Every ensure_* and
# sync_* checks before it acts, so a second run changes nothing. Secrets
# travel on stdin or through file descriptors, never on a command line, and
# are never written to a persistent disk; Vault's token is in VAULT_TOKEN,
# given to curl through a here-string header file.

shopt -s inherit_errexit # a failure inside $(…) stops the script too

# The bridge and the containers' fixed addresses, and WireGuard's.
BRIDGE_IP=10.10.0.1
VAULT_IP=10.10.0.10
NATS_IP=10.10.0.11
POSTGRES_IP=10.10.0.12
AXIOM_IP=10.10.0.20
WG_IP=10.99.0.1
WG_PORT=51820
export BRIDGE_IP VAULT_IP NATS_IP POSTGRES_IP AXIOM_IP WG_IP WG_PORT

log() { echo "$(basename "$0"): $*" >&2; }
die() { log "$*"; exit 1; }

# on NAME CMD...: runs CMD in the LXD container NAME, stdin passed through.
on() {
  local name=$1; shift
  lxc exec "$name" -- "$@"
}

# ensure_snap NAME: installs a snap unless it is installed.
ensure_snap() {
  if ! snap list "$1" >/dev/null 2>&1; then
    log "installing the $1 snap"
    snap install "$1" >/dev/null
  fi
}

# ensure_lxd_init PRESEED: initializes LXD unless its default pool exists.
ensure_lxd_init() {
  if ! lxc storage show default >/dev/null 2>&1; then
    log "initializing LXD"
    printf '%s\n' "$1" | lxd init --preseed
  fi
}

# ensure_apt PKG...: installs the host packages it lacks.
ensure_apt() {
  local missing=() p
  for p in "$@"; do
    # shellcheck disable=SC2016 # ${Status} is dpkg-query's
    [[ $(dpkg-query -W -f='${Status}' "$p" 2>/dev/null) == "install ok installed" ]] || missing+=("$p")
  done
  if (( ${#missing[@]} > 0 )); then
    log "installing ${missing[*]}"
    apt-get update -q >/dev/null
    DEBIAN_FRONTEND=noninteractive apt-get install -y -q "${missing[@]}" >/dev/null
  fi
}

# ensure_container NAME IP IMAGE: makes a container at a fixed address on
# the bridge unless it exists, starts it, and waits until it has booted.
ensure_container() {
  local name=$1 ip=$2 image=$3
  if ! lxc info "$name" >/dev/null 2>&1; then
    log "making the container $name at $ip"
    lxc init "$image" "$name" >/dev/null
    lxc config device override "$name" eth0 "ipv4.address=$ip" >/dev/null
  fi
  if [[ $(lxc list "$name" -c s --format csv) != RUNNING ]]; then
    lxc start "$name"
  fi
  on "$name" cloud-init status --wait >/dev/null 2>&1 || true
}

# ensure_packages NAME PKG...: installs the packages a container lacks.
ensure_packages() {
  local name=$1; shift
  local missing=() p
  for p in "$@"; do
    # shellcheck disable=SC2016 # ${Status} is dpkg-query's
    [[ $(on "$name" dpkg-query -W -f='${Status}' "$p" 2>/dev/null) == "install ok installed" ]] || missing+=("$p")
  done
  if (( ${#missing[@]} > 0 )); then
    log "installing ${missing[*]} in $name"
    on "$name" apt-get update -q >/dev/null
    on "$name" env DEBIAN_FRONTEND=noninteractive apt-get install -y -q "${missing[@]}" >/dev/null
  fi
}

# sync_file NAME PATH MODE: makes PATH in container NAME hold stdin; 0 when
# it changed it, 1 when it held it already.
sync_file() {
  local name=$1 path=$2 mode=$3 want have
  want=$(cat)
  have=$(on "$name" cat "$path" 2>/dev/null) || have=""
  [[ "$have" != "$want" ]] || return 1
  log "writing $path in $name"
  printf '%s\n' "$want" | lxc file push --create-dirs --mode "$mode" - "$name$path"
}

# sync_host_file PATH MODE: the same on the host.
sync_host_file() {
  local path=$1 mode=$2 want have
  want=$(cat)
  have=$(cat "$path" 2>/dev/null) || have=""
  [[ "$have" != "$want" || ! -e "$path" ]] || return 1
  log "writing $path"
  mkdir -p "$(dirname "$path")"
  printf '%s\n' "$want" >"$path.new"
  chmod "$mode" "$path.new"
  mv "$path.new" "$path"
}

# install_if_changed SRC DEST MODE: copies a file unless DEST holds it.
install_if_changed() {
  if cmp -s "$1" "$2"; then
    return 1
  fi
  log "installing $2"
  install -D -m "$3" "$1" "$2"
}

# ensure_unit NAME UNIT: enables and starts a container's unit unless it is.
ensure_unit() {
  local name=$1 unit=$2
  if ! on "$name" systemctl is-enabled --quiet "$unit" || ! on "$name" systemctl is-active --quiet "$unit"; then
    log "starting $unit in $name"
    on "$name" systemctl enable --now "$unit" >/dev/null 2>&1
  fi
}

# one_deb DIR NAME: the newest NAME_*.deb in DIR.
one_deb() {
  local deb
  deb=$(find "$1" -maxdepth 1 -name "${2}_*.deb" 2>/dev/null | sort -V | tail -1)
  [[ -n "$deb" ]] || die "no $2 package in $1"
  echo "$deb"
}

# ensure_deb NAME DEB: installs a package file in a container unless that
# version is installed.
ensure_deb() {
  local name=$1 deb=$2 pkg version
  pkg=$(dpkg-deb -f "$deb" Package)
  version=$(dpkg-deb -f "$deb" Version)
  # shellcheck disable=SC2016 # ${Version} is dpkg-query's
  if [[ $(on "$name" dpkg-query -W -f='${Version}' "$pkg" 2>/dev/null) != "$version" ]]; then
    log "installing $pkg $version in $name"
    lxc file push "$deb" "$name/root/$(basename "$deb")"
    on "$name" apt-get update -q >/dev/null
    on "$name" env DEBIAN_FRONTEND=noninteractive apt-get install -y -q "/root/$(basename "$deb")" >/dev/null
  fi
}

# ensure_host_deb DEB: the same on the host.
ensure_host_deb() {
  local deb=$1 pkg version
  pkg=$(dpkg-deb -f "$deb" Package)
  version=$(dpkg-deb -f "$deb" Version)
  # shellcheck disable=SC2016 # ${Version} is dpkg-query's
  if [[ $(dpkg-query -W -f='${Version}' "$pkg" 2>/dev/null) != "$version" ]]; then
    log "installing $pkg $version"
    DEBIAN_FRONTEND=noninteractive apt-get install -y -q "$deb" >/dev/null
  fi
}

# vapi METHOD PATH [JSON]: Vault's HTTP API at VAULT_ADDR, as VAULT_TOKEN
# when it is set, the body (if any) on curl's stdin. Prints the response
# body; returns 4 for 404 and 1 for another error. VAULT_WRAP_TTL wraps
# the response.
vapi() {
  local method=$1 path=$2 data=${3:-} headers="" out code body
  [[ -n "${VAULT_TOKEN:-}" ]] && headers="X-Vault-Token: $VAULT_TOKEN"
  [[ -n "${VAULT_WRAP_TTL:-}" ]] && headers+=$'\n'"X-Vault-Wrap-TTL: $VAULT_WRAP_TTL"
  local args=(-sS -X "$method" -w '\n%{http_code}')
  [[ -n "$data" ]] && args+=(-H 'Content-Type: application/json' --data-binary @-)
  out=$(printf '%s' "$data" | curl "${args[@]}" -H @<(printf '%s\n' "$headers") "$VAULT_ADDR/v1/$path") || return 1
  code=${out##*$'\n'} body=${out%$'\n'*}
  [[ "$code" != 404 ]] || return 4
  if (( code >= 400 )); then
    log "Vault answered $code for $method $path: $(jq -r '.errors | join("; ")' <<<"$body" 2>/dev/null || echo "$body")"
    return 1
  fi
  printf '%s' "$body"
}

# vault_health: Vault's health code (200 active, 501 not initialized, 503
# sealed), 000 when it does not answer.
vault_health() {
  curl -s -o /dev/null -w '%{http_code}' "$VAULT_ADDR/v1/sys/health" || true
}

# wait_vault CODES: waits until Vault's health is one of CODES (a regex).
wait_vault() {
  local i code
  for (( i = 0; i < ${HOST_WAIT_TRIES:-90}; i++ )); do
    code=$(vault_health)
    [[ "$code" =~ ^($1)$ ]] && return 0
    sleep "${HOST_WAIT_SECONDS:-2}"
  done
  die "Vault's health is $code, not $1"
}

# wait_serve URL: waits until the server is ready (axiom-unlock unseals it).
wait_serve() {
  local i state=""
  for (( i = 0; i < ${HOST_WAIT_TRIES:-90}; i++ )); do
    state=$(curl -fsS "$1/api/v1/bootstrap/status" 2>/dev/null | jq -r '.state // empty' 2>/dev/null) || state=""
    [[ "$state" == ready ]] && return 0
    # A server that failed and restarted is sealed again: unlock it now
    # rather than wait for the timer.
    if [[ "$state" == sealed ]] && (( i % 10 == 5 )); then
      systemctl start axiom-unlock.service >/dev/null 2>&1 || true
    fi
    sleep "${HOST_WAIT_SECONDS:-2}"
  done
  die "the server is ${state:-not answering}, not ready (journalctl -u axiom-unlock; lxc exec axiom -- journalctl -u axiom-serve)"
}

# setup_vault TENANT CLIENT_ID KEY_VAULT KEY: Vault in its container, from
# HashiCorp's repository, sealed by the Key Vault key through the VM's
# identity (no client secret: the identity's token comes from the
# instance metadata service).
setup_vault() {
  local tenant=$1 client_id=$2 key_vault=$3 key=$4 restart=0
  # shellcheck disable=SC2016 # expanded in the container
  if [[ -z $(on vault sh -c 'ls /etc/apt/sources.list.d/hashicorp.list 2>/dev/null') ]]; then
    log "adding HashiCorp's repository in vault"
    on vault sh -c 'apt-get update -q >/dev/null && DEBIAN_FRONTEND=noninteractive apt-get install -y -q gpg curl >/dev/null &&
      curl -fsSL https://apt.releases.hashicorp.com/gpg | gpg --dearmor -o /usr/share/keyrings/hashicorp.gpg &&
      echo "deb [signed-by=/usr/share/keyrings/hashicorp.gpg] https://apt.releases.hashicorp.com $(. /etc/os-release && echo "$VERSION_CODENAME") main" > /etc/apt/sources.list.d/hashicorp.list'
  fi
  ensure_packages vault vault
  sync_file vault /etc/vault.d/vault.hcl 0644 <<HCL && restart=1
ui            = false
disable_mlock = true
api_addr      = "http://$VAULT_IP:8200"

# Since Vault 2.0 generate-root needs a token unless named here, and the
# seed makes its root token from the recovery keys alone.
enable_unauthenticated_access = ["generate-root"]

storage "file" {
  path = "/opt/vault/data"
}

listener "tcp" {
  address     = "$VAULT_IP:8200"
  tls_disable = true
}

seal "azurekeyvault" {
  tenant_id  = "$tenant"
  vault_name = "$key_vault"
  key_name   = "$key"
}
HCL
  # The user-assigned identity Vault reaches Key Vault as.
  sync_file vault /etc/systemd/system/vault.service.d/axiom.conf 0644 <<UNIT && restart=1
[Service]
Environment=AZURE_CLIENT_ID=$client_id
UNIT
  if (( restart )); then
    on vault systemctl daemon-reload
    on vault systemctl restart vault
  fi
  ensure_unit vault vault
  wait_vault '200|429|501|503'
}

# vault_init: initializes Vault unless it is, revokes the first root token
# at once, and prints {"recoveryKeys": [...]} (or {} when it was already).
vault_init() {
  local init
  if [[ $(vapi GET sys/init | jq -r '.initialized') == true ]]; then
    echo '{}'
    return 0
  fi
  log "initializing Vault (auto-unsealed by Key Vault)"
  init=$(vapi PUT sys/init '{"recovery_shares": 3, "recovery_threshold": 2}')
  wait_vault 200
  VAULT_TOKEN=$(jq -r '.root_token' <<<"$init") vapi POST auth/token/revoke-self >/dev/null
  jq -c '{recoveryKeys: .recovery_keys_base64}' <<<"$init"
}

# root_token RECOVERY_JSON: a new root token made from the recovery keys
# ({"recoveryKeys": [...]}), printed for the caller to keep in a variable.
root_token() {
  local keys nonce otp key out encoded=""
  wait_vault 200
  keys=$(jq -r '.recoveryKeys[]? // empty' <<<"$1")
  [[ -n "$keys" ]] || die "no recovery keys on stdin"
  vapi DELETE sys/generate-root/attempt >/dev/null || true
  out=$(vapi PUT sys/generate-root/attempt '{}')
  nonce=$(jq -r '.nonce' <<<"$out")
  otp=$(jq -r '.otp' <<<"$out")
  while read -r key; do
    out=$(jq -nc --arg k "$key" --arg n "$nonce" '{key: $k, nonce: $n}' | { data=$(cat); vapi PUT sys/generate-root/update "$data"; })
    if [[ $(jq -r '.complete' <<<"$out") == true ]]; then
      encoded=$(jq -r '.encoded_token // .encoded_root_token' <<<"$out")
      break
    fi
  done <<<"$keys"
  [[ -n "$encoded" ]] || die "the recovery keys did not make a root token"
  # The encoded token is the token XOR the one-time password, in base64.
  printf '%s %s' "$encoded" "$otp" | python3 -c '
import base64, sys
enc, otp = sys.stdin.read().split()
enc += "=" * (-len(enc) % 4)
raw = base64.urlsafe_b64decode(enc) if ("-" in enc or "_" in enc) else base64.b64decode(enc)
print(bytes(a ^ b for a, b in zip(raw, otp.encode())).decode())'
}

# revoke_token: revokes VAULT_TOKEN, if any.
revoke_token() {
  if [[ -n "${VAULT_TOKEN:-}" ]]; then
    vapi POST auth/token/revoke-self >/dev/null 2>&1 || true
    unset VAULT_TOKEN
  fi
}

# random_secret: 40 random letters and digits.
random_secret() {
  head -c 64 /dev/urandom | base64 | tr -dc 'A-Za-z0-9' | cut -c1-40
}

# kv_get NAME: prints the foundation mount's secret NAME (its value).
kv_get() {
  vapi GET "foundation/data/$1" | jq -r '.data.data.value'
}

# kv_set NAME: writes stdin as the secret NAME's value.
kv_set() {
  local data
  data=$(jq -n --rawfile v /dev/stdin '{data: {value: ($v | rtrimstr("\n"))}}')
  vapi POST "foundation/data/$1" "$data" >/dev/null
}

# ensure_vault_secret NAME GENERATOR: makes the secret NAME from what
# GENERATOR prints, unless it exists.
ensure_vault_secret() {
  local rc=0
  vapi GET "foundation/data/$1" >/dev/null || rc=$?
  if (( rc == 4 )); then
    log "making $1 in Vault"
    $2 | kv_set "$1"
  elif (( rc != 0 )); then
    die "reading $1 from Vault failed"
  fi
}

# ensure_host_login TENANT PRINCIPAL: the azure auth method, by which the
# VM's identity (its object id PRINCIPAL) logs in as the host, and the
# axiom-host policy: the host's own secrets and the server's SecretIDs.
ensure_host_login() {
  local tenant=$1 principal=$2 policy
  if ! vapi GET sys/auth | jq -e '.data["azure/"]' >/dev/null; then
    log "enabling Vault's azure login"
    vapi POST sys/auth/azure '{"type": "azure"}' >/dev/null
  fi
  vapi POST auth/azure/config "$(jq -nc --arg t "$tenant" '{tenant_id: $t, resource: "https://management.azure.com/"}')" >/dev/null
  policy='path "foundation/data/host/*" { capabilities = ["create", "read", "update"] }
path "auth/approle/role/foundation/role-id" { capabilities = ["read"] }
path "auth/approle/role/foundation/secret-id" { capabilities = ["update"] }'
  vapi PUT sys/policies/acl/axiom-host "$(jq -nc --arg p "$policy" '{policy: $p}')" >/dev/null
  vapi POST auth/azure/role/host "$(jq -nc --arg p "$principal" '{bound_service_principal_ids: [$p], token_policies: ["axiom-host"], token_ttl: "15m", token_max_ttl: "30m"}')" >/dev/null
}

# ensure_pg_role: the axiom role, its password set from Vault through
# psql's stdin.
ensure_pg_role() {
  if [[ -z $(on postgres runuser -u postgres -- psql -tAc "SELECT 1 FROM pg_roles WHERE rolname = 'axiom'") ]]; then
    log "making the PostgreSQL role axiom"
    on postgres runuser -u postgres -- psql -qc "CREATE ROLE axiom LOGIN"
  fi
  { printf "ALTER ROLE axiom PASSWORD '"; kv_get server/postgres-password | tr -d '\n'; printf "';\n"; } |
    on postgres runuser -u postgres -- psql -q -v ON_ERROR_STOP=1 >/dev/null
}

# nginx_http DOMAIN: the front door's HTTP site: Let's Encrypt's challenges,
# everything else sent to HTTPS, and the HTTPS site axiom-unlock writes
# onto tmpfs once it has the certificate.
nginx_http() {
  cat <<NGINX
# Written by host.sh (forge 23d-4). The HTTPS site is /run/axiom/nginx/*.conf,
# written by axiom-unlock with the certificate it keeps in Vault.
server {
    listen 80 default_server;
    listen [::]:80 default_server;
    server_name $1;
    location /.well-known/acme-challenge/ {
        root /var/www/acme;
    }
    location / {
        return 301 https://\$host\$request_uri;
    }
}
include /run/axiom/nginx/*.conf;
NGINX
}

# nginx_https DOMAIN: the HTTPS site: the web UI's files, and the server
# behind /api (with the live connection's WebSocket) and /hooks.
nginx_https() {
  cat <<NGINX
# Written by axiom-unlock (forge 23d-4).
map \$http_upgrade \$connection_upgrade {
    default upgrade;
    ''      close;
}
server {
    listen 443 ssl http2;
    listen [::]:443 ssl http2;
    server_name $1;
    ssl_certificate     /run/axiom/tls/$1/fullchain.pem;
    ssl_certificate_key /run/axiom/tls/$1/privkey.pem;
    ssl_protocols TLSv1.2 TLSv1.3;
    add_header Strict-Transport-Security "max-age=31536000" always;
    client_max_body_size 100m;
    root /usr/share/axiom/ui;
    location / {
        try_files \$uri /index.html;
    }
    location /assets/ {
        expires 1y;
        add_header Cache-Control "public, immutable";
    }
    location ~ ^/(api|hooks)/ {
        proxy_pass http://$AXIOM_IP:8080;
        proxy_http_version 1.1;
        proxy_set_header Upgrade \$http_upgrade;
        proxy_set_header Connection \$connection_upgrade;
        proxy_set_header Host \$host;
        proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto https;
        proxy_buffering off;
        proxy_read_timeout 1h;
    }
}
NGINX
}
