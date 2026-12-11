# ZRoute Phase 0 Status

> **Phase 2 Gate:** Phase 2 (`ZRoute/gateway/` Go implementation) is **NOT open** until all Phase 0 contracts, audits, and the local golden replay harness are verified green. Phase 0 local verification is now complete and green; await explicit user sign-off before opening Phase 2.

---

## Phase 0 Checklist

- [x] **Step 1 — Static Audit (`OmniRoute/`) & Provider Registry:** Done
  - `docs/audit/mcp-tools.md` — 117 unique static MCP tools (+ 1 env-gated), 7 fork tools isolated in `compressionControls.ts`.
  - `docs/audit/provider-schemas.md` — OpenAI-compatible, Anthropic, and Claude-Code-compatible archetypes + redacted samples + registry fields.
  - `docs/audit/compression-config.md` — Env vars, DB keys, 16 engines, presets, exact/semantic cache, 12,000-char clip, Rust v1 subset.
  - `docs/audit/db-schema.md` — Effective SQLite -> PostgreSQL shape for the 13 core features.
  - `docs/audit/caveman-trim2.md` — `JuliusBrussee/caveman` `v5.1.0` (`35c0b3066f039a5e49f07faec2585270da15e37f`, `Apache-2.0`), `engine/trim2` stdlib-only imports, `3.57 MB` embedded `model.bin`, zero CGO, `x86-64-v2` build/test verified.
  - `contracts/registry/provider.schema.json` + `contracts/registry/providers/{openai,anthropic,claude-code-compatible}.json`.
- [x] **Step 2 — Folder Skeleton & `.gitignore`:** Done
  - `ZRoute/{gateway,dataplane,contracts,db,deploy,docs,harness}/` + `.gitignore` (ignores `/harness/fixtures/raw/` and `*.raw.json`).
- [x] **Step 3 — gRPC & PostgreSQL Baseline Contracts:** Done (Hermes `w2:p3G`, frozen)
  - `contracts/proto/dataplane.proto` & `contracts/proto/README.md`
  - `db/migrations/001_baseline.sql`
- [x] **Step 4 — Rust Dataplane Skeleton (`ZRoute/dataplane/`):** Done (OpenCode Muse Ember `w2:p3F`, frozen)
  - `dataplane/Cargo.toml` (`edition = "2024"`), `dataplane/build.rs` (in-place proto compile), `dataplane/src/{lib.rs,main.rs,grpc/mod.rs,cache/{mod.rs,canonical.rs,embedding.rs,semantic.rs},tokenizer/mod.rs,compression/mod.rs}`, `dataplane/tests/uds_integration.rs`.
- [x] **Step 5 — MCP & HTTP Contracts (`contracts/mcp/`, `contracts/http/`):** Done (Hermes `w2:p3G`)
  - `contracts/mcp/tools.json` (44 KEEP tools) & `contracts/mcp/README.md` (44 KEEP / 31 DEFER / 43 DROP).
  - `contracts/http/openapi.json` (OpenAPI 3.1.0, 38 paths) & `contracts/http/README.md` (13 core features, 5 compression profiles, Valkey-Cache vs Valkey-State, recovery prerequisite, fail-open compression vs fail-closed auth, uncontracted endpoints).
- [x] **Step 6 — Local Golden Replay Harness (`ZRoute/harness/`):** Done (AGY Executor)
  - `harness/{README.md,mock_upstream.py,replay.py,run.sh}` + 9 sanitized fixtures under `harness/fixtures/sanitized/`.

---

## Final Decisions (Superseding Prior Open Decisions)

1. **MCP Tool Scope (44 KEEP / 31 DEFER / 43 DROP):**
   - **KEEP (44):** 37 core/gateway/cache/compression/agent-skills tools + 2 promoted CCR tools (`omniroute_ccr_retrieve`, `omniroute_ccr_stats`) + 5 core Obsidian tools (`obsidian_check_status`, `obsidian_search_simple`, `obsidian_read_note`, `obsidian_list_vault`, `obsidian_get_active_file`).
   - **DEFER (31):** Remaining 31 deferred tools documented in `contracts/mcp/README.md` (no placeholders in `tools.json`).
   - **DROP (43):** Remaining 43 dropped tools including env-gated `omniroute_perplexity_research` documented in `contracts/mcp/README.md`.
