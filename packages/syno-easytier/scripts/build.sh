#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

EASYTIER_VERSION="2.6.4"
ET_DIR="$ROOT/third_party/easytier-v${EASYTIER_VERSION}/easytier-linux-x86_64"

if [ ! -f "$ET_DIR/easytier-core" ] || [ ! -f "$ET_DIR/easytier-cli" ]; then
  echo "=== 0. Downloading official EasyTier v${EASYTIER_VERSION} linux-x86_64 binaries ==="
  mkdir -p "$ROOT/third_party/easytier-v${EASYTIER_VERSION}"
  curl -fSL -o "$ROOT/third_party/easytier-linux-x86_64-v${EASYTIER_VERSION}.zip" \
    "https://github.com/EasyTier/EasyTier/releases/download/v${EASYTIER_VERSION}/easytier-linux-x86_64-v${EASYTIER_VERSION}.zip"
  unzip -o "$ROOT/third_party/easytier-linux-x86_64-v${EASYTIER_VERSION}.zip" \
    -d "$ROOT/third_party/easytier-v${EASYTIER_VERSION}"
fi

echo "=== 1. Running unit tests and building linux/amd64 binary ==="
if command -v go >/dev/null 2>&1; then
  go vet ./...
  go test -v ./...
  mkdir -p dist
  CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o dist/syno-easytier-linux-amd64 ./cmd/syno-easytier
else
  docker run --rm -v "$ROOT:/src" -w /src golang:1.24-alpine \
    sh -c 'go vet ./... && go test -v ./... && mkdir -p dist && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o dist/syno-easytier-linux-amd64 ./cmd/syno-easytier'
fi

echo "=== 2. Building Synology DSM 7.x SPK package ==="
python3 packaging/spk/build_spk.py

ls -lh dist/
