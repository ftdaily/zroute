# OmniRoute Provider Schemas Static Audit

> **Scope:** Read-only static audit of `OmniRoute/open-sse/{config,executors,translator}` (plus validation/discovery helpers in `OmniRoute/src/lib/providers/` and `OmniRoute/src/lib/providerModels/`), aligned with `ZRoute/ZROUTE_PROJECT.md` §2 (*Custom OpenAI / Anthropic Provider*, *CC Compatible Provider*). All credentials/keys are redacted.

---

## 1. Archetype Definitions Across `config/`, `executors/`, and `translator/`

### 1.1 Archetype A — OpenAI-Compatible (`openai` / `openai-responses` & `openai-compatible-*`)

This archetype covers both **built-in registry entries** (e.g. `openai`, `groq`, `openrouter`, `fireworks`, `anyapi`) and **dynamic operator-created nodes** prefixed with `openai-compatible-` (e.g. `openai-compatible-chat-<uuid>`, `openai-compatible-responses-<uuid>`).

- **Registry / Constant Files**
  - Schema & builder helper: `OmniRoute/open-sse/config/providers/shared.ts:147-345` (`RegistryEntry`), `OmniRoute/open-sse/config/providers/shared.ts:352-363` (`buildOpenAiCompatibleRegistryEntry` defaults `format: "openai"`, `executor: "default"`, `authType: "apikey"`, `authHeader: "bearer"`).
  - Registry barrel & legacy proxy: `OmniRoute/open-sse/config/providers/index.ts:325-651` (`REGISTRY`), `OmniRoute/open-sse/config/providerRegistry.ts:34-96` (`generateLegacyProviders`), `OmniRoute/open-sse/config/constants.ts:106-134` (`PROVIDERS` lazy `Proxy`).
  - Dynamic prefix & API-type detection: `OmniRoute/open-sse/services/provider.ts:16-27`, `OmniRoute/open-sse/services/provider.ts:52-82` (`getOpenAICompatibleType` resolves `"chat"` | `"responses"` | `"embeddings"` | `"audio-transcriptions"` | `"audio-speech"` | `"images-generations"` | `"custom-json"`).
  - Registry examples: `OmniRoute/open-sse/config/providers/registry/openai/index.ts:4-107`, `OmniRoute/open-sse/config/providers/registry/openrouter/index.ts:3-29`, `OmniRoute/open-sse/config/providers/registry/groq/index.ts:3-26`, `OmniRoute/open-sse/config/providers/registry/anyapi/index.ts:4-11`.

- **Base URL(s)**
  - Built-in entries define `baseUrl` (or `baseUrls[]`) and optional `responsesBaseUrl` / `urlSuffix`, e.g. `https://api.openai.com/v1/chat/completions` (`registry/openai/index.ts:9`).
  - Per-model or forced Responses routing rewrites `/chat(/completions)?$` -> `/responses` (`executors/default.ts:256-264`, `config/providerModels.ts:357-428`).
  - Dynamic `openai-compatible-*` nodes **require** `credentials.providerSpecificData.baseUrl` via `requireCompatibleBaseUrl` (`config/providerRegistry.ts:341-350`, `executors/default.ts:188-200`) and append `psd.chatPath`, `/responses`, or `/chat/completions` (`services/provider.ts:84-101`).
  - Local/self-hosted URLs normalize bare hosts or `/v1` to `/v1/chat/completions` via `normalizeOpenAIChatUrl` (`executors/default/urlNormalizers.ts:46-61`).

- **Auth Header Style**
  - Default: `Authorization: Bearer <token>` (`config/providers/shared.ts:359-360`, `executors/default.ts:622-631`).
  - Built-in overrides supported via `RegistryEntry.authHeader`: `"bearer"` (default), `"x-api-key"`, `"x-goog-api-key"` (`executors/default.ts:622-632`), `"key"` (`services/provider.ts:462-466`), or provider-specific branches (`azure-ai` `api-key`, `clarifai`/`maritalk` `Authorization: Key <token>`, `reka` dual `Bearer` + `X-Api-Key` at `executors/default.ts:474-522`).
  - Optional synthetic no-auth fallback `anonymousApiKey` when no credential exists (`config/providers/shared.ts:259`, `executors/default.ts:623`).

- **Required Static / Dynamic Headers**
  - Static: `Content-Type: application/json` (`executors/base.ts:543-544`), `Accept: text/event-stream` (stream) or `application/json` (non-stream) (`executors/default.ts:636`), plus any `entry.headers` / `entry.extraHeaders` (e.g. OpenRouter `HTTP-Referer`, `X-Title` at `registry/openrouter/index.ts:17-20`).
  - Dynamic: per-provider `User-Agent` env override (`<PROVIDER>_USER_AGENT` at `executors/base.ts:551-558`), connection `providerSpecificData.customUserAgent` (`executors/base.ts:945`, `executors/base/headers.ts:48-56`), and `providerSpecificData.customHeaders` sanitized via `applyCustomHeaders` (`executors/default.ts:642-648`, `executors/default/customHeaders.ts:46-57`).
  - **Fingerprint strip:** `stripStainlessHeadersForOpenAICompat` removes `X-Stainless-*` headers and replaces Node/Axios/Undici `openai` `User-Agent` strings to prevent 403 rejections (`executors/base.ts:952-958`, `executors/base/headers.ts:80-119`).

