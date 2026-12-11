# Hermes Phase 2 Handoff — M4 CC-Compatible Executor

## Context
`ZRoute/contracts/registry/providers/claude-code-compatible.json` has been amended with the audited `identity` block (derived from `OmniRoute` HEAD `32024af0` and a sanitized local loopback capture of `claude 2.1.198`) and validated against `provider.schema.json`.

## Rules & Guardrails
- **Budget Mode:** Do this yourself (at most 1 subagent if truly needed).
- **Strict Ownership:** Edit **ONLY** under `ZRoute/gateway/`.
- **READ-ONLY / FROZEN (NEVER EDIT):** `ZRoute/contracts/**`, `ZRoute/db/migrations/001_baseline.sql`, `ZRoute/dataplane/**`, `ZRoute/ZROUTE_PROJECT.md`.
- **ZERO HARDCODED VALUES:** Go code MUST read ALL CC identity values (`clientVersion`, `buildRevision`, `entrypoint`, `userAgentTemplate`, `stainless.*`, `billingHeaderTemplate`, `sentinelSystemPrompt`, `cch.*`, `headerOrder`, `bodyFieldOrder`, `anthropicBeta.*`, `staticHeaders`) from `contracts/registry/providers/claude-code-compatible.json` via `internal/registry/`.
  - **DILARANG / FORBIDDEN:** Do NOT hardcode any version (`2.1.198`, `2.1.280`), revision (`221`, `1e2`), UA string (`claude-cli/...`), Stainless version (`0.94.0`, `0.112.1`, `v26.3.0`), or CCH seed (`0x4d659218e32a3268`) in Go source!
- **Version Override Policy (Go v1):**
  - Read `identity.clientVersion` and `identity.buildRevision` from registry, overridable via env vars named by `identity.versionEnvOverride` (`CLAUDE_CODE_CLIENT_VERSION`) and `identity.buildRevisionEnvOverride` (`CLAUDE_CODE_CLIENT_BUILD_REVISION`).
  - **No npm auto-refresh** (`identity.npmAutoRefresh == false`) — conscious Go v1 deviation from OmniRoute TS.
- **No external dependencies:** Implement `xxhash64` in pure Go (~60 lines inside `internal/executor/`) using `identity.cch.seedHex`, `identity.cch.maskHex`, `identity.cch.tokenWidth`, and `identity.cch.hashView*` regexes from the registry.
- **All comments/docs in English.**

## Requirements
1. Extend `internal/registry/` structs to decode the `identity` block from `claude-code-compatible.json`.
2. Implement `archetype: "cc"` in `internal/executor/`:
   - Build headers using `staticHeaders`, `anthropicBeta`, `identity.userAgentTemplate`, `identity.stainless`, `X-Claude-Code-Session-Id`, `x-client-request-id`, and `identity.headerOrder`.
   - Build body using `identity.billingHeaderTemplate`, `identity.sentinelSystemPrompt`, `metadata.user_id`, `identity.bodyFieldOrder`, and pure-Go `xxhash64` CCH signing (`identity.cch`).
   - Support `streaming.forceStream: true`: send `stream: true` upstream and accumulate SSE into JSON when downstream asks for `stream: false`, or passthrough SSE when `stream: true`.
   - Preserve immutable pre-compression snapshot (`Adaptive Safe`).
3. Unit + `httptest` tests:
   - Verify all CC headers, UA, Stainless, and CCH signing are driven from registry JSON (test with a custom/synthetic registry fixture too to prove zero hardcoding!).
   - Verify `CLAUDE_CODE_CLIENT_VERSION` and `CLAUDE_CODE_CLIENT_BUILD_REVISION` env overrides.
   - Verify `cc_compatible_stream.json` fixture and `forceStream` non-stream accumulation.

## Acceptance Criteria
Run from `ZRoute/gateway/`:
```sh
CGO_ENABLED=0 GOAMD64=v2 GOOS=linux GOARCH=amd64 go build ./...
go vet ./...
go test ./...
```
All three must exit `0`. Reply `DONE` with the list of files created/edited and verification output.
