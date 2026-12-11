# Static Audit: OmniRoute Compression Config & Caching

- **Target Source:** `OmniRoute/` (branch `mine`, HEAD `32024af0`)
- **Reference Scope:** `ZRoute/ZROUTE_PROJECT.md` (§2 items 11 & 12, §3.2, §4, §6 Fase 1 & Fase 3)
- **Audit Mode:** Read-only static inspection (no secrets or `.env` values included)

---

## 1. Compression Settings & Architecture

### 1.1 Environment Variables

| Env Var | Default | Scope / Effect | Source |
|---|---|---|---|
| `DATA_DIR` | `~/.omniroute` | Base dir for user rule overlays (`<DATA_DIR>/compression/rules`), RTK filters/raw output, and LLMLingua model cache (`<DATA_DIR>/models/llmlingua`) | `OmniRoute/open-sse/services/compression/ruleLoader.ts:206`, `OmniRoute/open-sse/services/compression/engines/rtk/filterLoader.ts:83`, `OmniRoute/open-sse/services/compression/engines/rtk/rawOutput.ts:35`, `OmniRoute/open-sse/services/compression/engines/llmlingua/modelStore.ts:32` |
| `OMNI_COMPRESSION_WORKERS` | `2` | Worker thread pool size (`CompressionWorkerPool`) | `OmniRoute/open-sse/services/compression/compressionWorkerPool.ts:169` |
| `OMNI_COMPRESSION_WORKER_TIMEOUT_MS` | `120000` | Worker job dispatch timeout before abort (non-retryable in-process) | `OmniRoute/open-sse/services/compression/compressionWorkerPool.ts:170,297` |
| `OMNI_COMPRESSION_WORKER_IDLE_MS` | `60000` | Idle worker termination delay | `OmniRoute/open-sse/services/compression/compressionWorkerPool.ts:171,355` |
| `OMNI_COMPRESSION_WORKER_MAX_OLD_MB` | `1024` | V8 `maxOldGenerationSizeMb` resource limit per worker (min 128) | `OmniRoute/open-sse/services/compression/compressionWorkerPool.ts:172,185,191` |
| `OMNIROUTE_LITE_MAX_TOOL_LENGTH` | `2000` | Fallback character cap (clamped `256..1_000_000`) for `lite` tool-result truncation when `lite.maxToolLength` is unset | `OmniRoute/open-sse/services/compression/lite.ts:39-63` |
| `OMNIROUTE_RTK_TRUST_PROJECT_FILTERS` | unset (`"1"` = true) | Trust project-local RTK filter rules without SHA-256 `trust.json` verification | `OmniRoute/open-sse/services/compression/engines/rtk/filterLoader.ts:95,249` |
| `OMNIROUTE_RTK_STRUCTURAL_RENDERERS_ENABLED` | `"false"` (feature flag) | Enables structural RTK command-output renderers when `rtkConfig.enableRenderers === true` | `OmniRoute/open-sse/services/compression/engines/rtk/structuralFlag.ts:5,15,31` |
| `COMPRESSION_PIPELINE_BREAKER_ENABLED` | `"false"` | Master switch for cross-request per-engine circuit breaker in stacked loops | `OmniRoute/open-sse/services/compression/pipelineEngineBreaker.ts:65` |
| `COMPRESSION_PIPELINE_BREAKER_THRESHOLD` | `3` | Consecutive failures before opening an engine breaker | `OmniRoute/open-sse/services/compression/pipelineEngineBreaker.ts:69` |
| `COMPRESSION_PIPELINE_BREAKER_COOLDOWN_MS` | `30000` | Cooldown before half-open probe | `OmniRoute/open-sse/services/compression/pipelineEngineBreaker.ts:75` |
| `COMPRESSION_PREFIX_FREEZE_ENABLED` | `"false"` | Opt-in usage-observed prefix freeze (`resolvePrefixFreezeConfig`) | `OmniRoute/open-sse/services/compression/prefixFreeze.ts:50` |
| `COMPRESSION_PREFIX_FREEZE_THRESHOLD` | `3` | Repeated observations of a system prompt SHA-256 prefix before freezing | `OmniRoute/open-sse/services/compression/prefixFreeze.ts:52` |
| `COMPRESSION_CCR_DURABLE_STORE` | `"true"` (`"false"` disables) | Enables SQLite durable backing for CCR blocks (disabled in cloud runtimes) | `OmniRoute/open-sse/services/compression/engines/ccr/index.ts:198` |
| `COMPRESSION_CCR_RETRIEVAL_RAMP_FACTOR` | `2` | Linear ramp multiplier for CCR `minChars` after retrievals | `OmniRoute/open-sse/services/compression/engines/ccr/index.ts:586-590` |
| `LEAN_CTX_BASE_URL` | `http://127.0.0.1:4444` | Base URL for optional `lean-ctx` sidecar (`POST /v1/compress`) | `OmniRoute/open-sse/services/compression/engines/leanCtx/index.ts:24,83` |
| `LEAN_CTX_API_KEY` | `""` | Bearer token for `lean-ctx` sidecar | `OmniRoute/open-sse/services/compression/engines/leanCtx/index.ts:89` |
| `LLMLINGUA_BASE_URL` | `http://127.0.0.1:20135` | HTTP sidecar URL for LLMLingua before falling back to local ONNX worker | `OmniRoute/open-sse/services/compression/engines/llmlingua/index.ts:90,107` |
| `GEMINI_TOOL_OUTPUT_COMPRESSION_ENABLED` | unset (`"true"`/`"1"`/`"yes"`) | Opt-in projection of Gemini `functionResponse.response` leaves into `role:"tool"` for compression engines | `OmniRoute/open-sse/services/compression/geminiToolOutputs.ts:10,53-55` |
| `OMNIROUTE_MCP_COMPRESS_DESCRIPTIONS` / `OMNIROUTE_MCP_DESCRIPTION_COMPRESSION` | enabled (`"0"`/`"false"`/`"off"`/`"no"` disables) | Disables MCP tool/prompt/resource description Caveman-rule compression | `OmniRoute/open-sse/mcp-server/descriptionCompressor.ts:46-55` |
| `COMPRESSION_CACHE_AUTOMATIC_PREFIX_ESTIMATE` | `"false"` (feature flag) | Counts automatic-prefix-caching providers as estimated cache hits in compression cache stats even without `cache_control` | `OmniRoute/src/shared/constants/featureFlags/COMPRESSION_CACHE_AUTOMATIC_PREFIX_ESTIMATE.ts:4-11` |

