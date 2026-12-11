# ZRoute Phase 6 Status — Local Agent Setup Pack, Release Builds & Base Deployment Artifacts

Status: **COMPLETE (Local Stack & Drills Verified — Real VPS Deployment NOT Executed)**
Date: `2026-12-11`
Scope: Local-only (zero VPS access, zero SSH, zero production data, zero live provider calls).

---

## 1. Verified Local Release Artifacts

| Artifact | Build Target / Flags | Size (Bytes) | SHA-256 |
| :--- | :--- | :--- | :--- |
| `dist/zroute` | `CGO_ENABLED=0 GOAMD64=v2 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w"` | `43,962,528` (`41.93 MiB`) | `d8d6e04636337acae8931eca95eafdf77a7af019e6fd60ff2d7397cc7d8a9f87` |
| `dist/zroute-dataplane` | `RUSTFLAGS="-C target-cpu=x86-64-v2" cargo build --release` | `14,766,744` (`14.08 MiB`) | `742b494b5c25818d54e37f7965e5c6e8d12d5e5fef2f44ae2536e4f5bbd22fb7` |

### Offline `trim2` Proof
- Executed pre-compiled `compression.test` inside an isolated empty network namespace (`unshare -rn /tmp/compression.test -test.v -test.run TestCavemanProfileGateAndADR018`): **PASS (`0.04s`)**.
- Confirms `trim2` `model.bin` is embedded in `dist/zroute` with zero runtime model downloads.

---

## 2. One-Command Local Stack & Agent Setup Pack

