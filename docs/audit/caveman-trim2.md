# Audit: `JuliusBrussee/caveman` `engine/trim2` (Phase 0)

> **Scope:** Read-only dependency, license, API, model-artifact, CGO, and `x86-64-v2` compatibility audit of `JuliusBrussee/caveman` `engine/trim2` (`ADR-002`). No `.go` files were added to `ZRoute/`.

---

## 1. Pinned Version & Provenance

| Field | Verified Value |
|---|---|
| Repository | `https://github.com/JuliusBrussee/caveman` |
| Pinned Tag | `v5.1.0` (`Caveman 5.1.0`, published `2026-11-30T05:32:43Z`) |
| Commit SHA | `35c0b3066f039a5e49f07faec2585270da15e37f` |
| Go Module Path | `github.com/JuliusBrussee/caveman` (`go 1.26.11` in `go.mod`) |
| Target Import Path | `github.com/JuliusBrussee/caveman/engine/trim2` (package name `trim2`) |

---

## 2. License Audit

- **Repository License:** `Apache-2.0` (`LICENSE` at repo root: Apache License, Version 2.0, January 2004).
- **Third-Party Notice inside `engine/trim2/`:** `engine/trim2/LICENSE-go` (BSD-3-Clause, `Copyright 2009 The Go Authors`).
- **Compatibility:** Both `Apache-2.0` and `BSD-3-Clause` are permissive and compatible with ZRoute's Go 1.27 gateway.

---

## 3. Package API & Semantics (`github.com/JuliusBrussee/caveman/engine/trim2`)

Verified via `go doc ./engine/trim2`:
- **Behavior:** Query-aware extractive context compression. Given `(context, query)` and `Options`, it returns a **verbatim subset of `context` lines in original order** with one short marker line where lines were removed; **it never rewrites a line**.
- **Model & Selection:** Scores each line using a 2-stage gradient-boosted tree ensemble (`KEEP v2`: stage-1 base features + stage-2 sequence-aware contextual features) and selects lines via exact `O(N)` Viterbi token-knapsack DP (or legacy thresholding).
- **Failure Mode:** Deterministic, no network, no runtime filesystem I/O. Fails closed to unchanged `context` on unknown operating point, unusable model, blank/vague query, small/oversized input, marker-like lines, or negligible cut.
- **Key Exported Symbols:**
  - `func Compress(context, query string, opts Options) Result`
  - `func Score(context, query string) ([]string, []float64, error)` / `func ScoreWith(m *Forest, context, query string) ([]string, []float64)`
  - `func ParseModel(b []byte) (*Forest, error)` / `func ModelInfo() (string, error)`
  - `func ClassifyShape(lines []string) string` / `func IsWholeContentQuery(query string) bool` / `func ShouldRefuseQuery(query, point string) bool`
  - `func LineFeatures(context, query string) ([]string, [][]float32)` / `func LineFeaturesWithAux(context, query string) ([]string, [][]float32, *Stage2Aux)`
  - `func BuildStage2Rows(...)` / `func BuildStage2RowsWithAux(...)`
  - Types: `Options`, `Policy`, `Result`, `Forest`, `Stage2Aux`; constants `ShapeCode`, `DefaultPoint = "balanced"`, `MaxContextBytes`; vars `Points`, `FeatureNames`, `Stage2FeatureNames`.

---

## 4. Embedded Model Artifact & Dependencies

- **Embedded Model:** `engine/trim2/model.bin` (`3,565,964` bytes / ~3.40 MiB / ~3.57 MB), embedded at compile time via `//go:embed model.bin` in `engine/trim2/model.go:24`.
- **Direct Imports of `engine/trim2` (`go list -f '{{.Imports}}' ./engine/trim2`):**
  `bytes`, `embed`, `encoding/binary`, `errors`, `fmt`, `maps`, `math`, `regexp`, `slices`, `sort`, `strconv`, `strings`, `sync`, `unicode`, `unicode/utf8`.
  - **100% Go standard library only** inside `engine/trim2` itself.
  - Note: The root `github.com/JuliusBrussee/caveman` `go.mod` declares `go 1.26.11` and proxy/CLI dependencies (`chromedp`, `pgx/v5`, `go-tree-sitter`, `tiktoken-go`, `modernc.org/sqlite`, `modernc.org/quickjs`), but **`engine/trim2` does not import any of them**. Note that Go 1.27 (`gateway/`) is newer than `go 1.26.11`, so importing `github.com/JuliusBrussee/caveman/engine/trim2` directly is supported without toolchain issues.

---

## 5. CGO & `x86-64-v2` Compatibility Verification

- **CGO Check:** `grep -rn '"C"' engine/trim2/` returned **NONE**; all transitive imports of `engine/trim2` are Go stdlib.
- **Cross-Build & Test Command:**
  ```sh
  CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GOAMD64=v2 go build ./engine/trim2
  CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GOAMD64=v2 go test ./engine/trim2
  ```
- **Result:** Both exited `0` (`ok github.com/JuliusBrussee/caveman/engine/trim2 21.165s`). Verified zero CGO and full `linux/amd64` `x86-64-v2` compatibility.

---

## 6. Contrast with Legacy OmniRoute Caveman & P1/P2 Candidates

- **Different Engines (Do Not Equate):** OmniRoute's legacy `caveman` (`OmniRoute/open-sse/services/compression/caveman.ts`) is a **rule-based prose rewriter** (`rules/<lang>/*.json` + `lite`/`full`/`ultra` intensities). Upstream `JuliusBrussee/caveman/engine/trim2` is an **extractive line-selection model** (2-stage GBDT + Viterbi DP) that never rewrites lines. ZRoute MUST treat them as distinct engines behind Go's unified dispatcher (`ADR-004`) with no double compression (`ADR-014`).
- **P1/P2 Candidates (Audit-Only, Not Adopted in Phase 0):**
  - `Tare` (`mstuart/tare`, Rust reversible compression) — P1 evaluation candidate.
  - `llmtrim` (`fkiene/llmtrim`, Rust deterministic prompt compression) — P1 evaluation candidate.
  - `TOON` (`toon-format/toon-rust`) — P1 structured-data encoding expansion beyond v1 `headroom`.
  - `AST skeletonization` (`tree-sitter`) & `Code Mode` — P1 evaluation candidates.
  - Vendor benchmarks (including Dasein Labs) are retained strictly as external reference (`ADR-011`); internal replay/benchmark is the sole release gate (`ADR-012`).