---

### 1.2 Persisted Database / Settings Keys

Persisted in SQLite `key_value` under `namespace = 'compression'` (cached in-memory for 5s in `OmniRoute/src/lib/db/compression.ts:67-71,972`), plus dedicated tables `compression_combos`, `compression_combo_assignments`, `ccr_blocks`, and `api_keys` columns.

**`key_value` (`namespace = 'compression'`) keys (`OmniRoute/src/lib/db/compression.ts:774-942,1046-1114`):**

| DB Key | Type / Default | Notes | Source |
|---|---|---|---|
| `enabled` | `boolean` (`false`) | Master compression kill switch | `OmniRoute/src/lib/db/compression.ts:775` |
| `defaultMode` | `CompressionMode` (`"off"`) | Legacy fallback mode when `enginesExplicit` is false | `OmniRoute/src/lib/db/compression.ts:778` |
| `autoTriggerMode` | `CompressionMode` (`"lite"`) | Mode applied when `autoTriggerTokens` threshold is crossed | `OmniRoute/src/lib/db/compression.ts:783`, `types.ts:507` |
| `autoTriggerTokens` | `number` (`0`) | Token threshold (`>0`) for binary auto-trigger | `OmniRoute/src/lib/db/compression.ts:788`, `strategySelector.ts:103-105` |
| `cacheMinutes` | `number` (`5`) | Cache window metadata (min 1) | `OmniRoute/src/lib/db/compression.ts:794` |
| `preserveSystemPrompt` | `boolean` (`true`) | Engine-facing boolean projection of system-prompt preservation | `OmniRoute/src/lib/db/compression.ts:800` |
| `preserveSystemPromptMode` | `"always" \| "whenNoCache" \| "never"` (`"always"`) | Authoritative preservation intent; back-compat derived from `preserveSystemPrompt` if absent | `OmniRoute/src/lib/db/compression.ts:803,950-955`, `preserveSystemPromptMode.ts:21-64` |
| `mcpDescriptionCompressionEnabled` | `boolean` (`true`) | Controls MCP metadata description compression | `OmniRoute/src/lib/db/compression.ts:810` |
| `comboOverrides` | `Record<string, CompressionMode>` (`{}`) | Per routing-combo mode overrides | `OmniRoute/src/lib/db/compression.ts:813` |
| `compressionComboId` | `string \| null` (`null`) | Bound compression combo id | `OmniRoute/src/lib/db/compression.ts:824` |
| `stackedPipeline` | `CompressionPipelineStep[]` (`[{engine:"rtk",intensity:"standard"},{engine:"caveman",intensity:"full"}]`) | Global stacked pipeline steps (filtered by `STACKED_PIPELINE_ENGINE_IDS`) | `OmniRoute/src/lib/db/compression.ts:337-374,828`, `types.ts:515-518` |
| `engines` | `Record<string, EngineToggle>` | Panel-configured per-engine `{ enabled, level? }` map; sets `enginesExplicit = true` when stored | `OmniRoute/src/lib/db/compression.ts:515-691,915,969` |
| `activeComboId` | `string \| null` (`null`) | Active named compression combo preset id | `OmniRoute/src/lib/db/compression.ts:928` |
| `cavemanConfig` | `CavemanConfig` | Caveman rule engine config | `OmniRoute/src/lib/db/compression.ts:831` |
| `cavemanOutputMode` | `CavemanOutputModeConfig` | Legacy output instruction config (`{enabled:false, intensity:"lite", autoClarity:true}`) | `OmniRoute/src/lib/db/compression.ts:834`, `types.ts:546-550` |
| `outputStyles` | `OutputStyleSelectionEntry[]` (`[]`) | Phase 4A unified output styles (`[{id, level}]`), supersedes `cavemanOutputMode` | `OmniRoute/src/lib/db/compression.ts:837`, `outputStyles/apply.ts:11-16` |
| `rtkConfig` | `RtkConfig` | RTK command-output filter config | `OmniRoute/src/lib/db/compression.ts:840` |
| `codexResponsesConfig` | `CodexResponsesConfig` | Responses API tool-output compression config | `OmniRoute/src/lib/db/compression.ts:843` |
| `languageConfig` | `CompressionLanguageConfig` | `{ enabled: false, defaultLanguage: "en", autoDetect: true, enabledPacks: ["en"] }` | `OmniRoute/src/lib/db/compression.ts:846`, `types.ts:576-581` |
| `aggressive` (legacy: `aggressiveConfig`) | `AggressiveConfig` | Summarizer, aging thresholds, tool strategies | `OmniRoute/src/lib/db/compression.ts:849-856` |
| `ultra` (legacy: `ultraConfig`) | `UltraConfig` | Heuristic/SLM pruning params | `OmniRoute/src/lib/db/compression.ts:857-864` |
| `ultraEngine` | `"heuristic" \| "slm"` (`"heuristic"`) | Selects Tier-A heuristic vs Tier-B LLMLingua-2 ONNX SLM | `OmniRoute/src/lib/db/compression.ts:931`, `types.ts:382,521` |
| `ultraSlmPrewarm` | `boolean` (`false`) | Pre-warms SLM ONNX worker on enable/cold start | `OmniRoute/src/lib/db/compression.ts:936,981-987` |
| `lite` | `LiteConfig` | `{ compressToolResults: true, maxToolLength?, passes?, repeatedLinesEnabled?, repeatedLineThreshold?, maxToolTokens? }` | `OmniRoute/src/lib/db/compression.ts:566-597,865`, `compressionDetailNormalizers.ts:89-117` |
| `headroom` (legacy: `headroomConfig`) | `HeadroomConfig` | `{ minRows: 8 }` (clamped `2..10000`) | `OmniRoute/src/lib/db/compression.ts:459-466,874-881` |
| `sessionDedup` | `SessionDedupConfig` | `{ minBlockChars: 80, fuzzy: false }` | `OmniRoute/src/lib/db/compression.ts:882`, `compressionDetailNormalizers.ts:56-68` |
| `ccr` | `CcrConfig` | `{ minChars: 600, retrievalRampFactor: 2 }` | `OmniRoute/src/lib/db/compression.ts:883`, `compressionDetailNormalizers.ts:71-85` |
| `toolSchema` | `ToolSchemaConfig` | `{ enabled: false, maxDescriptionChars: 120, dropExamples: true, dropVendorExtensions: true }` | `OmniRoute/src/lib/db/compression.ts:884`, `compressionDetailNormalizers.ts:217-234` |
| `relevance` (legacy: `relevanceConfig`) | `RelevanceConfig` | `{ enabled: false, overlapThreshold: 0.1, budgetPercent: 0.5, boilerplateWeight: 0.5, scorer: "jaccard", bm25K1: 1.2, bm25B: 0.75 }` | `OmniRoute/src/lib/db/compression.ts:885-886`, `compressionDetailNormalizers.ts:238-266` |
| `llmlingua` | `LlmlinguaConfig` | `{ enabled: false, model: "tinybert", minTokens: 2000, compressionRate: 0.5, modelPath: "" }` | `OmniRoute/src/lib/db/compression.ts:887`, `compressionDetailNormalizers.ts:120-139` |
| `ionizer` | `IonizerConfig` | `{ enabled: false, threshold: 200, targetRows: 50 }` | `OmniRoute/src/lib/db/compression.ts:888`, `compressionDetailNormalizers.ts:142-149` |
| `llm` | `LlmCompressorConfig` | `{ enabled: false, model: "", minTokens: 2000, compressionRate: 0.5 }` | `OmniRoute/src/lib/db/compression.ts:889`, `compressionDetailNormalizers.ts:152-166` |
| `contextBudget` | `ContextBudgetConfig` | Adaptive context-budget config (`mode`, `policy`, `outputReserve`, `safetyMargin`, `pct`, `absoluteBudget`, `ladderOverride`) | `OmniRoute/src/lib/db/compression.ts:892`, `compressionContextBudget.ts:51-86` |
| `contextEditing` | `ContextEditingConfig` | `{ enabled: false }` — Anthropic `context-management-2025-06-27` delegated clearing | `OmniRoute/src/lib/db/compression.ts:895`, `types.ts:194-202` |
| `omniglyph` | `OmniglyphConfig` | `{ profile: "aggressive" }` (`"coding-safe" \| "balanced" \| "aggressive" \| "passthrough"`) | `OmniRoute/src/lib/db/compression.ts:311-322,898`, `types.ts:210-223,589-591` |
| `liveZone` | `LiveZoneConfig` | `{ enabled: false }` — freezes cold prefix and compresses only new turn suffix | `OmniRoute/src/lib/db/compression.ts:901` |
| `contentTypeRouter` | `ContentTypeRouterConfig` | `{ enabled: false, confidenceThreshold?: 0.7 }` | `OmniRoute/src/lib/db/compression.ts:904-914` |
| `exclusions` | `string[]` (`[]`) | Max 200 lowercase wildcard patterns (`model` or `provider/model`) | `OmniRoute/src/lib/db/compression.ts:939`, `exclusions.ts:15-47` |
| `mcpAccessibility` | `McpAccessibilityConfig` | `{ enabled: true, maxTextChars: 50000, collapseThreshold: 30, collapseKeepHead: 10, collapseKeepTail: 5, minLengthToProcess: 2000 }` | `OmniRoute/src/lib/db/compression.ts:1046-1066`, `engines/mcpAccessibility/constants.ts:1-63` |
| `proactiveConfig` | `{ thresholdRatio: number }` (`0.7`) | Context-window ratio (`0.1..0.99`) for proactive compaction in `chatCore.ts` (30s TTL) | `OmniRoute/src/lib/db/compression.ts:1080-1115` |

