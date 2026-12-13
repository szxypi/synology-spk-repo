#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

DBX_VERSION="0.6.80"
THIRD_PARTY="$ROOT/third_party"
DBX_DIR="$THIRD_PARTY/dbx-v${DBX_VERSION}"

fetch_dbx_arch() {
  local arch_tag="$1"
  local asset="DBX_${DBX_VERSION}_${arch_tag}-browser-static.tar.gz"
  local url="https://github.com/t8y2/dbx/releases/download/v${DBX_VERSION}/${asset}"
  local target_dir="$DBX_DIR/${arch_tag}"
  local archive="$THIRD_PARTY/${asset}"

  if [ ! -x "$target_dir/dbx-web-bin" ]; then
    echo "=== Downloading official DBX v${DBX_VERSION} (${arch_tag}) static binary ==="
    mkdir -p "$target_dir"
    if [ ! -f "$archive" ]; then
      curl -fSL -o "$archive" "$url"
    fi
    curl -fSL -o "${archive}.sha256" "${url}.sha256" || true
    if [ -s "${archive}.sha256" ]; then
      expected="$(awk '{print $1}' "${archive}.sha256")"
      if command -v sha256sum >/dev/null 2>&1; then
        actual="$(sha256sum "$archive" | awk '{print $1}')"
      else
        actual="$(shasum -a 256 "$archive" | awk '{print $1}')"
      fi
      if [ "$expected" != "$actual" ]; then
        echo "ERROR: checksum mismatch for ${asset}: expected ${expected}, got ${actual}" >&2
        exit 1
      fi
    fi
    tar -xzf "$archive" -C "$target_dir" --strip-components=2 "dbx-linux-${arch_tag}-browser-static/bin/dbx-web-bin"
    chmod +x "$target_dir/dbx-web-bin"
  fi
}

mkdir -p "$THIRD_PARTY" dist
fetch_dbx_arch "x64"
fetch_dbx_arch "arm64"

if [ ! -f "$THIRD_PARTY/logo-256.png" ]; then
  echo "=== Fetching official DBX logo and Apache-2.0 LICENSE ==="
  curl -fSL -o "$THIRD_PARTY/logo-256.png" "https://raw.githubusercontent.com/t8y2/dbx/main/docs/logo.png"
fi
if [ ! -f "$THIRD_PARTY/logo-72.png" ]; then
  if command -v sips >/dev/null 2>&1; then
    sips -z 72 72 "$THIRD_PARTY/logo-256.png" --out "$THIRD_PARTY/logo-72.png" >/dev/null
  else
    cp "$THIRD_PARTY/logo-256.png" "$THIRD_PARTY/logo-72.png"
  fi
fi
if [ ! -f "$THIRD_PARTY/LICENSE" ]; then
  curl -fSL -o "$THIRD_PARTY/LICENSE" "https://raw.githubusercontent.com/t8y2/dbx/main/LICENSE"
fi

echo "=== Running Go vet, tests, and cross-compiling linux/amd64 & linux/arm64 ==="
run_go() {
  if command -v mise >/dev/null 2>&1; then
    mise exec -- go "$@"
  else
    go "$@"
  fi
}

run_go vet ./...
run_go test -v ./...
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 run_go build -trimpath -ldflags="-s -w" -o dist/syno-dbx-linux-amd64 ./cmd/syno-dbx
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 run_go build -trimpath -ldflags="-s -w" -o dist/syno-dbx-linux-arm64 ./cmd/syno-dbx

echo "=== Building Synology DSM 7.x SPK packages ==="
chmod +x packaging/spk/scripts/*
if command -v mise >/dev/null 2>&1; then
  mise exec -- python3 packaging/spk/build_spk.py
else
  python3 packaging/spk/build_spk.py
fi

ls -lh dist/
