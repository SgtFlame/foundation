#!/usr/bin/env bash
# Runs VictoriaMetrics for development on :8428, downloading the pinned release
# into third_party/victoriametrics/ on first use. Its data lives in
# <data-dir>/victoriametrics (--data-dir, default ~/.foundation, as for serve).
# Other arguments go to victoria-metrics, e.g. -retentionPeriod=30d.
# serve.sh does not start it; the metrics of forge 72a-2 are pushed to it.
set -euo pipefail

version=v1.159.0

backend="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
dir="$backend/third_party/victoriametrics"
bin="$dir/victoria-metrics-$version"

data_dir="$HOME/.foundation"
args=()
while [[ $# -gt 0 ]]; do
  case "$1" in
    --data-dir) data_dir="$2"; shift 2 ;;
    --data-dir=*) data_dir="${1#*=}"; shift ;;
    *) args+=("$1"); shift ;;
  esac
done

log() { echo "victoriametrics.sh: $*" >&2; }

if [[ ! -x "$bin" ]]; then
  case "$(uname -s)" in
    Linux) os=linux ;;
    Darwin) os=darwin ;;
    *) log "unsupported OS $(uname -s)"; exit 1 ;;
  esac
  case "$(uname -m)" in
    x86_64 | amd64) arch=amd64 ;;
    aarch64 | arm64) arch=arm64 ;;
    *) log "unsupported architecture $(uname -m)"; exit 1 ;;
  esac
  name="victoria-metrics-$os-$arch-$version"
  url="https://github.com/VictoriaMetrics/VictoriaMetrics/releases/download/$version"
  tmp="$(mktemp -d)"
  trap 'rm -rf "$tmp"' EXIT
  log "downloading VictoriaMetrics $version ($os-$arch)"
  curl -fsSL -o "$tmp/$name.tar.gz" "$url/$name.tar.gz"
  curl -fsSL -o "$tmp/checksums.txt" "$url/${name}_checksums.txt"
  (cd "$tmp" && grep " $name.tar.gz\$" checksums.txt | sha256sum -c --quiet -)
  tar -xzf "$tmp/$name.tar.gz" -C "$tmp"
  mkdir -p "$dir"
  mv "$tmp/victoria-metrics-prod" "$bin"
fi

mkdir -p "$data_dir/victoriametrics"
log "VictoriaMetrics $version on :8428, data in $data_dir/victoriametrics"
exec "$bin" -httpListenAddr=:8428 -storageDataPath="$data_dir/victoriametrics" "${args[@]}"
