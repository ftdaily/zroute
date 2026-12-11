# ZRoute Phase 6.6 Status — Kubernetes Base Validation, Security Review & Release `v0.1.0`

Status: **COMPLETE (Local Release `v0.1.0` & Tag CI Green — VPS Cutover NOT Executed, Phase 7 NOT Opened)**
Date: `2026-12-11`
Scope: Local-only (zero VPS access, zero SSH, zero production data, zero live provider calls).

---

## 1. Track A — Kubernetes Base Validation (`deploy/kubernetes/base/`)

- **Tool**: Standalone official `kustomize v5.8.3` (extracted temporarily to `/tmp/kustomize-dl`, removed after validation; no system install).
- **Command**: `kustomize build deploy/kubernetes/base` -> **exit `0`** (zero manifest changes required).
- **Rendered YAML Summary (`6` documents total)**:
  - `Namespace`: `1` (`zroute`)
  - `ConfigMap`: `1` (`zroute-config`)
  - `Secret`: `1` (`zroute-secrets`, placeholder values only)
  - `PersistentVolumeClaim`: `1` (`zroute-state`)
  - `Deployment`: `1` (`zroute`, `zroute-gateway:local` + `zroute-dataplane:local` sidecar sharing `/run/zroute` `emptyDir`, port `20128`, `--healthcheck` liveness & `/api/health` readiness probes, CPU/memory requests & limits)
  - `Service`: `1` (`zroute` `ClusterIP` on port `20128`)

---

## 2. Track B — Security Review (`docs/SECURITY_REVIEW.md`)

Full evidence with `file:line` citations is recorded in [SECURITY_REVIEW.md](SECURITY_REVIEW.md):

| # | Control Area | Result | Notes |
| :--- | :--- | :--- | :--- |
| 1 | Auth fail-closed (API key, MCP scope, admin token, Valkey->PG->deny) | **PASS** | 1 non-critical defense-in-depth note (`tools/list` if `MCPServer()` called bypassing HTTP auth) |
| 2 | Log redaction (auth headers, secrets, canary strings, analytics) | **PASS** | Redacted synchronously before queue/insert/archive |
| 3 | SSRF protection in executor transport (URL provenance, redirects, IP filter, timeouts) | **PASS** | Public-IP check on resolved IPs, `CheckRedirect` rejects all redirects, 10s dial / 30s header timeouts |
| 4 | Secret at-rest (AES-256-GCM) & repo hygiene | **PASS** | Key from `ZROUTE_ENCRYPTION_KEY`, `Credentials.LogValue` redacted, zero real secrets in tracked files |
| 5 | UDS dataplane isolation (`0600` socket, `0700` dir, zero TCP) | **PASS** | 1 non-critical note (`prepare_socket_path` skips `chmod 0700` on pre-existing parent dirs) |
| 6 | Recovery isolation (tenant/session/hash scoping + negative tests) | **PASS** | 1 non-critical test-coverage note (negative cross-tenant tests live in `internal/recovery`, not `internal/mcp`) |

**Critical findings**: `0` (zero code refactoring needed).

---

## 3. Track C — Release `v0.1.0` & Tag CI

- **Annotated Tag**: `v0.1.0` -> commit `fa7ed44f0cf6094429c06f74bcc19c8a05887cff`
- **GitHub Release URL**: `https://github.com/ftdaily/zroute/releases/tag/v0.1.0`
- **Clean-Tag Build (`git archive v0.1.0`) Assets & `SHA256SUMS`**:
  - `zroute` (`CGO_ENABLED=0 GOAMD64=v2 GOOS=linux GOARCH=amd64 -trimpath -ldflags="-s -w"`, `43,962,528` bytes): `d8d6e04636337acae8931eca95eafdf77a7af019e6fd60ff2d7397cc7d8a9f87`
  - `zroute-dataplane` (`RUSTFLAGS="-C target-cpu=x86-64-v2" cargo build --release`, `14,766,744` bytes): `a791ecd3f936c9b45b9e665fc64de7f6e007782c8defe83391ec4488ae163681`
- **Downloaded Asset Verification**:
  - `sha256sum -c SHA256SUMS`: `zroute: OK`, `zroute-dataplane: OK`
  - Standalone gateway healthcheck (`ZROUTE_LISTEN_ADDR=127.0.0.1:20168 ./zroute --healthcheck`): **exit `0`** (`GET /api/health` returned `{"status":"degraded","version":"0.1.0"}` without backing DB/Valkey/Dataplane).
- **Tag CI Run (`v0.1.0`)**:
  - **URL**: `https://github.com/ftdaily/zroute/actions/runs/48705017852`
  - **Result**: `completed` / **`success`**

---

## 4. Final Verification & Explicit Scope Notice

- Frozen `contracts/proto/dataplane.proto` SHA-256: `b5f10c54928fc08b2cf04ae623b88502ed0e54769082ac4028c6d3e99da35110` (unchanged).
- Go (`CGO_ENABLED=0 GOAMD64=v2`), Rust (`x86-64-v2`), and `./harness/run.sh` all verified green.
- **VPS cutover has NOT been executed** and awaits separate explicit user sign-off ([CUTOVER_CHECKLIST.md](CUTOVER_CHECKLIST.md)).
- **Phase 7 is NOT opened** by this task.
