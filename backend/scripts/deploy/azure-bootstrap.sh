#!/usr/bin/env bash
# The Azure bootstrap (forge 23d-1, documentation/Infrastructure.md): run
# once from the bootstrap Axiom's machine (a Codespace), it makes what must
# exist before Axiom itself can make hosts in an Azure subscription, then
# hands the subscription to that Axiom as its infra.azure connection. Run
# again, it changes nothing.
#
#   azure-bootstrap.sh --admin tony --alert-email me@example.com < password
#
# It signs in with the Azure CLI (a device code, once), registers the
# resource providers, makes the core resource group <prefix>-core-<location>
# holding a Key Vault (RBAC, purge protection) with the RSA key Vault
# auto-unseals with and the user-assigned identity hosts reach it with
# (Key Vault Crypto User on the vault), a monthly budget with alerts, a
# passphrase-protected SSH key, and the service principal
# <prefix>-bootstrap with Contributor on the subscription, whose
# secret goes straight from az to the bootstrap Axiom's connection through
# a pipe (never a command line, a file or the terminal).
#
# Options: --server URL (the bootstrap Axiom, default http://localhost:8080),
# --admin NAME (its administrator; the password is stdin's first line, or
# asked on the terminal), --subscription ID (default: the only one),
# --location NAME (default westus2), --prefix NAME (default axiom),
# --key-vault NAME (default <prefix>-<first 8 hex of the subscription>),
# --connection NAME (default Azure), --connect-cmd "CMD" (default
# "foundation infra connect"; "forge infra-connect" with Forge's),
# --alert-email EMAIL and --budget USD (default 100), or --no-budget,
# --state DIR (default /workspaces/.axiom-bootstrap when /workspaces exists,
# else ~/.axiom-bootstrap: the SSH key and azure.env, which holds no
# secret), --rotate (a new service principal secret).
#
# The hosts the connection makes (forge 23d-3): --ports LIST (the security
# group's inbound ports, default the last run's, at first
# 22/tcp,80/tcp,443/tcp,51820/udp: SSH until the VPN works, HTTP and HTTPS
# for nginx, WireGuard), --ssh closed|open (drops 22/tcp from those ports,
# or adds it back: close it only once SSH over WireGuard works, then run
# infra deploy, which applies the change), --disk-type TYPE
# (default StandardSSD_LRS) and --disk-size GB (default 128); they run as
# the unseal identity. --dns-zone NAME (repeatable, e.g. trafnoai.com)
# makes an Azure DNS zone in the core group and prints the name servers to
# set at the registrar.
set -euo pipefail
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=lib.sh
source "$here/lib.sh"

server=http://localhost:8080 admin="" subscription="" location=westus2 prefix=axiom key_vault=""
connection=Azure connect_cmd="foundation infra connect" alert_email="" budget=100 no_budget=""
state="" rotate="" ports="" ssh="" disk_type=StandardSSD_LRS disk_size=128 dns_zones=()
if [[ -d /workspaces ]]; then state=/workspaces/.axiom-bootstrap; else state=$HOME/.axiom-bootstrap; fi
while [[ $# -gt 0 ]]; do
  case "$1" in
    --server) server=$2; shift 2 ;;
    --admin) admin=$2; shift 2 ;;
    --subscription) subscription=$2; shift 2 ;;
    --location) location=$2; shift 2 ;;
    --prefix) prefix=$2; shift 2 ;;
    --key-vault) key_vault=$2; shift 2 ;;
    --connection) connection=$2; shift 2 ;;
    --connect-cmd) connect_cmd=$2; shift 2 ;;
    --alert-email) alert_email=$2; shift 2 ;;
    --budget) budget=$2; shift 2 ;;
    --no-budget) no_budget=1; shift ;;
    --state) state=$2; shift 2 ;;
    --rotate) rotate=1; shift ;;
    --ports) ports=$2; shift 2 ;;
    --ssh) ssh=$2; shift 2 ;;
    --disk-type) disk_type=$2; shift 2 ;;
    --disk-size) disk_size=$2; shift 2 ;;
    --dns-zone) dns_zones+=("$2"); shift 2 ;;
    *) die "unknown option $1" ;;
  esac
