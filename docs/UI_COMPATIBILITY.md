# ZRoute UI Compatibility Matrix (P0)

Source audited: `OmniRoute` HEAD `32024af05859ccc69622a3749d96b54b11f6aca4` vs `ZRoute/contracts/http/openapi.json` (`38` paths) & `ZRoute/contracts/mcp/tools.json` (`44` KEEP tools).

**Status Legend:**
- `ADA`: Endpoint + method exists in `contracts/http/openapi.json` and matches directly.
- `ADAPTER`: Endpoint exists in `openapi.json` or `tools.json` (MCP) with different envelope/verb/path, bridged cleanly via `ZRoute/ui/src/lib/zrouteApi.ts` without modifying frozen contracts.
- `HILANG->SEMBUNYIKAN`: No equivalent endpoint in `openapi.json` — page or sub-section is hidden/omitted.

---

## 1. Shell, Layout & Auth

| Page / Component | Endpoints Called in OmniRoute | Status | Notes |
| :--- | :--- | :--- | :--- |
| `(dashboard)/layout` (`DashboardShell`, `Sidebar`, `Header`) | `GET /api/health/ping`, `POST /api/auth/logout`, `GET /api/settings`, `POST /api/restart`, `POST /api/shutdown`, `GET /api/sync/cloud`, `GET /api/token-health`, `GET /api/health/degradation` | `ADAPTER` / `HILANG->SEMBUNYIKAN` | `health/ping` -> `ADAPTER` (`GET /api/health`). Logout clears `sessionStorage`; restart/shutdown/cloud-sync/token-health/sponsor/update/i18n widgets `HILANG->SEMBUNYIKAN`. |
| `login` (`app/login/page.tsx`) | `GET /api/settings/require-login`, `POST /api/auth/login`, `POST /api/auth/mfa/verify`, `GET /api/auth/oidc/login`, `/api/auth/passkey/login/*` | `ADAPTER` | Replaced with Bearer token sign-in aligned to ZRoute `Admin` / `Inference` auth (validates via `GET /api/keys` or `GET /v1/models`, stored in `sessionStorage`). |

---

## 2. Group A — Core Pages Audited

