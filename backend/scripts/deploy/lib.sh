# shellcheck shell=bash
# Sourced by azure-bootstrap.sh (forge 23d-1). Every function checks before
# it acts, so a second run changes nothing. No secret is ever an argument.

shopt -s inherit_errexit # a failure inside $(…) stops the script too

log() { echo "bootstrap: $*" >&2; }
die() { log "$*"; exit 1; }

# ensure_provider NAMESPACE: registers a resource provider unless it is.
ensure_provider() {
  if [[ $(az provider show --namespace "$1" --query registrationState -o tsv 2>/dev/null) != Registered ]]; then
    log "registering $1 (can take minutes on a new subscription)"
    az provider register --namespace "$1" --wait >/dev/null
  fi
}

# ensure_group NAME LOCATION: makes a resource group unless it exists.
ensure_group() {
  if ! az group show --name "$1" >/dev/null 2>&1; then
    log "making the resource group $1"
    az group create --name "$1" --location "$2" --tags axiom=core >/dev/null
  fi
}

# ensure_key_vault NAME GROUP LOCATION: makes a Key Vault with RBAC and
# purge protection unless it exists (losing the unseal key loses Vault).
ensure_key_vault() {
  if ! az keyvault show --name "$1" >/dev/null 2>&1; then
    log "making the Key Vault $1"
    az keyvault create --name "$1" --resource-group "$2" --location "$3" \
      --enable-rbac-authorization true --enable-purge-protection true --retention-days 90 >/dev/null
  fi
}

# ensure_role OBJECT_ID TYPE ROLE SCOPE: assigns a role unless it is.
ensure_role() {
  local n
  n=$(az role assignment list --assignee "$1" --role "$3" --scope "$4" --query 'length(@)' -o tsv 2>/dev/null) || n=0
  if [[ "${n:-0}" == 0 ]]; then
    log "granting $3"
    az role assignment create --assignee-object-id "$1" --assignee-principal-type "$2" --role "$3" --scope "$4" >/dev/null
  fi
}

# ensure_dns_zone NAME GROUP: makes a public Azure DNS zone unless it exists.
ensure_dns_zone() {
  if ! az network dns zone show --resource-group "$2" --name "$1" >/dev/null 2>&1; then
    log "making the DNS zone $1"
    az network dns zone create --resource-group "$2" --name "$1" --tags axiom=core >/dev/null
  fi
}

# ensure_key VAULT NAME: makes an RSA key unless it exists. A new grant
# can take minutes to reach Key Vault, so the first try is repeated.
ensure_key() {
  local i
  if az keyvault key show --vault-name "$1" --name "$2" >/dev/null 2>&1; then
    return 0
  fi
  log "making the key $2"
  for (( i = 0; i < ${BOOTSTRAP_TRIES:-30}; i++ )); do
    if az keyvault key create --vault-name "$1" --name "$2" --kty RSA --size 2048 >/dev/null 2>&1; then
      return 0
    fi
    (( i % 3 == 2 )) && log "waiting for the Key Vault grant to reach $1 (Azure can take minutes)"
    sleep "${BOOTSTRAP_WAIT_SECONDS:-10}"
  done
  die "could not make the key $2 in $1"
}

# ensure_identity NAME GROUP LOCATION: makes a user-assigned identity.
ensure_identity() {
  if ! az identity show --resource-group "$2" --name "$1" >/dev/null 2>&1; then
    log "making the identity $1"
    az identity create --resource-group "$2" --name "$1" --location "$3" >/dev/null
  fi
}

# ensure_budget SCOPE NAME USD EMAIL: a monthly cost budget alerting at 80%
# spent and 100% forecast, written unless it holds that amount and email.
ensure_budget() {
  local scope=$1 name=$2 amount=$3 email=$4 url have start body
  url="https://management.azure.com$scope/providers/Microsoft.Consumption/budgets/$name?api-version=2023-05-01"
  have=$(az rest --method get --url "$url" --query '[properties.amount, properties.notifications.actual80.contactEmails[0]]' -o tsv 2>/dev/null | tr '\t\n' '  ') || have=""
  if [[ "$have" == "$amount $email "* || "$have" == "$amount.0 $email "* ]]; then
    return 0
  fi
  log "setting the budget $name to \$$amount a month"
  start=$(date -u +%Y-%m-01)
  body=$(jq -nc --arg start "$start" --argjson amount "$amount" --arg email "$email" '{properties: {category: "Cost", amount: $amount, timeGrain: "Monthly",
    timePeriod: {startDate: ($start + "T00:00:00Z")},
    notifications: {
      actual80: {enabled: true, operator: "GreaterThanOrEqualTo", threshold: 80, thresholdType: "Actual", contactEmails: [$email]},
      forecast100: {enabled: true, operator: "GreaterThanOrEqualTo", threshold: 100, thresholdType: "Forecasted", contactEmails: [$email]}}}}')
  az rest --method put --url "$url" --body "$body" >/dev/null
}

# sync_state FILE: makes FILE hold stdin unless it does.
sync_state() {
  local want
  want=$(cat)
  if [[ ! -f "$1" || $(cat "$1") != "$want" ]]; then
    printf '%s\n' "$want" >"$1"
  fi
}
