# OmniRoute TS Phase 5 Translator Parity Spec (HEAD `32024af0`)

Source repository: `/home/zuxler/Guest Folder/_OMNIROUTE REWRITE/OmniRoute` (branch `mine`, HEAD `32024af058`).
All behaviors below are derived directly from the TypeScript reference with exact `file:line` citations.

---

## 1. OpenAI -> Anthropic (Request) & Anthropic -> OpenAI (Response)

### 1.1 Request: OpenAI -> Claude (`open-sse/translator/request/openai-to-claude.ts`)
- **`system` / `developer` messages**:
  - `msg.role === "system" || msg.role === "developer"` extracted into `systemParts[]` via `normalizeContentToString(msg.content)`, skipping empty text to avoid Anthropic 400 (`openai-to-claude.ts:299-306,146-157`).
  - `response_format` (`json_schema` / `json_object`) appends strict JSON instruction strings to `systemParts` (`openai-to-claude.ts:562-574`).
  - `systemParts.join("\n")` is placed in `{ type: "text", text, cache_control }` (`claudeHelper.ts:521-528`), merged after any existing `body.system` (`openai-to-claude.ts:580-600`).
  - Empty-messages guard: if `result.messages.length === 0`, synthesizes `[{ role: "user", content: [{ type: "text", text: "." }] }]` (`openai-to-claude.ts:614-616`).
- **`tool_calls` -> `tool_use` & `tools[]`**:
  - Assistant `msg.tool_calls` (`tc.type === "function"`): skips empty `tc.function?.name`; sanitizes `tc.id` via `sanitizeToolId` (`[^a-zA-Z0-9_-]` -> `_`, or `tool_<uuid>`); parses arguments with `parseToolInput` (non-object/invalid -> `{}`) (`openai-to-claude.ts:167,813-830,993-997`; `schemaCoercion.ts:522-526`).
  - `tools[]` unwrapped via `unwrapOpenAIToolDefinition` (`{type:"function",function}`, bare `{function}`, `{type:"custom",custom}`) (`openai-to-claude.ts:436-459`; `unwrapToolDefinition.ts:20-23`).
  - `input_schema` ensures `properties: {}` when `type === "object"` and flattens root `anyOf`/`oneOf`/`allOf` (`openai-to-claude.ts:462-473`; `schemaCoercion.ts:767-800`). Preserves `strict: true` (`openai-to-claude.ts:481`).
  - Assistant turn with `tool_use` forces a turn boundary (`flushCurrentMessage()`, `openai-to-claude.ts:399-401`).
  - If `!result.tools?.length` but history contains `tool_use`, declares stub tools and sets `tool_choice: { type: "none" }` (`openai-to-claude.ts:540-557`).
- **`tool` role / `tool_result`**:
  - Resolves `tool_use_id` via `resolveToolResultId(rawId, pendingToolUseIds)` (sanitizes truthy ID; shifts oldest pending ID if missing; drops if none) (`openai-to-claude.ts:654-656,695-699`; `sanitizeToolResultId.ts:8-28`).
  - Strips empty text blocks (`stripEmptyTextBlocks`, `105-134`), hoists nested `cache_control` onto `tool_result` (`hoistNestedToolResultCacheControl`, `86-103,665-679,706-716`), defaults `is_error: false` (`676,715`).
  - `enforceToolResultAdjacency` attaches each result immediately after its issuing assistant turn in `tool_use` order; genuine orphans become `[Unpaired tool result <id>]` user text (`toolResultAdjacency.ts:13-113`; `claudeToolResultText.ts:8-16`).
- **`tool_choice`**:
  - `allowed_tools` narrows `result.tools`; `"auto"` -> `{type:"auto"}`, `"none"` -> `{type:"none"}`, `"required"` -> `{type:"any"}`, `{type:"function",function:{name}}` -> `{type:"tool", name}` (`openai-to-claude.ts:491-522,930-979`).
  - `parallel_tool_calls === false` sets `disable_parallel_tool_use: true` on `result.tool_choice` (synthesizing `{type:"auto"}` if unset, unless `type === "none"`) (`527-535`).
  - Forced `tool_choice` (other than `"auto"`/`"none"`) deletes `result.thinking` (`249-250`).
