# MCP contract v1.0

`tools.json` is the target catalog, not a claim that handlers exist. It contains
exactly **44 KEEP** tools. Each request/response schema is standalone JSON Schema
2020-12. `requestSchema` validates `tools/call` arguments; `responseSchema`
validates successful `structuredContent`, not the JSON-RPC wrapper. Reject
unknown argument fields. Validate cross-field semantics before any side effect.

## Inventory and scope decisions

Final split: **44 KEEP / 31 DEFER / 43 DROP = 118** audited static names.
The original 117-name static union excluded env-gated
`omniroute_perplexity_research`; this inventory includes it as DROP. Duplicate
registrations are counted once. No DEFER/DROP name is a runtime placeholder.

| KEEP group | Count | Rationale |
| --- | ---: | --- |
| Gateway, ops, routing, quota, analytics | 20 | Core capability router and observability |
| Cache | 2 | Tenant-scoped response-cache controls |
| Compression core | 5 | Shared Go policy and configuration |
| Fork compression controls | 7 | Engine discovery and reproducible preview/compare |
| Agent-skills catalog facade | 3 | Read-only API/CLI/config catalog, not DB skill execution |
| CCR retrieval and statistics | 2 | Authorized recovery prerequisite, promoted from DEFER |
| Core Obsidian reads | 5 | Minimal read-only vault facade, promoted from DEFER |

### KEEP (44)

- `omniroute_tool_search`
- `omniroute_get_health`
- `omniroute_list_combos`
- `omniroute_get_combo_metrics`
- `omniroute_switch_combo`
- `omniroute_create_combo`
- `omniroute_check_quota`
- `omniroute_route_request`
- `omniroute_cost_report`
- `omniroute_list_models_catalog`
- `omniroute_simulate_route`
- `omniroute_set_budget_guard`
- `omniroute_set_routing_strategy`
- `omniroute_set_resilience_profile`
- `omniroute_test_combo`
- `omniroute_get_provider_metrics`
- `omniroute_best_combo_for_task`
- `omniroute_explain_route`
- `omniroute_pick_fastest_model`
- `omniroute_get_session_snapshot`
- `omniroute_cache_stats`
- `omniroute_cache_flush`
- `omniroute_compression_status`
- `omniroute_compression_configure`
- `omniroute_set_compression_engine`
- `omniroute_list_compression_combos`
- `omniroute_compression_combo_stats`
- `omniroute_ccr_retrieve`
- `omniroute_ccr_stats`
- `omniroute_list_compression_engines`
- `omniroute_get_compression_engine`
- `omniroute_update_compression_engine`
- `omniroute_list_compression_rules`
- `omniroute_list_compression_language_packs`
- `omniroute_compression_preview`
- `omniroute_compression_compare`
- `omniroute_agent_skills_list`
- `omniroute_agent_skills_get`
- `omniroute_agent_skills_coverage`
- `obsidian_check_status`
- `obsidian_search_simple`
- `obsidian_read_note`
- `obsidian_list_vault`
- `obsidian_get_active_file`

### DEFER (31)

Maintenance/pricing (2) and search/fetch (3) await independent contracts.
CCR mutation/inspection/listing (4) and RTK learning (2) are not required for
read-only recovery. Memory (3), DB skills runtime (4) and remaining Obsidian
REST tools (13) need separate security and lifecycle qualification. OpenViking
remains external; the agent-skills catalog does not execute arbitrary code.

- `omniroute_web_search`
- `omniroute_x_search`
- `omniroute_web_fetch`
- `omniroute_db_health_check`
- `omniroute_sync_pricing`
- `omniroute_ccr_store`
- `omniroute_ccr_inspect`
- `omniroute_ccr_list`
- `omniroute_ccr_delete`
- `omniroute_rtk_discover`
- `omniroute_rtk_learn`
- `omniroute_memory_search`
- `omniroute_memory_add`
- `omniroute_memory_clear`
- `omniroute_skills_list`
- `omniroute_skills_enable`
- `omniroute_skills_execute`
- `omniroute_skills_executions`
- `obsidian_search_structured`
- `obsidian_get_document_map`
- `obsidian_get_note_metadata`
- `obsidian_get_periodic_note`
- `obsidian_get_tags`
- `obsidian_list_commands`
- `obsidian_write_note`
- `obsidian_append_note`
- `obsidian_patch_note`
- `obsidian_delete_note`
- `obsidian_move_note`
- `obsidian_execute_command`
- `obsidian_open_file`

### DROP (43)

