# Hermes Phase 2 Handoff — Go Gateway Milestones M1–M3

## Rules & Guardrails
- **Budget Mode:** Do this yourself (at most 1 subagent if truly needed). Use your installed skills & MCP (including `share/mcp`) and **LeanCTX** (`ctx_read`, `ctx_search`, `ctx_compose`, `ctx_shell`).
- **Strict Ownership:** Edit **ONLY** under `ZRoute/gateway/` and `ZRoute/db/queries/`.
- **READ-ONLY / FROZEN (NEVER EDIT):** `ZRoute/contracts/**`, `ZRoute/db/migrations/001_baseline.sql`, `ZRoute/dataplane/**`, `ZRoute/ZROUTE_PROJECT.md`. Wherever this handoff differs from `contracts/http/openapi.json` or `contracts/http/README.md`, **the frozen HTTP contracts win**. If you discover any genuine contract gap that cannot be implemented without changing `contracts/**`, STOP and report it.
- **Language:** ALL code comments, docstrings, and markdown docs MUST be in **English**.
- **No live provider calls, no real API keys.** All tests use local mocks/stubs.

## Required Reading
- `ZRoute/ZROUTE_PROJECT.md`
- `/home/zuxler/Downloads/ZRoute_Token_Maxxing_Complete_Plan.md` (ADR-001..018)
- `ZRoute/docs/PHASE0_STATUS.md`
- `ZRoute/contracts/http/openapi.json` & `README.md`
- `ZRoute/contracts/proto/dataplane.proto` & `README.md`
- `ZRoute/db/migrations/001_baseline.sql`

## Locked Go Stack (`ZRoute/gateway/go.mod`)
- Module path: `module zroute/gateway`, `go 1.27` (or `1.26`/`1.27` compatible with local `/usr/bin/go` `go1.27.4`)
- Allowed dependencies ONLY:
  - `github.com/go-chi/chi/v5`
  - `github.com/jackc/pgx/v5` (`pgxpool`)
  - `github.com/valkey-io/valkey-go`
  - `google.golang.org/grpc` + `google.golang.org/protobuf`
  - `log/slog` (stdlib)
- **FORBIDDEN in Phase 2:** `bytedance/sonic`, `oapi-codegen`, `koanf`, `otter`, `go-redis`, `JuliusBrussee/caveman/engine/trim2` (NO `trim2` integration in Phase 2!).

---

## Milestones to Implement & Verify Sequentially

### M1 — Skeleton
1. `gateway/cmd/zroute/main.go`: entrypoint with `log/slog` structured JSON/text logging, graceful shutdown on `SIGINT`/`SIGTERM`, and HTTP server startup.
2. `gateway/internal/config/config.go`: centralized env config (`ZROUTE_LISTEN_ADDR`, `ZROUTE_ADMIN_TOKEN`, `ZROUTE_ENCRYPTION_KEY`, `ZROUTE_POSTGRES_DSN`, `ZROUTE_VALKEY_CACHE_ADDR`, `ZROUTE_VALKEY_STATE_ADDR`, `ZROUTE_DATAPLANE_SOCKET`, `ZROUTE_REGISTRY_DIR`, `ZROUTE_LOG_LEVEL`) with safe redacted summary method.
3. `gateway/internal/api/router.go`: `chi/v5` router with request-id middleware, structured access logging (never logging auth headers/secrets), and `GET /api/health` matching `contracts/http/openapi.json` strictly (`status`, `version` only — no extra properties; log dependency health via `slog`). When optional backends are unconfigured/unreachable in standalone local mode, `/api/health` still returns `200`.
4. `gateway/internal/dataplane/`: stub UDS gRPC client (`grpc-go`) with per-call deadlines (`50ms`/`100ms`/`250ms`), circuit breaker, and graceful degrade (returns passthrough / disabled when socket path is empty or unavailable — `ADR-016`).
5. `gateway/internal/compression/`: unified Go dispatcher interface + empty/passthrough engine registry (`ADR-002`, `ADR-004`, `ADR-014`). Do NOT import `trim2`.

### M2 — Auth & Policy (`gateway/internal/auth/` + `/api/keys` + `db/queries/api_keys.sql`)
1. `sqlc`-compatible queries in `ZRoute/db/queries/api_keys.sql` + `ZRoute/gateway/sqlc.yaml` (and Go repository/store implementation using `pgxpool` or in-memory/mockable store interface for unit tests).
2. Admin token auth middleware for `/api/*` (constant-time compare against `ZROUTE_ADMIN_TOKEN`; `/api/health` is public).
3. API key CRUD endpoints (`/api/keys`, `/api/keys/{id}` GET/PATCH/DELETE/revoke/ban):
   - Store SHA-256 `key_hash` (`bytea`, 32 bytes) + `key_prefix`; never store or log plaintext secret after initial creation response.
4. Inference auth & policy middleware for `/v1/*`:
   - Accept `Authorization: Bearer <key>` across `/v1/*`; restrict `x-api-key: <key>` to native Anthropic ingress (`/v1/messages` and `/v1/messages/count_tokens`) per `contracts/http/openapi.json` & `README.md`.
   - Invalid / missing / deactivated / expired / revoked key -> `401 Unauthorized`.
   - Banned key -> `403 Forbidden` (or match `contracts/http/openapi.json` & `README.md` error envelope).
   - Valid key + model/combo not in `allowed_models` (when `allowed_models` is non-empty) -> `403 Forbidden` with error code `KEY_POLICY_DENIED`.
   - **Fail-closed auth (`ADR-017`):** Check `Valkey-State` first; if `Valkey-State` is unreachable, fall back to PostgreSQL; deny (`503`/`401`) if PostgreSQL is also unreachable.
   - **Instant ban invalidation without restart:** Implement immediate `Valkey-State` key deletion/update + Pub/Sub invalidation (or revision-checked short TTL) and document the chosen mechanism in `gateway/internal/auth/README.md`.
5. Unit tests in `internal/auth/`: `401`, `403 KEY_POLICY_DENIED`, allow-path, `Valkey-State` down -> PG fallback, both down -> fail-closed, ban reflected immediately without restart.

### M3 — Connections & Quota (`gateway/internal/connections/`, `gateway/internal/quota/` + `/api/providers`, `/api/usage/quota`)
1. `ZRoute/db/queries/connections_quotas.sql` (`sqlc`-compatible).
2. CRUD `/api/providers` & `/api/providers/{id}` (API key & OAuth token connections):
   - Encrypt `credentials_enc` at rest using AES-256-GCM (key from `ZROUTE_ENCRYPTION_KEY`, 32-byte hex).
   - Secrets MUST NEVER appear in HTTP responses or `slog` logs (mask/omit).
3. Basic provider quota tracking (`provider_quotas`) from upstream response metadata (`x-ratelimit-*` / `anthropic-ratelimit-*` headers or usage) + `GET /api/usage/quota`.
4. Unit tests: connection CRUD, AES-256-GCM encrypt/decrypt round-trip, secret absent from HTTP responses & captured `slog` output, quota update & read.

---

## Acceptance Criteria
Run from `ZRoute/gateway/`:
```sh
CGO_ENABLED=0 GOAMD64=v2 GOOS=linux GOARCH=amd64 go build ./...
go vet ./...
go test ./...
```
All three must exit `0`. Reply `DONE` with the list of files created/edited per milestone (M1, M2, M3), verification output, and any contract gaps found (if any).