**Other DB tables & columns:**
- `compression_combos` & `compression_combo_assignments` (`OmniRoute/src/lib/db/compressionCombos.ts:155-204`): named pipeline combos, seeded default `"default-caveman"` (`"Standard Savings"`, `[{ engine: "session-dedup" }, { engine: "lite" }]`).
- `api_keys.compression_enabled` & `api_keys.compression_engines` (`OmniRoute/open-sse/handlers/chatCore.ts:1494,1670-1674`, `OmniRoute/src/lib/db/apiKeys/compressionEngines.ts:1-26`).

---

### 1.3 Engines in `open-sse/services/compression/engines/`

All 16 builtin engines registered by `registerBuiltinCompressionEngines()` (`OmniRoute/open-sse/services/compression/engines/index.ts:19-50`):

| Engine ID | Stack Priority | Lossy (`engineCatalog.ts`) | Cache Impact | Single Mode? | Mechanism / Scope | Source |
|---|---|---|---|---|---|---|
| `session-dedup` | `3` | `false` | `low` | No | Cross-turn SHA-256 (24-hex) suffix-block deduplication (`minBlockChars=80`, `MIN_BLOCK_LINES=3`, `MAX_SUFFIX_STARTS=2000`, `MAX_TOTAL_BLOCK_BYTES=8MiB`) | `OmniRoute/open-sse/services/compression/engines/session-dedup/index.ts:1-74`, `engineCatalog.ts:32-44` |
| `ccr` | `4` | `false` | `low` | No | Replaces contiguous blocks `>= minChars` (`600`) with `[CCR retrieve hash=<24hex> chars=<N>]`; stores original in LRU + SQLite `ccr_blocks` | `OmniRoute/open-sse/services/compression/engines/ccr/index.ts:1-85,197-199`, `engineCatalog.ts:45-57` |
| `lite` | `5` | `false` (except `tool-truncate` when opted-in) | `none` | Yes | 6 toggleable passes (`whitespace`, `system-dedup`, `tool-truncate`, `redundant-remove`, `image-placeholder`, `repeated-lines`) | `OmniRoute/open-sse/services/compression/engines/cavemanAdapter.ts:284-378`, `lite.ts:390-455` |
| `read-lifecycle` | `5` (non-catalog) | `true` (opt-in) | n/a | No | Collapses superseded `Read`/`View` tool results when a later `Read`/`Write`/`Edit` touches the same file path | `OmniRoute/open-sse/services/compression/engines/readLifecycle/index.ts:1-53` |
| `tool-schema` | `6` | `false` | `none` | No | Trims `body.tools` / `body.functions` annotations only (`x-*`, `examples`, `title`, `$comment`, truncates `description > 120`) | `OmniRoute/open-sse/services/compression/engines/tool-schema/index.ts:1-90`, `engineCatalog.ts:124-136` |
| `rtk` | `10` | `true` | `moderate` | Yes (`minimal`/`standard`/`aggressive`) | Shell/command-output filtering (`filters/*.json` + ANSI/progress/dedup/line-grouping) | `OmniRoute/open-sse/services/compression/engines/rtk/index.ts:1-80,511-555`, `engineCatalog.ts:71-84` |
| `codex-responses` | `12` | `true` | `low` | Yes | Conservative compression of Responses `function_call_output`, `local_shell_call_output`, `apply_patch_call_output` | `OmniRoute/open-sse/services/compression/engines/codexResponses/index.ts:43-90`, `engineCatalog.ts:85-97` |
| `ionizer` | `13` (non-catalog, `sampling: true`) | `true` (sampling) | n/a | No | Statistical sampling of homogeneous JSON object arrays `> threshold` (`200`) down to `targetRows` (`50`), stores full array in CCR | `OmniRoute/open-sse/services/compression/engines/ionizer/index.ts:54-90` |
| `headroom` | `15` | `false` | `low` | No | SmartCrusher lossless columnar/tabular compaction (`omni-tabular`) of homogeneous JSON object arrays (`minRows = 8`) | `OmniRoute/open-sse/services/compression/engines/headroom/index.ts:1-90`, `engineCatalog.ts:98-110` |
| `relevance` | `18` | `true` | `moderate` | Yes | Extractive sentence scoring (`jaccard` or `bm25`) against last user query | `OmniRoute/open-sse/services/compression/engines/relevance/index.ts:1-90`, `engineCatalog.ts:111-123` |
| `caveman` | `20` | `true` | `moderate` | Yes (`lite`/`full`/`ultra`) | Rule-based prose compression with multi-language packs (`rules/<lang>/*.json`) + preservation tombstones | `OmniRoute/open-sse/services/compression/engines/cavemanAdapter.ts:380-445`, `caveman.ts:1-160` |
| `aggressive` | `30` | `true` | `high` | Yes | Tool-result compression + progressive turn aging + `RuleBasedSummarizer` | `OmniRoute/open-sse/services/compression/engines/cavemanAdapter.ts:447-503`, `aggressive.ts:31-160` |
| `llmlingua` | `35` (async-only) | `true` | `high` | No | Semantic token pruning via HTTP sidecar (`LLMLINGUA_BASE_URL`) or `@atjsh/llmlingua-2` ONNX worker; fail-open | `OmniRoute/open-sse/services/compression/engines/llmlingua/index.ts:1-112` |
| `lean-ctx` | `36` (async-only) | `true` | `low` | No | Optional local sidecar `POST {LEAN_CTX_BASE_URL}/v1/compress` (3000ms timeout); fail-open | `OmniRoute/open-sse/services/compression/engines/leanCtx/index.ts:1-115` |
| `llm` | `38` (non-catalog, async-only) | `true` | n/a | No | Pluggable LLM prose compressor (default `noopBackend` pass-through) | `OmniRoute/open-sse/services/compression/engines/llm/index.ts:1-66` |
| `ultra` | `40` | `true` | `high` | Yes | Tier-A heuristic token scorer/pruner + optional Tier-B `llmlingua` ONNX SLM | `OmniRoute/open-sse/services/compression/engines/cavemanAdapter.ts:505-561`, `ultra.ts:41-160` |
| `omniglyph` | `90` (async-only, `sampling: true`) | `true` | `high` | Yes | Context-as-image PNG encoder via external `omniglyph` npm package | `OmniRoute/open-sse/services/compression/engines/omniglyphAdapter.ts:1-308` |

