# Hermes Phase 3 Handoff — Go Dispatcher & Rust UDS Integration

## Rules & Guardrails
- **Budget Mode:** Do this yourself (at most 1 subagent if truly needed). Use LeanCTX & installed skills/MCP.
- **Strict Ownership:** Edit **ONLY** under `/home/zuxler/Guest Folder/_OMNIROUTE REWRITE/ZRoute/gateway/`.
- **READ-ONLY / FROZEN (NEVER EDIT):** `contracts/proto/**`, `contracts/mcp/**`, `contracts/http/**`, `contracts/registry/**`, `db/migrations/001_baseline.sql`, `dataplane/**`. If `dataplane.proto` is missing any RPC/field needed for wiring, STOP and report the gap — never edit frozen contracts.
- **Allowed Go Stack:** Keep Phase 2 `go.mod` stack (`chi/v5`, `pgx/v5`, `valkey-go`, `grpc-go`, `protobuf`, `slog`). **NO `trim2` integration**, **NO `go-redis`**, **NO `sonic`**, **NO Garage S3 archive worker** (Phase 4), **NO full MCP server** (Phase 4).
- **No live provider or embedding calls, no real API keys.**
- **Language:** All code comments, docstrings, and docs in **English**.

---

## Requirements

### 1. Protobuf Go Bindings & Typed UDS Client (`gateway/internal/dataplane/`)
- Generate Go bindings in `gateway/internal/dataplane/dataplanev1/` from `../contracts/proto/dataplane.proto` (install `protoc-gen-go` and `protoc-gen-go-grpc` via `go install` if not in PATH; never copy or edit `dataplane.proto`).
- Implement typed UDS methods on `dataplane.Client`: `Handshake` (verify `contract_major == 1`), `CanonicalHash`, `PrepareEmbeddingInput`, `SemanticSearch`, `SemanticUpsert`, `SemanticInvalidate`, `CountTokens`, `Compress`.
- Keep existing per-call deadlines (`50ms`/`100ms`/`250ms`), circuit breaker, and fail-open degrade (`ADR-016`).

### 2. Recovery Store (`gateway/internal/recovery/` — `ADR-018`)
- Implement a content-addressed recovery store interface:
  - Session/tenant-scoped metadata in `Valkey-State` (`noeviction`) + artifact backing store interface (with local in-memory/file test implementation and explicit `Ready(ctx) bool` health check).
  - Enforce strict tenant/session isolation on retrieval.
  - Lossy engines (`rtk`, aggressive dedup) MUST pass through unless `recovery.Ready(ctx)` is `true` and the original content is persisted before compression (`ADR-018`).

### 3. Unified Go Dispatcher (`gateway/internal/compression/`)
- Replace the Phase 2 passthrough stub with the **Unified Go Dispatcher** (`ADR-004`, `ADR-013`, `ADR-014`, `ADR-016`):
  - Single-compression guarantee per content block (`ADR-014`).
  - **Adaptive Safe** content selector: protect `system`/`developer` prompts, active source code, `tools` definitions, `tool_calls` arguments, `reasoning_signature`/`thinking`, and cached/frozen prefixes (`ADR-013`).
  - Neural compression remains **OFF** (`ADR-015`).
  - Caveman remains **passthrough** (`ADR-002` — `trim2` is a separate evaluation task).
  - Calls `dataplane.Client.Compress` over UDS; any error/timeout/disabled falls back to original immutable snapshot bytes (`ADR-016`).

### 4. Cache Orchestration (`gateway/internal/cache/`)
- Orchestrate `Valkey-Cache` (`allkeys-lfu`) + stubbable `EmbeddingGenerator` interface + Rust `CanonicalHash`, `PrepareEmbeddingInput`, `SemanticSearch`, `SemanticUpsert`, `SemanticInvalidate`.
- Semantic cache is **default OFF** for tool calling, agent execution, MCP tool execution, and coding assistants (`RequestKind` gate).

### 5. Executor & Benchmark Wiring (`gateway/internal/executor/`, `gateway/cmd/zroute/`, `gateway/cmd/zroute-bench/`)
- Wire the Go dispatcher & recovery gate into `internal/executor/` (immutable pre-compression snapshot preserved).
- Allow optional `ZROUTE_ALLOW_LOCAL_UPSTREAM=true` env flag in `cmd/zroute/main.go` (default `false` preserving SSRF protection) so the local harness can run end-to-end against `mock_upstream.py`.
- Add `gateway/cmd/zroute-bench/main.go` (small CLI helper taking `--socket <uds>` and `--fixture <json>`): connects to the live Rust dataplane UDS socket, runs `Handshake`, then runs `off`, `lite`, `tool-schema`, `session-dedup`, `headroom`, `rtk`, `caveman` and prints JSON with `tokens_before`, `tokens_after`, `token_delta` (from Rust `CountTokens`), `latency_ms`, and `outcome` (`APPLIED`/`SKIPPED_POLICY`/`PASSTHROUGH_UNSUPPORTED`).

---

## Acceptance Criteria
From `/home/zuxler/Guest Folder/_OMNIROUTE REWRITE/ZRoute/gateway`:
```sh
CGO_ENABLED=0 GOAMD64=v2 GOOS=linux GOARCH=amd64 go build ./...
go vet ./...
go test ./...
```
All three MUST exit `0`. Reply `DONE` with the file list and test summary.