Radar (1), oneproxy scraping (3), GitHub-skills collection (3), browser pools (6),
gamification (8), TS plugins (8), Notion (6), Obsidian sync plugin (4), local
corpus (3) and env-gated Perplexity research (1) are outside the core router.
No dynamic `skill_<name>` registration is contracted. Tunnels and Telegram had
zero MCP tools in the audit; neither expands this inventory.

- `omniroute_radar_catalog`
- `omniroute_oneproxy_fetch`
- `omniroute_oneproxy_rotate`
- `omniroute_oneproxy_stats`
- `omniroute_github_skills_search`
- `omniroute_github_skills_scan`
- `omniroute_github_skills_install`
- `omniroute_pool_status`
- `omniroute_pool_sessions`
- `omniroute_pool_reset`
- `omniroute_pool_warm`
- `omniroute_pool_health`
- `omniroute_browser_pool_status`
- `gamification_leaderboard`
- `gamification_rank`
- `gamification_profile`
- `gamification_badges`
- `gamification_transfer`
- `gamification_invite`
- `gamification_servers`
- `gamification_anomalies`
- `plugin_list`
- `plugin_install`
- `plugin_activate`
- `plugin_deactivate`
- `plugin_uninstall`
- `plugin_configure`
- `plugin_executions`
- `plugin_scan`
- `notion_search`
- `notion_get_page`
- `notion_list_block_children`
- `notion_query_database`
- `notion_get_database`
- `notion_append_blocks`
- `obsidian_sync_status`
- `obsidian_sync_trigger`
- `obsidian_sync_conflicts`
- `obsidian_sync_resolve_conflict`
- `local_corpus_status`
- `local_corpus_search`
- `local_corpus_read`
- `omniroute_perplexity_research`

## Authentication and tenant isolation

MCP uses the authenticated HTTP transport in `../http/openapi.json`.
Accept bearer credentials only over TLS or a deliberately isolated local
transport. No query-string tokens or anonymous administrative access. Validate
active key, expiry, tenant and bound session before discovery or execution.
Valkey-State is a policy cache, never the authority: on outage verify current
state in PostgreSQL; if both cannot verify authorization, deny with 503
`AUTH_STATE_UNAVAILABLE`. Invalid/deactivated/expired credentials get 401;
banned credentials get 403. Never trust stale revocation state.

Every `scopes` entry is required (AND), not an alternative. Filter `tools/list`
and `omniroute_tool_search` by caller scopes, then enforce them again at call
time. Empty visibility returns an empty list. No wildcard/manage scope implies
all permissions unless the server explicitly resolves that grant. A session ID
is not authorization. Revalidate on every call and stream reconnect; close
streams on revocation. `omniroute_pick_fastest_model` additionally requires
`write:combos` when `applyToCombo=true`; read scopes alone cannot mutate routing.
Inference tools also enforce quotas and `allowedModels` for requested combos,
resolved models and every fallback before provider dispatch.

All resource lookups and mutations are tenant-scoped. Recovery additionally
requires the authenticated session that owns the reference; callers cannot
supply another principal or session in arguments. Use indistinguishable 404s
for missing, expired and foreign IDs. CCR's legacy 24-hex ID is a lookup key,
not an integrity proof: keep/check a full SHA-256 behind it, reject ambiguous
collisions, and scope metadata and Garage object keys by tenant/session. Retain
original artifacts at least until references expire. Retrieval output is never
recompressed. Full retrieval is capped at 256 KiB UTF-8, with explicit metadata
and suggested partial modes for larger originals; no silent truncation. Enforce
`end >= start` for lines and bounded pattern evaluation for grep.

Obsidian is an approved read-only Local REST API adapter with separately stored
credentials. Its base URL is administrator-configured and egress-allowlisted,
never caller-provided. Enforce tenant-to-vault binding, normalized vault-relative
paths, traversal/symlink escape prevention and bounded output. Missing active
file returns `file: null`; unreachable backend is `DEPENDENCY_UNAVAILABLE`, not
an empty vault. The status tool can report `reachable=false` without claiming a
successful authenticated vault connection. No sync or write operation is kept.

## Compression ownership and compatibility

The handoff applies Complete Plan ADR-001 through ADR-018 to these target
contracts. Where older audit/proto vocabulary differs, this Go-facing policy
supersedes engine selection without changing the frozen protobuf wire schema.

