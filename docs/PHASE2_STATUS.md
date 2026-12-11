# ZRoute Phase 2 Status (Go Gateway M1–M6)

> **Scope:** Local Go gateway implementation (`ZRoute/gateway/` + `ZRoute/db/queries/` + `ZRoute/deploy/docker-compose.dev.yml`). Pure Repo Start — no VPS access, no production snapshots, no live provider calls.

---

## Milestone Checklist (M1–M6)

- [x] **M1 — Skeleton:** `gateway/cmd/zroute/main.go`, `internal/config/config.go`, `internal/api/router.go`, `internal/httpx/http.go`, `internal/dataplane/client.go` (UDS gRPC stub with deadlines, circuit breaker, graceful degrade), `internal/compression/dispatcher.go` (unified Go dispatcher interface, passthrough-only, no `trim2`), `GET /api/health` (`200`, `{status, version}`).
- [x] **M2 — Auth & Policy:** `internal/auth/{auth.go,keys.go,README.md}`, `db/queries/api_keys.sql`, `/api/keys` CRUD/revoke/ban, `allowedModels` (`403 KEY_POLICY_DENIED`), fail-closed `Valkey-State` -> `PostgreSQL` fallback, instant ban invalidation via `Valkey-State` delete + Pub/Sub.
- [x] **M3 — Connections & Quota:** `internal/connections/connections.go`, `internal/quota/quota.go`, `db/queries/connections_quotas.sql`, `/api/providers` CRUD with AES-256-GCM at-rest encryption and secret redaction, `/api/usage/quota` tracking.
- [x] **M4 — Executor (OpenAI + Anthropic + CC-Compatible):**
  - `internal/registry/{registry.go,identity.go}` loading `contracts/registry/providers/*.json` dynamically (zero hardcoded provider values).
  - `internal/executor/{executor.go,translate.go,transport.go,ordered_transport.go,xxhash.go,cc.go,cc_stream.go}` supporting OpenAI, Anthropic, and CC-compatible (`forceStream` SSE accumulation, `xxHash64` CCH signing, `CLAUDE_CODE_CLIENT_VERSION` / `CLAUDE_CODE_CLIENT_BUILD_REVISION` env overrides, `r.Context()` cancellation, SSRF-guarded transport, immutable pre-compression snapshot).
  - Unblocked via local loopback capture of `/usr/bin/claude` (`2.1.198`) + `OmniRoute` `32024af0` reference code, recorded in `docs/audit/cc-identity-intercept.md` and `contracts/registry/providers/claude-code-compatible.json`.
- [x] **M5 — Minimal Combo Resolver:** `internal/combo/combo.go`, `db/queries/combos.sql`, `/api/combos` CRUD + multi-step fallback across connections honoring per-connection `targetFormat` and forwarding last upstream error.
- [x] **M6 — Complete Logs, Basic Analytics & Topology Stub:** `internal/logs/{logs.go,postgres.go,http.go,README.md}`, `internal/analytics/analytics.go`, `internal/events/events.go`, `db/queries/logs_analytics.sql`, bounded async batch writer with header/secret redaction, daily `analytics_usage` upsert, and `GET /api/events/topology` SSE stub.

---

## Conscious Deviations (Go v1)
1. **No npm auto-refresh (`identity.npmAutoRefresh: false`):** Unlike `OmniRoute/src/shared/constants/claudeCodeClient.ts`, the Go gateway does not fetch `@anthropic-ai/claude-code` from `registry.npmjs.org` in the background; it reads pinned values from `contracts/registry/providers/claude-code-compatible.json` with runtime overrides via `CLAUDE_CODE_CLIENT_VERSION` and `CLAUDE_CODE_CLIENT_BUILD_REVISION`.
2. **Contract Alignment from M1–M3:** `GET /api/health` returns `{status, version}` strictly per `contracts/http/openapi.json` (`additionalProperties: false`); dependency health is emitted via `log/slog`. `x-api-key` auth is restricted to native Anthropic ingress (`/v1/messages`, `/v1/messages/count_tokens`) per `openapi.json`, while `Authorization: Bearer` is accepted across `/v1/*`.

---

## Verification Results
- **Go Build / Vet / Test (`ZRoute/gateway`):**
  - `CGO_ENABLED=0 GOAMD64=v2 GOOS=linux GOARCH=amd64 go build ./...` -> exit `0`
  - `go vet ./...` -> exit `0`
  - `go test ./...` -> exit `0` (`14/14` packages passing, including `TestGoldenNativeFixtures`, `TestCCFixtureStreamAndAccumulation`, `TestSnapshotProtection`, `TestComboFallback`, `TestClientCancellation`)
- **Hardcode Scan (`gateway/internal/`, `gateway/cmd/`, excluding `*_test.go`):** `NONE_HARDCODED`
- **Golden Replay Harness (`./ZRoute/harness/run.sh`):** exit `0`, `9/9` sanitized fixtures PASS + `8`-engine ON/OFF benchmark.
- **Frozen File Integrity (`sha256sum`):** `contracts/proto/dataplane.proto` (`b5f10c54928fc08b2cf04ae623b88502ed0e54769082ac4028c6d3e99da35110`), `contracts/proto/README.md`, `contracts/mcp/tools.json`, `contracts/http/openapi.json`, `contracts/registry/provider.schema.json`, and `db/migrations/001_baseline.sql` unchanged.

---

## Deferred Items (Not Implemented in Phase 2)
- **Rust Dataplane Engine Integration (Phase 3):** `gateway/internal/dataplane` is a UDS gRPC stub with graceful degrade; Rust compression/semantic/tokenizer execution is Phase 3.
- **Caveman `trim2` Integration:** Only the Go dispatcher interface (`internal/compression`) is present; `trim2` integration is a separate post-M4 evaluation task.
- **Full MCP Server (Phase 4):** `contracts/mcp/tools.json` (44 tools) is not yet served by Go.
- **Garage S3 Archive Worker (Phase 4):** Only baseline `archive_manifests` schema exists; cold archive export/read is Phase 4.
