# OpenCode Muse Ember Phase 0 Handoff — `ZRoute/dataplane/` Rust Skeleton

## Rules & Ownership
- **Ownership (STRICT):** Edit **ONLY** inside `/home/zuxler/Guest Folder/_OMNIROUTE REWRITE/ZRoute/dataplane/`.
- **Rust ONLY:** Do NOT write any Go code.
- **NEVER edit `contracts/`:** Do NOT copy `dataplane.proto` into `dataplane/`. `build.rs` must compile `../contracts/proto/dataplane.proto` in place. If the proto seems to need a change, STOP and report to the orchestrator.
- **Subagents:** Spawn as many native OpenCode subagents (**Muse Ember 1.1 Max**) as useful, one per module with separate files (`grpc`, `cache`, `tokenizer`, `compression`, `tests`), while the lead integrates `Cargo.toml`, `build.rs`, `src/lib.rs`, and `src/main.rs`.
- **LeanCTX & Ponytail:** Always use LeanCTX (`ctx_read`, `ctx_search`, `ctx_compose`, `ctx_shell`) and follow `OmniRoute/skills/ponytail/SKILL.md` conventions.
- **Normative Contract:** Read `ZRoute/contracts/proto/dataplane.proto` and `ZRoute/contracts/proto/README.md` before coding. `README.md` is normative.

---

## Crate & Dependencies (`ZRoute/dataplane/Cargo.toml`)
- Crate name: `zroute-dataplane`
- Edition: `edition = "2024"`
- **Strict Dependency Allowlist (add ONLY crates actually used by this skeleton):**
  - Core: `tokio` (features as needed: `rt-multi-thread`, `macros`, `net`, `signal`, `sync`), `tonic`, `prost`, `serde`, `serde_json`, `rayon`, `tiktoken-rs`, `thiserror`, `tracing`
  - Pre-approved minimal extras: `tokio-stream` (for `UnixListenerStream`), `tonic-health`, `sha2`, `tracing-subscriber`, and `tonic-prost` (if required by the `tonic` version)
  - Build-deps: `tonic-build` / `tonic-prost-build` / `prost-build`
  - **Dev-dependencies ONLY** (for UDS integration test): `tower` (`util`), `hyper-util` (`tokio`)
  - **Deferred to Phase 3 (do NOT add now):** `tokenizers`, `zstd`
  - **FORBIDDEN:** `axum`, `actix`, `redis`, `reqwest`, `hyper` directly, `anyhow`, `TcpListener`, or any external JCS/canonical-json crate. Anything outside the allowlist requires orchestrator approval.

---

## Functional & Contract Requirements
1. **`build.rs`**: Compiles `../contracts/proto/dataplane.proto` in place.
2. **`src/main.rs` & UDS Server (`src/grpc/`)**:
   - Socket path from `ZROUTE_DATAPLANE_SOCKET` (default `$XDG_RUNTIME_DIR/zroute/dataplane.sock`; reject missing `XDG_RUNTIME_DIR` when env var unset rather than falling back to `/tmp`).
   - Create parent dir (`0700`), remove stale socket if present, bind UDS, `chmod 0600` on the socket. **No TCP listener anywhere.**
   - Serve `zroute.dataplane.v1.Dataplane` + standard `grpc.health.v1`.
   - Graceful shutdown on SIGTERM / Ctrl-C that unlinks the socket file.
   - Bounded `rayon` thread pool (`min(4, available_parallelism)`), bridged to async via `tokio::sync::oneshot`.
3. **`Handshake`**:
   - Report `contract_major = 1`, `contract_minor = 0`, `dataplane_version = env!("CARGO_PKG_VERSION")`, and all 4 `Capability` values (`EXACT_HASH`, `SEMANTIC_INDEX`, `TOKENIZER`, `COMPRESSION`).