- **Model List Source**
  - Static catalog in `RegistryEntry.models[]` (`config/providers/shared.ts:184`, `config/providerModels.ts:31-108`) — or `models: []` with `passthroughModels: true` (`config/providers/shared.ts:214`, `registry/anyapi/index.ts:9-10`).
  - Live discovery / validation URL: `entry.modelsUrl` (or `entry.testKeyModelsUrl` for key validation only, e.g. `openrouter` `/api/v1/auth/key` at `registry/openrouter/index.ts:16`), or derived `${baseUrl}/models` / `addModelsSuffix(baseUrl)` (`src/lib/providers/validation/openaiFormat.ts:83-95`, `502-505`), parsed by `src/lib/providerModels/modelDiscovery.ts:1-250`.

- **Executor Class**
  - `DefaultExecutor` (`OmniRoute/open-sse/executors/default.ts:175-1223`), extending `BaseExecutor` (`OmniRoute/open-sse/executors/base.ts:347-1973`), instantiated lazily via `getDefaultExecutor(provider)` (`OmniRoute/open-sse/executors/defaultResolver.ts:9-19`) when `getExecutor()` (`OmniRoute/open-sse/executors/index.ts:238-264`) has no specialized executor.

- **Translator Format ID**
  - `FORMATS.OPENAI` (`"openai"`, `OmniRoute/open-sse/translator/formats.ts:3`) for Chat Completions; `FORMATS.OPENAI_RESPONSES` (`"openai-responses"`, `formats.ts:4`) for Responses API.
  - Format detection: `detectFormatFromEndpoint` / `detectFormat` (`services/provider.ts:111-276`), resolved per-provider/model by `getTargetFormat` (`services/provider.ts:494-519`) and `getModelTargetFormat` (`config/providerModels.ts:357-428`).
  - Pivot/normalization: `filterToOpenAIFormat` (`translator/index.ts:744-775`) and `openaiResponsesToOpenAIRequest` / `openaiToOpenAIResponsesRequest` (`translator/request/openai-responses.ts:1187-1188`).

- **Streaming Quirks**
  - `DefaultExecutor.transformRequest` injects `stream: true, stream_options: { include_usage: true }` for streaming `openai` Chat Completions unless `providerSpecificData.disableStreamOptions` is set, and strips `stream_options` on non-streaming or `openai-responses` calls (`executors/default.ts:906-953`).
  - `forceStream: true` forces `stream: true` upstream even if the client sent `stream: false`, draining SSE back to JSON (`config/providers/shared.ts:243`, `executors/default/forceStreamBody.ts:8-14`, `handlers/chatCore.ts:1232,2415`).
  - `stream.ts` drops keepalive events (`event: keepalive` at `open-sse/utils/stream.ts:1693-1697`), handles trailing `choices: []` usage-only chunks from `include_usage: true` while dropping malformed empty-choices chunks (`stream.ts:2283-2325`), normalizes non-string chunk/tool-call IDs (`openAIStreamChunk.ts:18-39`), and splits mixed `reasoning_content` + `content` deltas (`stream.ts:2379`).
  - OpenAI-compatible `response_format: { type: "json_schema" }` is downgraded to `json_object` with schema injected into the system message (`executors/default.ts:694-747`).
  - `requiresPlainStringContent` collapses single-text-part arrays to strings (`config/providers/shared.ts:278`, `config/providerRegistry.ts:294-296`); `strictChatHistory` repairs tool sequences (`config/providers/shared.ts:295`); `sseCommentsEnabled()` defaults `:` SSE comments OFF so strict OpenAI clients do not crash (`utils/sseHeartbeat.ts:122-129,232-234`).

---

### 1.2 Archetype B — Anthropic (`anthropic` & plain `anthropic-compatible-*`)

This archetype covers the native API-key **`anthropic`** provider, **Anthropic-format built-ins** (e.g. `zai` default format, `glm-coding-apikey`, `bailian-coding-plan`), and **plain operator-created `anthropic-compatible-*` nodes** (without the `-cc-` prefix).

- **Registry / Constant Files**
  - Schema & helpers: `OmniRoute/open-sse/config/providers/shared.ts:147-345`, `getAnthropicCompatHeaders()` at `shared.ts:982-986`.
  - Anthropic header constants & beta logic: `OmniRoute/open-sse/config/anthropicHeaders.ts:14-499` (`ANTHROPIC_VERSION_HEADER = "2023-06-01"`, `ANTHROPIC_BETA_API_KEY`, `FORWARDABLE_CLIENT_BETAS`, `SKILLS_BETA_HEADER = "skills-2025-10-02"`).
  - Native `anthropic` entry: `OmniRoute/open-sse/config/providers/registry/anthropic/index.ts:4-130`.
  - Dynamic prefix detection: `OmniRoute/open-sse/services/provider.ts:29-41` (`ANTHROPIC_COMPATIBLE_PREFIX = "anthropic-compatible-"`).