done
[[ "$admin" =~ ^[A-Za-z0-9._-]+$ ]] || die "--admin names the bootstrap Axiom's administrator"
[[ "$prefix" =~ ^[a-z][a-z0-9-]{0,39}$ ]] || die "--prefix is lower case letters, digits and dashes, starting with a letter"
[[ "$location" =~ ^[a-z0-9]+$ ]] || die "--location is an Azure location such as westus2"
[[ -n "$no_budget" || "$alert_email" == *@* ]] || die "--alert-email is needed for the budget's alerts (or --no-budget)"
[[ "$budget" =~ ^[0-9]+$ ]] || die "--budget is whole dollars"
# The ports: given, else the last run's (azure.env), else the default; --ssh
# then closes or opens 22/tcp.
if [[ -z "$ports" ]]; then
  ports=$(sed -n 's/^AZURE_PORTS=//p' "$state/azure.env" 2>/dev/null) || ports=""
  ports=${ports:-22/tcp,80/tcp,443/tcp,51820/udp}
fi
case "$ssh" in
  "") ;;
  closed) ports=$(tr , '\n' <<<"$ports" | grep -vx 22/tcp | paste -sd, -) ;;
  open) [[ ",$ports," == *,22/tcp,* ]] || ports=22/tcp${ports:+,$ports} ;;
  *) die "--ssh is closed or open" ;;
esac
[[ "$ports" =~ ^([0-9]+/(tcp|udp))?(,[0-9]+/(tcp|udp))*$ ]] || die "--ports is port/protocol separated by commas, such as 22/tcp,443/tcp"
[[ "$disk_type" =~ ^(Premium_LRS|StandardSSD_LRS|Standard_LRS|PremiumV2_LRS)$ ]] || die "--disk-type is Premium_LRS, StandardSSD_LRS, Standard_LRS or PremiumV2_LRS"
if ! [[ "$disk_size" =~ ^[0-9]+$ ]] || (( disk_size < 30 )); then die "--disk-size is at least 30 (GB)"; fi
for zone in "${dns_zones[@]}"; do
  [[ "$zone" =~ ^([a-z0-9-]+\.)+[a-z]{2,}$ ]] || die "--dns-zone $zone is not a domain name"
done
for tool in az jq ssh-keygen; do
  command -v "$tool" >/dev/null || die "$tool is needed (az is the Azure CLI: https://aka.ms/InstallAzureCLIDeb)"
done
read -r -a connect <<<"$connect_cmd"

# The administrator's password, from stdin (asked without echo on a terminal).
if [[ -t 0 ]]; then
  IFS= read -rsp "Password for $admin on $server: " password
  echo >&2
else
  IFS= read -r password || [[ -n "$password" ]] || die "no password on stdin"
fi
[[ -n "$password" ]] || die "an empty password"

# connect ARGS...: the connect command, the password first on its stdin,
# then whatever this function is given on its own stdin.
connect_axiom() {
  { printf '%s\n' "$password"; cat; } | "${connect[@]}" --server "$server" --username "$admin" --type infra.azure --name "$connection" "$@"
}

mkdir -p "$state"
chmod 700 "$state"

# 1. Signed in to Azure, on the subscription.
if ! az account show >/dev/null 2>&1; then
  log "signing in to Azure (a device code)"
  # Its device code and messages go to the terminal; the subscription
  # picker newer CLIs show after signing in is turned off (the script
  # chooses the subscription itself).
  AZURE_CORE_LOGIN_EXPERIENCE_V2=off az login --use-device-code --output none >&2
