# ZRoute Security Review (Phase 6.6)

Date: `2026-12-11`
Scope: Static code & config audit across `gateway/`, `dataplane/`, `deploy/`, `harness/fixtures/sanitized/`, and `contracts/`.
Summary: **0 CRITICAL findings** | **6/6 core controls PASS** | **3 NON-CRITICAL defense-in-depth notes** (no code refactoring performed).

---

## Security Control Summary

| # | Control Area | Status | Primary Evidence (`file:line`) | Findings |
| :--- | :--- | :--- | :--- | :--- |
| 1 | Auth fail-closed (API key, MCP scope, admin token, Valkey->PG->deny) | **PASS** | `gateway/internal/auth/auth.go:71-168`; `gateway/internal/api/router.go:60-88`; `gateway/internal/mcp/server.go:161-199`; `gateway/internal/mcp/auth.go:91-148` | 1 non-critical defense-in-depth note (`tools/list` if `MCPServer()` called bypassing HTTP auth) |
| 2 | Log redaction (auth headers, secrets, canary strings, analytics) | **PASS** | `gateway/internal/logs/logs.go:122,235-398`; `gateway/internal/logs/postgres.go:53,65-70,100`; `gateway/internal/executor/executor.go:202,301,525-541`; `gateway/internal/config/config.go:53-58` | None |
| 3 | SSRF protection in executor transport (URL provenance, redirects, IP filter, timeouts) | **PASS** | `gateway/internal/executor/transport.go:19-75`; `gateway/internal/executor/ordered_transport.go:31-57`; `gateway/internal/registry/registry.go:125-128`; `gateway/internal/connections/connections.go:169-176,299` | None |
| 4 | Secret at-rest (AES-256-GCM) & repo hygiene | **PASS** | `gateway/internal/connections/connections.go:24-70,153`; `gateway/internal/config/config.go:27-33`; `.gitignore:13-24` | None (only synthetic test placeholders like `fake-inference-key`, `sk-mock-placeholder` in repo) |
| 5 | UDS dataplane isolation (`0600` socket, `0700` dir, zero TCP) | **PASS** | `dataplane/src/grpc/mod.rs:104-151`; `dataplane/src/main.rs:14-43`; `deploy/systemd/zroute-dataplane.service:9-11`; `gateway/internal/dataplane/client.go:36-38` | 1 non-critical note (`prepare_socket_path` skips `chmod 0700` on pre-existing parent dirs; brief `bind`->`chmod` window) |
| 6 | Recovery artifact isolation (tenant/session/hash scoping + negative tests) | **PASS** | `gateway/internal/recovery/store.go:55-138`; `gateway/internal/recovery/s3.go:49-58`; `gateway/internal/recovery/valkey.go:50,64`; `gateway/internal/recovery/store_test.go:85-89,123-126`; `gateway/internal/mcp/handlers_compression.go:19-29,381-383` | 1 non-critical test-coverage note (cross-tenant negative test lives in `internal/recovery`, not duplicated in `internal/mcp/server_test.go`) |

---

## Detailed Findings & Recommendations (Non-Critical Only)

1. **Auth (`gateway/internal/mcp/auth.go:96-100`) — Defense-in-depth on `tools/list`:**
   - *Observation*: Over HTTP (`/api/mcp/stream`, `/api/mcp/sse`, `/api/mcp/status`), `opts.Auth.Authenticate` always authenticates before `scopeMiddleware` runs. However, inside `scopeMiddleware` itself, `case "tools/list"` has `if err != nil || !ok { return res, err }`, which would return the unfiltered tool list if exported `Server.MCPServer()` (`gateway/internal/mcp/server.go:203`) were ever invoked directly without auth middleware.
   - *Recommendation*: Return an empty `*mcp.ListToolsResult` or `UNAUTHORIZED` error when `!ok` inside `tools/list` in a future hardening pass.
2. **UDS Dataplane (`dataplane/src/grpc/mod.rs:110-114,132-133`) — Pre-existing dir & `umask`:**
   - *Observation*: `prepare_socket_path` only sets `0o700` when creating a new parent directory; in container mounts where `/run/zroute` already exists, host/mount permissions apply unless `UMask=0077` is set (as in `deploy/systemd/zroute-dataplane.service`).
   - *Recommendation*: Explicitly verify/enforce `0o700` on owned parent directories or set `umask` before `UnixListener::bind` in a future hardening pass.
3. **Recovery MCP Test Coverage (`gateway/internal/mcp/server_test.go:537,570`):**
   - *Observation*: Cross-tenant, cross-session, and delimiter-collision negative tests are thoroughly verified at the `recovery.Store` and `ValkeyState` layers (`gateway/internal/recovery/store_test.go:85-89`, `valkey_test.go:75-77`), while `internal/mcp/server_test.go` exercises `omniroute_ccr_retrieve` only on the positive path.
   - *Recommendation*: Add an MCP-level negative `omniroute_ccr_retrieve` test with a second `auth.Key` in `internal/mcp/server_test.go`.

---

## Executed Security Verification Tests
```text
cd gateway && go test -count=1 ./internal/logs ./internal/connections ./internal/recovery ./internal/auth ./internal/api ./internal/mcp ./internal/executor
```
All 7 security-critical packages passed (`exit 0`).