- **Base URL(s)**
  - Native `anthropic`: `baseUrl: "https://api.anthropic.com/v1/messages"` + `urlSuffix: "?beta=true"` (`registry/anthropic/index.ts:9-10`, `executors/default.ts:440`).
  - Dynamic `anthropic-compatible-*`: requires `credentials.providerSpecificData.baseUrl` via `requireCompatibleBaseUrl` (`executors/default.ts:201-213`), appending `psd.chatPath || "/messages"` (or `joinBaseUrlAndPath(baseUrl, "/messages")` in `services/claudeCodeCompatible.ts:142-144`).

- **Auth Header Style**
  - Native `anthropic` (`authType: "apikey"`, `authHeader: "x-api-key"`): sends `x-api-key: <apiKey>` (or `Authorization: Bearer <accessToken>` if OAuth token is present) (`executors/default.ts:524-546`).
  - **Official vs third-party gateway rule:** When `isOfficialAnthropicBaseUrl(baseUrl)` is `false` (third-party `anthropic-compatible-*` or custom proxy URL), `DefaultExecutor.buildHeaders` emits **both** `x-api-key: <key>` **and** `Authorization: Bearer <key>` because third-party gateways often require Bearer alongside `x-api-key` (`executors/default.ts:528-540,586-605`). When official (`api.anthropic.com`), `Authorization: Bearer` is omitted for API-key auth (`executors/default.ts:535-539`).

- **Required Static / Dynamic Headers**
  - `anthropic-version` / `Anthropic-Version`: `"2023-06-01"` (`registry/anthropic/index.ts:15`, `anthropicHeaders.ts:14`, defaulted for `anthropic-compatible-*` at `executors/default.ts:610-615`).
  - `anthropic-beta` / `Anthropic-Beta`:
    - Native `anthropic` starts with `ANTHROPIC_BETA_API_KEY` (`anthropicHeaders.ts:40-42`) — excludes `oauth-2025-04-20` and `claude-code-20250219`.
    - Plain `anthropic-compatible-*` starts with no static `anthropic-beta`, and uses `applyClientAnthropicBeta(..., { seedWhenAbsent: true, model, body })` (`executors/default.ts:661-665`, `anthropicHeaders.ts:405-426`) to forward only allowlisted betas from `FORWARDABLE_CLIENT_BETAS` (`anthropicHeaders.ts:292-323`), plus `mid-conversation-system-2026-04-07` if opted in (`anthropicHeaders.ts:209,414-417`).
    - Dynamic `skills-2025-10-02` is appended/removed by `maybeAppendSkillsBeta` / `syncSkillsBeta` strictly when `code_execution` tool is present (`anthropicHeaders.ts:156-206`, `executors/base.ts:1020`).
    - `normalizeAnthropicHeaderVariants` collapses case-variant `anthropic-version`/`Anthropic-Version` and `anthropic-beta`/`Anthropic-Beta` duplicates so Undici does not join them (`anthropicHeaders.ts:474-499`, `executors/default.ts:670`).
  - **Identity Scrubbing on Official API-Key Path:** When `isOfficialAnthropicApiKeyRequest` is true (`executors/base.ts:939-944`, `executors/base/anthropicApiKeyIdentity.ts:10-24`), `BaseExecutor.execute` strips CC identity headers (`x-app`, `anthropic-dangerous-direct-browser-access`, `claude-code-20250219` beta via `stripClaudeCodeIdentityHeaders` at `anthropicHeaders.ts:446-465`, `executors/base.ts:1596`) and strips CC billing/sentinel system lines via `stripClaudeCodeSystemIdentity` (`executors/base/anthropicApiKeyIdentity.ts:54-67`, `executors/base.ts:1571`).

- **Model List Source**
  - Static catalog in `RegistryEntry.models[]` (`registry/anthropic/index.ts:18-129`).
  - Live discovery/validation: best-effort `GET /models` (`addModelsSuffix(baseUrl)` or `joinBaseUrlAndPath(baseUrl, psd.modelsPath || "/models")` with `x-api-key` + `anthropic-version: 2023-06-01`), falling back to authoritative `POST /messages` (`max_tokens: 1`) probe because `/models` is non-standard across Anthropic proxies (`src/lib/providers/validation/anthropicFormat.ts:38-131,248-298`; Claude OAuth models headers in `src/lib/providerModels/claudeModelsHeaders.ts:3-26`).

- **Executor Class**
  - `DefaultExecutor` (`OmniRoute/open-sse/executors/default.ts:175-1223`) extending `BaseExecutor` (`OmniRoute/open-sse/executors/base.ts:347-1973`).

- **Translator Format ID**
  - `FORMATS.CLAUDE` (`"claude"`, `OmniRoute/open-sse/translator/formats.ts:6`).
  - Request translators: `openaiToClaudeRequest` (`translator/request/openai-to-claude.ts:1079`) and `claudeToOpenAIRequest` (`translator/request/claude-to-openai.ts:858`), plus `prepareClaudeRequest` (`translator/index.ts:785-792`).
  - Response translators: `claudeToOpenAIResponse` (`translator/response/claude-to-openai.ts:521`), `openaiToClaudeResponse` (`translator/response/openai-to-claude.ts:964`), `geminiToClaudeResponse` (`translator/response/gemini-to-claude.ts:534-535`).
  - Same-format `claude` -> `claude` passthrough skips OpenAI round-trip (`handlers/chatCore.ts:2400,2520-2535`).

