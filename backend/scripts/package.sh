#!/usr/bin/env bash
# Builds the first-party Debian packages (forge 20f-1), from binaries built
# with scripts/build.sh:
#
#   scripts/build.sh -o out/axiomd ./cmd/axiomd && scripts/build.sh -o out/cli
#   scripts/package.sh 1.4.0
#
# makes out/packages/axiomd_<v>_<arch>.deb (the daemon, with its agent and
# host units, not enabled: cloud-init or the operator enables one) and
# axiom-server_<v>_<arch>.deb (the one serve binary as /usr/bin/foundation,
# which the agent's axiom-serve@ units run). Each postinst only reloads
# systemd; nothing prompts. Forge builds its own server package the same
# way, from its serve:
#
#   scripts/package.sh 1.4.0 --server ../../forge/backend/out/cli --server-name forge-server
#
# A built web UI (vite's dist folder) is a package of its own, its files
# under /usr/share/axiom/ui for the front door (nginx) to serve (forge 23d-2):
#
#   scripts/package.sh 1.4.0 --only ui --ui ../frontend/example/dist --ui-name axiom-ui
#
# --guest-ui DIR (forge 68h-1) adds a second built client to that package,
# under /usr/share/axiom/guest, for the guest host's site.
#
# Built-in scripts (forge 23e-4a) go into the server package with
# --scripts DIR: its scripts.json and the files it names, under
# /usr/share/<server name>/infra-scripts, which serve's --infra-scripts
# keeps as the root tenant's infraScript records.
#
# Options: --out DIR, --axiomd BIN, --server BIN, --server-name NAME, --scripts DIR,
# --ui DIR, --guest-ui DIR, --ui-name NAME (default axiom-ui), --arch ARCH (dpkg's own by
# default), --only axiomd|server|ui (without --only: axiomd and server, and
# the UI when --ui is given).
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

die() { echo "package.sh: $*" >&2; exit 1; }
version=${1:-}
[[ "$version" =~ ^[0-9][A-Za-z0-9.+~-]*$ ]] || die "usage: package.sh <version> [options] (a Debian version starting with a digit)"
shift
out=out/packages axiomd=out/axiomd server=out/cli server_name=axiom-server only="" ui="" guest_ui="" ui_name=axiom-ui scripts=""
arch=$(dpkg --print-architecture 2>/dev/null || echo amd64)
while [[ $# -gt 0 ]]; do
  case "$1" in
    --out) out=$2; shift 2 ;;
    --axiomd) axiomd=$2; shift 2 ;;
    --server) server=$2; shift 2 ;;
    --server-name) server_name=$2; shift 2 ;;
    --ui) ui=$2; shift 2 ;;
    --guest-ui) guest_ui=$2; shift 2 ;;
    --scripts) scripts=$2; shift 2 ;;
    --ui-name) ui_name=$2; shift 2 ;;
    --arch) arch=$2; shift 2 ;;
    --only) only=$2; shift 2 ;;
    *) die "unknown option $1" ;;
  esac
done
[[ "$server_name" =~ ^[a-z0-9][a-z0-9.+-]+$ ]] || die "$server_name is not a package name"
[[ "$ui_name" =~ ^[a-z0-9][a-z0-9.+-]+$ ]] || die "$ui_name is not a package name"
[[ "$only" != ui || -n "$ui" ]] || die "--only ui needs --ui DIR"
[[ -z "$guest_ui" || -f "$guest_ui/index.html" ]] || die "$guest_ui has no index.html (yarn build)"
command -v dpkg-deb >/dev/null || die "dpkg-deb is needed"
if [[ -n "$scripts" ]]; then
  [[ -f "$scripts/scripts.json" ]] || die "$scripts has no scripts.json"
  command -v jq >/dev/null || die "jq is needed for --scripts"
fi
mkdir -p "$out"

