# ZRoute UI Implementation Plan (Phase 6.9)

## 1. Compatibility Summary
See [UI_COMPATIBILITY.md](UI_COMPATIBILITY.md) for the full audited matrix against `contracts/http/openapi.json` (38 paths) and `contracts/mcp/tools.json` (44 KEEP tools).

- **Kept Core Pages (15 routes + `/login`):**
  - `/login` (Bearer token entry -> `sessionStorage`)
  - `/home` (Overview)
  - `/dashboard/providers` (CRUD + status toggle)
  - `/dashboard/api-manager` (API Keys CRUD + `allowedModels` + `scopes` + 44-scope preset + one-time secret banner)
  - `/dashboard/combos` (+ `/dashboard/auto-combo` redirect)
  - `/dashboard/quota` (+ `/dashboard/limits` redirect)
  - `/dashboard/logs` (Hot PostgreSQL vs Archive Garage S3 + detail drawer)
  - `/dashboard/analytics` (+ `/dashboard/usage` redirect)
  - `/dashboard/costs` (Aggregated token/request cost & usage overview)
  - `/dashboard/mcp` (Status + live 44 `tools/list` + `tools/call` tester via `/api/mcp/stream`)
  - `/dashboard/playground` (`/v1/chat/completions`, `/v1/messages`, `/v1/responses` + Compression Engine/Profile headers)
  - `/dashboard/compression` & `/dashboard/context` (Adaptive Safe / Balanced / Aggressive + engines + preview + compare + CCR retrieve via MCP)
  - `/dashboard/cache` (Stats + Flush via MCP)
  - `/dashboard/health` (Live `/api/health` + `/api/mcp/status`)
  - `/dashboard/models` (Allowed models from `/v1/models` + `/api/combos`)
  - `/dashboard/endpoint` (Contracted `/v1/*` and `/api/mcp/*` URLs & `curl` examples)
  - `/dashboard/settings` (Appearance light/dark & Editions/Classic palette + policy links)
- **Hidden (`HILANG->SEMBUNYIKAN`):** `translator`, `tokens`, `log-export`, `activity`, `agent-ports`, `agent-skills`, `audit`, `batch`, `cli-agents`, `cli-code`, `conversations`, `discovery`, `media-providers`, `omni-skills`, `profile`, `provider-stats`, `resilience`, `runtime`, `search-tools`, `system`, `tools`.
- **Dropped (Group B):** `gamification`, `leaderboard`, `radar`, `free-provider-rankings`, `free-tiers`, `chaos`, `a2a`, `acp-agents`, `cloud-agents`, `relay`, `conductor`, `orchestration`, `plugins`, `webhooks`, `memory`, `onboarding`, `changelog`, sponsor/news/update banners.

## 2. Thin Client Adapter (`ZRoute/ui/src/lib/zrouteApi.ts`)
- Rewrites `/api/:path*` and `/v1/:path*` through Next.js `next.config.mjs` to `ZROUTE_GATEWAY_URL` (default `http://127.0.0.1:20128`).
- Attaches `Authorization: Bearer <adminToken>` for `/api/*` and `Authorization: Bearer <inferenceKey>` for `/v1/*` and `/api/mcp/stream`.
- Normalizes `{ items, nextCursor }` <-> OmniRoute arrays (`keys`, `providers`, `combos`, `callLogs`, `analytics`).
- Bridges compression & cache management calls through `/api/mcp/stream` (`omniroute_compression_*`, `omniroute_ccr_retrieve`, `omniroute_cache_*`) so `contracts/http/openapi.json` stays untouched.

## 3. Execution Order
- **P0:** `docs/UI_COMPATIBILITY.md` + `docs/UI_PLAN.md`
- **P1:** `ZRoute/ui/` skeleton copying `packages/ui-kit/`, `public/`, `globals.css` from OmniRoute `32024af0` (English-only, zero CDN), `login`, `home`, `providers`, `api-manager`; live verification against local Go gateway.
- **P2:** Implement & verify all remaining kept core pages (`combos`, `quota`, `logs`, `analytics`, `costs`, `mcp`, `playground`, `compression`, `context`, `cache`, `health`, `models`, `endpoint`, `settings`).
- **P3:** Prune dead nav/routes, delete `gateway/internal/ui/` + `api.Options.UI` wiring, verify `go build/vet/test ./...`.
- **P4:** Add `ui` to `deploy/docker-compose.dev.yml`, `deploy/systemd/zroute-ui.service`, `deploy/kubernetes/base/`, update `scripts/local-{setup,verify}.sh`, and run full cold-start drill from purged volumes.
