# Phase 6.9 Status — OmniRoute Dashboard UI Reuse

**Status:** Complete (local-only; VPS cutover is NOT included and remains gated on explicit user sign-off).

## 1. Phase Evidence (P0–P4)

| Phase | Scope | Evidence |
| --- | --- | --- |
| **P0** | Compatibility Matrix & Plan | `docs/UI_COMPATIBILITY.md` (58 dashboard dirs + `home`, `layout`, `login` audited against `contracts/http/openapi.json` and `contracts/mcp/tools.json`), `docs/UI_PLAN.md` |
| **P1** | Live UI Skeleton | `ZRoute/ui/` (`login`, `home`, `providers`, `api-manager`, `packages/ui-kit`, `public/`, local `@fontsource/inter`, English-only, zero external CDNs). `tsc --noEmit && npm run build` exit 0; live smoke against local gateway (`:20128`) returned HTTP 200 on `/`, `/login`, `/home`, `/dashboard/providers`, `/dashboard/api-manager`, `/api/health`, `/api/providers`, and `POST/GET/DELETE /api/keys`. |
| **P2** | Core Dashboard Pages | Implemented `combos`, `auto-combo` (redirect), `quota`, `limits` (redirect), `logs` (hot PG + archive Garage), `analytics`, `usage` (redirect), `costs`, `mcp` (44 tools + `tools/call` tester), `playground` (`/v1/chat/completions`, `/v1/messages`, `/v1/responses` + `X-ZRoute-Compression-*` headers + `Outcome`/`Recovery-Ref`), `compression`, `context` (redirect), `cache` (stats + flush via MCP), `health`, `models`, `endpoint`, `settings` (light/dark). `tsc --noEmit && npm run build` exit 0 (24 static routes). |
| **P3** | Prune & Remove Go Embedded UI | Deleted `gateway/internal/ui/` and `docs/handoff/agy-p3y-web-ui.md`; removed `UI` field and routes from `gateway/internal/api/router.go` and `gateway/cmd/zroute/main.go`. `CGO_ENABLED=0 GOAMD64=v2 GOOS=linux GOARCH=amd64 go build ./... && go vet ./... && go test -count=1 -timeout 60s ./...` passed 21/21 testable packages. |
| **P4** | Full Stack & Cold-Start Drill | Added `deploy/Dockerfile.ui`, `ui` service in `deploy/docker-compose.dev.yml`, `deploy/systemd/zroute-ui.service`, `deploy/kubernetes/base/{ui-deployment.yaml,ui-service.yaml}` (+ `kustomization.yaml`). Updated `scripts/local-setup.sh` & `scripts/local-verify.sh`. Cold-start drill from purged volumes (`local-down.sh --purge-volumes && rm -f deploy/.env.dev && ./scripts/local-setup.sh && ./scripts/local-verify.sh`) passed all 9 checks. |

## 2. Per-Page Smoke Table (Docker `zroute-dev-ui` on `:3000`)

| Route | HTTP Status | Result |
| --- | --- | --- |
| `/` | 307 -> 200 | PASS |
| `/login` | 200 | PASS |
| `/home` | 200 | PASS |
| `/dashboard/providers` | 200 | PASS |
| `/dashboard/api-manager` | 200 | PASS |
| `/dashboard/combos` | 200 | PASS |
| `/dashboard/auto-combo` | 200 (redirect to `/dashboard/combos`) | PASS |
| `/dashboard/quota` | 200 | PASS |
| `/dashboard/limits` | 200 (redirect to `/dashboard/quota`) | PASS |
| `/dashboard/logs` | 200 | PASS |
| `/dashboard/analytics` | 200 | PASS |
| `/dashboard/usage` | 200 (redirect to `/dashboard/analytics`) | PASS |
| `/dashboard/costs` | 200 | PASS |
| `/dashboard/mcp` | 200 | PASS |
| `/dashboard/playground` | 200 | PASS |
| `/dashboard/compression` | 200 | PASS |
| `/dashboard/context` | 200 (redirect to `/dashboard/compression`) | PASS |
| `/dashboard/cache` | 200 | PASS |
| `/dashboard/health` | 200 | PASS |
| `/dashboard/models` | 200 | PASS |
| `/dashboard/endpoint` | 200 | PASS |
| `/dashboard/settings` | 200 | PASS |

## 3. Kept, Hidden, and Dropped Pages

- **Kept (21 routes + `/`):** Listed in §2 above.
- **Hidden (`HILANG->SEMBUNYIKAN`, not linked in nav or implemented):** `translator`, `tokens`, `log-export` (export handled inline/archived logs in `logs`), and uncontracted `settings` tabs (kept only Appearance Light/Dark).
- **Dropped (Group B, omitted from `ZRoute/ui/`):** `gamification`, `leaderboard`, `radar`, `free-provider-rankings`, `free-tiers`, `chaos`, `a2a`, `acp-agents`, `cloud-agents`, `relay`, `conductor`, `orchestration`, `plugins`, `webhooks`, `memory`, `onboarding`, `changelog`, sponsor banners (`CheaperInference`, `Kimi`), `news`.

## 4. Cold-Start Drill (`./scripts/local-verify.sh` Output)

- `[PASS] 1. GET /api/health -> 200 status=ok`
- `[PASS] 2. MCP tools/list -> 44 KEEP tools`
- `[PASS] 3. Chat fixture replay -> 200 OK (mock-ok)`
- `[PASS] 4. Caveman Adaptive Safe=SKIPPED_POLICY vs Balanced=APPLIED (recovery_ref=26eddd2053f3874595a4eb18)`
- `[PASS] 5. Garage S3 archive round-trip -> TestArchiveRoundtripPostgresAndGarage PASS`
- `[PASS] 6. UI / + /login + admin /api/keys -> 200 OK`
- `[PASS] 7. UI Playground /v1/chat/completions -> 200 OK (mock-ok)`
- `[PASS] 8. UI MCP tools/call (omniroute_compression_status) -> 200 OK`
- `[PASS] 9. UI /dashboard/logs + /api/usage/call-logs -> 200 OK`

## 5. Deviations & Final Verification

- **Runtime Gateway Proxy Route Handlers (`ui/src/lib/gatewayProxy.ts`, `ui/src/app/api/[...path]/route.ts`, `ui/src/app/v1/[...path]/route.ts`):** Replaced build-time `next.config.mjs` `rewrites()` with runtime Next.js App Router catch-all proxy handlers so `ZROUTE_GATEWAY_URL` is resolved at container/process startup (`http://gateway:20128` in Docker Compose, `http://zroute-gateway:20128` in Kubernetes, `http://127.0.0.1:20128` locally) without rebuilding the image.
- **Go Build/Vet/Test:** `CGO_ENABLED=0 GOAMD64=v2 GOOS=linux GOARCH=amd64 go build ./... && go vet ./... && go test -count=1 -timeout 60s ./...` — 21/21 testable packages PASS.
- **Harness:** `./harness/run.sh` — 9/9 golden replay fixtures + Phase 3 Rust UDS benchmark PASS.
- **Frozen Contracts:** `sha256sum contracts/proto/dataplane.proto` = `b5f10c54928fc08b2cf04ae623b88502ed0e54769082ac4028c6d3e99da35110` (unchanged); `git status --short contracts/ db/migrations/001_baseline.sql` is empty.
- **Security/CDN Scan:** Zero external CDN URLs in `ui/src/` (only `http://127.0.0.1:20128` default fallback in `gatewayProxy.ts`). Zero real secrets committed.
- **VPS Cutover:** NOT executed and NOT included in this phase.
