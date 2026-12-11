# ZRoute Phase 4 Status (Full Go MCP Server & Garage S3 Archive Worker)

> **Scope:** Track A (Full Go MCP Server — 44 KEEP tools) and Track B (Garage S3 Archive Worker, `recovery/s3.go`, and on-the-fly cold log reads). Local only — no VPS, no production data, no live provider calls. **Phase 5 is NOT opened by this task.**

---

## Track A — Full Go MCP Server (`44` KEEP Tools)
- **Implementation (`ZRoute/gateway/internal/mcp/`):**
  - `server.go`, `catalog.go`, `auth.go`, `handlers_gateway.go`, `handlers_compression.go`, `obsidian.go`, `server_test.go`.
  - Uses `github.com/modelcontextprotocol/go-sdk v1.9.1` mounted at `/api/mcp/stream`, `/api/mcp/sse`, and `/api/mcp/status`.
  - Table-driven registration of **exactly 44 KEEP tools** from `contracts/mcp/tools.json` (`31` DEFER and `43` DROP tools omitted with zero placeholders).
  - Fail-closed auth & scope enforcement (`401` on missing/invalid/banned/expired key, `403 FORBIDDEN_SCOPE` on missing tool scope, `tools/list` filtered by caller scopes).
  - Compression & CCR tools (`omniroute_compression_*`, `omniroute_ccr_retrieve`, `omniroute_ccr_stats`) route through Phase 3 `compression.Dispatcher`, `dataplane.Client`, and `recovery.Store` (`ADR-018`); `caveman` stays `trim2-unqualified` / `PASSTHROUGH_UNSUPPORTED`.
  - 5 core Obsidian tools (`obsidian_check_status`, `obsidian_search_simple`, `obsidian_read_note`, `obsidian_list_vault`, `obsidian_get_active_file`) use a thin `3s`-timeout HTTP adapter that fails fast when unreachable.
  - 3 Agent-Skills catalog tools (`omniroute_agent_skills_{list,get,coverage}`) serve static catalog metadata; `memory_*` remains DEFER.
- **Verification:**
  - `go test -timeout 60s -v ./internal/mcp` -> **PASS** (`TestExact44ToolInventory`, `TestAuthAndScopeEnforcement` 6/6 subtests, `TestAll44ToolsSmoke` all 44 tools).

---

## Track B — Garage S3 Archive Worker & Cold Log Read
- **Implementation:**
  - `ZRoute/deploy/garage.toml` & `ZRoute/deploy/docker-compose.dev.yml` (local dev `dxflrs/garage:v1.0.1` added; `docker compose config` valid).
  - `ZRoute/gateway/internal/archive/{s3.go,worker.go,worker_test.go}` & `ZRoute/db/queries/archive.sql`:
    - Uses `github.com/aws/aws-sdk-go-v2` + `github.com/klauspost/compress/zstd`.
    - Exports `call_logs` partitions older than `HotWindowDays` to `logs/YYYY/MM/DD.ndjson.zst`, writes `archive_manifests` (`exported`), **verifies** via `HeadObject` + `GetObject` read-back + SHA-256 + zstd decompression + line count (`verified`), and **only then** drops the source partition (`dropped`). Verification failures mark `failed` and **never** drop the source partition.
    - Strictly scoped to `logs/` prefix; never touches `recovery/`.
  - `ZRoute/gateway/internal/recovery/{s3.go,s3_test.go}`: `S3Artifacts` implementing `recovery.ArtifactStore` under `recovery/` prefix.
  - `ZRoute/gateway/internal/logs/`: hot ranges served from PostgreSQL; archived ranges streamed on-the-fly from Garage S3 via verified `archive_manifests` (returns `503` on archive outage).
- **Verification:**
  - Unit tests (`internal/archive`, `internal/logs`, `internal/recovery`): **PASS** (`TestArchiveWorkerRoundtrip`, `TestArchiveWorkerVerificationFailureDoesNotDrop`, `TestArchivePrefixIsolation`, `TestReadArchiveRecordsAndOutage503`, `TestHTTPValidationRedactionAndCursor`, `TestS3ArtifactsPrefixAndRoundtrip`).
  - **Real Docker PostgreSQL 16 + Garage S3 (`dxflrs/garage:v1.0.1`) Integration Tests:**
    - `TestArchiveRoundtripPostgresAndGarage` -> **PASS (`0.17s`)**
    - `TestPostgresLogAnalyticsAtomicityAndArchive` -> **PASS (`0.11s`)**

---

## Full Regression & Integrity
- `CGO_ENABLED=0 GOAMD64=v2 GOOS=linux GOARCH=amd64 go build ./...` -> **exit `0`**
- `go vet ./...` -> **exit `0`**
- `go test -timeout 60s ./...` -> **exit `0`** (**20/20** packages passing)
- `./ZRoute/harness/run.sh` -> **exit `0`** (`9/9` golden fixtures + live Rust UDS benchmark)
- `contracts/proto/dataplane.proto` SHA-256: `b5f10c54928fc08b2cf04ae623b88502ed0e54769082ac4028c6d3e99da35110` (unchanged; all frozen files identical).
- `ZRoute/dataplane/` untouched in Phase 4.

---

## Conscious Deviations & Contract Gaps
- **Conscious Deviations:** None beyond Phase 2/3 (`identity.npmAutoRefresh: false`; `neuralEnabled: false`; `caveman` passthrough).
- **Contract Gaps:** None.

---

## Explicitly Deferred (Phase 5 NOT Opened)
- **Caveman `trim2` Integration:** Remains passthrough (`trim2-unqualified`); separate evaluation task.
- **Phase 5 Advanced SSE Translator Parity:** (`OpenAI <-> Anthropic <-> CC <-> Responses` full streaming translation parity) — **not opened** by this task.
- **VPS Cutover / Production Deployment:** Requires explicit sign-off.