| Page | Endpoints Called in OmniRoute | Status | Resolution in ZRoute UI |
| :--- | :--- | :--- | :--- |
| `(dashboard)/home` (Overview) | `GET /api/providers`, `GET /api/combos`, `GET /api/keys`, `GET /api/usage/call-logs`, `GET /api/usage/quota`, `GET /api/v1/ws`, `GET /api/system/metrics`, `GET /api/pricing/unpriced-usage` | `ADAPTER` / `HILANG->SEMBUNYIKAN` | Live cards from `GET /api/health`, `/api/providers`, `/api/keys`, `/api/combos`, `/api/usage/quota`, `/api/usage/call-logs`, and SSE `/api/events/topology`. Host metrics/unpriced/sponsor banners hidden. |
| `dashboard/providers` | `GET/POST/PUT/DELETE /api/providers`, `GET /api/provider-nodes`, `POST /api/providers/{id}/test`, `/api/oauth/*`, `/api/provider-models` | `ADA` / `ADAPTER` / `HILANG->SEMBUNYIKAN` | `GET/POST/PATCH/DELETE /api/providers` live (`PUT`->`PATCH` adapter). OAuth desktop importers & model-sync hidden. |
| `dashboard/api-manager` | `GET/POST/PATCH/DELETE /api/keys`, `GET /v1/models`, `GET /api/combos`, `GET /api/usage/analytics`, `GET /api/keys/{id}/reveal`, `/api/key-templates` | `ADA` / `ADAPTER` / `HILANG->SEMBUNYIKAN` | Full CRUD (`allowedModels`, `scopes` + *Grant All 44 MCP Scopes* preset, one-time secret banner on `POST`, ban/deactivate/delete). Reveal/regenerate/templates hidden. |
| `dashboard/combos` & `auto-combo` | `GET/POST/PUT/DELETE /api/combos`, `POST /api/combos/auto`, `POST /api/combos/test`, `GET /api/combos/metrics` | `ADA` / `ADAPTER` / `HILANG->SEMBUNYIKAN` | Multi-step fallback combo CRUD (`PUT`->`PATCH` adapter); `auto-combo` redirects to `/dashboard/combos`. Metrics/presets/reorder-extras hidden. |
| `dashboard/quota` & `limits` | `GET /api/usage/quota`, `GET /api/providers/quota-windows`, `GET /api/quota/pools`, `GET /api/balance`, `/api/resilience/cooldowns` | `ADA` / `ADAPTER` / `HILANG->SEMBUNYIKAN` | Live quota usage from `GET /api/usage/quota`; `limits` redirects to `/dashboard/quota`. Balance/cooldowns hidden. |
| `dashboard/logs` | `GET /api/usage/call-logs`, `GET /api/logs/{id}`, `GET /api/logs/console`, `GET /api/usage/proxy-logs`, `POST /api/settings/purge-request-history` | `ADA` / `ADAPTER` / `HILANG->SEMBUNYIKAN` | Redacted `hot` (PostgreSQL) & `archive` (Garage S3) call logs + detail drawer (`GET /api/usage/call-logs/{id}`). Console/proxy-logs/purge hidden. |
| `dashboard/log-export` | `GET/POST /api/log-export/*` | `HILANG->SEMBUNYIKAN` | No REST log-export endpoint in `openapi.json` (hidden from nav). |
| `dashboard/usage`, `analytics`, `costs` | `GET /api/usage/analytics`, `GET /api/usage/history`, `GET /api/quota/pools`, `GET /api/usage/combo-health-dashboard`, `/api/pricing*` | `ADAPTER` / `HILANG->SEMBUNYIKAN` | `analytics` & `costs` render daily aggregates (`recharts`) from `GET /api/usage/analytics` + `/api/usage/history`; `usage` redirects to `/dashboard/analytics`. |
| `dashboard/mcp` | `GET /api/mcp/status`, `POST /api/mcp/stream`, `GET /api/mcp/sse`, `GET /api/mcp/tools`, `GET /api/mcp/audit` | `ADA` / `ADAPTER` / `HILANG->SEMBUNYIKAN` | Status via `GET /api/mcp/status`; exact 44 tools & `tools/call` tester via `POST /api/mcp/stream` JSON-RPC. Audit log hidden. |
| `dashboard/playground` | `POST /v1/chat/completions`, `POST /v1/messages`, `POST /v1/responses`, `GET /v1/models`, `/v1/images/*`, `/v1/audio/*` | `ADA` / `HILANG->SEMBUNYIKAN` | Live tester for `/v1/chat/completions`, `/v1/messages`, `/v1/responses` with `X-ZRoute-Compression-Engine`/`Profile` & `Outcome`/`Recovery-Ref` display. Media tabs hidden. |
| `dashboard/compression` & `context` | `GET/PATCH /api/settings/compression`, `GET /api/compression/engines`, `POST /api/compression/{preview,compare,retrieve}` | `ADA` / `ADAPTER` | Profile selector (`Adaptive Safe`, `Balanced`, `Aggressive`), engines list, preview/compare, and CCR retrieve bridged via MCP `omniroute_compression_*` & `omniroute_ccr_retrieve`. |
| `dashboard/cache` | `GET /api/cache/stats`, `DELETE /api/cache`, `GET /api/cache/entries` | `ADA` / `ADAPTER` / `HILANG->SEMBUNYIKAN` | Stats & Flush bridged via MCP `omniroute_cache_stats` & `omniroute_cache_flush`. Entry browser hidden. |
| `dashboard/health` | `GET /api/health`, `GET /api/monitoring/health`, `GET /api/db/health`, `GET /api/admin/concurrency` | `ADA` / `HILANG->SEMBUNYIKAN` | Live `GET /api/health` (`{ status, version }`) + `/api/mcp/status`. Host concurrency/autopilot panels hidden. |
| `dashboard/models` | `GET /v1/models`, `GET /api/combos`, `GET /api/models/catalog`, `POST /api/models/test` | `ADA` / `ADAPTER` / `HILANG->SEMBUNYIKAN` | Read-only catalog from `GET /v1/models` + `GET /api/combos`. Model probe/alias mutations hidden. |
| `dashboard/endpoint` & `api-endpoints` | `GET /v1/models`, `/v1/chat/completions`, `/v1/messages`, `/v1/responses`, `/api/mcp/*`, `/api/tunnels/*` | `ADA` / `HILANG->SEMBUNYIKAN` | Displays live base URLs & `curl` snippets for contracted `/v1/*` and `/api/mcp/*` endpoints. Tunnels/Redoc/Obsidian settings hidden. |
| `dashboard/translator` | `POST /api/translator/{detect,translate,send,transform-stream}`, `GET /api/translator/history` | `HILANG->SEMBUNYIKAN` | No `/api/translator/*` endpoint in `openapi.json` (hidden from nav). |
| `dashboard/tokens` | `GET/POST /api/gamification/{invite,servers,transfer}` | `HILANG->SEMBUNYIKAN` | Gamification endpoints not in `openapi.json` (hidden from nav). |
| `dashboard/settings` | `GET/PATCH /api/settings/cache-config`, `GET /api/settings`, `/api/db-backups`, `/api/auth/mfa`, `/api/resilience` | `ADAPTER` / `HILANG->SEMBUNYIKAN` | Subset kept: client-side Appearance (Dark/Light + Editions/Classic palette) + Compression/Cache navigation links. |
| `activity`, `agent-ports`, `agent-skills`, `audit`, `batch`, `cli-agents`, `cli-code`, `conversations`, `discovery`, `media-providers`, `omni-skills`, `profile`, `provider-stats`, `resilience`, `runtime`, `search-tools`, `system`, `tools` | `/api/compliance/*`, `/api/agent-ports*`, `/api/agent-skills*`, `/api/v1/batches*`, `/api/cli-tools/*`, `/api/discovery/*`, `/api/skills/*`, `/api/tools/*`, `/api/settings/proxies*` | `HILANG->SEMBUNYIKAN` | None of these routes exist in `openapi.json` (hidden from nav). |

---

## 3. Group B — Dropped Without Deep Audit (`17` Directories + Banners)

- **Dropped routes:** `a2a`, `acp-agents`, `changelog`, `chaos`, `cloud-agents`, `conductor`, `free-provider-rankings`, `free-tiers`, `gamification`, `leaderboard`, `memory`, `onboarding`, `orchestration`, `plugins`, `radar`, `relay`, `webhooks`.
- **Dropped banners/widgets:** `CheaperInferenceSponsorBanner`, `KimiSponsorBanner`, `NewsBanner`, `VscodeCopilotBanner`, `ManualUpdateCommand`, `UpdateProgressDialog`, `TierCoverageWidget`, `LanguageSelector`, `ProductSwitcher`.