- **Streaming Quirks**
  - `DefaultExecutor.transformRequest` strips `stream_options` for `anthropic-compatible-*` (`executors/default.ts:900-905`).
  - `injectThinkingSignature` (`open-sse/utils/stream.ts:2204`, `open-sse/utils/streamHelpers.ts:557-572`): if `RegistryEntry.ensureThinkingSignature === true`, injects `signature: ""` on `content_block_start` for `thinking` blocks that omit `signature` before `signature_delta` arrives.
  - `shouldAbortEmptyClaudeStream` (`open-sse/utils/streamClaudeEmptyBody.ts:29-44`, `utils/stream.ts:2225-2233`): aborts partial/truly empty Claude SSE streams (no `content_block` and no clean `end_turn`/`stop_sequence`/`refusal` stop) so fallback can recover.
  - `claudeToOpenAIResponse` (`translator/response/claude-to-openai.ts:81-260`):
    - Combines `message_start.usage.input_tokens + cache_read_input_tokens` into `prompt_tokens` (`lines 117-127`).
    - Defers `</think>` close tag until first `text_delta` or `message_delta` finish so tool-only turns are not corrupted (`lines 177-184,242-253`).
    - Synthesizes `arguments: "{}"` on `content_block_stop` for zero-arg `tool_use` blocks (`lines 254-260`).
    - Emits `event: ping\ndata: {"type":"ping"}\n\n` for Claude-format SSE heartbeats (`utils/sseHeartbeat.ts:69-70,85-86`).
  - `finalizeClaudeBodyConstraints` (`executors/base.ts:1533-1535`, `services/claudeCodeConstraints.ts:44-48`) hoists leading system messages, pins `temperature: 1` and removes `top_p` when `thinking` is `enabled`/`adaptive` (`lines 25-41`), and strips `thinking` if `tool_choice` forces a tool (`lines 185-197`).

---

### 1.3 Archetype C — Claude-Code-Compatible (`claude` / `cc` OAuth, `anthropic-compatible-cc-*`, & `CC_WIRE_IMAGE_BUILTINS`)

This archetype emulates the official **Claude Code CLI** wire image (headers, header/body ordering, system prompt billing header + sentinel, `metadata.user_id`, tool remapping/cloaking, and `cch` xxHash64 body signing). It applies to:
1. Native `claude` (`alias: "cc"`, `authType: "oauth"`) when using OAuth (`sk-ant-oat*`) or a Claude Code client (`executors/base.ts:1107-1127`).
2. Dynamic `anthropic-compatible-cc-*` relay nodes (`services/claudeCodeCompatible.ts:46-48`, `services/provider.ts:30,43-50`).
3. Built-in wire-image adopters in `CC_WIRE_IMAGE_BUILTINS` (currently `agentrouter`, `services/ccWireImageBuiltins.ts:18-26`, `registry/agentrouter/index.ts:4-50`).

- **Registry / Constant Files**
  - Registry entries: `OmniRoute/open-sse/config/providers/registry/claude/index.ts:13-178` (`id: "claude"`, `alias: "cc"`), `OmniRoute/open-sse/config/providers/registry/agentrouter/index.ts:4-50`.
  - Static CLI headers & constants: `OmniRoute/open-sse/config/providers/shared.ts:963-980` (`getClaudeCliHeaders()`), `OmniRoute/open-sse/config/constants.ts:137` (`CLAUDE_SYSTEM_PROMPT`), `OmniRoute/open-sse/config/constants.ts:156-159` (`OAUTH_ENDPOINTS.anthropic`).
  - Version pins & identity: `OmniRoute/src/shared/constants/claudeCodeClient.ts:24-29,98-209` (`CLAUDE_CODE_CLIENT_VERSION = "2.1.280"`, `BUILD_REVISION = "1e2"`, `SDK_PACKAGE_VERSION = "0.112.1"`, `RUNTIME_VERSION = "v26.3.0"`), `OmniRoute/open-sse/config/cliVersions.ts:14-114`, `OmniRoute/open-sse/config/claudeCodeCompatibleIdentity.ts:9-40`, `OmniRoute/open-sse/executors/claudeIdentity.ts:26-349`.
  - Fingerprints & field ordering: `OmniRoute/open-sse/config/cliFingerprints.ts:64-142,319-407` (`CLI_FINGERPRINTS["claude"]`, `CLI_FINGERPRINTS["claude-code-compatible"]`, `isCliCompatEnabled` always `true` for CC-compatible at `line 391`).
  - CC bridge, CCH signing, constraints, & system transforms: `OmniRoute/open-sse/services/claudeCodeCompatible.ts:46-392`, `OmniRoute/open-sse/services/claudeCodeCompatibleBeta.ts:1-23`, `OmniRoute/open-sse/services/claudeCodeCCH.ts:1-152`, `OmniRoute/open-sse/services/claudeCodeConstraints.ts:1-365`, `OmniRoute/open-sse/services/systemTransforms.ts:147-170`.

