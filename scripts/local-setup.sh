#!/usr/bin/env bash
# Idempotent local full-stack setup for ZRoute (Phase 6).
# Safe to re-run N times: preserves existing .env.dev, PG data, Garage layout/keys, and volumes.
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
ENV_FILE="$ROOT_DIR/deploy/.env.dev"
COMPOSE=(docker compose -f "$ROOT_DIR/deploy/docker-compose.dev.yml" --env-file "$ENV_FILE")

if [ ! -f "$ENV_FILE" ]; then
  cp "$ROOT_DIR/deploy/.env.dev.example" "$ENV_FILE"
  chmod 0600 "$ENV_FILE"
  echo "[setup] Created $ENV_FILE (mode 0600) from template"
else
  chmod 0600 "$ENV_FILE"
  echo "[setup] Using existing $ENV_FILE (mode 0600)"
fi

mkdir -p "$ROOT_DIR/dist" "$ROOT_DIR/deploy/dataplane-libs"

if [ ! -x "$ROOT_DIR/dist/zroute" ] || [ "${ZROUTE_REBUILD:-0}" = "1" ]; then
  echo "[setup] Building dist/zroute (CGO_ENABLED=0 GOAMD64=v2)..."
  (cd "$ROOT_DIR/gateway" && CGO_ENABLED=0 GOAMD64=v2 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o ../dist/zroute ./cmd/zroute)
fi

if [ ! -x "$ROOT_DIR/dist/zroute-dataplane" ] || [ "${ZROUTE_REBUILD:-0}" = "1" ]; then
  echo "[setup] Building dist/zroute-dataplane (target-cpu=x86-64-v2)..."
  (cd "$ROOT_DIR/dataplane" && RUSTFLAGS="-C target-cpu=x86-64-v2" cargo build --release)
  cp "$ROOT_DIR/dataplane/target/release/zroute-dataplane" "$ROOT_DIR/dist/zroute-dataplane"
fi

# Stage minimal glibc runtime libraries for scratch dataplane container.
for lib in /lib64/ld-linux-x86-64.so.2 /usr/lib/libc.so.6 /usr/lib/libm.so.6 /usr/lib/libgcc_s.so.1; do
  if [ ! -f "$lib" ]; then
    echo "[setup] ERROR: missing host runtime library $lib" >&2
    exit 1
  fi
  cp -L "$lib" "$ROOT_DIR/deploy/dataplane-libs/$(basename "$lib")"
done

echo "[setup] Starting full local stack..."
"${COMPOSE[@]}" up -d --build

# Ensure idempotent migration succeeds even on re-run after DB start.
"${COMPOSE[@]}" run --rm --no-deps migrate --migrate >/dev/null

# Wait for Garage admin RPC and initialize single-node layout + bucket + key idempotently.
echo "[setup] Initializing Garage S3 (idempotent)..."
for i in $(seq 1 30); do
  if docker exec zroute-dev-garage /garage status >/dev/null 2>&1; then
    break
  fi
  sleep 1
done

NODE_ID="$(docker exec zroute-dev-garage /garage node id -q 2>/dev/null | head -n1 | cut -d'@' -f1)"
if [ -n "$NODE_ID" ]; then
  if ! docker exec zroute-dev-garage /garage layout show 2>/dev/null | grep -q "${NODE_ID:0:16}"; then
    docker exec zroute-dev-garage /garage layout assign -z dc1 -c 1G "$NODE_ID" >/dev/null
    docker exec zroute-dev-garage /garage layout apply --version 1 >/dev/null
  fi
fi

if ! docker exec zroute-dev-garage /garage bucket info zroute-archives >/dev/null 2>&1; then
  docker exec zroute-dev-garage /garage bucket create zroute-archives >/dev/null
fi

CURRENT_AK="$(grep -E '^ZROUTE_S3_ACCESS_KEY=' "$ENV_FILE" | cut -d'=' -f2- || true)"
CURRENT_SK="$(grep -E '^ZROUTE_S3_SECRET_KEY=' "$ENV_FILE" | cut -d'=' -f2- || true)"

if [ -z "$CURRENT_AK" ] || [ -z "$CURRENT_SK" ]; then
  KEY_NAME="zroute-dev-key"
  if docker exec zroute-dev-garage /garage key info "$KEY_NAME" >/dev/null 2>&1; then
    docker exec zroute-dev-garage /garage key delete --yes "$KEY_NAME" >/dev/null
  fi
  KEY_OUT="$(docker exec zroute-dev-garage /garage key create "$KEY_NAME")"
  AK="$(echo "$KEY_OUT" | awk '/Key ID:/ {print $3}')"
  SK="$(echo "$KEY_OUT" | awk '/Secret key:/ {print $3}')"
  docker exec zroute-dev-garage /garage bucket allow zroute-archives --read --write --owner --key "$KEY_NAME" >/dev/null

  sed -i "s|^ZROUTE_S3_ACCESS_KEY=.*|ZROUTE_S3_ACCESS_KEY=$AK|" "$ENV_FILE"
  sed -i "s|^ZROUTE_S3_SECRET_KEY=.*|ZROUTE_S3_SECRET_KEY=$SK|" "$ENV_FILE"
  chmod 0600 "$ENV_FILE"
  echo "[setup] Stored Garage S3 credentials in $ENV_FILE (0600); recreating gateway..."
  "${COMPOSE[@]}" up -d --force-recreate gateway >/dev/null
else
  docker exec zroute-dev-garage /garage bucket allow zroute-archives --read --write --owner --key zroute-dev-key >/dev/null 2>&1 || true
fi

# Verify dataplane UDS socket permissions (0600) and ContractMajor == 1 handshake.
"${COMPOSE[@]}" exec -T gateway /zroute --dataplane-check

echo "[setup] Waiting for gateway /api/health == 200..."
GATEWAY_OK=0
for i in $(seq 1 30); do
  if "${COMPOSE[@]}" exec -T gateway /zroute --healthcheck >/dev/null 2>&1; then
    GATEWAY_OK=1
    break
  fi
  sleep 1
done

if [ "$GATEWAY_OK" != "1" ]; then
  echo "[setup] ERROR: gateway /api/health did not become healthy in 30s" >&2
  exit 1
fi

UI_PORT="$(grep -E '^ZROUTE_UI_PORT=' "$ENV_FILE" | cut -d'=' -f2- || echo 3000)"
UI_PORT="${UI_PORT:-3000}"
echo "[setup] Waiting for UI http://127.0.0.1:${UI_PORT}/login == 200..."
for i in $(seq 1 30); do
  if [ "$(curl -s -o /dev/null -w '%{http_code}' "http://127.0.0.1:${UI_PORT}/login" || true)" = "200" ]; then
    echo "[setup] PASS: ZRoute local stack (gateway + ui) is healthy."
    exit 0
  fi
  sleep 1
done

echo "[setup] ERROR: UI /login did not become healthy in 30s" >&2
exit 1
