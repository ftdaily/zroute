# Phase 6.10 Status — ZRoute v0.2.0 Release

**Status:** Complete (`v0.2.0` released, local-only). **VPS cutover has NOT been executed** and awaits separate user sign-off. No new phase is opened.

## 1. Release Metadata

- **Commit (`main`):** `a37c8fd6478e0d844de4fdd34737eec7e6eeeeaf`
- **Tag:** `v0.2.0`
- **GitHub Release:** https://github.com/ftdaily/zroute/releases/tag/v0.2.0
- **GitHub Actions CI (`v0.2.0`):** https://github.com/ftdaily/zroute/actions/runs/48726830738 (`success`)

## 2. Reproducible Release Asset Hashes (`scripts/build-release.sh` from `git archive v0.2.0`)

Two clean builds from `/tmp/zroute-v020-a/src` and `/tmp/zroute-v020-b/deep/path/src` produced bit-identical `SHA256SUMS`:

| Artifact | SHA-256 | Comparison vs `v0.1.1` |
| --- | --- | --- |
| `zroute` | `8afaef44f4a2ec9a04113dadb4b772911be41187808e447201b9a965404d9932` | Identical to `v0.1.1` (the temporary embedded Go UI was never committed in `v0.1.1` and was removed prior to tagging `v0.2.0`) |
| `zroute-dataplane` | `137164f1303e98164f0d70025a1519780222dd27e3edfe21d2057c05eba35ade` | Identical to `v0.1.1` (no `dataplane/` source changes) |

## 3. Release & Regression Verification

- **Downloaded Release Assets (`gh release download v0.2.0`):**
  - `sha256sum -c SHA256SUMS`: `zroute: OK`, `zroute-dataplane: OK`
  - `zroute --healthcheck`: exit `0`
- **Go (`CGO_ENABLED=0 GOAMD64=v2 GOOS=linux GOARCH=amd64`):** `go build ./... && go vet ./... && go test -count=1 -timeout 60s ./...` — 21/21 testable packages PASS
- **Rust (`target-cpu=x86-64-v2`):** `cargo test` (113 unit + 1 UDS integration) + `cargo clippy --all-targets -- -D warnings` — PASS (0 warnings)
- **Harness:** `./harness/run.sh` — 9/9 golden replay + Phase 3 Rust UDS benchmark PASS
- **Frozen Proto SHA-256:** `b5f10c54928fc08b2cf04ae623b88502ed0e54769082ac4028c6d3e99da35110` (`contracts/proto/dataplane.proto` unchanged)