- **Base URL(s)**
  - Native `claude`: `https://api.anthropic.com/v1/messages?beta=true` (`registry/claude/index.ts:18-19`, `executors/default.ts:408-412`).
  - Built-in `agentrouter`: `https://agentrouter.org/v1/messages` + `?beta=true` when using CC protocol (`registry/agentrouter/index.ts:9`, `executors/default.ts:413-416`, `services/provider.ts:318-323`).
  - Dynamic `anthropic-compatible-cc-*`: `requireCompatibleBaseUrl` (`executors/default.ts:201-210`) joined via `joinClaudeCodeCompatibleUrl(baseUrl, customPath || "/v1/messages?beta=true")` (`services/claudeCodeCompatible.ts:47,146-148`).

- **Auth Header Style**
  - Native `claude` (`authType: "oauth"`): OAuth `Authorization: Bearer <accessToken>` (`sk-ant-oat*`), or `x-api-key` if an API key is supplied (`executors/default.ts:524-542`, `executors/base.ts:1117-1120`).
  - Dynamic `anthropic-compatible-cc-*`: `Authorization: Bearer <apiKey || accessToken>` (`services/claudeCodeCompatible.ts:175`, `executors/default.ts:571-576`).
  - Built-in `CC_WIRE_IMAGE_BUILTINS` (`agentrouter`): deletes `Authorization` and uses the registry's `authHeader` (`x-api-key`) (`executors/default.ts:577-580`, `executors/base.ts:1421-1430`, `services/provider.ts:395-405`).

- **Required Static / Dynamic Headers & Wire-Body Identity**
  - **Static & Stainless SDK Fingerprint Headers** (`services/claudeCodeCompatible.ts:163-194`, `executors/base.ts:1392-1433`, `config/anthropicHeaders.ts:538-549`):
    - `anthropic-version`: `"2023-06-01"`
    - `anthropic-dangerous-direct-browser-access`: `"true"`
    - `x-app`: `"cli"`
    - `User-Agent`: `claude-cli/<version> (external, cli)` (native `claude`) or `claude-cli/<version> (external, sdk-cli)` (CC bridge) (`src/shared/constants/claudeCodeClient.ts:207-209`)
    - `X-Stainless-Lang`: `"js"`, `X-Stainless-Runtime`: `"node"`, `X-Stainless-Package-Version`: `"0.112.1"`, `X-Stainless-Runtime-Version`: `"v26.3.0"` (CC bridge) or host `process.version` / pin, `X-Stainless-OS` (`MacOS`/`Linux`/`Windows`), `X-Stainless-Arch` (`arm64`/`x64`), `X-Stainless-Retry-Count`: `"0"`, `X-Stainless-Timeout`: `"600"` (or `getStainlessTimeoutSeconds()`).
    - `Accept`: `"application/json"` on native Claude wire image (`base.ts:1364-1365,1393`); `"text/event-stream"` when `stream=true` in `buildClaudeCodeCompatibleHeaders` (`claudeCodeCompatible.ts:174`).
    - `accept-encoding`: `"gzip, deflate, br, zstd"`.
  - **Dynamic Per-Request / Per-Account Identity Headers & Fields**:
    - `X-Claude-Code-Session-Id`: `<uuid>` matching `metadata.user_id.session_id` (`claudeIdentity.ts:101-107`, `services/claudeCodeCompatible.ts:192,212-221`).
    - `x-client-request-id`: random UUID per attempt (`executors/base.ts:1416`).
    - `anthropic-beta`:
      - Native `claude` / vanilla CC-compatible: computed dynamically per request shape via `selectBetaFlags(tb, null, clientAnthropicBeta)` merged with `mergeClientAnthropicBeta` (`executors/claudeIdentity.ts:379-481`, `executors/base.ts:1398-1408`).
      - Configured `anthropic-compatible-cc-*` (`providerSpecificData.requestDefaults`): `resolveClaudeCodeCompatibleAnthropicBeta` emits `"claude-code-20250219,interleaved-thinking-2025-05-14,effort-2025-11-24"` + optional `"redact-thinking-2026-02-12"` (`services/claudeCodeCompatibleBeta.ts:1-23`), plus `context-1m-2025-08-07` if `context1m: true` and not native 1M (`executors/base.ts:968-974`), plus `skills-2025-10-02` if `code_execution` tool is present (`executors/base.ts:1020`).
  - **Wire-Body Identity & Signing**:
    - `system[0]`: `{ type: "text", text: "x-anthropic-billing-header: cc_version=<ver>.<rev>; cc_entrypoint=cli; cch=00000;" }` (`executors/base.ts:1324-1338`).
    - `system[1]`: `{ type: "text", text: "You are Claude Code, Anthropic's official CLI for Claude." }` (`executors/base.ts:1325,1337`).
    - `metadata.user_id`: JSON-stringified `{"device_id":"<64-hex>","account_uuid":"<uuid>","session_id":"<uuid>"}` (`executors/claudeIdentity.ts:271-281`, `executors/base.ts:1358-1362`).
    - **CCH Signing:** `signRequestBody(bodyString)` hashes `hashView(bodyString)` (emptying `"model":"..."` values and stripping numeric `"max_tokens"`) with `xxHash64(..., 0x4d659218e32a3268n) & 0xFFFFFn` to replace `cch=00000;` with a 5-char lowercase hex token (`services/claudeCodeCCH.ts:123-150`, `executors/base.ts:1591-1593`).
    - **Header & Body Key Ordering:** `applyFingerprint` enforces exact `CLI_FINGERPRINTS` key order for headers and top-level JSON body keys (`config/cliFingerprints.ts:64-142,319-359`, `executors/base.ts:1575-1585`).