- **Compose stack** ([deploy/docker-compose.dev.yml](file:///home/zuxler/Guest%20Folder/_OMNIROUTE%20REWRITE/ZRoute/deploy/docker-compose.dev.yml)): `postgres:16-alpine`, `valkey-cache` (`allkeys-lfu`), `valkey-state` (`noeviction`), `dxflrs/garage:v1.0.1`, `migrate` (`--migrate` via `goose/v3`), `dataplane` (UDS `/run/zroute/dataplane.sock` mode `0600`), `gateway` (startup UDS `ContractMajor == 1` handshake + `--healthcheck`).
- **Entry point**: [docs/AGENTS.md](file:///home/zuxler/Guest%20Folder/_OMNIROUTE%20REWRITE/ZRoute/docs/AGENTS.md) + [AGENTS.md](file:///home/zuxler/Guest%20Folder/_OMNIROUTE%20REWRITE/ZRoute/AGENTS.md).
- **Idempotent scripts**: [scripts/local-setup.sh](file:///home/zuxler/Guest%20Folder/_OMNIROUTE%20REWRITE/ZRoute/scripts/local-setup.sh), [scripts/local-down.sh](file:///home/zuxler/Guest%20Folder/_OMNIROUTE%20REWRITE/ZRoute/scripts/local-down.sh), [scripts/local-verify.sh](file:///home/zuxler/Guest%20Folder/_OMNIROUTE%20REWRITE/ZRoute/scripts/local-verify.sh).

### Machine Verification Output (`./scripts/local-verify.sh`)
```text
[PASS] 1. GET /api/health -> 200 status=ok
[PASS] 2. MCP tools/list -> 44 KEEP tools
[PASS] 3. Chat fixture replay -> 200 OK (mock-ok)
[PASS] 4. Caveman Adaptive Safe=SKIPPED_POLICY vs Balanced=APPLIED (recovery_ref=26eddd2053f3874595a4eb18)
[PASS] 5. Garage S3 archive round-trip -> TestArchiveRoundtripPostgresAndGarage PASS
```

---

## 3. Local Drills (Real Execution Evidence)

1. **Drill 1 — Cold Stack From Zero + Idempotent Re-Run**:
   - Purged all volumes (`./scripts/local-down.sh --purge-volumes`) and removed `deploy/.env.dev`.
   - Ran `./scripts/local-setup.sh` twice consecutively: first run initialized `0600` `.env.dev`, applied `goose` migrations `1..2`, initialized Garage layout/bucket/key, verified UDS `ContractMajor == 1`, and reported `/api/health` 200; second run re-verified `goose: no migrations to run. current version: 2`, preserved Garage layout/keys, and exited `0`.
   - `./scripts/local-verify.sh`: **5/5 `[PASS]`**.
2. **Drill 2 — PG Backup / Drop / Restore**:
   - Created `drill2-key`, dumped PG with `pg_dump -Fc`, stopped `gateway`, ran `DROP DATABASE zroute; CREATE DATABASE zroute;`, restored with `pg_restore`, restarted `gateway`.
   - Result: `[DRILL 2 PASS] health=ok, restored_key_auth_code=200`.
3. **Drill 3 — Dataplane Kill Mid-Run & Valkey-State Fallback (ADR-016 / ADR-017 / ADR-018)**:
   - Stopped `dataplane` container while `gateway` running:
     `[DRILL 3a PASS] dataplane stopped -> chat=200, rtk=200 outcome=PASSTHROUGH_ERROR, invalid_auth=401`
   - Stopped `valkey-state` container:
     `[DRILL 3b PASS] valkey-state stopped -> pg_auth_fallback=200, caveman_balanced=SKIPPED_POLICY (ADR-018)`
4. **Drill 4 — Gateway Restart Recovery Persistence**:
   - Sent `caveman` Balanced request with `X-ZRoute-Session-Id: <key_id>` -> `APPLIED` (`X-ZRoute-Recovery-Ref: 26eddd2053f3874595a4eb18`).
   - Restarted `gateway` container and waited for `GET /api/health` `200` `status=ok`.
   - Called MCP `omniroute_ccr_retrieve` (`mode="full"`) -> `[DRILL 4 PASS] gateway restarted -> omniroute_ccr_retrieve(hash=26eddd2053f3874595a4eb18) returned identical 6939 bytes`.

---

## 4. Base Deployment Artifacts (Untested Outside Local)

- `deploy/systemd/`: `zroute-gateway.socket`, `zroute-gateway-proxy.service` (`systemd-socket-proxyd --exit-idle-time=15min`), `zroute-gateway-backend.service`, `zroute-dataplane.service` (`0700` runtime dir, `0600` UDS), `zroute-healthcheck.{service,timer}` (asleep-skip), `README.md`.
- `deploy/kubernetes/base/`: `namespace.yaml`, `configmap.yaml`, `secret.example.yaml` (placeholders only), `pvc.yaml`, `deployment.yaml` (gateway + dataplane sidecar sharing `emptyDir`), `service.yaml`, `kustomization.yaml`, `README.md`.
- **Explicit notice:** Neither `deploy/systemd/` nor `deploy/kubernetes/base/` has been executed on a remote host or cluster.

---

## 5. Additive Migration & Conscious Deviations

1. **Additive Migration `db/migrations/002_api_key_scopes.sql`**:
   - Added `scopes text[] NOT NULL DEFAULT '{}'` to `api_keys` (leaving `001_baseline.sql` untouched) so PostgreSQL-backed API keys persist fail-closed MCP scopes for live `tools/list` (`44` tools) and `tools/call` enforcement.
2. **Non-Colliding Host Dev Ports in `deploy/.env.dev.example`**:
   - Mapped host-exposed dev ports to `15432` (PG), `16379` (Valkey-Cache), `16380` (Valkey-State), `13900`/`13903` (Garage) to avoid colliding with host services on `5432`/`6379`/`6380`.
3. **Cross-Restart MCP Recovery Session Correlation**:
   - `injectRequestContext` & `recoverySessionID` in `gateway/internal/mcp/` prioritize `X-ZRoute-Session-Id` over the ephemeral per-process `Mcp-Session-Id` so persisted recovery artifacts remain retrievable across gateway restarts.

---

## 6. Final Verification Suite

- `cd gateway && CGO_ENABLED=0 GOAMD64=v2 GOOS=linux GOARCH=amd64 go build ./... && go vet ./... && go test -count=1 -timeout 60s ./...`: **exit 0 — 21/21 testable Go packages PASS**.
- `cd dataplane && cargo test && cargo clippy --all-targets -- -D warnings`: **exit 0 — 112/112 Rust tests PASS, 0 clippy warnings**.
- `./harness/run.sh`: **exit 0 — 9/9 Phase 0 + 11/11 Phase 5 parity + live UDS `0600` benchmark PASS**.
- Frozen SHA-256 hashes: all 6 unchanged (`contracts/proto/dataplane.proto` = `b5f10c54928fc08b2cf04ae623b88502ed0e54769082ac4028c6d3e99da35110`).
- No stray `.go`/`.rs` files outside `gateway/` and `dataplane/`.
- **Real VPS deployment is NOT part of Phase 6** (see [CUTOVER_CHECKLIST.md](CUTOVER_CHECKLIST.md) — document only, awaiting separate user sign-off).
