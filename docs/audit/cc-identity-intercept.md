# Claude Code Identity & Wire-Format Audit (Phase 2 M4 Unblock)

> **Authorized Sources:**
> 1. Local `OmniRoute` checkout (`HEAD` `32024af0`): `src/shared/constants/claudeCodeClient.ts`, `open-sse/config/claudeCodeCompatibleIdentity.ts`, `open-sse/config/cliFingerprints.ts`, `open-sse/services/claudeCodeCCH.ts`, `open-sse/config/constants.ts`.
> 2. Local loopback HTTP intercept of `/usr/bin/claude` (`2.1.198 (Claude Code)`) on `2026-12-10` with synthetic placeholder key (`x-api-key` redacted to `[REDACTED]`).
>
> **Precedence Rule:** Wire values -> intercept wins. Algorithm -> reference code wins.

---

## 1. Sanitized Local Capture Summary (`claude 2.1.198`, `2026-12-10`)

- **Endpoint:** `POST /v1/messages?beta=true`
- **Ordered Headers (with auth redacted):**
  `Accept`, `Content-Type`, `User-Agent`, `X-Claude-Code-Session-Id`, `X-Stainless-Arch`, `X-Stainless-Lang`, `X-Stainless-OS`, `X-Stainless-Package-Version`, `X-Stainless-Retry-Count`, `X-Stainless-Runtime`, `X-Stainless-Runtime-Version`, `X-Stainless-Timeout`, `anthropic-beta`, `anthropic-dangerous-direct-browser-access`, `anthropic-version`, `x-api-key` (`[REDACTED]`), `x-app`, `Connection`, `Host`, `Accept-Encoding`, `Content-Length`.
- **Observed Wire Values:**
  - `User-Agent`: `claude-cli/2.1.198 (external, sdk-cli)`
  - `X-Stainless-Package-Version`: `0.94.0`
  - `X-Stainless-Runtime-Version`: `v26.3.0`
  - `X-Stainless-Lang`: `js`, `X-Stainless-Runtime`: `node`, `X-Stainless-OS`: `Linux`, `X-Stainless-Arch`: `x64`, `X-Stainless-Retry-Count`: `0`, `X-Stainless-Timeout`: `600`
  - `anthropic-version`: `2023-06-01`, `anthropic-dangerous-direct-browser-access`: `true`, `x-app`: `cli`
  - `billing_header`: `x-anthropic-billing-header: cc_version=2.1.198.221; cc_entrypoint=sdk-cli;` (note: `cch=` token was omitted by the `2.1.198` binary under `-p` + `ANTHROPIC_API_KEY`; `OmniRoute` `claudeCodeCCH.ts` supplies the `xxHash64` `cch=` signing algorithm for CC relays that require it).
- **Ordered Body Keys:** `model`, `messages`, `system`, `tools`, `metadata`, `max_tokens`, `thinking`, `context_management`, `output_config`, `stream`.

---

## 2. Source Reconciliation & Go v1 Policy

| Field | OmniRoute `32024af0` | Local Capture `2.1.198` | Final Registry Value | Precedence |
|---|---|---|---|---|
| `clientVersion` | `2.1.280` | `2.1.198` | `2.1.198` | Intercept wins (wire) |
| `buildRevision` | `1e2` | `221` | `221` | Intercept wins (wire) |
| `stainless.packageVersion` | `0.112.1` | `0.94.0` | `0.94.0` | Intercept wins (wire) |
| `stainless.runtimeVersion` | `v26.3.0` | `v26.3.0` | `v26.3.0` | Identical |
| `entrypoint` | `sdk-cli` | `sdk-cli` | `sdk-cli` | Identical |
| `cch` algorithm & seed | `xxHash64`, `0x4d659218e32a3268`, `& 0xfffff` | omitted under `-p` API-key mode | `xxhash64`, `0x4d659218e32a3268`, `0xfffff` | Reference code wins (algorithm) |
| `npmAutoRefresh` | 6h background npm fetch | N/A | `false` | Go v1 conscious deviation |

### Conscious Deviations in Go v1
1. **No npm auto-refresh (`npmAutoRefresh: false`):** Unlike `OmniRoute/src/shared/constants/claudeCodeClient.ts:98-181`, the Go gateway reads the pinned version/revision from `contracts/registry/providers/claude-code-compatible.json` and supports runtime overrides via `CLAUDE_CODE_CLIENT_VERSION` and `CLAUDE_CODE_CLIENT_BUILD_REVISION` without making background HTTP calls to `registry.npmjs.org`.
2. **Zero hardcoded CC values in Go source:** `gateway/` reads `identity.*` exclusively from the registry JSON. Updating to a new Claude Code release requires only updating `claude-code-compatible.json` or env vars.