- **Model List Source**
  - Native `claude`: static catalog in `OmniRoute/open-sse/config/providers/registry/claude/index.ts:29-177`; live discovery uses `buildClaudeModelsHeaders` (`src/lib/providerModels/claudeModelsHeaders.ts:3-26`) with `Authorization: Bearer`, `anthropic-beta: oauth-2025-04-20`, and `User-Agent: claude-cli/<ver> (external, cli)`.
  - `anthropic-compatible-cc-*`: validation/discovery probes `joinClaudeCodeCompatibleUrl(baseUrl, psd.modelsPath || "/models")` (`services/claudeCodeCompatible.ts:48`, `src/lib/providers/validation/anthropicFormat.ts:313-325`) using `buildClaudeCodeCompatibleHeaders`, falling back to a streaming `buildClaudeCodeCompatibleValidationPayload` probe on `chatPath` (`anthropicFormat.ts:338-354`).
  - `agentrouter`: `passthroughModels: true` + seed models (`registry/agentrouter/index.ts:34-49`).

- **Executor Class**
  - `DefaultExecutor` (`OmniRoute/open-sse/executors/default.ts:175-1223`) + `BaseExecutor` (`OmniRoute/open-sse/executors/base.ts:1107-1600`), orchestrated with `chatCore/claudeCodeBridgeBody.ts` (`lines 25-158`) and `services/claudeCodeCompatible.ts`.

- **Translator Format ID**
  - Wire format is `FORMATS.CLAUDE` (`"claude"`, `OmniRoute/open-sse/translator/formats.ts:6`).
  - Note: For `CC_WIRE_IMAGE_BUILTINS` like `agentrouter`, `alternateFormats` allows switching per-connection `targetFormat` to `"openai"` or `"openai-responses"`, which bypasses the CC bridge (`handlers/chatCore/agentRouterProtocol.ts:10-24`, `executors/base.ts:498-502`).
  - CC bridge body construction (`handlers/chatCore/claudeCodeBridgeBody.ts:79-157`): if `sourceFormat === "claude"` and `isClaudeCodeSemanticPassthrough`, preserves Claude messages; if `sourceFormat !== "openai"`, translates to `openai` intermediate first, then `buildClaudeCodeCompatibleRequest` (`services/claudeCodeCompatible.ts:223-314`) builds the final Claude-shaped body (`max_tokens` default `64000`).

- **Streaming Quirks**
  - **Always-Stream Upstream:** `chatCore.ts:2415` sets `upstreamStream = stream || isClaudeCodeCompatible || providerRequiresStreaming`. Even when the downstream client asks for `stream: false`, OmniRoute sends `stream: true` upstream to CC-compatible relays and accumulates the SSE stream back into a JSON response (`chatCore.ts:2409-2415`, `handlers/chatCore/nonStreamingResponse.ts:421`).
  - **Tool-Name Remapping & Cloaking:** `remapToolNamesInRequest` & `cloakThirdPartyToolNames` rename third-party tool names on the way out and store a non-enumerable `_toolNameMap` (re-attached across `parseSerializedBody` at `executors/base.ts:1613-1641`) so `stream.ts:2235-2239` (`restoreClaudePassthroughToolUseName`) and `claude-to-openai.ts:154` restore original tool names in SSE chunks.
  - **1-hour Cache Control Defaulting & Limit:** `normalizeCacheControlTtl` (`services/claudeCodeConstraints.ts:327-365`, `executors/base.ts:1339`) defaults missing TTL to `"1h"` (unless `"5m"` already appears) and enforces max 4 `cache_control` breakpoints (`claudeCodeConstraints.ts:199-276`).
  - **Claude Usage Wall & Slow Lane:** `ClaudeUsageLimitGuard` handles `anthropic-usage-limit: slow` header negotiation and automatic retry on the same account (`executors/base.ts:809,1606,1867-1876`).

---

## 2. Concrete Redacted Samples (One Per Archetype)

### 2.1 Archetype A — OpenAI-Compatible Sample (`openai-compatible-chat-*` / `anyapi`)

```json
{
  "id": "openai-compatible-chat-00000000-0000-0000-0000-000000000001",
  "alias": "custom-openai",
  "archetype": "openai-compatible",
  "format": "openai",
  "executor": "default",
  "baseUrl": "https://api.example-llm.test/v1",
  "chatPath": "/chat/completions",
  "modelsPath": "/models",
  "authType": "apikey",
  "authHeader": "bearer",
  "passthroughModels": true,
  "providerSpecificData": {
    "apiType": "chat",
    "baseUrl": "https://api.example-llm.test/v1",
    "chatPath": "/chat/completions",
    "modelsPath": "/models",
    "customUserAgent": "ZRoute-Gateway/1.0",
    "customHeaders": {
      "X-Workspace-Id": "ws_redacted"
    },
    "disableStreamOptions": false
  },
  "credentials": {
    "apiKey": "sk-proj-[REDACTED]"
  }
}
```

