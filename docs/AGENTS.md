# ZRoute Local Agent Setup Pack

> **Scope:** Local development and verification only. Never run deployment artifacts against a remote VPS without separate explicit user sign-off.
> **Security Rule:** All credentials must live only in `0600` env files (`deploy/.env.dev`). Never paste real API keys, tokens, or secrets into chat, logs, fixtures, or git.

---

## 1. Prerequisites
- Linux x86-64-v2 host with Docker Engine + `docker compose` plugin
- Locally cached/available base images: `postgres:16-alpine`, `valkey/valkey:9-alpine`, `dxflrs/garage:v1.0.1`
- Go `1.27+` (`CGO_ENABLED=0 GOAMD64=v2`) and Rust `2024` (`target-cpu=x86-64-v2`)
- Python 3.10+ (`stdlib` + `jsonschema` for harness)

---

## 2. One-Command Local Setup (Idempotent)

```bash
./scripts/local-setup.sh
```

What this step guarantees (safe to re-run N times):
1. Creates `deploy/.env.dev` from `deploy/.env.dev.example` with `chmod 0600` if missing.
2. Builds `dist/zroute` (`CGO_ENABLED=0 GOAMD64=v2`) and `dist/zroute-dataplane` (`target-cpu=x86-64-v2`) if absent (set `ZROUTE_REBUILD=1` to force rebuild).
3. Starts `postgres`, `valkey-cache` (`allkeys-lfu`), `valkey-state` (`noeviction`), `garage`, `migrate` (`goose Up`), `dataplane` (UDS `0600`), and `gateway`.
4. Initializes Garage S3 layout, `zroute-archives` bucket, and local dev key idempotently.
5. Verifies `goose Up` is idempotent, `dataplane` UDS handshake reports `ContractMajor == 1`, and `GET /api/health` returns HTTP `200`.

Expected final output:
```text
[setup] PASS: ZRoute local stack is healthy.
```

---

## 3. Machine Verification

```bash
./scripts/local-verify.sh
```

Expected output (all 5 checks must print `[PASS]`):
```text
[PASS] 1. GET /api/health -> 200 status=ok
[PASS] 2. MCP tools/list -> 44 KEEP tools
[PASS] 3. Chat fixture replay -> 200 OK (mock-ok)
[PASS] 4. Caveman Adaptive Safe=SKIPPED_POLICY vs Balanced=APPLIED (recovery_ref=<24-hex>)
[PASS] 5. Garage S3 archive round-trip -> TestArchiveRoundtripPostgresAndGarage PASS
```

Run the golden replay + Rust UDS benchmark harness:
```bash
./harness/run.sh
```
Expected: `9/9` Phase 0 fixtures PASS, `11/11` Phase 5 translator parity fixtures PASS, live UDS `0600` benchmark PASS.

---

## 4. Local Teardown & Rollback

### Stop Stack (Preserves Data Volumes)
```bash
./scripts/local-down.sh
```

### Reset PostgreSQL to Empty Baseline (Destructive — Local Only)
```bash
docker compose -f deploy/docker-compose.dev.yml --env-file deploy/.env.dev stop gateway migrate
docker exec zroute-dev-postgres psql -U zroute -d postgres -c "DROP DATABASE zroute; CREATE DATABASE zroute;"
docker compose -f deploy/docker-compose.dev.yml --env-file deploy/.env.dev run --rm --no-deps migrate --migrate
docker compose -f deploy/docker-compose.dev.yml --env-file deploy/.env.dev up -d gateway
```

### Restore PostgreSQL From Local Dump
```bash
docker exec -i zroute-dev-postgres pg_restore -U zroute -d zroute --clean --if-exists < /tmp/zroute_local.dump
```

### Volumes That MUST NOT Be Deleted Unintentionally
Never pass `--purge-volumes` (`docker compose down -v`) unless intentionally wiping all local state:
- `zroute_pg_data` — PostgreSQL 16 authoritative database (API keys, connections, combos, call logs, archive manifests)
- `zroute_valkey_state` — Valkey-State (`noeviction`, key revocations, quotas, ADR-018 recovery metadata)
- `zroute_garage_meta` & `zroute_garage_data` — Garage S3 metadata and stored cold archives (`logs/`) + recovery artifacts (`recovery/`)
