# OpenCode Muse Ember Phase 3 Handoff — `ZRoute/dataplane/` Real Rust Engines

## Rules & Guardrails
- **Ownership (STRICT):** Edit **ONLY** under `/home/zuxler/Guest Folder/_OMNIROUTE REWRITE/ZRoute/dataplane/`.
- **Extend Existing Skeleton:** Build on the existing Phase 0 skeleton (`49` unit + `1` UDS integration tests). Do NOT rewrite from scratch.
- **Rust ONLY:** Never create `.go` files. Never edit `contracts/` or copy `dataplane.proto`.
- **Subagents:** Spawn as many native OpenCode subagents (**Muse Ember 1.1 Max**) as useful, one per engine module (`src/compression/{lite,tool_schema,session_dedup,headroom,rtk}.rs`), while the lead integrates `src/compression/mod.rs` and `src/grpc/mod.rs`.
- **Dependency Allowlist (STRICT):** Keep Phase 0 allowlist (`tokio`, `tonic`, `tonic-prost`, `prost`, `serde`, `serde_json`, `rayon`, `tiktoken-rs`, `thiserror`, `tracing`, `tokio-stream`, `tonic-health`, `sha2`, `tracing-subscriber`; dev-deps `tower`, `hyper-util`). **NO** `axum`, `actix`, `redis`, `reqwest`, `TcpListener`, or outbound HTTP/Valkey clients.
- **Language:** All code comments, docstrings, and docs in **English**.

---

## Requirements

### 1. Real Rust v1 Compression Engines (`src/compression/`)
Implement the 5 real v1 engines behind `CompressionEngine` trait:
1. **`lite`** (`COMPRESSION_STRATEGY_LITE`):
   - Structural cleanup on eligible `messages` / `tool` text content: collapse redundant whitespace/blank lines, deduplicate consecutive identical lines.
   - **Invariant:** NEVER mutate `system` / `developer` prompts, `tools` / `functions` definitions, `tool_calls` / tool `arguments`, or `reasoning_signature` / `thinking` blocks.
2. **`tool-schema`** (`COMPRESSION_STRATEGY_TOOL_SCHEMA`):
   - Compact `tools` / `functions` definitions by stripping non-semantic annotations (`x-*` vendor extensions, `examples`, `$comment`, `title`) and truncating verbose `description` fields (> 120 chars), while preserving `name`, `parameters.type`, `required`, and property keys/types verbatim.
3. **`session-dedup`** (`COMPRESSION_STRATEGY_SESSION_DEDUP`):
   - Cross-turn deduplication of repeated contiguous text blocks (`>= 80` chars, `>= 3` lines) across `messages` into `[dedup:ref sha=<24-hex>]`, keeping the first occurrence verbatim and preserving `system`, `tool_calls`, `arguments`, and `reasoning_signature` blocks.
4. **`headroom`** (`COMPRESSION_STRATEGY_HEADROOM`):
   - Lossless columnar/TOON compaction of homogeneous JSON object arrays (`>= 8` rows) inside `tool` or `user` content into `[N]{col1,col2,...}:\n  val1,val2,...`. Never alter `tools` schemas or `tool_calls` arguments.
5. **`rtk`** (`COMPRESSION_STRATEGY_RTK`):
   - Terminal/shell output & log noise filter on `tool` / log content: strip ANSI escape codes, progress bars, repetitive `Compiling ...` / `Downloading ...` build lines, and duplicate log lines, while preserving error/`FAIL`/`panic`/stack-trace lines.

### 2. Token & Fidelity Gate + Passthrough Policy
- Measure `tokens_before` and `tokens_after` using `src/tokenizer/` (exact `tiktoken-rs` or fallback estimator).
- Return `OUTCOME_APPLIED` **ONLY** when `tokens_after < tokens_before` AND `bytes_after <= bytes_before` AND all protected invariants (system prompt, tool definitions/arguments, reasoning signatures) pass.
- If tokens do not decrease or nothing eligible changed, return **original bytes unchanged** with `OUTCOME_SKIPPED_POLICY` (zero false savings).
- `COMPRESSION_STRATEGY_CAVEMAN` and any unknown/unsupported strategy MUST return **original bytes unchanged** with `OUTCOME_PASSTHROUGH_UNSUPPORTED` (fail-open).
- Internal errors MUST return **original bytes unchanged** with `OUTCOME_PASSTHROUGH_ERROR`.

### 3. Tokenizer, Exact Cache & Semantic Cache
- Complete `src/tokenizer/`: exact `tiktoken-rs` (`o200k_base` / `cl100k_base` for OpenAI models) + fallback estimator (`estimated = true`).
- Keep `CanonicalHash` (full-body RFC 8785 JCS), `PrepareEmbeddingInput` (12,000 Unicode scalar clip), and `SemanticIndex` (`RequestKind` refusal for non-`PLAIN_CHAT` unless `allow_non_chat=true`) intact and covered by tests.

---

## Acceptance Criteria
From `/home/zuxler/Guest Folder/_OMNIROUTE REWRITE/ZRoute/dataplane`:
```sh
RUSTFLAGS="-C target-cpu=x86-64-v2" cargo build --release
cargo test
cargo clippy --all-targets -- -D warnings
```
All three MUST exit `0` with 0 warnings. Reply `DONE` with the file list and test summary.
