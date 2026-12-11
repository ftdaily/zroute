# ZRoute Phase 3 Status (Rust Dataplane Engines & Go Dispatcher Integration)

> **Scope:** Real Rust v1 compression engines, tokenizer, exact/semantic cache in `ZRoute/dataplane/`, and typed UDS gRPC client, `ADR-018` recovery store, unified Go dispatcher, and cache orchestration in `ZRoute/gateway/`. Local only — no VPS, no production data, no live provider or embedding calls. **Phase 4 is NOT opened by this task.**

---

## Engine & Component Milestones

### 1. Rust Dataplane (`ZRoute/dataplane/` — OpenCode Muse Ember `w2:p3F`)
- **`src/compression/lite.rs` (`lite`):** Structural cleanup (redundant whitespace/blank-line collapse, consecutive line dedup) on eligible `messages`/`tool` text; preserves `system`/`developer` prompts, `tools`, `tool_calls`, and `reasoning_signature`.
- **`src/compression/tool_schema.rs` (`tool-schema`):** Strips `x-*`, `examples`, `$comment`, `title`, and truncates long `description` (>120 chars) while preserving `name`, `parameters.type`, `required`, and property schemas.
- **`src/compression/session_dedup.rs` (`session-dedup`):** Cross-turn deduplication of repeated `>= 80`-char, `>= 3`-line blocks into `[dedup:ref sha=<24-hex>]`, preserving protected blocks.
- **`src/compression/headroom.rs` (`headroom`):** Lossless columnar/TOON compaction of homogeneous JSON object arrays (`>= 8` rows) into `[N]{cols}:\n  rows`.
- **`src/compression/rtk.rs` (`rtk`):** Terminal/log noise filter (ANSI escapes, progress bars, `Compiling`/`Downloading` lines, duplicate info lines) while preserving `error`/`FAIL`/panic/stack-trace lines.
- **`src/compression/mod.rs`:** Token-delta & fidelity gate via `src/tokenizer/` (`OUTCOME_APPLIED` only when `tokens_after < tokens_before` and `bytes_after <= bytes_before`); `caveman` and unknown strategies return `OUTCOME_PASSTHROUGH_UNSUPPORTED` (fail-open).
- **`src/tokenizer/mod.rs`:** Exact `tiktoken-rs` (`o200k_base` / `cl100k_base`) + fallback estimator (`estimated = true`).
- **`src/cache/`:** Full-body RFC 8785 JCS `CanonicalHash`, 12,000-scalar `PrepareEmbeddingInput`, and `SemanticIndex` with `RequestKind` gate (`PLAIN_CHAT` only unless `allow_non_chat=true`).

### 2. Go Gateway Integration (`ZRoute/gateway/` — Hermes `w2:p3G` + Executor finalization)
- **`internal/dataplane/dataplanev1/` & `internal/dataplane/client.go`:** Generated protobuf bindings from frozen `contracts/proto/dataplane.proto` + typed UDS gRPC methods (`Handshake`, `CanonicalHash`, `PrepareEmbeddingInput`, `SemanticSearch`, `SemanticUpsert`, `SemanticInvalidate`, `CountTokens`, `Compress`) with `50ms`/`100ms`/`250ms` deadlines, circuit breaker, and fail-open degrade (`ADR-016`).
- **`internal/recovery/store.go` (`ADR-018`):** Content-addressed recovery store with length-prefixed `(tenant, session)` isolation, `StateStore` (`Valkey-State` `noeviction`) + `ArtifactStore` interfaces, and `Ready(ctx)` gate. Lossy engines (`rtk`, `session-dedup`) pass through when recovery is not ready.
- **`internal/compression/dispatcher.go` (`ADR-004`, `ADR-013`, `ADR-014`, `ADR-016`):** Unified Go dispatcher enforcing single-compression per block, Adaptive Safe protection (never mutates `system`, `tools`, `tool_calls`, `reasoning_signature`, `cache_control`/`frozen`), neural OFF (`ADR-015`), and Caveman passthrough.
- **`internal/cache/`:** Orchestrates `Valkey-Cache` (`allkeys-lfu`), stubbable `EmbeddingGenerator`, and Rust exact/semantic cache RPCs (`PLAIN_CHAT` only).
- **`internal/executor/executor.go` & `cmd/zroute/main.go`:** Wired `compression.Dispatcher` + `dataplane.Client` into `Executor` (preserving `obs.Request` immutable snapshot, recording `CompressionOutcome` & `CacheStatus`, and probing `dp.Handshake` in `/api/health`).
- **`internal/executor/e2e_dataplane_test.go` (`TestE2EDataplaneWiring`):** Verified full HTTP `POST /v1/chat/completions` -> Go `Executor` -> `compression.Dispatcher` -> live Rust UDS `zroute-dataplane` (`0600`) -> `httptest` mock upstream (`headroom_applied_end_to_end`, `rtk_without_recovery_skipped_policy` `ADR-018`, `rtk_with_recovery_applied`, `fail_open_when_dataplane_down` `ADR-016`).
- **`cmd/zroute-bench/main.go`:** Live UDS benchmark CLI measuring `tokens_before`, `tokens_after`, `token_delta`, `latency_ms`, and `outcome`.