### 2.2 Archetype B — Anthropic Sample (`anthropic`)

```json
{
  "id": "anthropic",
  "alias": "anthropic",
  "archetype": "anthropic",
  "format": "claude",
  "executor": "default",
  "baseUrl": "https://api.anthropic.com/v1/messages",
  "urlSuffix": "?beta=true",
  "authType": "apikey",
  "authHeader": "x-api-key",
  "defaultContextLength": 200000,
  "headers": {
    "Anthropic-Version": "2023-06-01",
    "Anthropic-Beta": "interleaved-thinking-2025-05-14,context-management-2025-06-27,prompt-caching-scope-2026-01-05,advanced-tool-use-2025-11-20,effort-2025-11-24,structured-outputs-2025-12-15,fast-mode-2026-02-01,redact-thinking-2026-02-12,token-efficient-tools-2026-03-28,advisor-tool-2026-03-01,extended-cache-ttl-2025-04-11,cache-diagnosis-2026-04-07,code-execution-2025-08-25"
  },
  "credentials": {
    "apiKey": "sk-ant-api03-[REDACTED]"
  }
}
```

### 2.3 Archetype C — Claude-Code-Compatible Sample (`anthropic-compatible-cc-*`)

```json
{
  "id": "anthropic-compatible-cc-00000000-0000-0000-0000-000000000002",
  "alias": "cc-relay",
  "archetype": "claude-code-compatible",
  "format": "claude",
  "executor": "default",
  "authType": "apikey",
  "authHeader": "bearer",
  "forceStream": true,
  "providerSpecificData": {
    "baseUrl": "https://cc-relay.example.test",
    "chatPath": "/v1/messages?beta=true",
    "modelsPath": "/models",
    "ccSessionId": "11111111-2222-4333-8444-555555555555",
    "requestDefaults": {
      "context1m": true,
      "redactThinking": false,
      "summarizeThinking": false
    }
  },
  "credentials": {
    "apiKey": "cr_live_[REDACTED]"
  }
}
```

---

## 3. Required Fields for `contracts/registry/provider.schema.json`