- **Sampling & `max_tokens`**:
  - `max_tokens` adjusted (`adjustMaxTokens`, `188`) and fitted via `fitThinkingToMaxTokens` (`258-270`).
  - Drops `temperature` when `result.thinking` is active (`210-215,279-285`).

### 1.2 Response: Claude -> OpenAI (`open-sse/handlers/responseTranslator.ts:653-791`, `open-sse/translator/response/claude-to-openai.ts:74-518`)
- **Non-stream**:
  - `text` -> `message.content`; `thinking` -> `message.reasoning_content`; `tool_use` -> `message.tool_calls` (`arguments: JSON.stringify(block.input || {})`).
  - `finish_reason`: `end_turn`/`stop_sequence` -> `"stop"`, `max_tokens`/`model_context_window_exceeded` -> `"length"`, `tool_use` -> `"tool_calls"`, `refusal` -> `"content_filter"` (`finishReason.ts:47-54,134-157`).
  - `usage`: `prompt_tokens = input_tokens + cache_read_input_tokens`; `completion_tokens = output_tokens`; `cache_creation_input_tokens` excluded from `prompt_tokens` (`responseTranslator.ts:753-787`).
- **SSE**:
  - `message_start`: emits `{ role: "assistant" }` delta, records `startUsage`.
  - `content_block_start`: `thinking` -> `{ reasoning_content: "" }`; `redacted_thinking` -> silent; `tool_use` -> `tool_calls: [{ index, id, type: "function", function: { name, arguments: "" } }]`.
  - `content_block_delta`: `text_delta` -> flushes deferred `</think>` unless `suppressThinkClose`, emits `content`; `thinking_delta` -> `reasoning_content`; `signature_delta` -> stored silently; `input_json_delta` -> `tool_calls[index].function.arguments`.
  - `content_block_stop`: on `thinking` sets `pendingThinkClose = true`; on zero-arg `tool_use` (no `input_json_delta` received) emits `{ arguments: "{}" }` (`claude-to-openai.ts:256-264`).
  - `message_delta`: flushes `</think>` only if `toolCalls.size === 0` (`355-361`), maps `stop_reason` -> `finish_reason`, emits final chunk with `usage`, sets `finishReasonSent = true`.
  - `message_stop`: fallback final chunk if `!finishReasonSent` (`437-494`).

---

## 2. Anthropic -> OpenAI (Request) & OpenAI -> Anthropic (Response)

### 2.1 Request: Claude -> OpenAI (`open-sse/translator/request/claude-to-openai.ts`)
- **`system`**: strips leading `x-anthropic-billing-header:...\n` (`27-30`), joins `.text` with `"\n"` (`225-260`). Mid-conversation `role: "system"` demoted to `role: "user"` (`304-316`).
- **Messages (`614-833`)**:
  - `thinking` -> `reasoning_content`; `tool_use` -> `tool_calls[]` (`arguments: JSON.stringify(input || {})`, `694-704`).
  - `tool_result` -> `role: "tool"` (`tool_call_id: block.tool_use_id`); prepends `"[tool_error: true]\n"` if `is_error === true` (`760-764`); lifts nested `image` blocks to trailing `user` message (`711-753`).
  - `regroupToolMessages` (`462-512`) moves `role:"tool"` immediately after issuing assistant (dropping orphans); `fixMissingToolResponses` (`515-548`) inserts `"[No response received]"` for unanswered calls.
- **`tools` & `tool_choice`**:
  - Regular tools -> `{ type: "function", function: { name, description: desc || "", parameters } }` (`375-393`).
  - `tool_choice`: `"auto"` -> `"auto"`, `"none"` -> `"none"`, `"any"` -> `"required"`, `{type:"tool",name}` -> `{type:"function",function:{name}}` (`836-855`); `disable_parallel_tool_use: true` -> `parallel_tool_calls: false` (`409-411`).

