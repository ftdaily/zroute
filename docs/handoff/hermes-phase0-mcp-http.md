# Hermes Phase 0 Handoff — `contracts/mcp/` & `contracts/http/`

## Rules & Constraints
- **Budget Mode:** Do this yourself (at most 1 subagent if truly needed). Use your installed skills & MCP (including `share/mcp`) and **LeanCTX** (`ctx_read`, `ctx_search`, `ctx_compose`, `ctx_shell`).
- **Strict Ownership:** Edit **ONLY** under:
  - `ZRoute/contracts/mcp/` (`tools.json`, `README.md`)
  - `ZRoute/contracts/http/` (`openapi.json`, `README.md`)
- **FORBIDDEN:** Do NOT edit `contracts/proto/**`, `db/**`, `dataplane/**`, `docs/**`, or `ZROUTE_PROJECT.md`. Do NOT create any `.go` files (Phase 2 is not open).
- **Language:** ALL files, schemas, comments, and documentation MUST be in **English**.

## Required Reading
1. `/home/zuxler/Downloads/ZRoute_Token_Maxxing_Complete_Plan.md` (§0 Executive decision summary, §7.1–7.2 Dashboard compression profiles & Adaptive Safe, §13 ADR-001 through ADR-018)
2. `/home/zuxler/Guest Folder/_OMNIROUTE REWRITE/ZRoute/ZROUTE_PROJECT.md`
3. `/home/zuxler/Guest Folder/_OMNIROUTE REWRITE/ZRoute/docs/audit/mcp-tools.md`
4. `/home/zuxler/Guest Folder/_OMNIROUTE REWRITE/ZRoute/docs/audit/provider-schemas.md`
5. `/home/zuxler/Guest Folder/_OMNIROUTE REWRITE/ZRoute/docs/audit/compression-config.md`
6. `/home/zuxler/Guest Folder/_OMNIROUTE REWRITE/ZRoute/docs/audit/db-schema.md`
7. `/home/zuxler/Guest Folder/_OMNIROUTE REWRITE/ZRoute/contracts/proto/dataplane.proto` and `README.md`

---

## Task A: `ZRoute/contracts/mcp/`

### 1. `ZRoute/contracts/mcp/tools.json`
Valid JSON defining **exactly 44 KEEP tools** (NO placeholders for DEFER/DROP tools):
- **37 KEEP** tools from `docs/audit/mcp-tools.md`:
  - Core Gateway/Ops/Routing/Quota/Analytics (20): `omniroute_tool_search`, `omniroute_get_health`, `omniroute_list_combos`, `omniroute_get_combo_metrics`, `omniroute_switch_combo`, `omniroute_create_combo`, `omniroute_check_quota`, `omniroute_route_request`, `omniroute_cost_report`, `omniroute_list_models_catalog`, `omniroute_simulate_route`, `omniroute_set_budget_guard`, `omniroute_set_routing_strategy`, `omniroute_set_resilience_profile`, `omniroute_test_combo`, `omniroute_get_provider_metrics`, `omniroute_best_combo_for_task`, `omniroute_explain_route`, `omniroute_pick_fastest_model`, `omniroute_get_session_snapshot`
  - Cache (2): `omniroute_cache_stats`, `omniroute_cache_flush`
  - Compression Core (5): `omniroute_compression_status`, `omniroute_compression_configure`, `omniroute_set_compression_engine`, `omniroute_list_compression_combos`, `omniroute_compression_combo_stats`
  - Fork Compression Controls (7): `omniroute_list_compression_engines`, `omniroute_get_compression_engine`, `omniroute_update_compression_engine`, `omniroute_list_compression_rules`, `omniroute_list_compression_language_packs`, `omniroute_compression_preview`, `omniroute_compression_compare`
  - Agent Skills Catalog Facade (3): `omniroute_agent_skills_list`, `omniroute_agent_skills_get`, `omniroute_agent_skills_coverage`
- **PLUS 2 CCR tools** promoted to KEEP: `omniroute_ccr_retrieve`, `omniroute_ccr_stats`
- **PLUS 5 core Obsidian tools** promoted to KEEP: `obsidian_check_status`, `obsidian_search_simple`, `obsidian_read_note`, `obsidian_list_vault`, `obsidian_get_active_file`
- **Total = 44 tools.**

Each tool object in `tools.json` MUST include:
- `name` (string)
- `category` (string)
- `scopes` (array of required scope strings)
- `requestSchema` (JSON Schema object)
- `responseSchema` (JSON Schema object)
- `errorSemantics` (array/object covering `UNAUTHORIZED`, `FORBIDDEN_SCOPE`, `INVALID_ARGUMENT`, `NOT_FOUND`, `RECOVERY_UNAVAILABLE` where applicable, `FAIL_OPEN_PASSTHROUGH` where applicable)

