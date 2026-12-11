# OmniRoute MCP Tools Static Audit (Phase 0)

- **Target Repository:** `OmniRoute` (branch `mine`, HEAD `32024af0` / upstream ref `upstream/release/v3.8.56`)
- **Scope Reference:** `ZRoute/ZROUTE_PROJECT.md` (§2, §3.1, §3.2)
- **Audit Target:** `OmniRoute/open-sse/mcp-server/`

---

## 1. Executive Summary & Exact Tool Count

- **Canonical Unique Count (`TOTAL_MCP_TOOL_COUNT`):** **`117`** unique static MCP tools (`open-sse/mcp-server/server.ts:131-144`, computed via `countUniqueMcpTools` in `open-sse/mcp-server/toolCount.ts:26-36`).
- **Why `countUniqueMcpTools` is Required:** Summing raw collection lengths across the 12 passed collections yields `131` entries (`MCP_TOOLS` 45 + `memoryTools` 3 + `skillTools` 4 + `agentSkillTools` 3 + `githubSkillTools` 3 + `poolTools` 6 + `gamificationTools` 8 + `pluginTools` 8 + `notionTools` 6 + `obsidianTools` 22 + `localCorpusTools` 3 + `compressionTools` 20 = 131). `14` names intentionally appear in both `MCP_TOOLS` and concrete handler collections:
  - `agentSkillTools` (3 overlaps: `omniroute_agent_skills_{list,get,coverage}` at `open-sse/mcp-server/schemas/tools.ts:1456-1532` and `open-sse/mcp-server/tools/agentSkillTools.ts:30-94`)
  - `compressionTools` (5 overlaps: `omniroute_compression_status`, `omniroute_compression_configure`, `omniroute_set_compression_engine`, `omniroute_list_compression_combos`, `omniroute_compression_combo_stats` at `open-sse/mcp-server/schemas/tools.ts:1164-1308` and `open-sse/mcp-server/tools/compressionTools.ts:549-586`)
  - `CCR_MCP_TOOLS` (6 overlaps: `omniroute_ccr_{store,retrieve,inspect,list,delete,stats}` at `open-sse/mcp-server/schemas/ccrTools.ts:58-202` and `open-sse/mcp-server/tools/compressionTools.ts:587-635`)
  - Union via `Set<string>` = `131 - 14 = 117`.
- **Non-Counted / Runtime-Conditional Tools:**
  1. `omniroute_perplexity_research` (`open-sse/mcp-server/tools/perplexityResearch.ts:266`, registered at `open-sse/mcp-server/server.ts:598`): **excluded** from `MCP_TOOLS` and `TOTAL_MCP_TOOL_COUNT`; only registered when `OMNIROUTE_PPLX_RESEARCH_ENABLED === "1"` (`open-sse/mcp-server/tools/perplexityResearch.ts:263`). If enabled, live `tools/list` exposes `118` static tools.
  2. Dynamic `skill_<name>` tools (`open-sse/mcp-server/server.ts:992-1043`): `0..N` tools loaded dynamically from enabled rows in SQLite `skills` table.
- **Tunnels & Telegram Check:** **0** tunnel MCP tools and **0** Telegram MCP tools in `open-sse/mcp-server/` (tunnels live only in `src/lib/{cloudflaredTunnel,ngrokTunnel,tailscaleTunnel}.ts`).
- **ZRoute Verdict Summary (117 counted + 1 env-gated = 118):**
  - **KEEP:** **37** (20 gateway/ops/routing/quota/analytics + 2 cache + 5 compression core + 7 fork `compressionControls` + 3 agent-skills catalog facade)
  - **DEFER:** **38** (2 db/pricing maintenance + 3 web search/fetch + 6 CCR + 2 RTK + 3 memory + 4 DB skills runtime + 18 Obsidian Local REST API)
  - **DROP:** **43** (1 radar + 3 oneproxy + 3 github-skills + 6 pool/browser-pool + 8 gamification + 8 plugins + 6 notion + 4 obsidian-sync + 3 local-corpus + 1 env-gated perplexity-research)

---

## 2. Isolation of the 7 Fork-Only Tools

### Git Ref & Diff Verification
- Command: `git -C "/home/zuxler/Guest Folder/_OMNIROUTE REWRITE/OmniRoute" branch -r` -> `upstream/HEAD -> upstream/release/v3.8.56`.
- Command: `git -C "/home/zuxler/Guest Folder/_OMNIROUTE REWRITE/OmniRoute" diff upstream/release/v3.8.56...mine --stat -- open-sse/mcp-server`:
  - `open-sse/mcp-server/README.md` (`39 +-`, updates `110 tools` -> `117 tools`)
  - `open-sse/mcp-server/__tests__/compressionControls.test.ts` (`508 +`)
  - `open-sse/mcp-server/tools/compressionControls.ts` (`481 +`)
  - `open-sse/mcp-server/tools/compressionTools.ts` (`2 +`, spreads `...compressionControlTools` at `open-sse/mcp-server/tools/compressionTools.ts:270,656`)