| Section | Field | Type / Enum | Purpose & OmniRoute Source Mapping |
|---|---|---|---|
| **Identity** | `id` | `string` (slug / prefix pattern) | Canonical provider ID (`RegistryEntry.id`, `shared.ts:148`). |
| | `alias` | `string` (optional) | Public model-prefix alias e.g. `cc` (`RegistryEntry.alias`, `shared.ts:149`). |
| | `archetype` | `"openai-compatible" \| "anthropic" \| "claude-code-compatible"` | Selects Go executor behavior + wire-image rules (`default.ts`, `claudeCodeCompatible.ts`). |
| | `format` | `"openai" \| "openai-responses" \| "claude"` | Primary translator wire format (`FORMATS`, `formats.ts:2-13`, `shared.ts:150`). |
| | `alternateFormats` | `array<{ format, baseUrl, chatPath?, authHeader?, headers?, urlSuffix?, label }>` | Per-connection protocol switch (`alternateFormats.ts:15-36`, `shared.ts:344`). |
| **Endpoints** | `baseUrl` / `baseUrls` | `string` / `string[]` | Default upstream URL(s) (`shared.ts:152-153`). |
| | `requiresCustomBaseUrl` | `boolean` | Enforces `requireCompatibleBaseUrl` for custom nodes (`providerRegistry.ts:341-350`). |
| | `chatPath` | `string` (optional) | Default path appended to base URL (`/chat/completions`, `/responses`, `/messages`, `/v1/messages?beta=true`) (`default.ts:192-212`). |
| | `responsesBaseUrl` | `string` (optional) | Alternate Responses endpoint (`shared.ts:158`). |
| | `messagesUrl` | `string` (optional) | Alternate Anthropic Messages endpoint (`shared.ts:174`). |
| | `urlSuffix` | `string` (optional) | Query suffix e.g. `?beta=true` (`shared.ts:175`). |
| | `modelsUrl` / `modelsPath` | `string` | Live catalog discovery endpoint/path (`shared.ts:197`, `validation/anthropicFormat.ts:256,313`). |
| | `testKeyModelsUrl` | `string` (optional) | Auth-only validation endpoint when `/models` is public (`shared.ts:157`). |
| **Auth** | `authType` | `"apikey" \| "oauth" \| "none"` | Credential category & resilience profile (`shared.ts:177`, `providerRegistry.ts:304-308`). |
| | `authHeader` | `"bearer" \| "x-api-key" \| "key" \| "x-goog-api-key" \| "api-key"` | Primary auth header style (`shared.ts:178`, `default.ts:622-632`). |
| | `dualBearerFallbackOnNonOfficial` | `boolean` | Emit `Authorization: Bearer` alongside `x-api-key` when `baseUrl` is non-official (`default.ts:535-539,599-605`). |
| | `anonymousApiKey` | `string` (optional) | Fallback token when credential is absent (`shared.ts:259`). |
| | `oauth` | `{ clientIdEnv?, tokenUrl?, refreshUrl?, authUrl? }` | OAuth endpoints & env var bindings (`RegistryOAuth`, `shared.ts:133-143`). |
| **Headers & Wire Image** | `headers` | `Record<string, string>` | Static upstream headers (e.g. `anthropic-version`, `HTTP-Referer`) (`shared.ts:180-181`). |
| | `allowCustomHeaders` | `boolean` | Permit `providerSpecificData.customHeaders` (with hop-by-hop/auth denylist) (`default/customHeaders.ts:46-57`). |
| | `stripStainlessHeaders` | `boolean` | Strip `X-Stainless-*` & normalize SDK `User-Agent` (`executors/base/headers.ts:93-119`). |
| | `anthropicBeta` | `{ static?: string[], clientAllowlist?: string[], seedWhenAbsent?: boolean, skillsBetaGate?: boolean }` | Static betas, client beta forwarding allowlist, and `skills-2025-10-02` gate (`anthropicHeaders.ts:17-42,156-206,292-323,405-426`). |
| | `claudeCodeWireImage` | `{ enabled: boolean, entrypoint?: "cli" \| "sdk-cli", cchSigning?: boolean, injectBillingHeader?: boolean, injectSentinel?: boolean, injectMetadataUserId?: boolean, cloakTools?: boolean, stripOfficialApiKeyIdentity?: boolean, headerOrder?: string[], bodyFieldOrder?: string[] }` | Declarative switch for CC fingerprint, billing/sentinel blocks, `metadata.user_id`, xxHash64 `cch` signing, and key ordering (`cliFingerprints.ts:64-142`, `claudeCodeCCH.ts`, `base.ts:1122-1600`, `anthropicApiKeyIdentity.ts`). |
| **Request / Body Quirks** | `requestDefaults` | `Record<string, unknown>` | Default request params (`shared.ts:182`, `requestDefaults.ts`). |
| | `modelIdPrefix` / `acceptedModelIdPrefixes` | `string` / `string[]` | Prefix prepended before upstream dispatch (`shared.ts:199-205`). |
| | `toolNameMaxLength` | `number` (optional) | Truncate/alias tool names (e.g. `64` for OpenAI) (`shared.ts:235`). |
| | `unsupportedParams` | `string[]` (optional) | Provider-wide stripped parameters (`shared.ts:270`). |
| | `downgradeJsonSchema` | `boolean` | Rewrite `response_format: json_schema` -> `json_object` + prompt (`default.ts:694-747`). |
| | `requiresPlainStringContent` | `boolean` | Collapse single-text-part arrays to plain string (`shared.ts:278`). |
| | `strictChatHistory` | `boolean` | Coalesce/repair tool-call history (`shared.ts:295`). |
| | `requiresReasoningContentEcho` | `boolean` | Echo `reasoning_content` placeholder on thinking turns (`shared.ts:170`). |
| | `bodyStringReplacements` | `Array<[string, string]>` | Literal string replacements on outgoing body (`shared.ts:306`). |
| **Streaming & Resilience** | `forceStream` | `boolean` | Always send `stream: true` upstream & accumulate JSON when client requests non-streaming (`shared.ts:243`, `chatCore.ts:2415`). |
| | `injectStreamIncludeUsage` | `boolean` | Inject `stream_options: { include_usage: true }` on OpenAI streaming (`default.ts:920-928`). |
| | `stripStreamOptions` | `boolean` | Strip `stream_options` (Anthropic/Responses) (`default.ts:900-905,946-953`). |
| | `ensureThinkingSignature` | `boolean` | Inject empty `signature: ""` on Claude `thinking` `content_block_start` (`shared.ts:312`, `streamHelpers.ts:557-572`). |
| | `timeoutMs` / `fetchStartTimeoutCapMs` | `number` | Header-wait timeouts (`shared.ts:208,213`). |
| | `naiveResetTimezone` / `trustUpstreamResetDate` | `string` / `boolean` | 429 reset timestamp parsing (`shared.ts:318,338`). |
| **Model Catalog** | `passthroughModels` | `boolean` | Accept arbitrary model IDs & isolate 404s per-model (`shared.ts:214`). |
| | `liveCatalogAuthoritative` | `boolean` | Whether live `/models` discovery overrides static `models[]` (`shared.ts:223`). |
| | `defaultContextLength` / `defaultContextLengthAuthoritative` | `number` / `boolean` | Default context window (`shared.ts:225,233`). |
| | `models` | `array<{ id, name, aliases?, targetFormat?, contextLength?, maxInputTokens?, maxOutputTokens?, toolCalling?, supportsReasoning?, alwaysReasons?, supportedThinkingEfforts?, supportsXHighEffort?, supportsVision?, unsupportedParams?, strip?, interleavedField?, timeoutMs? }>` | Per-model capability & routing overrides (`RegistryModel`, `shared.ts:50-119`). |