Key semantic alignment in `tools.json`:
- Compression tools align with **native Go Caveman `trim2`** (distinct from OmniRoute's legacy rule-based Caveman; never equate behaviors) + **Rust v1 subset** (`lite`, `tool-schema`, `session-dedup`, `headroom`, `rtk`; others `PASSTHROUGH_UNSUPPORTED` fail-open).
- Unified Go dispatcher (ADR-004), no double compression on the same block (ADR-014), recovery prerequisite (Valkey + Garage S3) before any lossy compression (ADR-018), neural compression OFF by default (ADR-015).

### 2. `ZRoute/contracts/mcp/README.md`
- Document the final **44 KEEP / 31 DEFER / 43 DROP** split with rationale per group.
- List all **31 DEFER** tools (the 38 audit DEFER minus the 7 promoted above) and all **43 DROP** tools (including env-gated `omniroute_perplexity_research`) in `README.md` only.
- Document MCP authentication, fail-closed scope enforcement, and error semantics.

---

## Task B: `ZRoute/contracts/http/`

### 1. `ZRoute/contracts/http/openapi.json`
Valid OpenAPI 3.1.0 **JSON** document covering:
- **Inference (`/v1/*`):** `/v1/chat/completions`, `/v1/messages`, `/v1/messages/count_tokens`, `/v1/responses`, `/v1/models`, `/v1/embeddings`
- **Control Plane & 13 Core Features (`/api/*`):**
  1. Custom OpenAI / Anthropic Provider (`/api/provider-nodes`, `/api/provider-nodes/{id}`, `/api/provider-nodes/validate`)
  2. CC Compatible Provider (`anthropic-compatible-cc-*` wire-image & header contract)
  3. Combo (`/api/combos`, `/api/combos/{id}`, `/api/combos/auto`, `/api/combos/{id}/test`)
  4. Manage API Key + Restrict Model/Combo (`/api/keys`, `/api/keys/{id}`, `allowedModels`, `403 KEY_POLICY_DENIED`)
  5. Connections (`/api/providers`, `/api/providers/{id}`, `/api/providers/{id}/validate`)
  6. Key Ban / Deactivate (`401`/`403`, instant Valkey-State invalidation, fail-closed)
  7. Complete Logs (`/api/usage/call-logs`, `/api/usage/call-logs/{id}` — Postgres hot window + Garage S3 cold archive via `archive_manifests`, redacted bodies)
  8. Provider Quota (`/api/quota/pools`, `/api/usage/quota`, `/api/providers/quota-windows`)
  9. Realtime Animated Provider Topology (`/api/events/topology` SSE/WS event stream schema)
  10. Analytics Usage (`/api/usage/analytics`, `/api/usage/history`)
  11. Modular Compression System (`/api/settings/compression`, `/api/compression/engines`, `/api/compression/preview`, `/api/compression/compare`, `/api/compression/retrieve`)
  12. Better Caching (`/api/cache/stats`, `/api/cache`, `/api/settings/cache-config`)
  13. Health & MCP transport (`/api/health`, `/api/mcp/stream`, `/api/mcp/sse`, `/api/mcp/status`)

### 2. `ZRoute/contracts/http/README.md`
Must explicitly document:
- **5 Compression Profiles:** `OFF`, `Adaptive Safe` (production v1 default — content-type rules from Complete Plan §7.1–7.2: system/developer/user prompts OFF, active source code OFF/conservative, tool definitions/arguments OFF, reasoning signatures OFF, terminal output Balanced when validated, tabular TOON/reversible, cached/frozen prefix always preserved, neural OFF), `Balanced`, `Aggressive`, `Max`.
- **Recovery Prerequisite (ADR-018):** Valkey + Garage S3 recovery MUST be healthy/available BEFORE any lossy compression engine is enabled.
- **Compression Ownership & Failure Semantics:** Unified Go dispatcher (ADR-004), no double compression (ADR-014), native Go Caveman `trim2` vs Rust v1 subset (`lite`, `tool-schema`, `session-dedup`, `headroom`, `rtk`), optional compression fails open to original payload (ADR-016).
- **Valkey-Cache vs Valkey-State + Fallbacks:**
  - `Valkey-Cache` (`allkeys-lfu`): exact/semantic response cache, memoization, temporary embeddings.
  - `Valkey-State` (`noeviction`): key revocation, quota, rate-limit, session affinity, recovery metadata.
  - `PostgreSQL`: authoritative persistent store.
  - `Garage S3`: recovery artifacts + cold log archives.
  - **Fail-closed auth (ADR-017):** if `Valkey-State` is down, fall back to `PostgreSQL`; deny (`503`/`401`) only if `PostgreSQL` is also unreachable.
  - **Semantic cache policy:** default OFF for tool calling, agent execution, MCP tool execution, and coding assistants.
  - **CanonicalHash:** full-body RFC 8785 JCS + `namespace/provider/model/hash_params`; a different `stream` flag results in a documented `MISS`.
- **Intentionally Uncontracted Endpoints:** explicitly list dropped OmniRoute endpoints not contracted in ZRoute (gamification, radar, chaos, evals, playground, tunnels, vncSession, web-scraping/cookie/oneproxy, notion, telegram, local-corpus, a2a, acp, i18n/docs/landing, TS plugins, github-skills).

When finished, reply `DONE` with the exact list of files created/edited.
