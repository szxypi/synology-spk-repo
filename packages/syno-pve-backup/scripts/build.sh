#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

mkdir -p dist

run_go() {
  if command -v mise >/dev/null 2>&1; then
    mise exec -- go "$@"
  else
    go "$@"
  fi
}

echo "=== Running Go vet & unit tests ==="
run_go vet ./...
run_go test -v ./...

echo "=== Cross-compiling linux/amd64 & linux/arm64 ==="
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 run_go build -trimpath -ldflags="-s -w" -o dist/syno-pve-backup-linux-amd64 ./cmd/syno-pve-backup
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 run_go build -trimpath -ldflags="-s -w" -o dist/syno-pve-backup-linux-arm64 ./cmd/syno-pve-backup

echo "=== Building Synology DSM 7.x SPK packages ==="
chmod +x packaging/spk/scripts/*
if command -v mise >/dev/null 2>&1; then
  mise exec -- python3 packaging/spk/build_spk.py
else
  python3 packaging/spk/build_spk.py
fi

ls -lh dist/
