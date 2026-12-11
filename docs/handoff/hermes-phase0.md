# Hermes Phase 0 Handoff — `dataplane.proto` & `001_baseline.sql`

## Rules & Constraints
- **Budget Mode:** Do this yourself; spawn **at most 1 subagent** if truly needed.
- **Use your installed skills & MCP** (including Hermes MCP `share/mcp`) and **LeanCTX** (`ctx_read`, `ctx_search`, `ctx_compose`, `ctx_shell`).
- **Ponytail:** Follow `OmniRoute/skills/ponytail/` conventions.
- **File Ownership (STRICT):** Edit **ONLY**:
  1. `ZRoute/contracts/proto/dataplane.proto`
  2. `ZRoute/contracts/proto/README.md`
  3. `ZRoute/db/migrations/001_baseline.sql`
  Do NOT touch `ZRoute/dataplane/`, `ZRoute/contracts/registry/`, or `ZRoute/docs/`.
- **Reference Docs:** Read `ZRoute/docs/audit/compression-config.md`, `ZRoute/docs/audit/db-schema.md`, and `ZRoute/ZROUTE_PROJECT.md`.

---

## Deliverable 1: `ZRoute/contracts/proto/dataplane.proto`

Locked decisions:
- `syntax = "proto3";`
- `package zroute.dataplane.v1;`
- `option go_package = "zroute/gateway/internal/dataplane/dataplanev1;dataplanev1";` *(Go module path is locked as `zroute/gateway`)*
- **Valkey / HTTP Split (LOCKED):** The Rust dataplane has **NO Redis/Valkey client and NO HTTP client**. Go owns all Valkey I/O and all external embedding HTTP calls. Rust is pure CPU compute + an in-memory semantic index (index loss on restart -> cache misses, acceptable).
- **One service:** `service Dataplane`, **unary RPCs only**. Bodies are `bytes` holding raw immutable snapshot JSON.
- **Every request** carries `RequestMeta meta = 1;` (`message RequestMeta { string request_id = 1; }`).
- **Health:** Use standard `grpc.health.v1` — do NOT add a custom Health RPC.

Required RPCs:
1. `Handshake(HandshakeRequest) returns (HandshakeResponse)`
   - Returns `contract_major` (uint32), `contract_minor` (uint32), `dataplane_version` (string), `repeated Capability capabilities`.
   - `enum Capability { CAPABILITY_UNSPECIFIED = 0; CAPABILITY_EXACT_HASH = 1; CAPABILITY_SEMANTIC_INDEX = 2; CAPABILITY_TOKENIZER = 3; CAPABILITY_COMPRESSION = 4; }`
   - If `contract_major` does not match, Go disables the dataplane.
2. `CanonicalHash(CanonicalHashRequest) returns (CanonicalHashResponse)`
   - Request: `meta`, `bytes body`, `string provider`, `string model`, `string namespace`, `map<string, string> hash_params`.
   - Response: `string hash` (hex SHA-256), `uint64 canonical_len`.
   - Different `provider` or `model` MUST yield a different hash.
3. `PrepareEmbeddingInput(PrepareEmbeddingInputRequest) returns (PrepareEmbeddingInputResponse)`
   - Request: `meta`, `repeated string texts`.
   - Response: `string clipped_text` (clipped at **12,000 chars**, NOT bytes), `bool truncated`.
4. `SemanticSearch(SemanticSearchRequest) returns (SemanticSearchResponse)`
   - Request: `meta`, `string namespace` (must encode provider+model), `repeated float vector`, `float threshold`, `uint32 top_k`, `RequestKind request_kind`, `bool allow_non_chat`.
   - `enum RequestKind { REQUEST_KIND_UNSPECIFIED = 0; REQUEST_KIND_PLAIN_CHAT = 1; REQUEST_KIND_TOOL_CALLING = 2; REQUEST_KIND_AGENT_EXECUTION = 3; REQUEST_KIND_MCP_TOOL_EXECUTION = 4; REQUEST_KIND_CODING_ASSISTANT = 5; }`
   - Policy: Rust **refuses** semantic ops for any `RequestKind` other than `PLAIN_CHAT` unless `allow_non_chat = true` is explicitly set (default OFF; defense in depth alongside Go).
