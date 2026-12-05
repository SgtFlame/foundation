#!/usr/bin/env bash
# Builds the backend CLI.
#
#   scripts/build.sh                 build out/cli
#   scripts/build.sh -o out/cli.next build to another path
#   scripts/build.sh --test [args]   run go test ./... (or args)
#   scripts/build.sh --vet [args]    run go vet ./... (or args)
#   scripts/build.sh -o out/axiomd   build the control plane daemon
#
# LanceDB is lancedb-go v0.2.0 or later, pure Go: it loads LanceDB's
# published native library (lancedb-c) at run time from a companion Go
# module that go.mod requires (go.lancedb.io/lancedb-go/artifacts/<target>),
# so nothing is compiled from Rust and no C compiler is needed. The first
# Connect extracts the library into the user cache directory, or into
# $LANCEDB_C_CACHE_DIR (or uses $LANCEDB_C_LIBRARY_PATH). Linux needs glibc
# 2.35 or newer (Ubuntu 22.04+); Intel macOS is not supported.
#
# Plain go build, go test and go vet work too; this script stays as the one
# entry point that scripts, CI and the release call.
set -euo pipefail

backend="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$backend"

out=out/cli
mode=build
while [[ $# -gt 0 ]]; do
  case "$1" in
    -o) out="$2"; shift 2 ;;
    --test) mode=test; shift; break ;;
    --vet) mode=vet; shift; break ;;
    *) echo "build.sh: unknown argument $1" >&2; exit 2 ;;
  esac
done

export CGO_ENABLED=0

case "$mode" in
  build)
    mkdir -p "$(dirname "$out")"
    if [[ "$(basename "$out")" == axiomd ]]; then
      version="$(git describe --always --dirty 2>/dev/null || echo dev)"
      go build -ldflags "-s -X github.com/SgtFlame/foundation/backend/features/controlplane/daemon.Version=$version" -o "$out" ./cmd/axiomd
    else
      echo "build.sh: compiling and linking $out (go build)..." >&2
      go build -o "$out" ./cli
    fi
    ;;
  test) go test "${@:-./...}" ;;
  vet) go vet "${@:-./...}" ;;
esac
