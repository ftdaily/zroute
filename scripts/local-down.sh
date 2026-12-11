#!/usr/bin/env bash
# One-command local stack teardown for ZRoute.
# Preserves named data volumes by default; pass --purge-volumes to delete all local state.
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
ENV_FILE="$ROOT_DIR/deploy/.env.dev"
ENV_ARGS=()
if [ -f "$ENV_FILE" ]; then
  ENV_ARGS=(--env-file "$ENV_FILE")
fi

if [ "${1:-}" = "--purge-volumes" ]; then
  echo "[down] Stopping stack AND purging all local volumes (PG, Valkey-State, Garage, Run)..."
  docker compose -f "$ROOT_DIR/deploy/docker-compose.dev.yml" "${ENV_ARGS[@]}" down -v
else
  echo "[down] Stopping stack (preserving persistent data volumes)..."
  docker compose -f "$ROOT_DIR/deploy/docker-compose.dev.yml" "${ENV_ARGS[@]}" down
fi