---

### 1.4 Presets: `caveman`, `omniglyph`, `quantumLock`

1. **`caveman`** (`OmniRoute/open-sse/services/compression/types.ts:89-99,528-550`, `cavemanRules.ts`, `ruleLoader.ts`): Intensities `"lite" | "full" | "ultra"`; defaults `enabled: false`, `compressRoles: ["user"]`, `minMessageLength: 50`; bundled JSON rules in `rules/<lang>/*.json`.
2. **`omniglyph`** (`OmniRoute/open-sse/services/compression/engines/omniglyphAdapter.ts:1-308`, `imageTransportPolicy.ts:12-33`): Profiles `"coding-safe" | "balanced" | "aggressive" | "passthrough"`; hard fail-closed gates (`supportsVision`, `direct` transport, `byte-preserving` fidelity, model allowlist).
3. **`quantumLock`** (`OmniRoute/open-sse/services/compression/quantumLock/`): Opt-in cache-prefix stabilization (`enabled === true && isCachingProvider === true`). Scans first `role: "system"` string message, replaces volatile spans (`jwt` -> `api_key_shape` -> `uuid` -> `request_id` -> `long_hex` -> `unix_ts`) with `⟦Q0⟧`, `⟦Q1⟧`, ... and appends `⟦QUANTUMLOCK⟧` tail. Lossless and idempotent.

