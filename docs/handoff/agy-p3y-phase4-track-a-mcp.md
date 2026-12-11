# AGY (`w2:p3Y`) Phase 4 Track A Handoff — Full Go MCP Server (`44` KEEP Tools)

## Rules & Guardrails
- **Strict Ownership:** Edit **ONLY** under `ZRoute/gateway/`.
- **READ-ONLY / FROZEN (NEVER EDIT):** `contracts/proto/**`, `contracts/mcp/**`, `contracts/http/**`, `contracts/registry/**`, `db/migrations/001_baseline.sql`, `dataplane/**`. If you find a genuine contract gap, STOP and report it without editing contracts.
- **Allowed Go Dependency Addition:** `github.com/modelcontextprotocol/go-sdk` ONLY. **NO** `trim2`, `go-redis`, `sonic`, `oapi-codegen`, `koanf`, `otter`, or `aws-sdk-go-v2` (Track B).
- **NO live provider calls, NO real secrets, NO VPS/production data.**
- **Language:** All code comments, docstrings, and docs in **English**.

## Required Reading
- `ZRoute/contracts/mcp/tools.json` (44 KEEP tools — source of truth)
- `ZRoute/contracts/mcp/README.md`
- `ZRoute/contracts/http/README.md` (§"Topology and MCP transports" — `/api/mcp/stream`, `/api/mcp/sse`, `/api/mcp/status`)
- `ZRoute/gateway/internal/auth/auth.go`
- `ZRoute/gateway/internal/compression/dispatcher.go`
- `ZRoute/gateway/internal/dataplane/client.go`
- `ZRoute/gateway/internal/recovery/store.go`
- `ZRoute/gateway/internal/api/router.go`
- `ZRoute/gateway/cmd/zroute/main.go`

---

## Requirements

### 1. Table-Driven MCP Server (`gateway/internal/mcp/`)
- Use `github.com/modelcontextprotocol/go-sdk` (`mcp.NewServer`, `mcp.NewStreamableHTTPHandler` or equivalent SDK handler + tool registration).
- Load or embed/register **exact 44 KEEP tools** from `contracts/mcp/tools.json`:
  - `tools/list` MUST return **exactly 44 tools** matching the 44 names in `contracts/mcp/tools.json` verbatim.
  - **ZERO placeholders** for the 31 DEFER or 43 DROP tools.
  - Validate `tools/call` arguments against the tool's contract (reject unknown/missing required fields cleanly).

### 2. Fail-Closed Auth & Scope Enforcement (`ADR-017`)
- Reuse `internal/auth` (`Valkey-State` -> `PostgreSQL` fallback -> deny if both unreachable).
- Missing/invalid/revoked/deactivated/expired bearer credential -> HTTP `401 Unauthorized` (banned -> `403`).
- Authenticated caller lacking ANY required scope for the requested tool (per `tools.json` `scopes`) -> explicit `403` / scope error (`FORBIDDEN_SCOPE`). Never silently pass.
- Filter `tools/list` and `omniroute_tool_search` to caller-visible tools (and/or enforce scope at call time per `contracts/mcp/README.md`).

### 3. Backend Routing per Tool Group
1. **Dataplane / Compression / CCR tools (`14` tools):**
   - `omniroute_compression_status`, `omniroute_compression_configure`, `omniroute_set_compression_engine`, `omniroute_list_compression_combos`, `omniroute_compression_combo_stats`
   - `omniroute_list_compression_engines`, `omniroute_get_compression_engine`, `omniroute_update_compression_engine`, `omniroute_list_compression_rules`, `omniroute_list_compression_language_packs`, `omniroute_compression_preview`, `omniroute_compression_compare`
   - `omniroute_ccr_retrieve`, `omniroute_ccr_stats`
   - MUST route through existing Phase 3 `internal/compression.Dispatcher`, `internal/dataplane.Client`, and `internal/recovery.Store` (no second path!). `caveman` stays passthrough (NO `trim2`).
2. **Obsidian Core (`5` tools):**
   - `obsidian_check_status`, `obsidian_search_simple`, `obsidian_read_note`, `obsidian_list_vault`, `obsidian_get_active_file`
   - Thin HTTP adapter to configurable local Obsidian Local REST API (`ZROUTE_OBSIDIAN_URL`, `ZROUTE_OBSIDIAN_TOKEN`) with a short timeout (`3s`) — fail fast with clear error when unreachable, never hang.
3. **Agent-Skills Catalog Facade (`3` tools):**
   - `omniroute_agent_skills_list`, `omniroute_agent_skills_get`, `omniroute_agent_skills_coverage`
   - Read-only static catalog facade (no DB skill execution; `memory_*` stays DEFER and is NOT an MCP tool).
4. **Gateway / Ops / Routing / Combos / Quota / Analytics / Cache (`22` tools):**
   - Table-driven handlers backed by Go gateway interfaces (`Executor`, `Combo`, `Quota`, `Connections`, `Logs`, `Analytics`, `Cache`/Valkey-Cache, `Registry`), returning contract-compliant `structuredContent` or explicit errors when an optional backend is unconfigured.

### 4. HTTP Transport Wiring (`internal/api/router.go`, `cmd/zroute/main.go`)
- Mount `/api/mcp/stream` (Streamable HTTP: `POST`/`GET`/`DELETE`), `/api/mcp/sse` (authenticated `GET`), and `/api/mcp/status` (returns `visibleToolCount` etc. per `contracts/http/README.md` & `openapi.json`) behind `internal/auth`.

---

## Required Tests (`gateway/internal/mcp/`)
1. **Exact 44-tool inventory test:** Verify `tools/list` returns exactly the 44 names in `contracts/mcp/tools.json` (load `../../../contracts/mcp/tools.json` in test and assert exact set equality!).
2. **Auth & Scope enforcement tests:** `401` on invalid/missing/revoked key (and fail-closed when both Valkey-State & PG are down), `403` when caller lacks required scope for each tool category.
3. **44-tool smoke test:** Invoke every one of the 44 KEEP tools via `tools/call` against local mock backends (including verifying `compression_preview`/`compare`/`ccr_retrieve` go through Phase 3 dispatcher/recovery, and Obsidian tools fail fast in `< 1s` when vault URL is closed/unreachable).

## Verification Before Replying
Run from `ZRoute/gateway/`:
```sh
CGO_ENABLED=0 GOAMD64=v2 GOOS=linux GOARCH=amd64 go build ./...
go vet ./...
go test -v ./internal/mcp
go test ./...
```
All commands must exit `0`. Reply `DONE` with the exact list of files created/edited and test output.
