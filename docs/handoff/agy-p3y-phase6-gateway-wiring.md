# Handoff: Phase 6 Step 1 — Gateway Production-Readiness Wiring (`w2:p3Y`)

Working directory: `/home/zuxler/Guest Folder/_OMNIROUTE REWRITE/ZRoute`
Language: **English only** for all new code, comments, and tests.

## Hard Constraints
- `contracts/**`, `db/migrations/001_baseline.sql`, and `dataplane/**` are **READ-ONLY**.
- Do NOT alter compression behavior (`caveman` stays `SKIPPED_POLICY` under `adaptive_safe`, `APPLIED` under `balanced`/`aggressive` only after `Recovery.Save`).
- Do NOT alter translator, MCP, or archive behavior.

## Deliverables

### 1. Add `github.com/pressly/goose/v3` & Wire CLI Flags in `gateway/cmd/zroute/main.go`
- `cd gateway && go get github.com/pressly/goose/v3`
- Support 3 lightweight CLI flags in `cmd/zroute/main.go` (using `flag.NewFlagSet` or `flag.Parse()`):
  - `--migrate`:
    - Reads `ZROUTE_POSTGRES_DSN` and `ZROUTE_MIGRATIONS_DIR` (defaults to `../db/migrations`).
    - Opens `*sql.DB` via `pgx/v5/stdlib` (`pgx.RegisterConnConfig` or `sql.Open("pgx", dsn)` — `pgx/v5/stdlib` is already part of `github.com/jackc/pgx/v5` in `go.mod`!).
    - Calls `goose.SetDialect("postgres")` and `goose.Up(db, migrationsDir)`.
    - Prints a concise JSON or text line `{"migrated":true}` and exits 0 (idempotent on re-run).
  - `--healthcheck`:
    - Reads `ZROUTE_LISTEN_ADDR` (defaults to `127.0.0.1:20130`), normalizes `0.0.0.0:PORT` or `:PORT` to `127.0.0.1:PORT`.
    - Performs HTTP GET `http://127.0.0.1:<port>/api/health` with a 2s timeout; exits 0 iff status == 200, else exits 1.
  - `--dataplane-check`:
    - Reads `ZROUTE_DATAPLANE_SOCKET`; dials UDS via `dataplane.New(...)`, calls `Handshake`, verifies `ContractMajor == 1`, exits 0 iff valid, else exits 1.

### 2. Wire Persistent ADR-018 Recovery Store & Safe Startup Handshake in `gateway/cmd/zroute/main.go`
- When `stateClient != nil` and `s3Cfg.Endpoint != "" && s3Cfg.Bucket != ""`:
  - Construct `s3Rec, err := recovery.NewS3Artifacts(ctx, s3Cfg.Endpoint, s3Cfg.Region, s3Cfg.Bucket, s3Cfg.AccessKey, s3Cfg.SecretKey)`
  - If `err == nil`: create `recStore = &recovery.Store{Artifacts: s3Rec, State: recovery.ValkeyState{Client: stateClient}, TTL: 24 * time.Hour}`.
  - Pass `recStore` to BOTH `exec.Compression.Recovery` AND `mcp.Options.Recovery`!
- Safe startup handshake:
  - When `cfg.DataplaneSocket != ""`, poll `dp.Handshake` (`ContractMajor == 1`) for up to 10s (every 200ms) before binding the HTTP listener, logging if dataplane is ready or degraded (never crash on transient startup race, and keep runtime fail-open per ADR-016).

### 3. Session & Compression Outcome Headers in `gateway/internal/executor/executor.go`
- In `execute()`:
  - Read optional `X-ZRoute-Session-Id` request header; if non-empty, use it as `session` (instead of generating a fresh `httpx.ID()`), so callers/scripts can correlate `Recovery.Save` with MCP `omniroute_ccr_retrieve`.
  - Track `compressionRef` alongside `obs.CompressionOutcome`.
  - Before writing the HTTP response (both stream and non-stream 2xx paths), set:
    - `w.Header().Set("X-ZRoute-Compression-Outcome", obs.CompressionOutcome)`
    - If `compressionRef != ""`, `w.Header().Set("X-ZRoute-Recovery-Ref", compressionRef)`.

### 4. Tests
- Add unit tests in `gateway/cmd/zroute/main_test.go` (covering `--healthcheck` 200 vs non-200 and `--migrate` flag parsing/error on missing DSN) and in `gateway/internal/executor/` (covering `X-ZRoute-Session-Id`, `X-ZRoute-Compression-Outcome`, `X-ZRoute-Recovery-Ref` response headers).
- Verify: `cd gateway && CGO_ENABLED=0 GOAMD64=v2 GOOS=linux GOARCH=amd64 go build ./... && go vet ./... && go test -count=1 -timeout 60s ./...`