- **ADR-002/004:** native Go Caveman `trim2`, one unified Go dispatcher. It is
  not OmniRoute's legacy rule-based Caveman. Do not equate its algorithms,
  language packs or `lite/full/ultra` presets. `caveman` always means native
  `trim2`; legacy intensity values are compatibility input, never invented
  trim2 presets. Until an exact pinned mapping is qualified, return
  `PASSTHROUGH_UNSUPPORTED`. Legacy rule/pack listing returns empty lists with
  explicit unsupported metadata, never fabricated native rules.
- Rust v1 candidates are `lite`, `tool-schema`, `session-dedup`, `headroom` and
  `rtk`, enabled only when capability and safety qualification pass. Other
  engine IDs, legacy modes such as `omniglyph`, `codex-responses` and unqualified
  `stacked`, unknown presets and unavailable engines preserve the original with
  `PASSTHROUGH_UNSUPPORTED` or `PASSTHROUGH_ERROR`. Never dispatch the protobuf
  CAVEMAN slot to a second Rust implementation. CCR reads are Go-owned recovery
  store operations, not proof of an implemented Rust CCR compression engine.
- **ADR-014:** at most one accepted compression per original content block.
  Preview `pipeline` and compare `engineIds` are independent candidates against
  the same original, not successive output-to-input engines. Preview chooses
  one safe candidate or passes through; compare reports each candidate.
- **ADR-018:** before lossy enablement, healthy Valkey-State metadata AND Garage
  S3 artifacts plus authorized retrieval must be verified. Reject unsafe config
  writes with `RECOVERY_UNAVAILABLE`; never acknowledge enablement and hope.
  Runtime recovery failure preserves the original. No orphan references.
- **ADR-015/016:** neural OFF by default, separate opt-in and qualification.
  Optional transform failure returns original unchanged; it never bypasses
  authorization or quota checks. Frozen prefixes, exact instructions, tool
  arguments and reasoning signatures remain protected under every profile.
  Profiles express eligibility, not guarantees of engine implementation.

Engine config objects must validate against the discovered `configSchema`.
Reject unknown config keys, filesystem/model paths (including legacy `modelPath`),
URLs, executable hooks and protected policy overrides over MCP. Do not expose
secrets through config reads or diagnostic errors. Unknown engine on get/update
is `NOT_FOUND`; an execution request for an unknown engine passes through.

## Result and error semantics

Successful tool calls return MCP `content` text containing serialized JSON and
matching `structuredContent`, with `isError=false`. Both encode the same result.
Tool execution failures return `isError=true` and this structured payload:

```json
{"error":{"code":"INVALID_ARGUMENT","message":"Invalid request arguments","requestId":"correlation-id"}}
```

Use native JSON-RPC errors for malformed protocol messages, unknown methods or
unknown tool names; do not disguise protocol errors as successful tool results.
Missing transport credentials fail HTTP 401 before tool invocation; missing
scope fails HTTP 403 or the above tool error when already inside MCP. Scope or
policy denials produce no mutation and no upstream execution.

| Code | Meaning |
| --- | --- |
| `UNAUTHORIZED` | Missing/invalid/expired/deactivated credential; deny |
| `FORBIDDEN_SCOPE` | Any required or conditional scope absent; deny |
| `INVALID_ARGUMENT` | Schema, limits or cross-field validation failure |
| `NOT_FOUND` | Missing, expired or inaccessible tenant/session resource |
| `AUTH_STATE_UNAVAILABLE` | Neither state cache nor PostgreSQL can verify policy |
| `DEPENDENCY_UNAVAILABLE` | Required non-optional backend unavailable |
| `RECOVERY_UNAVAILABLE` | Recovery cannot be verified before lossy enablement/retrieval |
| `KEY_POLICY_DENIED` | Effective combo/model/fallback not allowed; HTTP 403 |
| `QUOTA_EXCEEDED` | Authoritative quota/rate limit exhausted; HTTP 429 |
| `FAIL_OPEN_PASSTHROUGH` | Not a tool failure: HTTP 200, `isError=false`, original unchanged with explicit compression outcome |

Unsupported transforms use `PASSTHROUGH_UNSUPPORTED`; processing failures use
`PASSTHROUGH_ERROR`; policy exclusions use `SKIPPED_POLICY`. A configured engine
is not automatically qualified. Never fabricate token savings: unmeasured token
counts/savings are null. Unknown outcomes are rejected and the original is used.
Budget, authentication and policy errors are never optional-compression errors.

Mutation replies must reflect committed state, not optimistic intentions. Key
policy changes invalidate Go/Valkey-State hot caches before success; cache flush
only touches caller response-cache data, never state or recovery metadata.
Audit names, request IDs, durations and safe error codes; never raw secrets,
vault content, recovery originals or inference payloads in audit summaries.
