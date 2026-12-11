# ZRoute Phase 6.7 Status — Non-Critical Security Hardening & Reproducible Release Builds

Status: **COMPLETE (`v0.1.1-candidate` on `main` — VPS Cutover NOT Executed, Phase 7 NOT Opened)**
Date: `2026-12-11`
Scope: Local-only (zero VPS access, zero production data, zero live provider calls).

---

## 1. Track A — Closure of All 3 Non-Critical Notes From `docs/SECURITY_REVIEW.md`

| # | Item | Fix Implemented | Named Verification Test(s) | Status |
| :--- | :--- | :--- | :--- | :--- |
| 1 | MCP `tools/list` defense-in-depth (`gateway/internal/mcp/auth.go`) | `scopeMiddleware()` now rejects unauthenticated `tools/list` (`!ok` for `auth.Principal(ctx)`) with `UNAUTHORIZED: authentication required` **before** invoking `next`, protecting direct `Server.MCPServer()` callers as well as HTTP middleware. | `TestMCPServerToolsListRejectsUnauthenticatedDirectCall` (`gateway/internal/mcp/server_test.go`) | **PASS** |
| 2 | `prepare_socket_path` dir ownership/mode (`dataplane/src/grpc/mod.rs`) | Added `current_euid()` (`/proc/self`) and `validate_parent_dir_policy()`: owned existing parent dirs are tightened to `0o700`; unowned permissive dirs (`(mode & 0o077) != 0`) are refused with `PermissionDenied` (never silently `chmod`-ing another user's dir). | `prepare_socket_path_tightens_owned_existing_dir_to_0700`, `prepare_socket_path_rejects_unowned_permissive_dir` (`dataplane/src/grpc/mod.rs`) | **PASS** |
| 3 | Cross-tenant/session recovery isolation test in `internal/mcp` (`gateway/internal/mcp/server_test.go`) | Added MCP-handler-level negative isolation tests for `omniroute_ccr_retrieve` across distinct tenants and distinct `X-ZRoute-Session-Id` values. | `TestMCPCCRRetrieveCrossTenantAndCrossSessionIsolation` (`gateway/internal/mcp/server_test.go`) | **PASS** |

---

## 2. Track B — Reproducible Release Builds (`scripts/build-release.sh`)

### Root Cause of Phase 6 (`742b494b...`) vs `v0.1.0` (`a791ecd3...`) Hash Divergence
- **Gateway (`zroute`)**: Already used `-trimpath -ldflags="-s -w"`, so Phase 6 and `v0.1.0` produced the identical hash `d8d6e046...`.
- **Dataplane (`zroute-dataplane`)**: Phase 6 built from `/home/zuxler/Guest Folder/_OMNIROUTE REWRITE/ZRoute/dataplane` while `v0.1.0` built from `/tmp/zroute-release-src/dataplane` with default parallel `codegen-units = 16`, unstripped symbols/DWARF debug paths, and un-remapped `SRC_DIR` / `CARGO_HOME` paths embedded in panic/location metadata.

### Reproducibility Configuration Applied
- `dataplane/Cargo.toml` `[profile.release]`: `codegen-units = 1`, `debug = 0`, `strip = "symbols"`, `incremental = false`.
- [scripts/build-release.sh](file:///home/zuxler/Guest%20Folder/_OMNIROUTE%20REWRITE/ZRoute/scripts/build-release.sh):
  - Go: `CGO_ENABLED=0 GOAMD64=v2 GOOS=linux GOARCH=amd64 go build -trimpath -buildvcs=false -ldflags="-s -w -buildid="`
  - Rust: `CARGO_INCREMENTAL=0 SOURCE_DATE_EPOCH=1700000000 RUSTFLAGS="-C target-cpu=x86-64-v2 --remap-path-prefix=$SRC_DIR=/build --remap-path-prefix=$CARGO_HOME_DIR=/cargo --remap-path-prefix=$HOME=/home -C symbol-mangling-version=v0" cargo build --release --locked`

### Two-Path Clean `git archive` Proof (`a36c6ed`)

| Binary | Path A (`/tmp/zroute-repro-a/src`) SHA-256 | Path B (`/tmp/zroute-repro-b/deep/nested/path/src`) SHA-256 | Identical? |
| :--- | :--- | :--- | :--- |
| `zroute` | `8afaef44f4a2ec9a04113dadb4b772911be41187808e447201b9a965404d9932` | `8afaef44f4a2ec9a04113dadb4b772911be41187808e447201b9a965404d9932` | **YES (bit-for-bit)** |
| `zroute-dataplane` | `137164f1303e98164f0d70025a1519780222dd27e3edfe21d2057c05eba35ade` | `137164f1303e98164f0d70025a1519780222dd27e3edfe21d2057c05eba35ade` | **YES (bit-for-bit)** |

---

## 3. Final Verification & Explicit Scope Notice

- **Go (`CGO_ENABLED=0 GOAMD64=v2`)**: `go build/vet/test -count=1 ./...` -> **exit 0, 21/21 testable packages PASS**.
- **Rust (`target-cpu=x86-64-v2`)**: `cargo test` (**114/114 PASS**: 113 unit + 1 UDS integration) + `cargo clippy --all-targets -- -D warnings` (**0 warnings**).
- **Golden Replay & UDS Harness (`./harness/run.sh`)**: **exit 0** (9/9 Phase 0 + 11/11 Phase 5 parity + live UDS `0600` benchmark PASS).
- **Frozen `contracts/proto/dataplane.proto` SHA-256**: `b5f10c54928fc08b2cf04ae623b88502ed0e54769082ac4028c6d3e99da35110` (unchanged).
- **VPS cutover has NOT been executed** and awaits separate explicit user sign-off ([CUTOVER_CHECKLIST.md](CUTOVER_CHECKLIST.md)).
- **Phase 7 is NOT opened**; the project pauses locally at **`v0.1.1-candidate`** on `main`.
