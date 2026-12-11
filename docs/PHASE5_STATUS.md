# ZRoute Phase 5 Status — Advanced Translator Parity & Caveman `trim2` Evaluation

Status: **COMPLETE (Local Verification Passed — Phase 6 NOT Opened)**
Date: `2026-12-11`
Scope: Local-only (zero VPS access, zero production data, zero live provider calls).
Execution model: Failover Go worker `w2:p3Y` (`AGY Hydrogen 4 Medium`) with independent Orchestrator diff review and full verification.

---

## 1. Track A — Bidirectional Translator Parity (`gateway/internal/translator` & `gateway/internal/executor`)

Derived directly from local `OmniRoute` HEAD `32024af0` TypeScript reference ([translator-parity-spec.md](audit/translator-parity-spec.md)).

### Parity Matrix (11 Sanitized Fixtures + End-to-End Executor Tests)

| Format Pair / Edge Case | Fixture | OmniRoute Reference (`file:line`) | Status |
| :--- | :--- | :--- | :--- |
| OpenAI -> Anthropic (non-stream) | `parity_openai_to_anthropic_nonstream.json` | `openai-to-claude.ts:299-306,436-481,654-716,813-830`; `responseTranslator.ts:653-791` | **PASS** |
| OpenAI -> Anthropic (SSE stream) | `parity_openai_to_anthropic_stream.json` | `claude-to-openai.ts:74-518` | **PASS** |
| Anthropic -> OpenAI (non-stream) | `parity_anthropic_to_openai_nonstream.json` | `claude-to-openai.ts:27-30,225-260,304-316,614-855`; `responseTranslator.ts:889-1046` | **PASS** |
| Anthropic -> OpenAI (SSE stream) | `parity_anthropic_to_openai_stream.json` | `response/openai-to-claude.ts:340-379,420-964` | **PASS** |
| CC-compatible (`forceStream` accumulate + CCH + constraints) | `parity_cc_stream_accumulate.json` | `claudeCodeCompatible.ts:316-392`; `claudeCodeConstraints.ts:25-41,185-197`; `sseParser.ts:384-591` | **PASS** |
| OpenAI Responses (`/v1/responses` items, tools, reasoning, SSE lifecycle) | `parity_responses_tools_reasoning.json` | `request/openai-responses.ts:363-746,749-917`; `response/openai-responses.ts:215-1046` | **PASS** |
| Edge: Reasoning replay/continuity & deferred `</think>` close | `parity_edge_reasoning_continuity.json` | `openai-to-claude.ts:767-792,832-919`; `claude-to-openai.ts:242-253,355-361` | **PASS** |
| Edge: Tool-call ID repair, >64-char clamping & orphan/missing `tool_result` | `parity_edge_tool_id_repair_orphan.json` | `schemaCoercion.ts:522-526`; `toolResultAdjacency.ts:13-113`; `claude-to-openai.ts:462-548`; `openai-responses/helpers.ts:41-48` | **PASS** |
| Edge: `cache_control` block limit (max 4), nested hoisting, `defer_loading` skip | `parity_edge_cache_control_limit.json` | `claudeHelper.ts:413,423-444,464-491`; `openai-to-claude.ts:86-103,501-508` | **PASS** |
| Edge: Deferred/inline tools (`tool_addition` hoist, `defer_loading`, zero-arg `{}`) | `parity_edge_deferred_inline_tools.json` | `claudeDeferredTools.ts:25-131`; `openai-to-claude.ts:65,504`; `claude-to-openai.ts:256-264` | **PASS** |
| Edge: Effort-variant formatting (`-high`/`-xhigh`, `fitThinkingToMaxTokens`, forced `tool_choice`) | `parity_edge_effort_variant.json` | `claudeEffortVariant.ts:82-105`; `thinkingConfig.ts:18-119`; `thinkingBudget.ts:48-99`; `claude-to-openai.ts:53-92,414-443` | **PASS** |
| Edge: Mid-stream client disconnect cancels upstream (`OpenAI<->Anthropic`, `CC`, `Responses`) | `executor/translator_parity_test.go` | `TestExecutorTranslatorParityEndToEnd` | **PASS** |

