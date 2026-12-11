# AGY (`w2:p3Y`) Phase 4 Track B Handoff — Garage S3 Archive Worker & Cold Log Read

## Rules & Guardrails
- **Strict Ownership:** Edit **ONLY** under `ZRoute/gateway/` and `ZRoute/db/queries/`.
- **READ-ONLY / FROZEN (NEVER EDIT):** `contracts/proto/**`, `contracts/mcp/**`, `contracts/http/**`, `contracts/registry/**`, `db/migrations/001_baseline.sql`, `dataplane/**`.
- **Allowed Go Dependency Additions:** `github.com/aws/aws-sdk-go-v2` (`aws`, `config`, `credentials`, `service/s3`) and `github.com/klauspost/compress/zstd`. **NO** `trim2`, `go-redis`, `sonic`, `oapi-codegen`, `koanf`, `otter`.
- **NO live provider calls, NO real secrets, NO VPS/production data.**
- **Language:** All code comments, docstrings, and docs in **English**.

## Required Reading
- `ZRoute/contracts/http/README.md` (§"Complete logs, analytics and archives")
- `ZRoute/db/migrations/001_baseline.sql` (`call_logs` partitioned monthly, `archive_manifests`, `zroute_ensure_call_logs_partition`)
- `ZRoute/gateway/internal/logs/{logs.go,postgres.go,http.go}`
- `ZRoute/gateway/internal/recovery/store.go`
- `ZRoute/gateway/internal/config/config.go`
- `ZRoute/gateway/cmd/zroute/main.go`

---

## Requirements

### 1. S3 ObjectStore & Garage Recovery Adapter (`gateway/internal/archive/`, `gateway/internal/recovery/s3.go`)
- Add `gateway/internal/archive/s3.go`:
  - `ObjectStore` interface (`PutObject`, `GetObject`, `HeadObject`, `ListObjects`, `Ready(ctx) bool`).
  - `S3Store` implementation using `github.com/aws/aws-sdk-go-v2/service/s3` with `UsePathStyle = true` for Garage S3 (`ZROUTE_S3_ENDPOINT`, `ZROUTE_S3_REGION`, `ZROUTE_S3_BUCKET`, `ZROUTE_S3_ACCESS_KEY`, `ZROUTE_S3_SECRET_KEY`).
  - Prefix safety: `archive` worker MUST operate strictly under `logs/` prefix and NEVER list/read/delete under `recovery/` prefix.
- Add `gateway/internal/recovery/s3.go`:
  - `S3Artifacts` implementing `recovery.ArtifactStore` using the same Garage S3 bucket strictly under the `recovery/` prefix.

### 2. Monthly Partition Archive Worker (`gateway/internal/archive/worker.go`, `ZRoute/db/queries/archive.sql`)
- `ArchiveWorker` with configurable `HotWindowDays` (default `30`, must be `>= 1`; never drops the current UTC month or any partition overlapping the hot window).
- Workflow per eligible partition `call_logs_YYYY_MM`:
  1. Query all rows in that partition ordered deterministically (`created_at ASC, id ASC`).
  2. Encode as NDJSON compressed with `github.com/klauspost/compress/zstd` -> object key `logs/YYYY/MM/01.ndjson.zst` (or per-day `logs/YYYY/MM/DD.ndjson.zst` — note: per `ZROUTE_PROJECT.md` §4 & prompt, export as `logs/YYYY/MM/DD.ndjson.zst` grouped by UTC day, OR single manifest per day/partition; if a partition has multiple days, either write per-day `logs/YYYY/MM/DD.ndjson.zst` or record each manifest cleanly; ensure every `archive_manifests` row has unique `partition_name` or check `001_baseline.sql`! **IMPORTANT:** `001_baseline.sql:182` has `partition_name text UNIQUE NOT NULL`, `period_month date NOT NULL CHECK (extract(day FROM period_month) = 1)`, `object_key text NOT NULL`, `sha256 text NOT NULL CHECK (sha256 ~ '^[0-9a-f]{64}$')`, `record_count bigint`, `bytes bigint`, `status IN ('exported','verified','dropped','failed')`! Because `partition_name` is `UNIQUE`, there is 1 `archive_manifests` row per monthly partition, and its `object_key` points to `logs/YYYY/MM/01.ndjson.zst` — or if `object_key` is `logs/YYYY/MM/DD.ndjson.zst` for a single-day/partition export, document it cleanly and match `001_baseline.sql`!).
  3. Insert/upsert `archive_manifests` with `status = 'exported'`, `sha256`, `record_count`, `bytes`.
  4. **Verify before drop:** `HeadObject` + `GetObject` read-back from S3 -> verify `sha256` matches, `zstd` decompresses cleanly, and decoded NDJSON line count == `record_count`.
  5. If verification passes: update `archive_manifests.status = 'verified'`, then `DROP TABLE public.<partition_name>`, then update `archive_manifests.status = 'dropped'`.
  6. If verification fails (checksum mismatch, size mismatch, corrupt zstd, read-back error): update `archive_manifests.status = 'failed'`, **DO NOT DROP** `public.<partition_name>`, return error. No data loss.

### 3. On-the-Fly Archived Complete Logs Read (`gateway/internal/logs/`)
- Extend `logs.PGStore` / `logs.Handler` (`GET /api/usage/call-logs` & `GET /api/usage/call-logs/{id}`):
  - Hot range (present in PostgreSQL `call_logs`) -> served from PostgreSQL.
  - Archived range (covered by `archive_manifests` with `status IN ('verified', 'dropped')`) -> stream `.ndjson.zst` on-the-fly from S3 via `archive_manifests` (never guessed paths), apply same tenant scoping & redaction.
  - If an archive read is required for the requested range and S3/archive store is unreachable/errors -> return HTTP `503` (never return an empty history).

### 4. Tests (`internal/archive/`, `internal/logs/`, `internal/recovery/`)
- Unit tests (with in-memory `ObjectStore` + mock/PG) covering:
  - Full roundtrip (`export -> verify -> manifest 'dropped' -> partition dropped -> hot partition untouched -> cold log read returns identical rows`).
  - Verification failure (`checksum mismatch` -> `status = 'failed'`, partition **NOT** dropped).
  - Prefix isolation (`logs/` worker never touches `recovery/` keys, and `recovery.S3Artifacts` uses `recovery/`).
  - Archive outage during cold read -> `503`.
- Real Docker integration test (`TestArchiveRoundtripPostgresAndGarage` gated on `ZROUTE_TEST_POSTGRES_DSN` & `ZROUTE_TEST_S3_ENDPOINT` env vars): exercises real PostgreSQL 16 + real Garage S3 (`dxflrs/garage:v1.0.1`).

## Verification Before Replying
Run from `ZRoute/gateway/`:
```sh
CGO_ENABLED=0 GOAMD64=v2 GOOS=linux GOARCH=amd64 go build ./...
go vet ./...
go test -v ./internal/archive ./internal/logs ./internal/recovery
go test ./...
```
All commands must exit `0`. Reply `DONE` with the exact list of files created/edited and test output.