---

### 1.5 Modes, Precedence, Adaptive & Fail-Open

- **Top-level `CompressionMode`:** `"off" | "lite" | "standard" | "aggressive" | "ultra" | "rtk" | "codex-responses" | "omniglyph" | "stacked"`.
- **Plan Resolution Precedence (`strategySelector.ts:133-266`):** Master kill -> `x-omniroute-compression` header -> per-API-key engine list -> routing-combo override -> active named profile -> legacy auto-trigger -> panel default -> `lossyRequestPolicy` downgrade -> `adaptiveCompression` (`contextBudget`) -> `cachingAware`.
- **Fail-Open Mechanisms:** Worker pool timeout/OOM fallback, stacked circuit breaker, TV1 per-request bailout, aggregate inflation guard (`compressedTokens > originalTokens` reverts to `originalBody`), and per-engine catch-and-passthrough.

---

### 1.6 Content-Type Gates, Exclusions, Budget & Fidelity Gates

1. **Content-Type Gate (`contentTypeGate.ts:23-57`, `contentTypeRouter.ts:15-188`):** Opt-in, 32KB scan cap, 6 types (`code`, `diff`, `json`, `log`, `search`, `text`).
2. **Exclusions (`exclusions.ts:15-73`):** Max 200 lowercase wildcard patterns (`model` or `provider/model`).
3. **Hard Budget Post-Pass (`hardBudget.ts:20-202`):** Drops lowest-saliency units until `<= effectiveTarget`, preserving `UNIT_PRESERVE_RE`.
4. **Fidelity Gate (`fidelityGate.ts:3-124`):** 4 deterministic invariants (`protected-tokens` 95%, `diff-hunks`, `numeric`, `json-keys` 90%).
5. **Risk Gate (`riskGate/riskGate.ts:3-136`):** Masks/restores sensitive spans (`private_key`, `k8s_secret`, `db_migration`, `secret_assignment`, `stack_trace`, `legal`).