- Cross-check with `OmniRoute/fork/PATCHES.md:13`: confirms `117` live fork tools vs `110` upstream tools (`7` fork-only tools).

### The 7 Fork-Only Tools (`open-sse/mcp-server/tools/compressionControls.ts`)

| # | Tool Name | Source File:Line | Required Scope | Input Schema | Purpose | ZRoute Verdict |
|---|---|---|---|---|---|---|
| 1 | `omniroute_list_compression_engines` | `open-sse/mcp-server/tools/compressionControls.ts:423` | `read:compression` | `{}` | Lists all registered compression engines, config schemas, and runtime state | **KEEP** (maps to Go MCP -> Rust dataplane capability discovery) |
| 2 | `omniroute_get_compression_engine` | `open-sse/mcp-server/tools/compressionControls.ts:432` | `read:compression` | `{ engineId: string }` | Gets metadata, schema, and runtime state for one compression engine | **KEEP** |
| 3 | `omniroute_update_compression_engine` | `open-sse/mcp-server/tools/compressionControls.ts:440` | `write:compression` | `{ engineId: string, enabled?: boolean, config?: Record<string, unknown> }` | Validates and persists engine enablement/config (explicitly blocks `llmlingua`/`ultra` `modelPath` writes over MCP at `:162-170`) | **KEEP** |
| 4 | `omniroute_list_compression_rules` | `open-sse/mcp-server/tools/compressionControls.ts:449` | `read:compression` | `{ intensity?: "lite"\|"full"\|"ultra" }` | Lists Caveman compression rule metadata filtered by intensity | **KEEP** (gRPC-backed or fail-open subset per §3.2) |
| 5 | `omniroute_list_compression_language_packs` | `open-sse/mcp-server/tools/compressionControls.ts:457` | `read:compression` | `{}` | Lists supported compression languages and installed Caveman rule packs | **KEEP** (gRPC-backed or fail-open subset per §3.2) |
| 6 | `omniroute_compression_preview` | `open-sse/mcp-server/tools/compressionControls.ts:466` | `read:compression` | `{ text: string (1..500k), engineId?: string, pipeline?: string[] (1..16), intensity?: enum }` | Dry-runs compression on input text via single engine or stacked pipeline | **KEEP** (delegates to Rust dataplane compression v1) |
| 7 | `omniroute_compression_compare` | `open-sse/mcp-server/tools/compressionControls.ts:474` | `read:compression` | `{ text: string (1..500k), engineIds?: string[] (1..16) }` | Deterministic A/B benchmark across compression engines | **KEEP** (delegates to Rust dataplane compression v1) |

---

## 3. Complete Inventory of All 117 MCP Tools (+ 1 Env-Gated Tool)

*(Note: Every tool in `MCP_TOOLS` registered directly in `server.ts` omits inline scopes in `withScopeEnforcement(...)` and resolves `Required Scope` from `MCP_TOOL_MAP[name].scopes` at `open-sse/mcp-server/scopeEnforcement.ts:137`.)*

