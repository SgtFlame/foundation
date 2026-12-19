#!/usr/bin/env bash
# The host seed's driver (forge 23d-4, documentation/Infrastructure.md):
# run from the bootstrap Axiom's machine (a Codespace) after the bootstrap
# (azure-bootstrap.sh) and infra deploy have made the VM. It points the
# hosted app's DNS name at the VM, fetches the release's packages, copies
# host/ and them to the VM over SSH (the key's passphrase asked once, by
# ssh-add) and runs host/host.sh there as root: first vault-init, whose
# recovery keys go straight into Key Vault (the secret vault-recovery-keys),
# then setup, given the recovery keys and the administrator's password on
# stdin. Run again, it changes nothing.
#
#   host-seed.sh --admin tony --domain axiom.trafnoai.com --release v0.1.0 < password
#
# Options: --admin NAME (the hosted Axiom's first administrator; the
# password is stdin's first line, or asked on the terminal), --domain NAME,
# --zone NAME (the Azure DNS zone, default the domain without its first
# label; none: --no-dns), --host NAME (the VM, default <location>-main-1),
# --release TAG and --repo OWNER/NAME (default SgtFlame/forge: gh downloads
# the release's packages and SHA256SUMS) or --packages DIR, --acme-email
# EMAIL (Let's Encrypt's notices), --wg-peer KEY=10.99.0.N (repeatable: a
# WireGuard peer's public key; make the key on the device, such as in the
# WireGuard app), --wg-remove KEY (repeatable: drop a peer), --state DIR
# (the bootstrap's, holding azure.env).
#
# The peers are kept in <state>/wg-peers (public keys only), so a later run
# without --wg-peer keeps them. SSH goes over WireGuard (10.99.0.1) when it
# answers there, else to the VM's public address, so the VM stays
# reachable once port 22 is closed (azure-bootstrap.sh --ports without
# 22/tcp, then infra deploy).
set -euo pipefail
here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)

log() { echo "host-seed: $*" >&2; }
die() { log "$*"; exit 1; }

admin="" domain="" zone="" no_dns="" host="" release="" repo=SgtFlame/forge packages="" acme_email="" add_peers=() remove_peers=() state=""
if [[ -d /workspaces ]]; then state=/workspaces/.axiom-bootstrap; else state=$HOME/.axiom-bootstrap; fi
while [[ $# -gt 0 ]]; do
  case "$1" in
    --admin) admin=$2; shift 2 ;;
    --domain) domain=$2; shift 2 ;;
    --zone) zone=$2; shift 2 ;;
    --no-dns) no_dns=1; shift ;;
    --host) host=$2; shift 2 ;;
    --release) release=$2; shift 2 ;;
    --repo) repo=$2; shift 2 ;;
    --packages) packages=$2; shift 2 ;;
    --acme-email) acme_email=$2; shift 2 ;;
    --wg-peer) add_peers+=("$2"); shift 2 ;;
    --wg-remove) remove_peers+=("$2"); shift 2 ;;
    --state) state=$2; shift 2 ;;
    *) die "unknown option $1" ;;
  esac
done
[[ "$admin" =~ ^[A-Za-z0-9._-]+$ ]] || die "--admin names the hosted Axiom's first administrator"
[[ "$domain" =~ ^([a-z0-9-]+\.)+[a-z]{2,}$ ]] || die "--domain is the hosted app's name, e.g. axiom.trafnoai.com"
[[ -n "$release" || -n "$packages" ]] || die "give --release TAG or --packages DIR"
[[ -r "$state/azure.env" ]] || die "$state/azure.env is missing: run the bootstrap first"
for tool in az jq ssh ssh-add ssh-agent tar; do
  command -v "$tool" >/dev/null || die "$tool is needed"
done
# shellcheck disable=SC1091 # written by azure-bootstrap.sh
source "$state/azure.env"

# The WireGuard peers: those kept from earlier runs, with --wg-peer added
# (a key given again moves to its new address) and --wg-remove dropped.
peer_re='^[A-Za-z0-9+/]{42}[AEIMQUYcgkosw480]=\=10\.99\.0\.([2-9]|[1-9][0-9]|1[0-9][0-9]|2[0-4][0-9]|25[0-4])$'
declare -A peer_of=()
if [[ -r "$state/wg-peers" ]]; then
  while read -r p; do
    [[ -n "$p" ]] && peer_of[${p%=*}]=$p
  done <"$state/wg-peers"
fi
for p in ${add_peers[@]+"${add_peers[@]}"}; do
  [[ "$p" =~ $peer_re ]] || die "--wg-peer $p is not KEY=10.99.0.N (a WireGuard public key, N from 2 to 254)"
  peer_of[${p%=*}]=$p
done
for k in ${remove_peers[@]+"${remove_peers[@]}"}; do
  unset "peer_of[$k]"