### 2.2 Response: OpenAI -> Claude (`responseTranslator.ts:889-1046`, `open-sse/translator/response/openai-to-claude.ts:420-964`)
- **Non-stream**:
  - `reasoning_content` -> `{ type: "thinking", thinking, signature: "" }`; if `requestedThinking === false` and reasoning-only (no `content`/`refusal`), emits reasoning as `text` block (`919-958`).
  - `tool_calls` -> `tool_use` (`id: sanitizeToolId`, `input: parseToolUseInput`, `{}` on empty, `965-980`).
  - `stop_reason`: mapped from `finish_reason`, overridden to `"tool_use"` if `hasToolCalls && mappedStopReason === "end_turn"` (`982-987`).
  - `usage`: `input_tokens = max(0, prompt_tokens - cached_tokens)`, `output_tokens = completion_tokens`, `cache_read_input_tokens` set (`989-1032`).
- **SSE**:
  - `trackUsageFromChunk` (`340-379`) runs BEFORE `choices` guard so trailing `choices: [], usage: {...}` chunks are captured.
  - `message_start` emitted on first chunk with `choices[0]` (`457-490`).
  - Reasoning (`reasoning_content`) opens `thinking` block and emits `thinking_delta` unless `requestedThinking === false` (`525-543`), always accumulating `_reasoningAccum`.
  - Tool calls: **deferred `content_block_start`** (`#2077`, `732-751`) — if neither `id` nor `name` has arrived yet, buffers arguments until identity arrives, then emits `content_block_start` (`input: {}`) + buffered `input_json_delta`.
  - Finish (`803-958`): uses `state.claudeFinishEmitted` (never `state.finishReason`, `#5828`). Defers finish via `pendingClaudeFinishChoice` if `finish_reason` arrives without `usage` (`804-807,445-455`). Closes blocks, overrides `end_turn` -> `"tool_use"` when tool calls emitted, emits `message_delta` + `message_stop`. Early EOF emits Anthropic `error` event (`281-299`).

---

## 3. CC-Compatible (`claudeCodeCompatible.ts`, `claudeCodeConstraints.ts`, `forceStream`)

- **Stream accumulation (`forceStream`)**:
  - Providers with `forceStream: true` set `stream: true` on upstream wire (`forceStreamBody.ts:8-14`).
  - When client requested `stream: false`, gateway drains SSE up to terminal event (`message_stop` / `[DONE]`) and assembles into a single JSON response (`nonStreamingResponseBody.ts:31-120`, `sseParser.ts:384-591`).
- **Constraints (`claudeCodeConstraints.ts`, `claudeCodeCompatible.ts`)**:
  - `enforceThinkingTemperature`: if `thinking.type` is `"enabled"`/`"adaptive"`, pins `temperature = 1` and deletes `top_p` (`claudeCodeConstraints.ts:25-41`).
  - `disableThinkingIfToolChoiceForced`: deletes `thinking` when `tool_choice` is `"any"` or `{type:"any"|"tool"}` (`185-197`).
  - `fixToolPairs` + `fixToolAdjacency` + `stripTrailingAssistantOrphanToolUse` (`claudeCodeCompatible.ts:360-371`).
  - Wire identity, headers, billing block, sentinel, and CCH xxHash64 signature remain driven strictly from `contracts/registry/providers/claude-code-compatible.json`.

---

## 4. OpenAI Responses API (`/v1/responses`)

- **Request (`open-sse/translator/request/openai-responses.ts` & `toResponses.ts`)**:
  - `input`: `null`/`undefined` -> `[]`; bare string -> user `message` (`input_text`) (`responsesInputNormalization.ts:170-175`).
  - `instructions` <-> leading `system` message (`openai-responses.ts:363-365`, `toResponses.ts:274-284`).
  - Items: `message` (`input_text`/`output_text`/`refusal`/`input_image`/`input_file`), `function_call` <-> `tool_calls`, `function_call_output` <-> `role: "tool"`, `reasoning` <-> `reasoning_content`.
  - `clampCallId`: IDs >64 chars deterministically truncated to `id[:55] + "_" + sha256(id)[:8]` (`helpers.ts:41-48`).
  - Orphan `function_call_output` -> `[Unpaired tool result <id>]` user message for Chat (`openai-responses.ts:929-944`), or dropped/repaired in `toResponses.ts:167-238`.
  - `tools`: `function`, `web_search*`, `tool_search*` (`openai-responses.ts:749-917`).