| # | Tool Name | Source File:Line | Category | Required Scope | Input Schema Summary | Verdict |
|---|---|---|---|---|---|---|
| 1 | `omniroute_tool_search` | `open-sse/mcp-server/schemas/toolSearch.ts:28` | Discovery | `read:tools` | `{ query: string, limit?: int(1..25) }` | **KEEP** |
| 2 | `omniroute_get_health` | `open-sse/mcp-server/schemas/tools.ts:110` | Ops / Health | `read:health` | `{}` | **KEEP** |
| 3 | `omniroute_list_combos` | `open-sse/mcp-server/schemas/tools.ts:156` | Combos | `read:combos` | `{ includeMetrics?: boolean }` | **KEEP** |
| 4 | `omniroute_get_combo_metrics` | `open-sse/mcp-server/schemas/tools.ts:192` | Combos | `read:combos` | `{ comboId: string }` | **KEEP** |
| 5 | `omniroute_switch_combo` | `open-sse/mcp-server/schemas/tools.ts:220` | Combos | `write:combos` | `{ comboId: string, active: boolean }` | **KEEP** |
| 6 | `omniroute_create_combo` | `open-sse/mcp-server/schemas/tools.ts:267` | Combos | `write:combos` | `{ name: string(1..100), description?: string, strategy?: routingStrategy, models: [{ provider, model }](min 1) }` | **KEEP** |
| 7 | `omniroute_check_quota` | `open-sse/mcp-server/schemas/tools.ts:315` | Quota | `read:quota` | `{ provider?: string, connectionId?: string }` | **KEEP** |
| 8 | `omniroute_route_request` | `open-sse/mcp-server/schemas/tools.ts:374` | Inference | `execute:completions` | `{ model: string, messages: [{ role, content }], combo?: string, budget?: number, role?: enum, stream?: boolean }` | **KEEP** |
| 9 | `omniroute_cost_report` | `open-sse/mcp-server/schemas/tools.ts:423` | Analytics | `read:usage` | `{ period?: "session"\|"day"\|"week"\|"month" }` | **KEEP** |
| 10 | `omniroute_list_models_catalog` | `open-sse/mcp-server/schemas/listModelsCatalog.ts:102` | Models | `read:models` | `{ provider?: string, capability?: enum, query?: string(1..200), mode?: "models"\|"summary", limit?: int(1..100), cursor?: string }` | **KEEP** |
| 11 | `omniroute_radar_catalog` | `open-sse/mcp-server/schemas/radarCatalog.ts:57` | Radar | `read:radar` | `{ provider?: string, familyId?: string, enabledOnly?: boolean }` | **DROP** |
| 12 | `omniroute_web_search` | `open-sse/mcp-server/schemas/tools.ts:484` | Web Search | `execute:search` | `{ query: string(1..500), max_results?: int(1..20), search_type?: "web"\|"news", provider?: activeSearchProvider }` | **DEFER** |
| 13 | `omniroute_x_search` | `open-sse/mcp-server/schemas/tools.ts:516` | Web Search | `execute:search` | `{ query: string(1..500), max_results?: int(1..20), provider?: "x-search"\|"xquik-search" }` | **DEFER** |
| 14 | `omniroute_web_fetch` | `open-sse/mcp-server/schemas/tools.ts:579` | Web Fetch | `execute:search` | `{ url: string, provider?: webFetchProvider, format?: "markdown"\|"html"\|"links"\|"screenshot", include_metadata?: boolean, depth?: int(0..2), wait_for_selector?: string }` | **DEFER** |
| 15 | `omniroute_simulate_route` | `open-sse/mcp-server/schemas/tools.ts:622` | Routing | `read:health`, `read:combos` | `{ model: string, promptTokenEstimate: number, combo?: string }` | **KEEP** |
| 16 | `omniroute_set_budget_guard` | `open-sse/mcp-server/schemas/tools.ts:656` | Quota / Budget | `write:budget` | `{ maxCost: number, action: "degrade"\|"block"\|"alert", degradeToTier?: "cheap"\|"free" }` | **KEEP** |
| 17 | `omniroute_set_routing_strategy` | `open-sse/mcp-server/schemas/tools.ts:691` | Combos | `write:combos` | `{ comboId: string, strategy: routingStrategy, autoRoutingStrategy?: autoRoutingStrategy }` | **KEEP** |
| 18 | `omniroute_set_resilience_profile` | `open-sse/mcp-server/schemas/tools.ts:723` | Resilience | `write:resilience` | `{ profile: "aggressive"\|"balanced"\|"conservative" }` | **KEEP** |
| 19 | `omniroute_test_combo` | `open-sse/mcp-server/schemas/tools.ts:761` | Combos | `execute:completions`, `read:combos` | `{ comboId: string, testPrompt: string(max 500) }` | **KEEP** |
| 20 | `omniroute_get_provider_metrics` | `open-sse/mcp-server/schemas/tools.ts:804` | Metrics / Health | `read:health` | `{ provider: string }` | **KEEP** |
| 21 | `omniroute_best_combo_for_task` | `open-sse/mcp-server/schemas/tools.ts:849` | Combos | `read:combos`, `read:health` | `{ taskType: enum, budgetConstraint?: number, latencyConstraint?: number }` | **KEEP** |
| 22 | `omniroute_explain_route` | `open-sse/mcp-server/schemas/tools.ts:895` | Routing / Logs | `read:health`, `read:usage` | `{ requestId: string }` | **KEEP** |
| 23 | `omniroute_pick_fastest_model` | `open-sse/mcp-server/schemas/pickFastestModel.ts:96` | Routing / Telemetry | `read:combos`, `read:health`, `read:usage` | `{ comboId?: string, includeUnhealthy?: boolean, weights?: {...}, applyToCombo?: boolean, limit?: int(1..50) }` | **KEEP** |
| 24 | `omniroute_get_session_snapshot` | `open-sse/mcp-server/schemas/tools.ts:944` | Analytics | `read:usage` | `{}` | **KEEP** |
| 25 | `omniroute_db_health_check` | `open-sse/mcp-server/schemas/tools.ts:988` | DB Maintenance | `read:health`, `write:resilience` | `{ autoRepair?: boolean }` | **DEFER** |
| 26 | `omniroute_sync_pricing` | `open-sse/mcp-server/schemas/tools.ts:1024` | Pricing | `pricing:write` | `{ sources?: string[], dryRun?: boolean }` | **DEFER** |
| 27 | `omniroute_cache_stats` | `open-sse/mcp-server/schemas/tools.ts:1071` | Cache | `read:cache` | `{}` | **KEEP** |
| 28 | `omniroute_cache_flush` | `open-sse/mcp-server/schemas/tools.ts:1094` | Cache | `write:cache` | `{ signature?: string, model?: string }` | **KEEP** |
| 29 | `omniroute_compression_status` | `open-sse/mcp-server/schemas/tools.ts:1164` (`tools/compressionTools.ts:550`) | Compression | `read:compression` | `{}` | **KEEP** |
| 30 | `omniroute_compression_configure` | `open-sse/mcp-server/schemas/tools.ts:1233` (`tools/compressionTools.ts:558`) | Compression | `write:compression` | `{ enabled?: boolean, strategy?: enum, autoTriggerMode?: enum, maxTokens?: int>=0, targetRatio?: number, preserveSystemPrompt?: boolean, mcpDescriptionCompressionEnabled?: boolean }` | **KEEP** |
| 31 | `omniroute_set_compression_engine` | `open-sse/mcp-server/schemas/tools.ts:1260` (`tools/compressionTools.ts:566`) | Compression | `write:compression` | `{ engine?: "off"\|"caveman"\|"rtk"\|"codex-responses"\|"stacked", cavemanIntensity?: enum, rtkIntensity?: enum, outputMode?: boolean }` | **KEEP** |
| 32 | `omniroute_list_compression_combos` | `open-sse/mcp-server/schemas/tools.ts:1279` (`tools/compressionTools.ts:573`) | Compression | `read:compression` | `{}` | **KEEP** |
| 33 | `omniroute_compression_combo_stats` | `open-sse/mcp-server/schemas/tools.ts:1300` (`tools/compressionTools.ts:580`) | Compression | `read:compression` | `{ comboId?: string, since?: "24h"\|"7d"\|"30d"\|"all" }` | **KEEP** |
| 34 | `omniroute_ccr_store` | `open-sse/mcp-server/schemas/ccrTools.ts:59` (`tools/compressionTools.ts:588`) | Compression (CCR) | `write:compression` | `{ content: string(<=2MiB), contentType?: string, ttlSeconds?: int(60..604800) }` | **DEFER** |
| 35 | `omniroute_ccr_retrieve` | `open-sse/mcp-server/schemas/ccrTools.ts:97` (`tools/compressionTools.ts:596`) | Compression (CCR) | `read:compression` | `{ hash: 24hex, mode?: "full"\|"head"\|"tail"\|"lines"\|"grep"\|"stats", n?: int, start?: int, end?: int, pattern?: string, unique?: boolean }` | **DEFER** |
| 36 | `omniroute_ccr_inspect` | `open-sse/mcp-server/schemas/ccrTools.ts:118` (`tools/compressionTools.ts:608`) | Compression (CCR) | `read:compression` | `{ hash: 24hex }` | **DEFER** |
| 37 | `omniroute_ccr_list` | `open-sse/mcp-server/schemas/ccrTools.ts:140` (`tools/compressionTools.ts:615`) | Compression (CCR) | `read:compression` | `{ offset?: int>=0, limit?: int(1..100) }` | **DEFER** |
| 38 | `omniroute_ccr_delete` | `open-sse/mcp-server/schemas/ccrTools.ts:153` (`tools/compressionTools.ts:622`) | Compression (CCR) | `write:compression` | `{ hash: 24hex }` | **DEFER** |
| 39 | `omniroute_ccr_stats` | `open-sse/mcp-server/schemas/ccrTools.ts:184` (`tools/compressionTools.ts:629`) | Compression (CCR) | `read:compression` | `{}` | **DEFER** |
| 40 | `omniroute_rtk_discover` | `open-sse/mcp-server/tools/compressionTools.ts:637` | Compression (RTK) | `read:compression` | `{ limit?: int(1..2000) }` | **DEFER** |
| 41 | `omniroute_rtk_learn` | `open-sse/mcp-server/tools/compressionTools.ts:647` | Compression (RTK) | `read:compression` | `{ command: string(1..500), limit?: int(1..2000) }` | **DEFER** |
| 42 | `omniroute_list_compression_engines` | `open-sse/mcp-server/tools/compressionControls.ts:423` | Compression (Fork) | `read:compression` | `{}` | **KEEP** |
| 43 | `omniroute_get_compression_engine` | `open-sse/mcp-server/tools/compressionControls.ts:432` | Compression (Fork) | `read:compression` | `{ engineId: string }` | **KEEP** |
| 44 | `omniroute_update_compression_engine` | `open-sse/mcp-server/tools/compressionControls.ts:440` | Compression (Fork) | `write:compression` | `{ engineId: string, enabled?: boolean, config?: Record<string, unknown> }` | **KEEP** |
| 45 | `omniroute_list_compression_rules` | `open-sse/mcp-server/tools/compressionControls.ts:449` | Compression (Fork) | `read:compression` | `{ intensity?: "lite"\|"full"\|"ultra" }` | **KEEP** |
| 46 | `omniroute_list_compression_language_packs` | `open-sse/mcp-server/tools/compressionControls.ts:457` | Compression (Fork) | `read:compression` | `{}` | **KEEP** |
| 47 | `omniroute_compression_preview` | `open-sse/mcp-server/tools/compressionControls.ts:466` | Compression (Fork) | `read:compression` | `{ text: string(1..500k), engineId?: string, pipeline?: string[](1..16), intensity?: enum }` | **KEEP** |
| 48 | `omniroute_compression_compare` | `open-sse/mcp-server/tools/compressionControls.ts:474` | Compression (Fork) | `read:compression` | `{ text: string(1..500k), engineIds?: string[](1..16) }` | **KEEP** |
| 49 | `omniroute_oneproxy_fetch` | `open-sse/mcp-server/schemas/tools.ts:1341` | 1proxy Scraper | `read:proxies` | `{ protocol?: string, countryCode?: string, minQuality?: number, limit?: number }` | **DROP** |
| 50 | `omniroute_oneproxy_rotate` | `open-sse/mcp-server/schemas/tools.ts:1373` | 1proxy Scraper | `read:proxies` | `{ strategy?: "random"\|"quality"\|"sequential" }` | **DROP** |
| 51 | `omniroute_oneproxy_stats` | `open-sse/mcp-server/schemas/tools.ts:1408` | 1proxy Scraper | `read:proxies` | `{}` | **DROP** |
| 52 | `omniroute_agent_skills_list` | `open-sse/mcp-server/schemas/tools.ts:1456` (`tools/agentSkillTools.ts:31`) | Agent Skills Catalog | `read:catalog` | `{ category?: "api"\|"cli"\|"config", area?: string }` | **KEEP** |
| 53 | `omniroute_agent_skills_get` | `open-sse/mcp-server/schemas/tools.ts:1498` (`tools/agentSkillTools.ts:64`) | Agent Skills Catalog | `read:catalog` | `{ id: string }` | **KEEP** |
| 54 | `omniroute_agent_skills_coverage` | `open-sse/mcp-server/schemas/tools.ts:1523` (`tools/agentSkillTools.ts:85`) | Agent Skills Catalog | `read:catalog` | `{}` | **KEEP** |
| 55 | `omniroute_memory_search` | `open-sse/mcp-server/tools/memoryTools.ts:56` | Memory | `read:memory` | `{ apiKeyId?: string, query?: string, type?: enum, maxTokens?: int(1..8000), limit?: int(1..100) }` | **DEFER** |
| 56 | `omniroute_memory_add` | `open-sse/mcp-server/tools/memoryTools.ts:96` | Memory | `write:memory` | `{ apiKeyId?: string, sessionId?: string, type: enum, key: string, content: string, metadata?: Record }` | **DEFER** |
| 57 | `omniroute_memory_clear` | `open-sse/mcp-server/tools/memoryTools.ts:123` | Memory | `write:memory` | `{ apiKeyId?: string, type?: enum, olderThan?: string }` | **DEFER** |
| 58 | `omniroute_skills_list` | `open-sse/mcp-server/tools/skillTools.ts:28` | Skills Runtime | `read:skills` | `{ apiKeyId?: string, name?: string, enabled?: boolean }` | **DEFER** |
| 59 | `omniroute_skills_enable` | `open-sse/mcp-server/tools/skillTools.ts:60` | Skills Runtime | `write:skills` | `{ apiKeyId: string, skillId: string, enabled: boolean }` | **DEFER** |
| 60 | `omniroute_skills_execute` | `open-sse/mcp-server/tools/skillTools.ts:77` | Skills Runtime | `execute:skills` | `{ apiKeyId: string, skillName: string, input: Record, sessionId?: string }` | **DEFER** |
| 61 | `omniroute_skills_executions` | `open-sse/mcp-server/tools/skillTools.ts:101` | Skills Runtime | `read:skills` | `{ apiKeyId?: string, limit?: int(1..100) }` | **DEFER** |
| 62 | `omniroute_github_skills_search` | `open-sse/mcp-server/tools/githubSkillTools.ts:111` | GitHub Skills | `read:skills` | `{ query?: string, minStars?: number, maxResults?: number, minScore?: number }` | **DROP** |
| 63 | `omniroute_github_skills_scan` | `open-sse/mcp-server/tools/githubSkillTools.ts:122` | GitHub Skills | `read:skills` | `{ repoName: string, content: string }` | **DROP** |
| 64 | `omniroute_github_skills_install` | `open-sse/mcp-server/tools/githubSkillTools.ts:133` | GitHub Skills | `read:skills`, `write:skills` | `{ repoName: string, targets?: enum[], description?: string }` | **DROP** |
| 65 | `omniroute_pool_status` | `open-sse/mcp-server/tools/poolTools.ts:158` | Web/Browser Pool | `read:health` | `{ provider?: string }` | **DROP** |
| 66 | `omniroute_pool_sessions` | `open-sse/mcp-server/tools/poolTools.ts:166` | Web/Browser Pool | `read:health` | `{ provider: string }` | **DROP** |
| 67 | `omniroute_pool_reset` | `open-sse/mcp-server/tools/poolTools.ts:174` | Web/Browser Pool | `write:resilience` | `{ provider: string }` | **DROP** |
| 68 | `omniroute_pool_warm` | `open-sse/mcp-server/tools/poolTools.ts:182` | Web/Browser Pool | `write:resilience` | `{ provider: string, count?: int(1..50) }` | **DROP** |
| 69 | `omniroute_pool_health` | `open-sse/mcp-server/tools/poolTools.ts:190` | Web/Browser Pool | `read:health` | `{ provider?: string }` | **DROP** |
| 70 | `omniroute_browser_pool_status` | `open-sse/mcp-server/tools/poolTools.ts:198` | Web/Browser Pool | `read:health` | `{}` | **DROP** |
| 71 | `gamification_leaderboard` | `open-sse/mcp-server/tools/gamificationTools.ts:11` | Gamification | `read:gamification` | `{ scope?: enum, limit?: number(1..100) }` | **DROP** |
| 72 | `gamification_rank` | `open-sse/mcp-server/tools/gamificationTools.ts:25` | Gamification | `read:gamification` | `{ apiKeyId: string, scope?: enum }` | **DROP** |
| 73 | `gamification_profile` | `open-sse/mcp-server/tools/gamificationTools.ts:39` | Gamification | `read:gamification` | `{ apiKeyId: string }` | **DROP** |
| 74 | `gamification_badges` | `open-sse/mcp-server/tools/gamificationTools.ts:68` | Gamification | `read:gamification` | `{ apiKeyId?: string, category?: string }` | **DROP** |
| 75 | `gamification_transfer` | `open-sse/mcp-server/tools/gamificationTools.ts:88` | Gamification | `write:gamification` | `{ fromApiKeyId: string, toApiKeyId: string, amount: number>0, reason?: string }` | **DROP** |
| 76 | `gamification_invite` | `open-sse/mcp-server/tools/gamificationTools.ts:114` | Gamification | `write:gamification` | `{ apiKeyId: string, serverUrl?: string, maxUses?: number>0 }` | **DROP** |
| 77 | `gamification_servers` | `open-sse/mcp-server/tools/gamificationTools.ts:129` | Gamification | `read:gamification` | `{}` | **DROP** |
| 78 | `gamification_anomalies` | `open-sse/mcp-server/tools/gamificationTools.ts:139` | Gamification | `read:gamification` | `{}` | **DROP** |
| 79 | `plugin_list` | `open-sse/mcp-server/tools/pluginTools.ts:15` | Plugins | `read:plugins` | `{ status?: "installed"\|"active"\|"inactive"\|"error" }` | **DROP** |
| 80 | `plugin_install` | `open-sse/mcp-server/tools/pluginTools.ts:43` | Plugins | `write:plugins` | `{ path: string }` | **DROP** |
| 81 | `plugin_activate` | `open-sse/mcp-server/tools/pluginTools.ts:69` | Plugins | `write:plugins` | `{ name: string }` | **DROP** |
| 82 | `plugin_deactivate` | `open-sse/mcp-server/tools/pluginTools.ts:87` | Plugins | `write:plugins` | `{ name: string }` | **DROP** |
| 83 | `plugin_uninstall` | `open-sse/mcp-server/tools/pluginTools.ts:105` | Plugins | `write:plugins` | `{ name: string }` | **DROP** |
| 84 | `plugin_configure` | `open-sse/mcp-server/tools/pluginTools.ts:123` | Plugins | `write:plugins` | `{ name: string, config?: Record<string, unknown> }` | **DROP** |
| 85 | `plugin_executions` | `open-sse/mcp-server/tools/pluginTools.ts:166` | Plugins | `read:plugins` | `{ name?: string, limit?: number(1..100) }` | **DROP** |
| 86 | `plugin_scan` | `open-sse/mcp-server/tools/pluginTools.ts:189` | Plugins | `write:plugins` | `{}` | **DROP** |
| 87 | `notion_search` | `open-sse/mcp-server/tools/notionTools.ts:13` | Notion | `read:notion` | `{ query: string(1..500), pageSize?: number(1..100), startCursor?: string }` | **DROP** |
| 88 | `notion_get_page` | `open-sse/mcp-server/tools/notionTools.ts:27` | Notion | `read:notion` | `{ pageId: string }` | **DROP** |
| 89 | `notion_list_block_children` | `open-sse/mcp-server/tools/notionTools.ts:39` | Notion | `read:notion` | `{ blockId: string, pageSize?: number(1..100), startCursor?: string }` | **DROP** |
| 90 | `notion_query_database` | `open-sse/mcp-server/tools/notionTools.ts:53` | Notion | `read:notion` | `{ databaseId: string, filter?: unknown, sorts?: unknown[], pageSize?: number(1..100), startCursor?: string }` | **DROP** |
| 91 | `notion_get_database` | `open-sse/mcp-server/tools/notionTools.ts:81` | Notion | `read:notion` | `{ databaseId: string }` | **DROP** |
| 92 | `notion_append_blocks` | `open-sse/mcp-server/tools/notionTools.ts:93` | Notion | `write:notion` | `{ blockId: string, children: unknown[], after?: string }` | **DROP** |
| 93 | `obsidian_check_status` | `open-sse/mcp-server/tools/obsidianTools.ts:32` | Obsidian (REST) | `read:obsidian` | `{}` | **DEFER** |
| 94 | `obsidian_search_simple` | `open-sse/mcp-server/tools/obsidianTools.ts:43` | Obsidian (REST) | `read:obsidian` | `{ query: string(1..500), contextLength?: number(20..500) }` | **DEFER** |
| 95 | `obsidian_search_structured` | `open-sse/mcp-server/tools/obsidianTools.ts:62` | Obsidian (REST) | `read:obsidian` | `{ jsonLogic: unknown }` | **DEFER** |
| 96 | `obsidian_read_note` | `open-sse/mcp-server/tools/obsidianTools.ts:75` | Obsidian (REST) | `read:obsidian` | `{ path: string, targetType?: "heading"\|"block"\|"frontmatter", target?: string }` | **DEFER** |
| 97 | `obsidian_list_vault` | `open-sse/mcp-server/tools/obsidianTools.ts:101` | Obsidian (REST) | `read:obsidian` | `{ path?: string }` | **DEFER** |
| 98 | `obsidian_get_document_map` | `open-sse/mcp-server/tools/obsidianTools.ts:118` | Obsidian (REST) | `read:obsidian` | `{ path: string }` | **DEFER** |
| 99 | `obsidian_get_note_metadata` | `open-sse/mcp-server/tools/obsidianTools.ts:131` | Obsidian (REST) | `read:obsidian` | `{ path: string }` | **DEFER** |
| 100 | `obsidian_get_active_file` | `open-sse/mcp-server/tools/obsidianTools.ts:144` | Obsidian (REST) | `read:obsidian` | `{}` | **DEFER** |
| 101 | `obsidian_get_periodic_note` | `open-sse/mcp-server/tools/obsidianTools.ts:154` | Obsidian (REST) | `read:obsidian` | `{ period: "daily"\|"weekly"\|"monthly", year?: int, month?: int(1..12), day?: int(1..31) }` | **DEFER** |
| 102 | `obsidian_get_tags` | `open-sse/mcp-server/tools/obsidianTools.ts:173` | Obsidian (REST) | `read:obsidian` | `{}` | **DEFER** |
| 103 | `obsidian_list_commands` | `open-sse/mcp-server/tools/obsidianTools.ts:183` | Obsidian (REST) | `read:obsidian` | `{}` | **DEFER** |
| 104 | `obsidian_write_note` | `open-sse/mcp-server/tools/obsidianTools.ts:194` | Obsidian (REST) | `write:obsidian` | `{ path: string, content: string }` | **DEFER** |
| 105 | `obsidian_append_note` | `open-sse/mcp-server/tools/obsidianTools.ts:212` | Obsidian (REST) | `write:obsidian` | `{ path: string, content: string, targetType?: enum, target?: string }` | **DEFER** |
| 106 | `obsidian_patch_note` | `open-sse/mcp-server/tools/obsidianTools.ts:243` | Obsidian (REST) | `write:obsidian` | `{ path: string, operation: "append"\|"prepend"\|"replace", targetType: enum, target: string, content: string, createTargetIfMissing?: boolean }` | **DEFER** |
| 107 | `obsidian_delete_note` | `open-sse/mcp-server/tools/obsidianTools.ts:285` | Obsidian (REST) | `write:obsidian` | `{ path: string }` | **DEFER** |
| 108 | `obsidian_move_note` | `open-sse/mcp-server/tools/obsidianTools.ts:298` | Obsidian (REST) | `write:obsidian` | `{ path: string, destination: string }` | **DEFER** |
| 109 | `obsidian_execute_command` | `open-sse/mcp-server/tools/obsidianTools.ts:315` | Obsidian (REST) | `write:obsidian` | `{ commandId: string }` | **DEFER** |
| 110 | `obsidian_open_file` | `open-sse/mcp-server/tools/obsidianTools.ts:329` | Obsidian (REST) | `write:obsidian` | `{ path: string }` | **DEFER** |
| 111 | `obsidian_sync_status` | `open-sse/mcp-server/tools/obsidianTools.ts:343` | Obsidian (Sync) | `read:obsidian` | `{}` | **DROP** |
| 112 | `obsidian_sync_trigger` | `open-sse/mcp-server/tools/obsidianTools.ts:355` | Obsidian (Sync) | `write:obsidian` | `{}` | **DROP** |
| 113 | `obsidian_sync_conflicts` | `open-sse/mcp-server/tools/obsidianTools.ts:368` | Obsidian (Sync) | `read:obsidian` | `{}` | **DROP** |
| 114 | `obsidian_sync_resolve_conflict` | `open-sse/mcp-server/tools/obsidianTools.ts:380` | Obsidian (Sync) | `write:obsidian` | `{ path: string, resolution: "local"\|"remote"\|"keep-both" }` | **DROP** |
| 115 | `local_corpus_status` | `open-sse/mcp-server/tools/localCorpusTools.ts:11` | Local Corpus | `read:local-corpus` | `{}` (strict) | **DROP** |
| 116 | `local_corpus_search` | `open-sse/mcp-server/tools/localCorpusTools.ts:19` | Local Corpus | `read:local-corpus` | `{ query: string(1..500), limit?: int(1..20), refresh?: boolean }` (strict) | **DROP** |
| 117 | `local_corpus_read` | `open-sse/mcp-server/tools/localCorpusTools.ts:40` | Local Corpus | `read:local-corpus` | `{ relativePath: string(1..2048), startLine?: int>=1, endLine?: int>=1 }` (strict) | **DROP** |