done
peers=()
for k in "${!peer_of[@]}"; do
  peers+=(--wg-peer "${peer_of[$k]}")
done
dup=$(for k in "${!peer_of[@]}"; do echo "${peer_of[$k]##*=}"; done | sort | uniq -d | head -1)
[[ -z "$dup" ]] || die "two WireGuard peers have the address $dup"
host=${host:-$AZURE_LOCATION-main-1}
zone=${zone:-${domain#*.}}

# The administrator's password, from stdin (asked without echo on a terminal).
if [[ -t 0 ]]; then
  IFS= read -rsp "Password for $admin on https://$domain: " password
  echo >&2
else
  IFS= read -r password || [[ -n "$password" ]] || die "no password on stdin"
fi
[[ ${#password} -ge 8 ]] || die "the password needs at least 8 characters"

# 1. The VM's address and identity.
group=$AZURE_PREFIX-host-$host
ip=$(az network public-ip show --resource-group "$group" --name "$host-ip" --query ipAddress -o tsv 2>/dev/null) || ip=""
[[ -n "$ip" ]] || die "the VM $host has no address yet (forge infra-deploy --apply makes it)"
client_id=$(az identity show --ids "$AZURE_UNSEAL_IDENTITY" --query clientId -o tsv)
principal_id=$(az identity show --ids "$AZURE_UNSEAL_IDENTITY" --query principalId -o tsv)
log "the VM $host is at $ip"

# 2. The hosted app's DNS name.
if [[ -z "$no_dns" ]]; then
  az network dns zone show --resource-group "$AZURE_CORE_GROUP" --name "$zone" >/dev/null 2>&1 ||
    die "there is no DNS zone $zone in $AZURE_CORE_GROUP (azure-bootstrap.sh --dns-zone $zone), or use --no-dns"
  label=${domain%".$zone"}
  [[ "$label" != "$domain" ]] || label=@
  have=$(az network dns record-set a show --resource-group "$AZURE_CORE_GROUP" --zone-name "$zone" --name "$label" --query 'ARecords[].ipv4Address' -o tsv 2>/dev/null) || have=""
  if [[ "$have" != "$ip" ]]; then
    log "pointing $domain at $ip"
    for old in $have; do
      az network dns record-set a remove-record --resource-group "$AZURE_CORE_GROUP" --zone-name "$zone" --record-set-name "$label" --ipv4-address "$old" --keep-empty-record-set >/dev/null
    done
    az network dns record-set a add-record --resource-group "$AZURE_CORE_GROUP" --zone-name "$zone" --record-set-name "$label" --ipv4-address "$ip" --ttl 300 >/dev/null
  fi
fi

# 3. The packages, checked against the release's checksums.
if [[ -n "$release" ]]; then
  command -v gh >/dev/null || die "gh is needed for --release"
  packages=$state/packages/$release
  mkdir -p "$packages"
  if ! (cd "$packages" && sha256sum --quiet -c SHA256SUMS >/dev/null 2>&1); then
    log "downloading $repo's release $release"
    gh release download "$release" --repo "$repo" --pattern '*.deb' --pattern SHA256SUMS --dir "$packages" --clobber
    (cd "$packages" && sha256sum --quiet -c SHA256SUMS) || die "the packages do not match SHA256SUMS"
  fi
fi
compgen -G "$packages/*.deb" >/dev/null || die "no packages in $packages"

# 4. SSH: the key's passphrase asked once, by an agent of this run's own.
eval "$(ssh-agent -s)" >/dev/null
trap 'ssh-agent -k >/dev/null 2>&1' EXIT
ssh-add "$AXIOM_SSH_KEY" <"${BOOTSTRAP_TTY:-/dev/tty}" >&2
# The VM's key is known by its name (HostKeyAlias), whichever address SSH
# goes to; a key known only by the public address (earlier runs) is copied.
known=$state/known_hosts
if [[ -r "$known" ]] && ! ssh-keygen -F "$host" -f "$known" >/dev/null 2>&1; then
  by_ip=$(ssh-keygen -F "$ip" -f "$known" 2>/dev/null | grep -v '^#' | awk -v h="$host" '{ $1 = h; print }') || by_ip=""
  [[ -z "$by_ip" ]] || printf '%s\n' "$by_ip" >>"$known"
fi
ssh_opts=(-o IdentitiesOnly=yes -i "$AXIOM_SSH_KEY" -o StrictHostKeyChecking=accept-new -o "UserKnownHostsFile=$known" -o "HostKeyAlias=$host" -o BatchMode=yes)
# Over WireGuard when the tunnel answers, else the public address.
if ssh "${ssh_opts[@]}" -o ConnectTimeout=5 "$AZURE_PREFIX@10.99.0.1" true 2>/dev/null; then
  remote=$AZURE_PREFIX@10.99.0.1
  log "reaching $host over WireGuard (10.99.0.1)"
else
  remote=$AZURE_PREFIX@$ip
fi
ssh_opts+=(-o ConnectTimeout=20)
# vm_sh SCRIPT: a shell line on the VM; vm_run CMD ARG...: one command,
# each argument quoted for the VM's shell (ssh joins them into one line).
# shellcheck disable=SC2029 # the line is meant for the VM
vm_sh() { ssh "${ssh_opts[@]}" "$remote" "$1"; }
vm_run() { vm_sh "$(printf '%q ' "$@")"; }
for (( i = 0; ; i++ )); do
  vm_sh true 2>/dev/null && break
  (( i < ${HOST_SEED_TRIES:-30} )) || die "cannot reach $remote over SSH"
  (( i % 6 == 5 )) && log "waiting for $remote to answer SSH"
  sleep "${HOST_SEED_WAIT_SECONDS:-10}"
done

# 5. The host's scripts and the packages, to /var/lib/axiom-seed.
log "copying the seed to $host"
vm_sh 'sudo rm -rf /var/lib/axiom-seed.new && sudo mkdir -p /var/lib/axiom-seed.new/secrets /var/lib/axiom-seed.new/packages'
tar -C "$here/host" -cf - host.sh lib.sh axiom-unlock axiom-unlock.service axiom-unlock.timer | vm_sh 'sudo tar -xf - -C /var/lib/axiom-seed.new'
tar -C "$here/../secrets" -cf - init.sh lib.sh | vm_sh 'sudo tar -xf - -C /var/lib/axiom-seed.new/secrets'
(cd "$packages" && tar -cf - ./*.deb) | vm_sh 'sudo tar -xf - -C /var/lib/axiom-seed.new/packages'
vm_sh 'sudo rm -rf /var/lib/axiom-seed && sudo mv /var/lib/axiom-seed.new /var/lib/axiom-seed'

common=(--tenant "$AZURE_TENANT" --client-id "$client_id" --key-vault "$AZURE_KEY_VAULT" --unseal-key "$AZURE_UNSEAL_KEY")

# 6. Vault's recovery keys: made once, kept only in Key Vault.
secret=vault-recovery-keys
recovery=$(az keyvault secret show --vault-name "$AZURE_KEY_VAULT" --name "$secret" --query value -o tsv 2>/dev/null) || recovery=""
out=$(vm_run sudo /var/lib/axiom-seed/host.sh vault-init "${common[@]}" </dev/null)
if [[ $(jq -r '.recoveryKeys | length' <<<"$out" 2>/dev/null) -gt 0 ]]; then
  log "keeping Vault's recovery keys in Key Vault as $secret"
  if ! jq -c '{recoveryKeys}' <<<"$out" | az keyvault secret set --vault-name "$AZURE_KEY_VAULT" --name "$secret" --file /dev/stdin --encoding utf-8 >/dev/null; then
    umask 077
    jq -c '{recoveryKeys}' <<<"$out" >"$state/$secret.json"
    die "Key Vault refused the recovery keys; they are in $state/$secret.json: keep them safe, then run again"
  fi
  recovery=$(jq -c '{recoveryKeys}' <<<"$out")
fi
unset out
[[ -n "$recovery" ]] || die "Vault was initialized before, but Key Vault has no $secret"

# 7. Everything else, the recovery keys and the password on stdin.
log "seeding $host (the first run takes a while: LXD, four containers, packages)"
result=$({ printf '%s\n' "$recovery"; printf '%s' "$password" | jq -Rs .; } |
  jq -sc --arg admin "$admin" '{recoveryKeys: .[0].recoveryKeys, admin: $admin, password: .[1]}' |
  vm_run sudo /var/lib/axiom-seed/host.sh setup "${common[@]}" --principal-id "$principal_id" \
    --domain "$domain" --acme-email "$acme_email" "${peers[@]}")
unset recovery password
for k in "${!peer_of[@]}"; do echo "${peer_of[$k]}"; done | sort -t= -k2 >"$state/wg-peers"
wg_key=$(jq -r '.wireguardPublicKey // empty' <<<"$result")

cat >&2 <<DONE
host-seed: done. Sign in as $admin at https://$domain once its name reaches
$ip (the zone's name servers set at the registrar) and Let's Encrypt has
answered; the host asks every five minutes.

WireGuard peers: ${#peer_of[@]} ($state/wg-peers). Give each device a key of
its own (the WireGuard app's "Add empty tunnel" makes one), run again with
--wg-peer <its public key>=10.99.0.N (N from 2), and use:

  [Interface]
  PrivateKey = <the device's private key>
  Address = 10.99.0.N/32

  [Peer]
  PublicKey = ${wg_key:-<the host key>}
  Endpoint = $ip:51820
  AllowedIPs = 10.99.0.0/24, 10.10.0.0/24
DONE