---

## Verification & Benchmark Results

- **Rust (`ZRoute/dataplane/`):**
  - `RUSTFLAGS="-C target-cpu=x86-64-v2" cargo build --release` -> exit `0`
  - `cargo test` -> exit `0` (**111** unit tests + **1** UDS integration test = **112 passed, 0 failed**)
  - `cargo clippy --all-targets -- -D warnings` -> exit `0` (0 warnings)
- **Go (`ZRoute/gateway/`):**
  - `CGO_ENABLED=0 GOAMD64=v2 GOOS=linux GOARCH=amd64 go build ./...` -> exit `0`
  - `go vet ./...` -> exit `0`
  - `go test ./...` -> exit `0` (**18/18** packages passing)
- **Harness (`./ZRoute/harness/run.sh`):** exit `0`:
  - `9/9` golden fixtures PASS (`canonical_hash_stream_diff` = `MISS`, `snapshot_cache_mutation` = `HIT`, `adaptive_safe_protection` = PASS).
  - **Live Rust UDS + Go Dispatcher Benchmark (`adaptive_safe_protection.json`, real Rust tokenizer, UDS mode `0600`):**

| Engine | Tokens Before | Tokens After | Token Delta | Latency (ms) | Outcome |
|---|---:|---:|---:|---:|---|
| `off` | 536 | 536 | 0 | 3.230 | `SKIPPED_POLICY` |
| `lite` | 536 | 536 | 0 | 3.462 | `SKIPPED_POLICY` |
| `tool-schema` | 536 | 536 | 0 | 1.311 | `SKIPPED_POLICY` |
| `session-dedup` | 536 | 536 | 0 | 4.053 | `SKIPPED_POLICY` |
| `headroom` | 536 | 335 | -201 | 3.994 | `APPLIED` |
| `rtk` | 536 | 369 | -167 | 4.615 | `APPLIED` |
| `caveman` | 536 | 536 | 0 | 1.427 | `PASSTHROUGH_UNSUPPORTED` |

- **Frozen `contracts/proto/dataplane.proto` SHA-256:** `b5f10c54928fc08b2cf04ae623b88502ed0e54769082ac4028c6d3e99da35110` (unchanged).

---

## Conscious Deviations & Contract Gaps
- **Conscious Deviations:** None beyond Phase 2 (`identity.npmAutoRefresh: false`; `ZROUTE_ALLOW_LOCAL_UPSTREAM=true` opt-in for local harness only, default `false`).
- **Contract Gaps:** None — `dataplane.proto` v1.0 covered all Phase 3 RPCs without modification.

---

## Explicitly Deferred (NOT Implemented in Phase 3)
- **Caveman `trim2` Integration:** Remains passthrough (`PASSTHROUGH_UNSUPPORTED`); separate evaluation task in Go dispatcher.
- **Full MCP Server (44 KEEP tools) & Garage S3 Archive Worker:** Deferred to **Phase 4** (Phase 4 is NOT opened).
- **Neural Compression (`LLMLingua-2` / `Paritok-4B`):** Remains **OFF** (`ADR-015`).