---

## 2. Caching Audit

### 2.1 Exact-Cache Key / Hash Algorithm & Inputs

1. **Legacy Exact-Match Cache (`src/lib/semanticCache.ts:180-363`):** `canonicalJson(JSON.parse(JSON.stringify(payload)))` + `SHA-256` hex digest, prefixed with `${apiKeyId}.`. Inputs: `schema: 2`, `model`, normalized `messages` (`conversationSignatureFields`), `temperature` (default `0`), `top_p` (default `1`), `tool_choice`, `tools`, `response_format`, `text_format`, plus 34 `GENERATION_PARAM_KEYS` from `outputContractOf(body)`.
2. **Dual-Layer Manager Layer-1 Direct Hash (`open-sse/services/cache/semanticCacheManager.ts:177-213`):** Same `canonicalJson` + `SHA-256` hex + `${apiKeyId}.` prefix. Inputs: `schema: 2`, `model` (`*` if `cacheByModel === false`), `provider` (`*` if `!cacheByProvider`), `cacheKey` (`x-omniroute-cache-key`), normalized `messages`, `temperature`, `top_p`, `outputContract`.

### 2.2 `structuredClone` Snapshotting

- **Location:** `OmniRoute/open-sse/handlers/chatCore.ts:1321-1326`: `const bodyForCacheWrite = structuredClone(body);`
- **Reason:** `body` is mutated by `sanitizeChatRequestBody`, `injectMemoryAndSkills`, compression, and translation before cache write. The canonical hash must be computed over the **immutable pre-sanitization, pre-injection, pre-compression request snapshot**.

