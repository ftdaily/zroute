# Handoff: Phase 5 Track A — Bidirectional Translator Parity (`w2:p3Y`)

Working directory: `/home/zuxler/Guest Folder/_OMNIROUTE REWRITE/ZRoute`
Language: **English only** for all new code, comments, and tests.

## Read First (Source of Truth — DO NOT MODIFY)
1. `docs/audit/translator-parity-spec.md` (audited OmniRoute HEAD `32024af0` rules & `file:line` citations)
2. `harness/fixtures/sanitized/parity_*.json` (11 sanitized parity fixtures)
3. `gateway/internal/executor/executor.go`, `translate.go`, `cc.go`
4. `contracts/http/openapi.json` (`/v1/chat/completions`, `/v1/messages`, `/v1/responses`)
5. `contracts/registry/providers/claude-code-compatible.json` (CC identity — NEVER hardcode CC version/UA/CCH in Go!)

## Hard Constraints
- `contracts/**`, `db/migrations/001_baseline.sql`, `dataplane/**` are **READ-ONLY**.
- Do NOT alter MCP (Phase 4) or Garage archive behavior.
- Do NOT integrate `caveman` `trim2` yet (that is Track B).
- All upstream tests use local mocks (`httptest.Server`), zero live provider calls, zero real secrets.

## Deliverables

### 1. Create `ZRoute/gateway/internal/translator/`
Implement cleanly structured, single-purpose files:

- **`openai_claude.go`**:
  - `OpenAIToClaudeRequest(body []byte, model string, stream bool, preserveCacheControl bool) ([]byte, error)`:
    - Hoist `system`/`developer` messages into `system` blocks; handle `response_format` (`json_schema`/`json_object`) instructions.
    - Unwrap `tools[]` (`function`/`custom`), normalize `input_schema` (`properties: {}` for `object`), preserve `defer_loading` and `strict`.
    - Convert `tool_calls` -> `tool_use` (sanitize IDs `[^a-zA-Z0-9_-]` -> `_`, valid JSON object fallback `{}`), `role:"tool"` -> `tool_result` (`is_error: false` default, hoist nested `cache_control`, enforce adjacency after issuing assistant turn, convert genuine orphans to `[Unpaired tool result <id>]` user text).
    - Handle `tool_addition` inline blocks: hoist `tool.definition` to `tools[]` if `target != "claude"` (or keep if native Claude).
    - `tool_choice` (`auto`/`none`/`required`->`any`/`function`->`tool`), `parallel_tool_calls: false` -> `disable_parallel_tool_use: true`.
    - Effort/thinking: strip `-(low|medium|high|xhigh)` model suffix into `reasoning_effort` when unset; map `reasoning_effort` (`low`: 1024, `medium`: 10240, `high`: 131072, `xhigh`: `adaptive`); `fitThinkingToMaxTokens` (preserve `max_tokens > budget_tokens`, reserve 1024); drop `temperature` when thinking active; drop `thinking` on forced `tool_choice`.
    - Reasoning replay: drop unsigned `thinking` and empty `redacted_thinking`; NEVER fabricate `redacted_thinking` placeholders from `reasoning_content`.
    - `cache_control` limit: enforce max 4 breakpoints across `system -> tools -> messages` keeping the **last 4** (deleting earliest excess), skipping `defer_loading: true` tools.
  - `ClaudeToOpenAIRequest(body []byte, model string, stream bool, preserveCacheControl bool) ([]byte, error)`:
    - Flatten `system` (strip leading `x-anthropic-billing-header:...`), demote mid-conversation `system` to `user`.
    - `thinking` -> `reasoning_content`; `tool_use` -> `tool_calls` (arguments JSON, `{}` fallback); `tool_result` -> `role:"tool"` (prepend `"[tool_error: true]\n"` if `is_error`).
    - Drop orphan `role:"tool"` messages and insert `"[No response received]"` for missing tool responses.
    - Hoist `tool_addition` blocks into `tools[]`.
    - Map `output_config.effort` > `thinking.budget_tokens` buckets -> `reasoning_effort`; `disable_parallel_tool_use: true` -> `parallel_tool_calls: false`.
  - Non-stream response translators:
    - `ClaudeToOpenAIResponse(raw []byte) ([]byte, error)`: `text` -> `content`, `thinking` -> `reasoning_content`, `tool_use` -> `tool_calls`, `stop_reason` -> `finish_reason`, `usage` (`prompt_tokens = input_tokens + cache_read_input_tokens`, exclude `cache_creation_input_tokens`).
    - `OpenAIToClaudeResponse(raw []byte, requestedThinking *bool) ([]byte, error)`: `reasoning_content` -> `thinking` (or `text` if `requestedThinking != nil && !*requestedThinking` and no content/tool_calls), `tool_calls` -> `tool_use` (`{}` fallback), `finish_reason` -> `stop_reason` (override `end_turn` -> `tool_use` when `tool_calls` present), `usage` (`input_tokens = max(0, prompt_tokens - cached_tokens)`).
  - Streaming SSE translators:
    - `NewClaudeToOpenAIStream(model string)` with `ProcessLine(line []byte) ([][]byte, error)` & `Flush() ([][]byte, error)`:
      - `message_start` -> `{role:"assistant"}` delta + capture `startUsage`.
      - `content_block_start`: `thinking` -> `{reasoning_content:""}`; `redacted_thinking` -> silent; `tool_use` -> `tool_calls[{index, id, type:"function", function:{name, arguments:""}}]`.
      - `content_block_delta`: `text_delta` (flush deferred `</think>` if pending) -> `content`; `thinking_delta` -> `reasoning_content`; `signature_delta` -> silent; `input_json_delta` -> `tool_calls` arguments.
      - `content_block_stop`: on `thinking` set `pendingThinkClose = true`; on zero-arg `tool_use` emit `{arguments:"{}"}`.
      - `message_delta`: flush `</think>` ONLY if `len(toolCalls) == 0`, map `stop_reason` -> `finish_reason`, emit final chunk with `usage`, set `finishReasonSent = true`.
      - `message_stop`: emit fallback final chunk if `!finishReasonSent`, then `[DONE]`.
    - `NewOpenAIToClaudeStream(model string, requestedThinking *bool)` with `ProcessLine(line []byte) ([][]byte, error)` & `Flush() ([][]byte, error)`:
      - Parse `usage` BEFORE `choices` check (capture trailing usage-only chunk).
      - Emit `message_start` on first chunk with choices.
      - `reasoning_content` -> `thinking` block + `thinking_delta` (unless `requestedThinking == false`, in which case accumulate for fallback).
      - Deferred `content_block_start` for `tool_calls`: if neither `id` nor `name` has arrived yet, buffer arguments until identity arrives, then emit `content_block_start` (`input:{}`) + buffered `input_json_delta`.
      - Separate `claudeFinishEmitted` guard; defer finish via `pendingFinishChoice` if `finish_reason` arrives without `usage` until trailing usage chunk or `Flush()`.
      - Override `end_turn` -> `tool_use` when tool calls emitted; emit `message_delta` + `message_stop` (or Anthropic `error` event on early EOF).