2. **Caveman Ownership:** Native Go `github.com/JuliusBrussee/caveman/engine/trim2` (`v5.1.0`, `Apache-2.0`) embedded in the Go gateway (`ADR-002`); **no Rust port in v1**. Legacy rule-based OmniRoute Caveman is a distinct engine and must not be equated with `trim2`. Unified dispatcher in Go (`ADR-004`), no double compression (`ADR-014`).
3. **Compression Rust v1 Subset & Profiles:**
   - Rust v1 implements `lite`, `tool-schema`, `session-dedup`, `headroom`, `rtk`; all others return `PASSTHROUGH_UNSUPPORTED` fail-open (`ADR-003`, `ADR-016`).
   - Neural compression is **OFF by default** (`ADR-015`).
   - Default production profile is **Adaptive Safe** (`ADR-008`): system/developer/user prompts, active source code, tool definitions/arguments, and reasoning signatures are OFF/protected; terminal output is Balanced when validated; tabular data uses TOON/reversible; cached prefixes are always preserved (`ADR-013`). `Balanced` (`ADR-009`) and `Aggressive`/`Max` (`ADR-010`) require release-gate qualification.
   - **Recovery prerequisite (`ADR-018`):** Valkey + Garage S3 recovery MUST be available before any lossy compression is enabled.
4. **Cache & State Store Separation (Valkey, PostgreSQL, Garage S3):**
   - **Valkey-Cache (`allkeys-lfu`):** Exact/semantic response cache, memoization, temporary embeddings (`ADR-005`).
   - **Valkey-State (`noeviction`):** Key revocation, quota, rate-limit, session affinity, recovery metadata (`ADR-005`).
   - **PostgreSQL (`ADR-006`):** Authoritative persistent store.
   - **Garage S3 (`ADR-007`):** Recovery artifacts and cold log archives.
   - **Failure semantics:** Auth is **fail-closed** (`ADR-017`); if Valkey-State is down, fall back to PostgreSQL, and deny only if PostgreSQL is also unreachable. Semantic cache is default OFF for tool calling, agent execution, MCP tool execution, and coding assistants.
5. **CanonicalHash:** Retain full-body RFC 8785 JCS + `namespace/provider/model/hash_params` for v1; differing `stream` flag produces a documented `MISS`.
6. **External Benchmarks & P1/P2 Candidates:** Vendor benchmarks (including Dasein Labs) are external references only (`ADR-011`); internal reproducible replay/benchmark is the release gate (`ADR-012`). `Tare`, `llmtrim`, `TOON`, `AST skeletonization`, and `Code Mode` are recorded as P1/P2 audit candidates only (not adopted in Phase 0).

### ADR Reference Index (`ZRoute_Token_Maxxing_Complete_Plan.md` §13)
`ADR-001` (Go Gateway + Rust Dataplane), `ADR-002` (Native Go `trim2`), `ADR-003` (Rust CPU engines), `ADR-004` (Unified Go dispatcher), `ADR-005` (Valkey), `ADR-006` (PostgreSQL), `ADR-007` (Garage S3), `ADR-008` (Adaptive Safe default), `ADR-009` (Balanced post-gate), `ADR-010` (Aggressive/Max opt-in), `ADR-011` (Vendor benchmarks reference-only), `ADR-012` (Internal benchmark release gate), `ADR-013` (Prefix cache preservation), `ADR-014` (No double compression), `ADR-015` (Neural OFF by default), `ADR-016` (Compression fail-open), `ADR-017` (Auth fail-closed), `ADR-018` (Recovery prerequisite before lossy compression).

---

## Verification Log

| Check | Command | Result |
|---|---|---|
| Provider registry schemas | `python3` + `jsonschema` against `contracts/registry/providers/*.json` | **PASS** (3/3 valid) |
| Proto descriptor compile | `protoc --proto_path=ZRoute/contracts/proto --descriptor_set_out=/dev/null ZRoute/contracts/proto/dataplane.proto` | **PASS** (exit 0) |
| Baseline SQL migration | `docker` `postgres:16-alpine` `psql -v ON_ERROR_STOP=1` Up -> Down -> Up + `INSERT INTO call_logs` | **PASS** (exit 0, `INSERT 0 1`) |
| Rust dataplane build/test/lint | `cd ZRoute/dataplane && cargo build && cargo test && cargo clippy --all-targets -- -D warnings` | **PASS** (0 warnings, 49/49 unit + 1/1 UDS integration) |
| `caveman/engine/trim2` audit | `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GOAMD64=v2 go build ./engine/trim2 && go test ./engine/trim2` (in temp clone) | **PASS** (`21.165s`, 0 CGO, stdlib-only) |
| MCP & HTTP contracts | `python3` validation on `contracts/mcp/tools.json` & `contracts/http/openapi.json` | **PASS** (44 MCP tools; OpenAPI 3.1.0, 38 paths) |
| Golden replay harness | `./ZRoute/harness/run.sh` | **PASS** (9/9 golden cases + 8-engine ON/OFF benchmark) |
| Frozen file integrity | `sha256sum contracts/proto/{dataplane.proto,README.md} db/migrations/001_baseline.sql` & `find ZRoute -name '*.go'` | **PASS** (hashes unchanged, 0 `.go` files) |