### 2.3 Semantic Cache Threshold, Embedding Call & 12k Char Clip

- **Enablement:** Exact-match enabled by default; Layer-2 vector semantic cache **OFF by default** (`OMNIROUTE_SEMANTIC_CACHE_ENABLED=true` or DB `semanticCacheVectorEnabled === true`).
- **Threshold:** Default `0.8` (`similarityThreshold`), `x-omniroute-cache-threshold` can only tighten. Cosine similarity via `dotProduct` on L2-normalized vectors.
- **12k Char Clip (`embeddingClient.ts:178,211`, `remote.ts:20-21`, commit `32024af0`):** `const clippedText = text.length > 12_000 ? text.slice(0, 12_000) : text;`. Timeout default `3000ms`, fail-open.

### 2.4 Bypasses for Tool Calling / Agents / MCP / Coding Assistants

- Layer-2 vector similarity & embedding skipped whenever `outputContractOf(body)` is non-null (`tools`, `tool_choice`, `response_format`, `system`, `instructions`, `reasoning`, `thinking`, etc.), or `!isCompleteTextProjection(...)`, or `conv.length > 50`.
- Response-side `responseCarriesToolCalls` / `carriesToolCalls` blocks storing tool-calling responses.
- `provider === "muse-code"`, `cacheDefaultMode === "bypass"`, `temperature !== 0`, `no-cache` headers bypass cache.
- **ZRoute Guardrail Note:** Go + Rust must enforce an explicit `RequestKind` gate (`PLAIN_CHAT` only; refuse `TOOL_CALLING`, `AGENT_EXECUTION`, `MCP_TOOL_EXECUTION`, `CODING_ASSISTANT` unless explicitly overridden).

---

## 3. Proposed Split: Rust Dataplane v1 Subset vs. Passthrough Later

### 3.1 Rust v1 Subset (`ZRoute/dataplane/src/compression/`)
- **Core Pipeline & Guards:** `exclusions`, `preserveSystemPromptMode`, `lossyRequestPolicy`, `pipelineGuards` (inflation guard), `fidelityGate`, `hardBudget`, `contentTypeRouter`/`contentTypeGate`, `adaptiveCompression`, `quantumLock`, `riskGate`.
- **v1 Engines (Pure, Deterministic, Zero External Runtime/Network):** `lite`, `tool-schema`, `session-dedup`, `headroom` (SmartCrusher), `rtk` (core bundled filters), `caveman` (core bundled JSON rules).

### 3.2 Passthrough Later (`PASSTHROUGH_UNSUPPORTED` in v1)
- `omniglyph` (PNG/vision external npm), `llmlingua` / `ultra` SLM (ONNX/sidecar), `lean-ctx` (HTTP sidecar), `llm` (noop/external), `ccr` + `ionizer` (stateful CCR store + MCP coupling), `aggressive` + `ultra` Tier-A (high-risk lossy), `codex-responses` (v1.1 after Fase 5), `relevance` + `read-lifecycle` (v1.1), `liveZone` + `resultMemo` (Go/Valkey control plane or v1.1).