### Env-Gated Static Tool (Not Included in `TOTAL_MCP_TOOL_COUNT` = 117)

| # | Tool Name | Source File:Line | Category | Required Scope | Input Schema Summary | Verdict |
|---|---|---|---|---|---|---|
| 118 | `omniroute_perplexity_research` | `open-sse/mcp-server/tools/perplexityResearch.ts:266` | Web-Scraping / Cookie | `manage` | `{ query: string, connectionId: string, maxTotalMinutes?: int(5..120) }` | **DROP** |

---

## 4. Deep-Dive Rationale on Selective Items (§3.2)

### A. `obsidianTools.ts` (`open-sse/mcp-server/tools/obsidianTools.ts:30-403`)
- **18 Local REST API tools -> `DEFER`:** Reaching a user's Obsidian vault from a VPS ZRoute gateway requires Tailscale/LAN connectivity to the desktop Obsidian Local REST API. Defer out of Phase 0–4 core and decide in Phase 4+ whether to expose a thin HTTP proxy adapter in Go vs running Obsidian MCP locally.
- **4 Sync plugin tools -> `DROP`:** Tied to OmniRoute's custom sync server (`src/lib/obsidian/api.ts`), outside ZRoute's core gateway scope.

### B. `localCorpusTools.ts` (`open-sse/mcp-server/tools/localCorpusTools.ts:9-62`)
- **Verdict -> `DROP`:** Assumes a single local filesystem root mounted inside the gateway host; ZRoute uses **OpenViking** over HTTP for external knowledge/memory (`ZROUTE_PROJECT.md` §3.3).