---

## 2. Track B — Caveman `trim2` Evaluation & Integration (`gateway/internal/compression`)

### Dependency & Build Audit (Re-verified in `ZRoute/gateway/`)
- **Pinned module**: `github.com/JuliusBrussee/caveman v1.10.1-0.20261130040057-35c0b3066f03` (commit `35c0b3066f039a5e49f07faec2585270da15e37f`, upstream tag `v5.1.0`).
- **Imports (`go list -f '{{.Imports}}' github.com/JuliusBrussee/caveman/engine/trim2`)**:
  `[bytes embed encoding/binary errors fmt maps math regexp slices sort strconv strings sync unicode unicode/utf8]` — **Go stdlib only, zero CGO**.
- **Target build**: `CGO_ENABLED=0 GOAMD64=v2 GOOS=linux GOARCH=amd64 go build ./...` — **PASS**.
- **Binary size delta (`cmd/zroute`)**:
  - Pre-`trim2`: `57,207,274` bytes (`54.56 MiB`)
  - Post-`trim2`: `61,291,110` bytes (`58.45 MiB`)
  - Delta: **`+4,083,836` bytes (`+3.89 MiB`)**

### Qualification Result & Policy Gates
- **Status**: **Integrated behind `compression.Dispatcher` (ADR-004); PASSES quality gates under explicit opt-in (`Balanced` / `Aggressive` + ready recovery store); remains UNCONDITIONAL PASSTHROUGH (`SKIPPED_POLICY`) under default `Adaptive Safe` profile.**
- **ADR-004**: Sole entrypoint is `gateway/internal/compression/dispatcher.go` (`X-ZRoute-Compression-Profile` header, defaulting to `adaptive_safe`).
- **ADR-014**: `AlreadyCompressed` prevents double compression; Rust-transformed blocks never enter `trim2` and vice versa.
- **ADR-018**: `applyCaveman` verifies `d.Recovery.Ready(ctx)` and persists original text via `d.Recovery.Save(...)` **before** invoking `trim2.Compress`. Missing recovery store -> `SKIPPED_POLICY`.
- **Protected invariants**: System/developer prompts, tool definitions/arguments, `thinking`/`reasoning_signature`, `cache_control`/`frozen` prefixes, code fences (` ``` `), and diff/edit anchors (`@@ `, `<<<<<<<`, `=======`, `>>>>>>>`, `--- `, `+++ `) are never modified.

### Live Rust UDS + Go Dispatcher Benchmark (`./harness/run.sh`, Real Rust Tokenizer)

| Engine / Profile | Tokens (Before -> After) | Token Delta | Latency | Outcome |
| :--- | :--- | :--- | :--- | :--- |
| `off` | `536 -> 536` | `+0` | `1.555 ms` | `SKIPPED_POLICY` |
| `lite` | `536 -> 536` | `+0` | `3.872 ms` | `SKIPPED_POLICY` |
| `tool-schema` | `536 -> 536` | `+0` | `1.257 ms` | `SKIPPED_POLICY` |
| `session-dedup` | `536 -> 536` | `+0` | `3.111 ms` | `SKIPPED_POLICY` |
| `headroom` | `536 -> 335` | `-201` | `3.384 ms` | `APPLIED` |
| `rtk` | `536 -> 369` | `-167` | `3.444 ms` | `APPLIED` |
| `caveman@adaptive_safe` | `536 -> 536` | `+0` | `1.502 ms` | `SKIPPED_POLICY` |
| `caveman@balanced` | `536 -> 536` | `+0` | `1.434 ms` | `SKIPPED_POLICY` (protected/non-prose fixture; compresses verbose prose in `TestCavemanProfileGateAndADR018`) |

---

## 3. Conscious Deviations & Documented TS Quirks Not Mimicked

1. **`cache_control` pruning divergence**: `OmniRoute` has two conflicting pruners (`claudeCodeConstraints.ts:234-276` keeps first 4; `claudeHelper.ts:457-473` keeps last 4). ZRoute standardizes on **keep last 4** (`claudeHelper.ts` order) across all Claude/CC paths.
2. **`preserveCacheControl` ignored in CC helper**: `OmniRoute` `claudeCodeCompatible.ts:872` has `void preserveCacheControl;` and hardcodes `true`. ZRoute honors the flag consistently.
3. **No fabricated `redacted_thinking` placeholders**: Unsigned `thinking` blocks and empty `redacted_thinking` blocks are dropped rather than replaced with synthetic placeholders (`openai-to-claude.ts:784-789,865-870`).
4. **Anthropic `cache_creation_input_tokens` billing exclusion**: Preserved deliberately (`prompt_tokens = input_tokens + cache_read_input_tokens`, excluding `cache_creation_input_tokens`).
5. **Go module pseudo-version for `caveman v5.1.0`**: Because upstream `github.com/JuliusBrussee/caveman` lacks a `/v5` module path suffix in `go.mod`, Go resolves commit `35c0b3066f039a5e49f07faec2585270da15e37f` (tag `v5.1.0`) as `v1.10.1-0.20261130040057-35c0b3066f03`.

---

## 4. Contract Gaps

- **None.** All 6 frozen contract files remain unmodified (`contracts/http/openapi.json` already declared `/v1/responses`).

---

## 5. Independent Verification Evidence

- **Go build/vet/test**:
  `cd gateway && CGO_ENABLED=0 GOAMD64=v2 GOOS=linux GOARCH=amd64 go build ./... && go vet ./... && go test -count=1 -timeout 60s ./...`
  - Exit code: `0`
  - Result: **21/21 testable Go packages PASS** (22 packages total including `internal/dataplane/dataplanev1`).
- **Golden Replay & Live UDS Harness**:
  `./harness/run.sh`
  - Exit code: `0`
  - Result: **9/9 original Phase 0 fixtures PASS**, **11/11 Phase 5 parity fixtures PASS**, live Rust UDS `0600` benchmark PASS.
- **Frozen File Integrity (`sha256sum`)**:
  - `contracts/proto/dataplane.proto`: `b5f10c54928fc08b2cf04ae623b88502ed0e54769082ac4028c6d3e99da35110` (unchanged)
  - `contracts/proto/README.md`: `51715a07399102bbba4438811d33bfcdf223b79aeb5eac01668ded75a1d3e78c` (unchanged)
  - `contracts/mcp/tools.json`: `fa152ce4f3f6967a80cbbc0d4bb699659953482e891ff3a6d330eff78fa5ac9f` (unchanged)
  - `contracts/http/openapi.json`: `39c543ad57f61b1175be85cd94907a500b02cc273c3f116112f41ba9deb04f16` (unchanged)
  - `contracts/registry/provider.schema.json`: `599223e0319e43414ff4d86544463c11ae6b9f6d3d92c8182ffcc3d61bb71933` (unchanged)
  - `db/migrations/001_baseline.sql`: `775889644a0d8877ab214bef5eb159e68ad41610992d2a3712bf7787a82c1eb5` (unchanged)
- **Hardcode Scan**: Zero hardcoded CC version, User-Agent, Stainless, or CCH values in `gateway/internal/` or `gateway/cmd/` (non-test `.go`).
- **Rust `dataplane/`**: Untouched in Phase 5.

---

## 6. Explicitly Deferred (Not Part of Phase 5)

- **VPS cutover / production deployment**: Requires separate sign-off and deployment plan.
- **Neural compression**: Remains **OFF** (ADR-015).
- **Phase 6**: **NOT opened** by this task.