5. `SemanticUpsert(SemanticUpsertRequest) returns (SemanticUpsertResponse)`
   - Request: `meta`, `string namespace`, `string entry_id`, `repeated float vector`, `uint32 ttl_seconds`, `RequestKind request_kind`, `bool allow_non_chat`.
6. `SemanticInvalidate(SemanticInvalidateRequest) returns (SemanticInvalidateResponse)`
   - Request: `meta`, `string namespace`.
7. `CountTokens(CountTokensRequest) returns (CountTokensResponse)`
   - Request: `meta`, `string model`, `string tokenizer_hint`, `repeated string texts`.
   - Response: `repeated uint32 counts`, `uint32 total_tokens`, `bool estimated`.
8. `Compress(CompressRequest) returns (CompressResponse)`
   - Request: `meta`, `CompressionStrategy strategy`, `string preset`, `CompressionMode mode`, `bytes body`, `CompressionBudget budget`.
   - Strategy enum values from `docs/audit/compression-config.md` v1 subset: `COMPRESSION_STRATEGY_UNSPECIFIED = 0`, `COMPRESSION_STRATEGY_PASSTHROUGH = 1`, `COMPRESSION_STRATEGY_LITE = 2`, `COMPRESSION_STRATEGY_TOOL_SCHEMA = 3`, `COMPRESSION_STRATEGY_SESSION_DEDUP = 4`, `COMPRESSION_STRATEGY_HEADROOM = 5`, `COMPRESSION_STRATEGY_RTK = 6`, `COMPRESSION_STRATEGY_CAVEMAN = 7`.
   - Response: `bytes body`, `Outcome outcome`, `CompressionStats stats` (`bytes_before`, `bytes_after`, `tokens_before`, `tokens_after`), `string detail`.
   - `enum Outcome { OUTCOME_UNSPECIFIED = 0; OUTCOME_APPLIED = 1; OUTCOME_PASSTHROUGH_UNSUPPORTED = 2; OUTCOME_PASSTHROUGH_ERROR = 3; OUTCOME_SKIPPED_POLICY = 4; }`
   - Unknown/unimplemented strategy returns original `body` bytes with `OUTCOME_PASSTHROUGH_UNSUPPORTED` (fail-open).

---

## Deliverable 2: `ZRoute/contracts/proto/README.md`

Document:
- Versioning & evolution rules: additive changes only within `v1`, never reuse field numbers, always use `reserved` for removed fields/numbers.
- Go graceful-degradation rules:
  - Per-call deadlines: `CanonicalHash` / `CountTokens` = `50ms`, `Semantic*` / `PrepareEmbeddingInput` = `100ms`, `Compress` = `250ms`.
  - Circuit breaker after `N` consecutive failures.
  - Any error/timeout/unavailable = no cache / no compression; the gateway request still succeeds normally.
- Transport: Unix Domain Socket (UDS), default `$XDG_RUNTIME_DIR/zroute/dataplane.sock` (prod `/run/zroute/dataplane.sock`), file mode `0600`.

---

## Deliverable 3: `ZRoute/db/migrations/001_baseline.sql`

