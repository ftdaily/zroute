# Handoff: Phase 6.7 Track A (Go) — MCP `tools/list` Auth & Cross-Tenant Recovery Tests (`w2:p3Y`)

Working directory: `/home/zuxler/Guest Folder/_OMNIROUTE REWRITE/ZRoute`
Language: **English only** for all new code, comments, and tests.

## Hard Constraints
- `contracts/**`, `db/migrations/001_baseline.sql`, `db/migrations/002_api_key_scopes.sql`, and `dataplane/**` are **READ-ONLY** for this handoff.
- Do NOT alter public behavior for valid authenticated callers (`tools/list` still returns exact 44 tools for authorized keys).

## Deliverables

### 1. Defense-in-depth `tools/list` in `gateway/internal/mcp/auth.go`
- In `scopeMiddleware()` (`gateway/internal/mcp/auth.go:96-114`):
  - Inside `case "tools/list":`, check `if !ok { return nil, errors.New("UNAUTHORIZED: authentication required") }` **before** calling `next(ctx, method, req)`!
  - This guarantees that even if exported `Server.MCPServer()` is ever invoked directly (bypassing HTTP `opts.Auth.Authenticate` middleware), unauthenticated `tools/list` is rejected fail-closed instead of returning the unfiltered 44-tool catalog.

### 2. Named Negative Tests in `gateway/internal/mcp/server_test.go`
1. **`TestMCPServerToolsListRejectsUnauthenticatedDirectCall`**:
   - Construct `srv` via `mcp.New(...)`.
   - Connect directly to `srv.MCPServer()` using `mcp.NewInMemoryTransports()` (NO HTTP auth middleware, NO `auth.Principal` in context).
   - Call `session.ListTools(ctx, &mcp.ListToolsParams{})` and assert it returns a non-nil error containing `"UNAUTHORIZED"`.
2. **`TestMCPCCRRetrieveCrossTenantAndCrossSessionIsolation`**:
   - Save a recovery artifact in `rec` bound to `("tenant-alpha", "session-alpha")`.
   - Call `omniroute_ccr_retrieve` via MCP stream handler as:
     - `tenant-beta` with `X-ZRoute-Session-Id: session-alpha` -> assert `IsError == true` and error code `"NOT_FOUND"` (never leaks `tenant-alpha`'s artifact).
     - `tenant-alpha` with `X-ZRoute-Session-Id: session-beta` -> assert `IsError == true` and error code `"NOT_FOUND"` (cross-session isolation).
     - `tenant-alpha` with `X-ZRoute-Session-Id: session-alpha` -> assert `IsError == false` and original content matches verbatim.

## Verification
Run:
`cd gateway && CGO_ENABLED=0 GOAMD64=v2 GOOS=linux GOARCH=amd64 go build ./... && go vet ./... && go test -count=1 -v ./internal/mcp/... -run 'TestMCPServerToolsListRejectsUnauthenticatedDirectCall|TestMCPCCRRetrieveCrossTenantAndCrossSessionIsolation|TestToolsListMatches44ContractTools|TestAuthAndScopeEnforcement'`
Report exact test output.
