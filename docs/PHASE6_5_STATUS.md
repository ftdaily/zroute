# ZRoute Phase 6.5 Status — GitHub Publish, CI & Local `systemd --user` Rehearsal

Status: **COMPLETE (Local Rehearsal & CI Run #1 Green — VPS Cutover NOT Executed, Phase 7 NOT Opened)**
Date: `2026-12-11`
Scope: Local-only (zero VPS access, zero SSH, zero production data, zero live provider calls).

---

## 1. Track A — GitHub Repository & CI Verification

- **Repository**: `https://github.com/ftdaily/zroute` (private)
- **Initial Snapshot Commit (`main`)**: `388659dd89587e4aa439e5a3c68dab4ca717630b` (`235` files, Phase 0–6 local snapshot; zero production claims)
- **Sensitive-file audit (`git ls-files`)**: **CLEAN** — zero `.env` (except `.env.example` / `deploy/.env.dev.example`), zero `dist/`, zero `deploy/dataplane-libs/`, zero `harness/fixtures/raw/`, zero `*.sqlite`/`*.dump`/`*.pem`/`*.key`.
- **GitHub Actions CI Run #1**:
  - **URL**: `https://github.com/ftdaily/zroute/actions/runs/48703154934`
  - **Result**: `completed` / **`success`** (green on first run, `7m30s`)
  - **Jobs/Steps verified**:
    - Frozen contract SHA-256 (`contracts/proto/dataplane.proto` = `b5f10c54928fc08b2cf04ae623b88502ed0e54769082ac4028c6d3e99da35110`)
    - Go `build`, `vet`, `test -count=1 ./...` (`CGO_ENABLED=0 GOAMD64=v2 GOOS=linux GOARCH=amd64`)
    - Rust `cargo build --release`, `cargo test`, `cargo clippy --all-targets -- -D warnings` (`RUSTFLAGS="-C target-cpu=x86-64-v2"`)
    - `./harness/run.sh` (9/9 Phase 0 + 11/11 Phase 5 parity + live UDS `0600` benchmark)

---

## 2. Track B — Local `systemd --user` Rehearsal (VPS Substitute)

### Unit Verification (`systemd-analyze --user verify`)
- Ran `systemd-analyze --user verify deploy/systemd/zroute-*.{socket,service,timer}`: zero syntax or dependency-cycle errors (expected dev-host warnings only for un-installed `/usr/local/bin/zroute` and `/usr/local/bin/zroute-dataplane`).

### Live `systemd --user` Rehearsal (Using Phase 6 `dist/zroute` & `dist/zroute-dataplane`)
- **1. Cold wake on first request**: `[PASS] cold_wake: before=inactive after=active health={"status":"ok","version":"0.1.0"}`
- **2. Idle-exit proxy (`--exit-idle-time=5s`, waited `7s`)**: `[PASS] idle_exit: proxy=inactive backend=inactive socket=active`
- **3. Asleep-skip healthcheck**: `[PASS] asleep_skip: healthcheck_exit=0 backend_after=inactive` (did NOT wake idle backend)
- **4. Dataplane kill + PG auth fallback**:
  - `[PASS] dataplane_killed: valid_chat=200, invalid_auth=401` (fail-open chat, fail-closed auth)
  - `[PASS] valkey_state_stopped_pg_fallback: valid_chat=200` (ADR-017 PostgreSQL fallback)
- **Total teardown**: Stopped/removed all temporary `zroute-rehearsal*` user units, `daemon-reload`, removed temp dir `/tmp/zroute-rehearsal`, stopped local Docker backing stack (`0 loaded units listed`, `NO_ZROUTE_PROCESSES`).

---

## 3. Explicit Gaps & Deferred Items

- **Kubernetes base render (`kubectl kustomize`)**: `kubectl` and `kustomize` are **not installed** on this local machine, so `deploy/kubernetes/base/` manifest rendering was not executed locally (recorded as an explicit gap; no tools installed outside scope).
- **VPS cutover**: **NOT executed** and awaits separate explicit user sign-off ([CUTOVER_CHECKLIST.md](CUTOVER_CHECKLIST.md)).
- **Phase 7**: **NOT opened** by this task.