- **`responses.go`**:
  - `ResponsesToOpenAIRequest(body []byte, model string, stream bool) ([]byte, error)` & `OpenAIToResponsesRequest(body []byte, model string, stream bool) ([]byte, error)`:
    - Handle `input` string vs item array (`message`, `function_call`, `function_call_output`, `reasoning`), `instructions` <-> leading `system`, `tools` (`function`, `web_search`, `tool_search`).
    - `ClampCallID(id string) string`: if `len(id) > 64`, truncate to `id[:55] + "_" + sha256Hex(id)[:8]`.
    - `reasoning.effort` <-> `reasoning_effort`.
    - Orphan `function_call_output` -> `[Unpaired tool result <id>]` user message (or repair in `OpenAIToResponsesRequest`).
  - Non-stream `OpenAIToResponsesResponse` & `ResponsesToOpenAIResponse`.
  - Streaming SSE `NewOpenAIToResponsesStream(model string)` & `NewResponsesToOpenAIStream(model string)`:
    - Monotonic `sequence_number` counter on every Responses SSE event.
    - Full lifecycle: `response.created` -> `response.in_progress` -> reasoning (`response.output_item.added`, `response.reasoning_summary_part.added`, `response.reasoning_summary_text.delta`, `*.done`, `response.output_item.done`) -> message (`response.output_item.added`, `response.content_part.added`, `response.output_text.delta`, `*.done`, `response.output_item.done`) -> function_call (`response.output_item.added`, `response.function_call_arguments.delta`, `response.function_call_arguments.done`, `response.output_item.done`) -> `response.completed` (with trailing usage deferral).
  - Cross-format `claude <-> openai-responses` via the OpenAI hub (`Claude -> OpenAI -> Responses` and `Responses -> OpenAI -> Claude`).

### 2. Update `ZRoute/gateway/internal/executor/`
- `executor.go`:
  - `ServeHTTP`: accept `POST /v1/responses` in addition to `/v1/chat/completions` and `/v1/messages` (setting `source = "openai-responses"`).
  - Allow `target == "openai-responses"` in `execute()` and `direct()` when `p.Archetype == "responses"` or `m.TargetFormat == "openai-responses"` (keep `/v1/models` filtering behavior intact if needed by existing tests, or check existing tests first!).
  - Remove the `target != source` streaming error (`executor.go:346`) and wire stateful SSE stream translation (`NewClaudeToOpenAIStream`, `NewOpenAIToClaudeStream`, `NewOpenAIToResponsesStream`, `NewResponsesToOpenAIStream`, and Claude<->Responses composed stream) with `r.Context()` cancellation cancelling upstream immediately.
  - CC-compatible (`p.Archetype == "cc"`): apply `enforceThinkingTemperature` (`temperature = 1`, delete `top_p` when thinking active) and `disableThinkingIfToolChoiceForced` in `ccBody`, and ensure `accumulateCC` handles `thinking`, `signature_delta`, `text`, and zero-arg `tool_use` (`{}`) cleanly.
- `translate.go`: delegate `prepare` and `translateResponse` to `internal/translator`.

### 3. Tests
- `gateway/internal/translator/parity_test.go`:
  - Load and replay all 11 `harness/fixtures/sanitized/parity_*.json` fixtures.
  - Assert per-chunk SSE diff (ignoring dynamic `id`, `created`, `created_at`, `timestamp`) and non-stream structural parity.
- `gateway/internal/executor/translator_parity_test.go`:
  - End-to-end HTTP tests through `executor.ServeHTTP` with `httptest.Server` mocks for all 4 pairs (`OpenAI<->Anthropic`, `CC`, `Responses`), including **mid-stream client disconnect cancellation** verifying upstream `req.Context().Done()` fires promptly.

## Verification Before Reporting
Run:
`cd gateway && CGO_ENABLED=0 GOAMD64=v2 GOOS=linux GOARCH=amd64 go build ./... && go vet ./... && go test -timeout 60s ./internal/translator/... ./internal/executor/...`
Report files created/modified and exact test results.