# build <name> <description> <binary or folder> <installed as> [extra control lines] -- [unit files]
# A folder is copied whole (files 0644, folders 0755) to <installed as>.
build() {
  local name=$1 desc=$2 bin=$3 dest=$4 extra=$5; shift 5
  local root
  root=$(mktemp -d)
  chmod 0755 "$root" # mktemp makes it 0700, and the package's ./ would say so
  trap 'rm -rf "$root"' RETURN
  if [[ -d "$bin" ]]; then
    [[ -f "$bin/index.html" ]] || die "$bin has no index.html (yarn build)"
    mkdir -p "$root$dest"
    cp -R "$bin"/. "$root$dest"/
    if [[ -n "$guest_ui" && "$name" == "$ui_name" ]]; then
      mkdir -p "$root/usr/share/axiom/guest"
      cp -R "$guest_ui"/. "$root/usr/share/axiom/guest"/
      find "$root/usr/share/axiom/guest" -type d -exec chmod 0755 {} +
      find "$root/usr/share/axiom/guest" -type f -exec chmod 0644 {} +
    fi
    find "$root$dest" -type d -exec chmod 0755 {} +
    find "$root$dest" -type f -exec chmod 0644 {} +
  else
    [[ -x "$bin" ]] || die "$bin is not built (scripts/build.sh)"
    install -D -m 0755 "$bin" "$root$dest"
  fi
  if [[ -n "$scripts" && "$name" == "$server_name" ]]; then
    # only the index and the files it names, each inside the folder
    local into="$root/usr/share/$server_name/infra-scripts" file
    install -D -m 0644 "$scripts/scripts.json" "$into/scripts.json"
    while IFS= read -r file; do
      [[ "$file" != /* && "$file" != *..* ]] || die "scripts.json names $file, outside the folder"
      install -D -m 0644 "$scripts/$file" "$into/$file"
    done < <(jq -r '.scripts[].file' "$scripts/scripts.json")
  fi
  for unit in "$@"; do
    install -D -m 0644 "$unit" "$root/lib/systemd/system/$(basename "$unit")"
  done
  mkdir -p "$root/DEBIAN"
  local size
  size=$(du -sk --exclude=DEBIAN "$root" | cut -f1)
  {
    echo "Package: $name"
    echo "Version: $version"
    echo "Architecture: $arch"
    echo "Maintainer: Axiom <packages@axiom.invalid>"
    echo "Installed-Size: $size"
    echo "Section: admin"
    echo "Priority: optional"
    [[ -n "$extra" ]] && printf '%s\n' "$extra"
    echo "Description: $desc"
  } > "$root/DEBIAN/control"
  cat > "$root/DEBIAN/postinst" <<'POST'
#!/bin/sh
set -e
if [ -d /run/systemd/system ]; then systemctl daemon-reload || true; fi
POST
  chmod 0755 "$root/DEBIAN/postinst"
  dpkg-deb --root-owner-group -Zxz --build "$root" "$out/${name}_${version}_${arch}.deb" >/dev/null
  echo "$out/${name}_${version}_${arch}.deb"
}

if [[ -z "$only" || "$only" == axiomd ]]; then
  build axiomd "Axiom control plane daemon (axiomd host, axiomd agent, axiomd gate, axiomd forward, axiomd mail)" "$axiomd" /usr/bin/axiomd "" \
    packaging/axiomd-agent.service packaging/axiomd-host.service packaging/axiomd-gate.service packaging/axiomd-forward.service packaging/axiomd-mail.service
fi
if [[ -z "$only" || "$only" == server ]]; then
  extra=""
  if [[ "$server_name" != axiom-server ]]; then
    extra=$'Provides: axiom-server\nConflicts: axiom-server\nReplaces: axiom-server'
  fi
  build "$server_name" "Axiom server (serve)" "$server" /usr/bin/foundation "$extra"
fi
if [[ "$only" == ui || ( -z "$only" && -n "$ui" ) ]]; then
  build "$ui_name" "Axiom web UI (static files for the front door)" "$ui" /usr/share/axiom/ui ""
fi