- **SSE Lifecycle (`open-sse/translator/response/openai-responses.ts:215-1046`)**:
  - `sequence_number` monotonically increments per event (`eventEmitter.ts:5-12`).
  - `response.created` -> `response.in_progress` -> (`response.output_item.added` [reasoning] -> `response.reasoning_summary_part.added` -> `response.reasoning_summary_text.delta` -> `*.done` -> `response.output_item.done`) -> (`response.output_item.added` [message] -> `response.content_part.added` -> `response.output_text.delta` -> `*.done` -> `response.output_item.done`) -> (`response.output_item.added` [function_call] -> `response.function_call_arguments.delta` -> `response.function_call_arguments.done` -> `response.output_item.done`) -> `response.completed` (with trailing usage deferral `awaitingTrailingUsage` `#6906`).
- **Non-stream Response**: `{ id: "resp_...", object: "response", created_at, model, status: "completed"|"incomplete", output: [...], output_text?, usage? }` (`responseSanitizer.ts:1036-1097`).

---

## 5. Mandatory Edge Cases & Documented TS Quirks (Not Silently Mimicked)

1. **`cache_control` pruning mismatch (TS quirk)**:
   - `claudeCodeConstraints.ts:234-276` keeps the **first 4** breakpoints and deletes from the end, whereas `claudeHelper.ts:457-473` deletes the **earliest** excess breakpoints and keeps the **last 4**.
   - **ZRoute decision**: Standardize on `claudeHelper.ts` (**keep last 4**, deleting earliest excess markers across `system -> tools -> messages`), hoist nested `tool_result.content` `cache_control` onto `tool_result`, and skip `defer_loading: true` tools.
2. **`preserveCacheControl` ignored in `prepareClaudeCodeCompatibleBody` (TS bug)**:
   - `claudeCodeCompatible.ts:872` has `void preserveCacheControl;` and hardcodes `true`.
   - **ZRoute decision**: Honor `preserveCacheControl` consistently.
3. **Never fabricate `redacted_thinking` placeholders**:
   - `openai-to-claude.ts:784-789,865-870` & `claudeThinkingStore.ts:240-252` drop unsigned `thinking` and empty `redacted_thinking`, and do not fabricate `redacted_thinking` from `reasoning_content` on standard Anthropic targets.
4. **Anthropic `cache_creation_input_tokens` billing exclusion**:
   - `claude-to-openai.ts:309-313,395-427` folds `cache_read_input_tokens` into `prompt_tokens` and excludes `cache_creation_input_tokens` (`#2215`). ZRoute preserves this deliberately.
5. **Effort-variant formatting**:
   - Model suffix `-(low|medium|high|xhigh)` sets `reasoning_effort` when unset (`claudeEffortVariant.ts:82-105`).
   - `reasoning_effort` -> Claude `thinking` (`low: 1024`, `medium: 10240`, `high: 131072`, `xhigh: adaptive`) + `fitThinkingToMaxTokens` (`thinkingConfig.ts:18-119`, `thinkingBudget.ts:48-99`).
   - Claude -> OpenAI `reasoning_effort` priority: `output_config.effort` > `thinking.budget_tokens` buckets (`claude-to-openai.ts:53-92,414-443`).
6. **Deferred / inline tools**:
   - `tool_addition` blocks preserved for native Claude, hoisted to `tools[]` for non-Claude targets (`claudeDeferredTools.ts:25-131`).
   - `defer_loading: true` preserved on tool definitions (`openai-to-claude.ts:65,504`).
   - Zero-arg `tool_use` always emits `arguments: "{}"` (`claude-to-openai.ts:256-264`, `toolArguments.ts:21-37`).