4. **`CanonicalHash` (`src/cache/`) — RFC 8785 (JCS) in-house (no extra crate)**:
   - Parse `body` rejecting invalid UTF-8, invalid JSON, **duplicate object keys** (use a custom `serde` Visitor — `serde_json` silently keeps the last key!), and non-finite numbers (`NaN`/`Infinity`) -> return `Status::invalid_argument`.
   - Sort object/map keys by **UTF-16 code units** (NOT Rust's default UTF-8 byte order).
   - Format numbers per ECMAScript / RFC 8785: shortest round-trip digits, exponent form (e.g. `1e+21`, `1e-7`), `-0` -> `0`, reject non-finite.
   - Hash the UTF-8 RFC 8785 canonical JSON of:
     `{"schema":1,"namespace":"<namespace>","provider":"<provider>","model":"<model>","hash_params":{...},"body":<parsed>}`
     -> lowercase hex SHA-256 (`hash`), `canonical_len` = byte length of that canonical JSON.
   - Different `provider` or `model` must produce a different hash.
   - Unit tests MUST cover RFC 8785 Appendix examples (number formatting + UTF-16 key sorting), duplicate-key rejection, and different provider/model -> different hash.
5. **`PrepareEmbeddingInput` (`src/cache/`)**:
   - Join `texts` with `'\n'` (no trailing LF), clip to at most **12,000 Unicode scalar values** (`chars().take(12_000)`), set `truncated = true` only when joined length > 12,000 scalar values.
6. **Semantic Index (`src/cache/`)**:
   - In-memory brute-force cosine similarity behind a trait (`SemanticIndex`).
   - Enforce `RequestKind`: refuse `SemanticSearch` and `SemanticUpsert` with `Status::failed_precondition` for any `RequestKind` other than `REQUEST_KIND_PLAIN_CHAT` (including `UNSPECIFIED`) unless `allow_non_chat == true`.
   - Validate non-empty finite nonzero-norm vectors with consistent dimension per namespace (`INVALID_ARGUMENT`), finite threshold in `[-1, 1]`, `top_k > 0`, non-empty `entry_id`, `ttl_seconds > 0`, non-empty `namespace`.
   - Return matches `score >= threshold` sorted by `score` descending, `entry_id` ascending on ties; TTL tracked via monotonic `std::time::Instant`.
   - `SemanticInvalidate` removes exact non-empty `namespace` and returns `removed` count.
7. **`CountTokens` (`src/tokenizer/`)**:
   - Use `tiktoken-rs` for OpenAI models; fallback to `char_count / 4` (ceiling or floor consistent) with `estimated = true` otherwise.
   - Reject `uint32` overflow with `Status::out_of_range`. Empty input -> empty `counts` + `total_tokens = 0`.
8. **`Compress` (`src/compression/`)**:
   - Engine trait + registry.
   - `mode == OFF` or `strategy == PASSTHROUGH` -> `OUTCOME_SKIPPED_POLICY` with original bytes unchanged.
   - All real strategies (`LITE`, `TOOL_SCHEMA`, `SESSION_DEDUP`, `HEADROOM`, `RTK`, `CAVEMAN`) and unknown strategies -> `OUTCOME_PASSTHROUGH_UNSUPPORTED` with original bytes unchanged (fail-open).
   - Validate `budget.target_ratio` (`0` or finite in `(0, 1]`, else `INVALID_ARGUMENT`).

---

## Acceptance Criteria
From `ZRoute/dataplane`:
1. `cargo build` (exits 0)
2. `cargo test` (exits 0; includes RFC 8785 tests, RequestKind refusal tests, and a **UDS integration test** calling `Handshake` and `Compress` -> passthrough)
3. `cargo clippy --all-targets -- -D warnings` (exits 0)

When finished, reply in the pane with:
- `DONE`
- Exact file list created/edited
- Dependency list from `Cargo.toml`
- Output of `cargo build`, `cargo test`, and `cargo clippy --all-targets -- -D warnings`.
