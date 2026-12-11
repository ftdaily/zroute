# ZRoute Future VPS Cutover Checklist (DOCUMENT ONLY — NOT EXECUTED)

> **STOP / NOTICE:** This document is a **planning artifact only**. No step below has been executed, and **explicit separate user sign-off** is required before touching any VPS, SSH host, or production data.

---

## 1. Pre-Cutover Prerequisites (Must All Be True Before Sign-Off)
- [ ] Explicit user sign-off authorizing VPS cutover window.
- [ ] Release binaries built and SHA-256 verified against `dist/zroute` (`CGO_ENABLED=0 GOAMD64=v2`) and `dist/zroute-dataplane` (`target-cpu=x86-64-v2`).
- [ ] Target host has PostgreSQL 16+, Valkey 9+ (`Valkey-Cache` `allkeys-lfu` + `Valkey-State` `noeviction`), and Garage S3 (`zroute-archives` bucket).
- [ ] Production secrets prepared strictly in `/etc/zroute/gateway.env` (`chmod 0600`, root/zroute owned) — never committed to git or pasted into logs.
- [ ] Frozen contract SHA-256 verified (`contracts/proto/dataplane.proto` = `b5f10c54...`).
- [ ] Existing OmniRoute backup/snapshot taken before any DNS/port switch.

## 2. Cutover Sequence (Future Execution Only)
1. **Install binaries & units**:
   - Place `zroute` and `zroute-dataplane` in `/usr/local/bin/` (`0755`).
   - Install `contracts/mcp/tools.json`, `contracts/registry/providers/`, and `db/migrations/` under `/etc/zroute/`.
   - Install `deploy/systemd/*.{socket,service,timer}` and run `systemctl daemon-reload`.
2. **Run database migrations (idempotent)**:
   - Run `ZROUTE_POSTGRES_DSN=... ZROUTE_MIGRATIONS_DIR=/etc/zroute/migrations /usr/local/bin/zroute --migrate`.
3. **Start dataplane & verify UDS `0600`**:
   - `systemctl enable --now zroute-dataplane.service`
   - Verify `/run/zroute/dataplane.sock` is `0600` and `/usr/local/bin/zroute --dataplane-check` exits `0` (`ContractMajor == 1`).
4. **Enable socket-activated gateway & asleep-skip healthcheck**:
   - `systemctl enable --now zroute-gateway.socket zroute-healthcheck.timer`
5. **Warm smoke validation**:
   - Hit `GET /api/health` -> verify `200 {"status":"ok",...}`.
   - Verify MCP `tools/list` returns `44` tools with scoped key.
   - Verify non-stream + stream inference against a single Canary key before shifting full traffic.
6. **Traffic switch**:
   - Point reverse proxy / local clients to the ZRoute socket port.

## 3. Rollback Procedure
1. **Immediate traffic rollback**:
   - Revert reverse proxy / port binding back to previous OmniRoute service.
2. **Stop ZRoute units**:
   - `systemctl stop zroute-gateway.socket zroute-gateway-proxy.service zroute-gateway-backend.service zroute-dataplane.service`
3. **Preserve state**:
   - Do **NOT** delete PostgreSQL data, `Valkey-State` AOF, or Garage S3 `logs/` / `recovery/` buckets during rollback.
4. **Database rollback (only if schema rollback is required)**:
   - Restore pre-cutover `pg_dump` snapshot or run targeted `goose Down` only after verifying no post-cutover writes need preservation.
