#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

echo "=== 1. Running unit tests and building linux/amd64 binary ==="
if command -v go >/dev/null 2>&1; then
  go vet ./...
  go test -v ./...
  mkdir -p dist
  CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o dist/syno-docker-updater-linux-amd64 ./cmd/syno-docker-updater
else
  docker run --rm -v "$ROOT:/src" -w /src golang:1.24-alpine \
    sh -c 'go vet ./... && go test -v ./... && mkdir -p dist && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o dist/syno-docker-updater-linux-amd64 ./cmd/syno-docker-updater'
fi

echo "=== 2. Building Synology DSM 7.x SPK package ==="
python3 packaging/spk/build_spk.py

ls -lh dist/