### C. `headroom` vs `open-sse/services/combo/headroomRanking.ts`
1. **Combo Quota-Headroom Ranking (`open-sse/services/combo/headroomRanking.ts:1-91`) -> `KEEP` (port to Go `gateway/internal/combo`):** Pure leaf module computing `headroom = 1 - max(util_5h, util_7d)` from 5h/7d saturation signals, used by `applyStrategyOrdering.ts:356`. Zero dependency on compression or `headroom-ai`.
2. **Built-in Structural Compression Engine (`open-sse/services/compression/engines/headroom/index.ts:89-100`) -> `DEFER`:** Lossless tabular compaction of homogeneous JSON arrays; can be added to Rust `dataplane/compression` later while failing open in v1.
3. **Third-Party Python Proxy (`src/lib/headroom/`) -> `DROP`:** Spawns external Python CLI `headroom-ai`; superseded by Rust `dataplane`.

### D. Other §3.1 / §3.2 Removals Confirmed
- **Gamification (8), Perplexity Deep Research (1), Notion (6), 1proxy (3), Web/Browser Pool (6), Radar (1), TS Plugins (8), GitHub Skill Collector (3) -> `DROP`.**
- **Tunnels & Telegram:** Verified **0** MCP tools exist in `OmniRoute/open-sse/mcp-server/`.
