# Hermes Phase 2 Handoff — Go Gateway Milestones M4–M6

## Rules & Guardrails
- **Budget Mode:** Do this yourself (at most 1 subagent if truly needed). Use your installed skills & MCP (`share/mcp`) and **LeanCTX**.
- **Strict Ownership:** Edit **ONLY** under `ZRoute/gateway/` and `ZRoute/db/queries/`.
- **READ-ONLY / FROZEN (NEVER EDIT):** `ZRoute/contracts/**`, `ZRoute/db/migrations/001_baseline.sql`, `ZRoute/dataplane/**`, `ZRoute/ZROUTE_PROJECT.md`. Wherever this handoff differs from `contracts/http/openapi.json` or `contracts/http/README.md`, **the frozen HTTP contracts win**. If you discover any genuine contract gap, STOP and report it instead of editing contracts.
- **NO Caveman `trim2` integration** in Phase 2 (keep empty/passthrough Go dispatcher interface).
- **NO Garage S3 archive worker** in Phase 2 (Phase 4). **NO full MCP server** (Phase 4).
- **Language:** ALL code comments, docstrings, and markdown docs MUST be in **English**.
- **No live provider calls, no real API keys.** All tests use local mocks/stubs.

---

## Milestones to Implement & Verify Sequentially

### M4 — Executor (`gateway/internal/registry/`, `gateway/internal/executor/` + `/v1/chat/completions`, `/v1/messages`, `/v1/models`)
1. **Declarative Registry Loader (`internal/registry/`):**
   - Load provider JSON files dynamically from `ZROUTE_REGISTRY_DIR` (default `../contracts/registry/providers/*.json`, schema `provider.schema.json`). Do NOT hardcode provider configs.
2. **Executor Archetypes (`internal/executor/`):**
   - **OpenAI-compatible first (`archetype: "openai"`):**
     - `POST /v1/chat/completions` (non-stream JSON + SSE stream passthrough with `http.Flusher` per chunk).
     - `GET /v1/models` (serve models from loaded registry + active connections).
     - Propagate client `r.Context()` cancellation to the upstream HTTP request (`http.NewRequestWithContext`) so client disconnect cancels upstream immediately.
   - **Anthropic (`archetype: "anthropic"`) & CC-compatible (`archetype: "cc"`):**
     - Once OpenAI M4 tests are green, wire `POST /v1/messages` using `anthropic.json` and `claude-code-compatible.json` from registry (auth headers `x-api-key` / `Authorization: Bearer`, `anthropic-version`, `anthropic-beta`, CC wire headers, non-stream + SSE passthrough).
   - **Snapshot & Adaptive Safe Invariant:**
     - Capture an immutable pre-compression request snapshot before calling the compression dispatcher (passthrough in Phase 2), guaranteeing system prompt, tool definitions/arguments, and reasoning signatures are never mutated.
   - **Quota metadata hook:** After upstream response headers arrive, update `internal/quota/` from rate-limit headers (`x-ratelimit-*` / `anthropic-ratelimit-*`) if present.
3. **Tests:** Unit + `httptest` tests with local mock upstream covering `openai_chat_nonstream.json`, `openai_chat_stream.json`, `anthropic_nonstream.json`, `anthropic_stream.json`, `cc_compatible_stream.json`, and client context cancellation.

### M5 — Minimal Combo Resolver (`gateway/internal/combo/` + `/api/combos` + `db/queries/combos.sql`)
1. `ZRoute/db/queries/combos.sql` (`sqlc`-compatible).
2. CRUD `/api/combos` and `/api/combos/{id}` (ordered steps, strategy, `auto_combo`, `enabled`).
3. Combo resolution & multi-step fallback in `/v1/*`:
   - When `model` matches an enabled combo (and passes `allowedModels` policy), iterate steps across connections honoring per-connection `targetFormat` (`openai` vs `claude`) and `base_url_override`.
   - On connection failure/5xx/429, fall back to the next step; if all steps fail, forward the **last upstream error** (status + body) to the client.
4. **Tests:** Unit + `httptest` tests verifying multi-step fallback on OpenAI fixtures (step 1 fails 503 -> step 2 succeeds 200; all fail -> last error returned).

### M6 — Complete Logs, Basic Analytics & Topology Stub (`gateway/internal/logs/`, `gateway/internal/analytics/`, `gateway/internal/events/` + `db/queries/logs_analytics.sql`)
1. `ZRoute/db/queries/logs_analytics.sql` (`sqlc`-compatible).
2. **Complete Logs (`internal/logs/`):**
   - Bounded async batch writer (`chan` + ticker/batch flush + graceful drain on shutdown) writing to PostgreSQL `call_logs` (or mockable sink in unit tests).
   - **Mandatory redaction:** strip `Authorization`, `x-api-key`, `cookie`, and any bearer/API-key secrets from logged headers/payloads before persistence.
   - `GET /api/usage/call-logs` and `GET /api/usage/call-logs/{id}` (read-only query).
   - **NO Garage S3 archive worker** in Phase 2.
3. **Basic Analytics (`internal/analytics/`):**
   - Daily aggregation upsert (`analytics_usage` per `day, api_key_id, provider_id, model, combo_id`) + `GET /api/usage/analytics`.
4. **Realtime Topology Stub (`internal/events/`):**
   - `GET /api/events/topology`: SSE endpoint (`Content-Type: text/event-stream`) emitting an initial `health` / `topology_snapshot` event and periodic keepalive/heartbeat until client disconnect.
5. **Tests:** Unit tests for secret redaction, async batch flush & drain, analytics upsert, and `GET /api/events/topology` SSE stream.

---

## Acceptance Criteria
Run from `ZRoute/gateway/`:
```sh
CGO_ENABLED=0 GOAMD64=v2 GOOS=linux GOARCH=amd64 go build ./...
go vet ./...
go test ./...
```
All three must exit `0`. Reply `DONE` with the list of files created/edited per milestone (M4, M5, M6), verification output, and any contract gaps found (if any).