fi
if [[ -z "$subscription" ]]; then
  # shellcheck disable=SC2016 # the backticks are JMESPath's
  mapfile -t subs < <(az account list --query '[?state==`Enabled`].id' -o tsv)
  (( ${#subs[@]} == 1 )) || die "${#subs[@]} enabled subscriptions: choose one with --subscription"
  subscription=${subs[0]}
fi
if [[ $(az account show --query id -o tsv) != "$subscription" ]]; then
  az account set --subscription "$subscription"
fi
scope=/subscriptions/$subscription
tenant=$(az account show --query tenantId -o tsv)
key_vault=${key_vault:-$prefix-$(tr -d '-' <<<"$subscription" | cut -c1-8)}
[[ "$key_vault" =~ ^[a-zA-Z][a-zA-Z0-9-]{1,22}[a-zA-Z0-9]$ ]] || die "--key-vault $key_vault is not a Key Vault name (3 to 24 letters, digits and dashes)"

# 2. The resource providers.
for ns in Microsoft.Compute Microsoft.Network Microsoft.KeyVault Microsoft.ManagedIdentity Microsoft.Storage; do
  ensure_provider "$ns"
done

# 3. The core group, its Key Vault, the unseal key and the hosts' identity.
core=$prefix-core-$location
ensure_group "$core" "$location"
ensure_key_vault "$key_vault" "$core" "$location"
vault_id=$(az keyvault show --name "$key_vault" --query id -o tsv)
me=$(az ad signed-in-user show --query id -o tsv)
ensure_role "$me" User "Key Vault Crypto Officer" "$vault_id" # to make the key
ensure_role "$me" User "Key Vault Secrets Officer" "$vault_id" # to keep Vault's recovery keys (host-seed.sh)
ensure_key "$key_vault" vault-unseal
identity=$prefix-vault-unseal
ensure_identity "$identity" "$core" "$location"
identity_id=$(az identity show --resource-group "$core" --name "$identity" --query id -o tsv)
identity_principal=$(az identity show --resource-group "$core" --name "$identity" --query principalId -o tsv)
ensure_role "$identity_principal" ServicePrincipal "Key Vault Crypto User" "$vault_id"

# 4. The budget.
if [[ -z "$no_budget" ]]; then
  ensure_budget "$scope" "$prefix-monthly" "$budget" "$alert_email"
fi

# 5. The SSH key, protected by a passphrase ssh-keygen asks for itself.
key=$state/${prefix}_ed25519
if [[ ! -f "$key" ]]; then
  log "making the SSH key $key: choose a passphrase"
  ssh-keygen -q -t ed25519 -C "$prefix-bootstrap" -f "$key" <"${BOOTSTRAP_TTY:-/dev/tty}" >&2
fi
if ssh-keygen -y -P "" -f "$key" >/dev/null 2>&1; then
  die "$key has no passphrase: remove it and run again"
fi
ssh_public=$(cat "$key.pub")

# 6. The DNS zones.
for zone in "${dns_zones[@]}"; do
  ensure_dns_zone "$zone" "$core"
  # shellcheck disable=SC2016 # the backticks are JMESPath's
  log "$zone's name servers (set them at the registrar): $(az network dns zone show --resource-group "$core" --name "$zone" --query 'join(`, `, nameServers)' -o tsv)"
done

# 7. The service principal and the bootstrap Axiom's connection; settings
# that are not text go as JSON on stdin.
sp=$prefix-bootstrap
settings=(--setting "tenantId=$tenant" --setting "subscriptionId=$subscription" --setting "location=$location"
  --setting "resourceGroupPrefix=$prefix" --setting "adminUsername=$prefix" --setting "sshPublicKey=$ssh_public")
hosts=$(jq -nc --arg ports "$ports" --arg type "$disk_type" --argjson size "$disk_size" --arg identity "$identity_id" \
  '{inboundPorts: $ports, osDiskType: $type, osDiskSizeGB: $size, identityId: $identity}')
conn=$(connect_axiom --exists </dev/null)
app=$(az ad sp list --display-name "$sp" --query '[0].appId' -o tsv)
if [[ -z "$conn" || -z "$app" || -n "$rotate" ]]; then
  log "making the service principal $sp's secret and the connection $connection"
  az ad sp create-for-rbac --name "$sp" --role Contributor --scopes "$scope" -o json 2>/dev/null \
    | jq -c --argjson hosts "$hosts" '{settings: ({clientId: .appId} + $hosts), secrets: {clientSecret: .password}}' \
    | connect_axiom "${settings[@]}" >&2
else
  settings+=(--setting "clientId=$app")
  jq -nc --argjson hosts "$hosts" '{settings: $hosts}' | connect_axiom "${settings[@]}" >&2
fi
conn=$(connect_axiom --exists </dev/null)

# 8. What later steps read: no secret.
sync_state "$state/azure.env" <<EOF
AZURE_SUBSCRIPTION=$subscription
AZURE_TENANT=$tenant
AZURE_LOCATION=$location
AZURE_PREFIX=$prefix
AZURE_CORE_GROUP=$core
AZURE_KEY_VAULT=$key_vault
AZURE_UNSEAL_KEY=vault-unseal
AZURE_UNSEAL_IDENTITY=$identity_id
AXIOM_CONNECTION=$conn
AXIOM_SSH_KEY=$key
AZURE_DNS_ZONES="${dns_zones[*]}"
AZURE_PORTS=$ports
EOF
log "done: the connection $connection ($conn) holds subscription $subscription; see $state/azure.env"
