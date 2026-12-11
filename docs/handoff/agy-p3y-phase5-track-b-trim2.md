# Handoff: Phase 5 Track B — Caveman `trim2` Evaluation & Integration (`w2:p3Y`)

Working directory: `/home/zuxler/Guest Folder/_OMNIROUTE REWRITE/ZRoute`
Language: **English only** for all new code, comments, and tests.

## Read First
1. `docs/audit/caveman-trim2.md` (Phase 0 audit: `JuliusBrussee/caveman v5.1.0`, commit `35c0b3066f039a5e49f07faec2585270da15e37f`, `engine/trim2`)
2. `gateway/internal/compression/dispatcher.go` (sole compression entrypoint, ADR-004)
3. `gateway/internal/executor/executor.go` (where `compression.Dispatcher.Apply` is called)
4. `gateway/cmd/zroute-bench/main.go` & `harness/e2e_phase3.py` & `harness/run.sh`

## Hard Constraints
- `contracts/**`, `db/migrations/001_baseline.sql`, and `dataplane/**` are **READ-ONLY**.
- Do NOT alter MCP (Phase 4) or Garage archive behavior.
- Pre-trim2 `zroute` binary size is recorded as `57207274` bytes.

## Deliverables

### 1. Pin & Verify `github.com/JuliusBrussee/caveman v5.1.0` in `ZRoute/gateway/`
- Run `cd gateway && go get github.com/JuliusBrussee/caveman@v5.1.0`.
- Verify:
  - `go.mod` / `go.sum` pins `v5.1.0`.
  - `go list -f '{{.Imports}}' github.com/JuliusBrussee/caveman/engine/trim2` contains **Go stdlib packages only** (zero external deps, zero CGO).
  - `CGO_ENABLED=0 GOAMD64=v2 GOOS=linux GOARCH=amd64 go build ./...` succeeds.
  - Measure post-trim2 binary size (`go build -o /tmp/zroute-post-trim2 ./cmd/zroute && stat -c%s /tmp/zroute-post-trim2`) and report exact delta vs `57207274` bytes.

### 2. Integrate `"caveman"` Behind `gateway/internal/compression/dispatcher.go` (ADR-004, ADR-014, ADR-018)
- Add `Profile string` to `compression.Request` (empty defaults to `"adaptive_safe"`).
- Wire optional `X-ZRoute-Compression-Profile` header in `executor.go` into `compression.Request.Profile`.
- Create `gateway/internal/compression/caveman.go` (or add cleanly to `compression`):
  - **Profile gate**: `"caveman"` is ONLY active when `Profile == "balanced" || Profile == "aggressive"`. Under `"adaptive_safe"` (default) or `"off"` or any other profile, `"caveman"` returns `SKIPPED_POLICY` unconditionally (ADR-002 / Phase 5 rule).
  - **No double compression (ADR-014)**: If `r.AlreadyCompressed` is true, return `SKIPPED_POLICY`. Content transformed by Rust engines must NEVER enter `trim2`, and content transformed by `trim2` must NEVER enter Rust engines.
  - **Recovery first (ADR-018)**: Require `d.Recovery != nil && r.Tenant != "" && r.Session != "" && d.Recovery.Ready(ctx)`. Save the original block via `d.Recovery.Save(ctx, r.Tenant, r.Session, []byte(text))` **before** calling `trim2.Compress`. If recovery is unavailable or Save fails, return `SKIPPED_POLICY` (or `PASSTHROUGH_ERROR` on Save failure).
  - **Protected content invariants**:
    - Never touch `system` / `developer` prompts, `tools` definitions/arguments, `thinking` / `reasoning_signature`, `cache_control` / `frozen` prefixes, code fences (` ``` `), or edit anchors (`@@ `, `<<<<<<<`, `=======`, `>>>>>>>`, unified diff headers `--- `/`+++ `).
    - Run `trim2.Compress` only on eligible `role: "tool"` or plain-text non-system `role: "user"` blocks that pass the safety checks above (note: check what `trim2` API returns — e.g. `trim2.Compress(text)` — and keep it strict).
    - **Quality gate**: verify output is non-empty, `len(after) < len(before)`, and all edit anchors (if any) are preserved verbatim. If not, discard and keep original (`SKIPPED_POLICY`).
    - **Important**: If `trim2` fails quality gates on the harness fixtures (corrupts edit anchors, increases tokens/length, or violates safety invariants), leave `"caveman"` as passthrough by default and document the exact failure honestly — do NOT force it on!

### 3. Tests & Benchmark (`internal/compression/caveman_test.go`, `cmd/zroute-bench/main.go`, `harness/`)
- `internal/compression/caveman_test.go`:
  - Test `Adaptive Safe` (default) -> `caveman` is `SKIPPED_POLICY` passthrough even with recovery ready.
  - Test `Balanced` without recovery (`Recovery == nil` or `Ready == false`) -> `SKIPPED_POLICY` passthrough (ADR-018).
  - Test `Balanced` with recovery ready -> saves original before compressing, compresses verbose prose, preserves system prompt / tool definitions / `thinking` / `cache_control` / code fences / edit anchors.
  - Test `AlreadyCompressed: true` -> `SKIPPED_POLICY` (ADR-014).
- Update `gateway/cmd/zroute-bench/main.go`:
  - Benchmark `off`, `lite`, `tool-schema`, `session-dedup`, `headroom`, `rtk`, `caveman@adaptive_safe`, `caveman@balanced` (using `Profile` for `caveman@...`).
- Update `harness/run.sh` (or `harness/e2e_phase3.py`):
  - Ensure `./harness/run.sh` runs the existing 9 fixtures, the `zroute-bench` ON/OFF benchmark (including `caveman@adaptive_safe` & `caveman@balanced`), AND `go test ./internal/translator/...` (or a Python parity check) so `./harness/run.sh` validates all 9 old + 11 new parity fixtures + per-engine benchmark.

## Verification Before Reporting
Run:
`cd gateway && CGO_ENABLED=0 GOAMD64=v2 GOOS=linux GOARCH=amd64 go build ./... && go vet ./... && go test -timeout 60s ./internal/compression/... ./internal/executor/... ./cmd/zroute-bench/...`
and `./harness/run.sh` (from `ZRoute/`).
Report exact binary size delta, `trim2` imports check, benchmark table, and test results.
