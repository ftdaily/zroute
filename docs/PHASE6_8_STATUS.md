# ZRoute Phase 6.8 Status — Reproducible Release `v0.1.1`

Status: **COMPLETE (Local Reproducible Release `v0.1.1` Published & Verified — VPS Cutover NOT Executed, Phase 7 NOT Opened)**
Date: `2026-12-11`
Scope: Local-only (zero VPS access, zero SSH, zero production data, zero live provider calls).

---

## 1. Frozen Candidate & Release Tag

- **Annotated Tag**: `v0.1.1` -> commit `d29b88322d5f48c98ee22153ba7f88a6567bdedc` (`main` frozen before tag creation, zero code changes after tagging).
- **GitHub Release URL**: `https://github.com/ftdaily/zroute/releases/tag/v0.1.1`
- **Tag `v0.1.1` CI Run**: `https://github.com/ftdaily/zroute/actions/runs/48710753045` — `completed` / **`success`**.

---

## 2. Two-Path Reproducible Build From `git archive v0.1.1` (`scripts/build-release.sh`)

Built purely via [scripts/build-release.sh](file:///home/zuxler/Guest%20Folder/_OMNIROUTE%20REWRITE/ZRoute/scripts/build-release.sh) from two clean `git archive v0.1.1` exports at distinct paths (`/tmp/rel-a/src` vs `/tmp/rel-b/deep/path/src`):

| Asset | Size (Bytes) | Path A SHA-256 | Path B SHA-256 | Identical? |
| :--- | :--- | :--- | :--- | :--- |
| `zroute` (`CGO_ENABLED=0 GOAMD64=v2 GOOS=linux GOARCH=amd64`) | `43,962,492` | `8afaef44f4a2ec9a04113dadb4b772911be41187808e447201b9a965404d9932` | `8afaef44f4a2ec9a04113dadb4b772911be41187808e447201b9a965404d9932` | **YES (bit-for-bit)** |
| `zroute-dataplane` (`target-cpu=x86-64-v2`, `--locked`) | `11,669,488` | `137164f1303e98164f0d70025a1519780222dd27e3edfe21d2057c05eba35ade` | `137164f1303e98164f0d70025a1519780222dd27e3edfe21d2057c05eba35ade` | **YES (bit-for-bit)** |

### Offline `trim2` Proof
- Executed `TestCavemanProfileGateAndADR018` compiled from `/tmp/rel-a/src/gateway` inside an isolated empty network namespace (`unshare -rn`): **PASS (`0.06s`)** — confirms `trim2` `model.bin` is embedded with zero runtime downloads.

---

## 3. Downloaded Release Asset Verification (`/tmp/rel-verify`)

All 3 release assets (`zroute`, `zroute-dataplane`, `SHA256SUMS`) were downloaded from `https://github.com/ftdaily/zroute/releases/download/v0.1.1/` into a clean `/tmp/rel-verify` directory:
- `sha256sum -c SHA256SUMS`: `zroute: OK`, `zroute-dataplane: OK`.
- **Downloaded `zroute-dataplane`**: bound UDS socket with **`UDS_MODE=600`**.
- **Downloaded `zroute --dataplane-check`**: **`DATAPLANE_CHECK_EXIT=0`** (`ContractMajor == 1` handshake verified).
- **Downloaded `zroute --healthcheck`**: **`HEALTHCHECK_EXIT=0`** (`GET /api/health` -> `200 {"status":"degraded","version":"0.1.0"}` standalone without DB/Valkey).

---

## 4. Frozen Integrity & Scope Closure

- Frozen `contracts/proto/dataplane.proto` SHA-256: `b5f10c54928fc08b2cf04ae623b88502ed0e54769082ac4028c6d3e99da35110` (unchanged).
- **VPS cutover has NOT been executed** and awaits separate explicit user sign-off ([CUTOVER_CHECKLIST.md](CUTOVER_CHECKLIST.md)).
- **Phase 7 is NOT opened**; the project stops at local release **`v0.1.1`** until user decides on cutover.