Requirements:
- **Goose format:** `-- +goose Up` and `-- +goose Down`. Wrap functions/DO blocks in `-- +goose StatementBegin` / `-- +goose StatementEnd`.
- **PostgreSQL 16+**, compatible with **Neon / Supabase** (avoid extensions beyond `pgcrypto`, and preferably **no extensions at all** — use `gen_random_uuid()` built-in to PG 13+).
- Tables required:
  1. `api_keys`: `id` (`uuid PRIMARY KEY DEFAULT gen_random_uuid()`), `name`, `key_prefix`, `key_hash` (`bytea UNIQUE NOT NULL` — SHA-256, never plaintext), `status` (enum or CHECK `'active'|'deactivated'|'banned'`), `status_reason`, `status_changed_at`, `allowed_models` (`text[] NOT NULL DEFAULT '{}'`, holds provider models and combo names; empty = all), `expires_at`, `revision` (`bigint NOT NULL DEFAULT 1` for Valkey invalidation), `created_at`, `updated_at`, `last_used_at`.
  2. `provider_connections`: `id` (`uuid PRIMARY KEY DEFAULT gen_random_uuid()`), `provider_id` (`text NOT NULL`, references registry id), `name`, `auth_type` (`'api_key'|'oauth'`), `credentials_enc` (`bytea` — app-level AES-GCM, key from env), `oauth_expires_at`, `base_url_override`, `status`, `priority`, `metadata` (`jsonb NOT NULL DEFAULT '{}'::jsonb`), `created_at`, `updated_at`.
  3. `combos`: `id`, `name`, `steps` (`jsonb NOT NULL DEFAULT '[]'::jsonb`), `strategy`, `auto_combo` (`boolean NOT NULL DEFAULT false`), `enabled` (`boolean NOT NULL DEFAULT true`), `created_at`, `updated_at`.
  4. `provider_quotas`: `id`, `connection_id` (`uuid NOT NULL REFERENCES provider_connections(id) ON DELETE CASCADE`), `window` (enum/CHECK `'5h'|'daily'|'weekly'|'monthly'`), `limit_requests`, `limit_tokens`, `used_requests`, `used_tokens`, `reset_at`, `updated_at`.
  5. `call_logs`: **`PARTITION BY RANGE (created_at)`** monthly, **`PRIMARY KEY (id, created_at)`**. Columns: `id` (`uuid NOT NULL DEFAULT gen_random_uuid()`), `created_at` (`timestamptz NOT NULL DEFAULT now()`), `request_id`, `api_key_id`, `model_requested`, `model_resolved`, `provider_id`, `connection_id`, `combo_id`, `status_code`, `latency_ms`, `ttft_ms`, `tokens_in`, `tokens_out`, `tokens_cached`, `cache_status` (enum/CHECK `'hit_exact'|'hit_semantic'|'miss'|'bypass'`), `compression_outcome`, `compression_bytes_saved`, `error_code`, `request_body` (`jsonb`), `response_body` (`jsonb`) (already redacted).
     - Add function `zroute_ensure_call_logs_partition(month date)` (creating `call_logs_YYYY_MM` partition `FOR VALUES FROM (...) TO (...)`).
     - Add a `DO $$ ... END $$;` block calling `zroute_ensure_call_logs_partition` for the current month and next month from `now()`.
     - **NO `DEFAULT` partition.**
  6. `analytics_usage`: `day` (`date NOT NULL`), `api_key_id` (`uuid NOT NULL`), `provider_id` (`text NOT NULL`), `model` (`text NOT NULL`), `combo_id` (`text NOT NULL DEFAULT ''`), `requests` (`bigint NOT NULL DEFAULT 0`), `tokens_in` (`bigint NOT NULL DEFAULT 0`), `tokens_out` (`bigint NOT NULL DEFAULT 0`), `tokens_cached` (`bigint NOT NULL DEFAULT 0`), `cost_micros` (`bigint NOT NULL DEFAULT 0`), composite `PRIMARY KEY (day, api_key_id, provider_id, model, combo_id)` for upsert — permanent.
  7. `archive_manifests`: `id`, `partition_name` (`text UNIQUE NOT NULL`), `period_month` (`date NOT NULL`), `object_key` (`text NOT NULL`), `sha256` (`text NOT NULL`), `record_count` (`bigint NOT NULL`), `bytes` (`bigint NOT NULL`), `status` (enum/CHECK `'exported'|'verified'|'dropped'|'failed'`), `created_at`, `updated_at`.
  8. `settings`: `key` (`text PRIMARY KEY`), `value` (`jsonb NOT NULL`), `updated_at` (`timestamptz NOT NULL DEFAULT now()`).
- **Omit** tables for gamification, i18n, MCP audit, or topology (topology is in memory).
- **`-- +goose Down`:** Drops all tables, functions, and enum types in reverse dependency order.

When finished, reply `DONE` with the exact list of files created/edited.
