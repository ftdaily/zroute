#!/usr/bin/env bash
# Reproducible release build script for ZRoute (Go gateway + Rust dataplane).
# Usage: ./scripts/build-release.sh [SRC_DIR] [OUT_DIR]
set -euo pipefail

SRC_DIR="$(cd "${1:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}" && pwd)"
OUT_DIR="${2:-$SRC_DIR/dist}"
mkdir -p "$OUT_DIR"
OUT_DIR="$(cd "$OUT_DIR" && pwd)"

echo "[build-release] SRC_DIR=$SRC_DIR OUT_DIR=$OUT_DIR"

# 1. Go gateway (CGO_ENABLED=0, GOAMD64=v2, -trimpath, -buildvcs=false, -buildid=)
(
  cd "$SRC_DIR/gateway"
  CGO_ENABLED=0 GOAMD64=v2 GOOS=linux GOARCH=amd64 \
    go build -trimpath -buildvcs=false -ldflags="-s -w -buildid=" -o "$OUT_DIR/zroute" ./cmd/zroute
)

# 2. Rust dataplane (target-cpu=x86-64-v2, strip symbols, remap paths, deterministic codegen)
CARGO_HOME_DIR="${CARGO_HOME:-$HOME/.cargo}"
(
  cd "$SRC_DIR/dataplane"
  CARGO_INCREMENTAL=0 \
  SOURCE_DATE_EPOCH="${SOURCE_DATE_EPOCH:-1700000000}" \
  RUSTFLAGS="-C target-cpu=x86-64-v2 --remap-path-prefix=$SRC_DIR=/build --remap-path-prefix=$CARGO_HOME_DIR=/cargo --remap-path-prefix=$HOME=/home -C symbol-mangling-version=v0" \
    cargo build --release --locked
  cp target/release/zroute-dataplane "$OUT_DIR/zroute-dataplane"
)

(
  cd "$OUT_DIR"
  sha256sum zroute zroute-dataplane > SHA256SUMS
  cat SHA256SUMS
)
