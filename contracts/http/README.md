# HTTP contract v1.0

`openapi.json` is an OpenAPI **3.1.0** target contract with JSON Schema 2020-12.
This Phase 0 artifact does not claim any endpoint or engine is implemented.
Paths are relative to the deployment origin; use TLS externally. Descriptions,
`x-required-scopes`, event-data schemas and the invariants below are normative.
MCP shares the tool catalog in `../mcp/tools.json` rather than inventing a second
set of tool names. No Go, database or dataplane implementation is included here.

## Surface and authentication

| Surface | Contract |
| --- | --- |
| `/v1/chat/completions`, `/v1/messages`, `/v1/responses` | Native JSON or SSE inference, model/combo routing and fail-closed policy |
| `/v1/messages/count_tokens`, `/v1/embeddings`, `/v1/models` | Native counts, embeddings and caller-allowed model discovery |
| `/api/provider-nodes`, `/api/providers` | Custom archetype definitions and separately encrypted connections |
| `/api/combos`, `/api/keys` | Routing and authoritative key/model/combo policy |
| `/api/usage/*`, `/api/quota/pools`, `/api/providers/quota-windows` | Complete logs, permanent analytics and provider quotas |
| `/api/settings/compression`, `/api/compression/*`, `/api/cache*`, `/api/settings/cache-config` | Shared compression and cache policy |
| `/api/events/topology` | Authenticated SSE topology events |
| `/api/health`, `/api/mcp/stream`, `/api/mcp/sse`, `/api/mcp/status` | Minimal liveness and authenticated MCP transport |

Bearer authentication is required except for minimal `/api/health`. Only native
Anthropic ingress additionally accepts `x-api-key`; conflicting credentials are
`400 INVALID_ARGUMENT`. Infer tenant from the authenticated credential, never a
caller-supplied tenant field. Infer recovery session from an authenticated,
server-bound session, not a claimed arbitrary header value. No tokens in URLs.

Every `x-required-scopes` entry is mandatory (AND). OpenAPI HTTP bearer security
cannot express scopes, so the extension is enforced by the server, not ignored.
Management credentials need explicit grants; an inference key cannot edit
providers, keys or settings merely because it can call `/v1/*`. Scope checks,
resource ownership and key state are revalidated on each call and reconnect.
Do not expose another tenant's catalog, telemetry, logs, vault or recovery IDs.

API-key policy uses `allowedModels` for literal provider model IDs and combo
names; empty means all permitted by tenant policy. Preserve model IDs exactly,
including tier-embedded IDs. Check requested combos, effective models and every
fallback before upstream dispatch. A disallowed target returns **403
`KEY_POLICY_DENIED`**, not a silent fallback to an unauthorized model. Invalid,
expired or deactivated keys get 401; banned keys get 403. Quotas/rate limits get
429. Failures to verify live authorization get 503, not an inference attempt.

Key create returns the secret exactly once with `Cache-Control: no-store`.
Persist only a SHA-256 key digest and safe prefix; never return a digest or
plaintext secret on read/list. Key changes update PostgreSQL revision and
invalidate Valkey-State plus Go hot caches before success. Do not acknowledge
ban/deactivate/delete while stale authorization can still be accepted. Fence
stale revisions and verify in PostgreSQL until invalidation is confirmed.

All error bodies follow the OpenAPI `Error` schema with a safe code, message and
requestId. Return `X-Request-Id`; never echo raw upstream bodies or secrets in
errors. Resource absence/expiry/foreign ownership uses indistinguishable 404.
Schema and cross-field validation runs before side effects. PATCH requires at
least one field. Enforce pagination limits, opaque cursors, UTC half-open
`[from,to)` ranges and `from < to`. Mutation success describes committed state,
not a queued intention. Concurrent state conflicts return 409.

## Compression profiles and Adaptive Safe

The handoff applies Complete Plan ADR-001 through ADR-018 to these public target
contracts; the source plan itself labels its recommendations as proposed. This
contract is not evidence of implementation, benchmarking or upstream qualification.

| Profile | v1 policy |
| --- | --- |
| `OFF` | Original payload, debugging and benchmark control group |
| `Adaptive Safe` | **Production v1 default**; content-aware, protected prefix, only qualified transforms |
| `Balanced` | Qualified reversible pruning, selective tool filtering and adaptive Caveman on eligible content; not default before release gates |
| `Aggressive` | Explicit opt-in; stronger pruning, context aging and AST skeletonization only after workload qualification and recovery |
| `Max` | Explicit experimental opt-in; neural engines still require separate explicit enablement and qualification |

Adaptive Safe is not blanket aggressive rewriting. Content classification and
the following rules override coarse profile or legacy intensity labels:

| Content | Adaptive Safe decision |
| --- | --- |
| System / developer / user prompts | OFF; preserve exact instructions and intent |
| Active source code | OFF or independently qualified conservative transform |
| Reference code | Conservative qualified retrieval only |
| Git diff / stack trace | Conservative; preserve patch/edit anchors and causal context |
| Terminal output | Balanced when validated; retain errors and relevant evidence |
| Repeated logs | Aggressive only with healthy recovery and validation |
| Tabular data | TOON/reversible when qualified and beneficial |
| JSON tool results | Structural only; preserve meaning, types and protocol |
| Tool definitions / arguments | OFF; never alter execution semantics |
| Duplicate content | Dedup only with safe scoped recovery |
| Reasoning signatures | OFF; exact provider continuity |
| Cached / frozen prefix | Always preserve bytes and ordering |
| Recovery responses | OFF; no recompression of retrieved originals |
| Neural pruning | OFF by default |

Profiles select eligibility, not implementations. Missing qualified engines
means unchanged payload, not invented compression. Promote Balanced only after
internal OFF-baseline comparisons show task correctness, tool-call/edit-anchor
integrity, tenant isolation, successful recovery, zero frozen-prefix mutation,
lower actual cost per successful task and acceptable added latency. Vendor
benchmarks are external references, never claimed ZRoute results.

### Ownership, prerequisites and outcomes

**ADR-004:** Go owns the unified dispatcher, eligibility, tenant/session policy,
immutable snapshot, external HTTP and all Valkey/Garage I/O. Rust is CPU-only
behind versioned gRPC/UDS, as defined in `../proto/`. Neither ownership nor
transport is changed by these public schemas.

**Native Caveman is Go `trim2`**, not OmniRoute's legacy rule-based Caveman.
Do not equate their behavior, rule packs or `lite/full/ultra` presets. Audit and
pin the native library before enabling it. `caveman` routes only to Go; never
invoke a duplicate Rust Caveman because the frozen protobuf reserves a CAVEMAN
enum. Legacy intensity names do not imply a native mapping; until qualified,
return `PASSTHROUGH_UNSUPPORTED`. Rules/pack MCP discovery explicitly returns
empty unsupported metadata rather than made-up native rule lists.

The Rust v1 candidate subset is **`lite`, `tool-schema`, `session-dedup`,
`headroom`, `rtk`**, subject to capability, actual implementation and safety
qualification. A reserved strategy is not proof it runs. TOON/reversible and
future CPU engines remain gated until qualified; neural is OFF by default
(ADR-015). Unknown/deferred strategies, modes and presets, including unqualified
`omniglyph`, `codex-responses` and legacy `stacked`, preserve original content.

**ADR-014:** one accepted transform per original content block. Preview
`pipeline` and compare `engineIds` evaluate independent candidates against the
same original. Never feed one engine's output into another by default. Frozen
prefixes and recovery responses are never candidates for recompression.

**ADR-018:** **Valkey-State recovery metadata AND Garage S3 recovery artifacts
must be healthy and available, with authorized retrieval verified, BEFORE any
lossy engine is enabled or applied.** Config writes that cannot establish this
prerequisite fail `503 RECOVERY_UNAVAILABLE`; no successful-looking enablement.
Persist and verify the original artifact before publishing its reference. Keep
artifacts and metadata until references expire; no response-cache eviction may
remove recoverable originals. If recovery degrades at runtime, skip lossy
transforms and send the original. An opaque hash alone is not usable context.

**ADR-016:** optional compression fails open to the exact original payload,
never partial edits. API results expose `APPLIED`, `PASSTHROUGH_UNSUPPORTED`,
`PASSTHROUGH_ERROR` or `SKIPPED_POLICY`. Non-APPLIED results preserve original
bytes. `FAIL_OPEN_PASSTHROUGH` names this successful unchanged behavior, not a
new wire outcome. Protected-content exclusions or absent recovery skip safely;
engine timeout/error passes through. Reject inflation, invalid JSON/tool
schemas, broken edit anchors, protocol changes and unsupported outcomes. Never
invent savings: null token counts mean unmeasured; byte counts are exact.
Auth, quota and rate-limit failures are never optional-compression errors.

Legacy configure fields are policy compatibility inputs, not a second engine
pipeline. Go resolves profile/key/combo/provider settings once before dispatch;
strictest tenant safety and protected-content constraints always win. Native
engine config validates against the exposed configSchema. MCP/control writes
must reject model/filesystem paths, executable hooks, arbitrary URLs and unknown
config properties, not write them into process configuration.

### Authorized recovery

`POST /api/compression/retrieve` and `omniroute_ccr_retrieve` share semantics.
The legacy **24-hex** hash remains literal input, not a repaired or lengthened
token. Scope lookup by tenant AND bound session, verify a full SHA-256 behind
it, and reject ambiguous collisions. Foreign, missing and expired originals
all return NOT_FOUND. Missing recovery infrastructure returns
RECOVERY_UNAVAILABLE rather than fabricated data.

Modes: full, head, tail, lines, grep, stats. Lines are one-based inclusive with
`end >= start`; grep must use bounded safe matching. Full replies above 256 KiB
UTF-8 return metadata, `tooLargeForFull=true` and `suggestedModes`, never a
silently truncated original. Stats omits content. Retrieval responses are not
recompressed. `omniroute_ccr_stats` is tenant/session-scoped; promotion of reads
does not enable deferred CCR store/delete/list/inspect tools.

## Storage, fallbacks and cache correctness

| Store | Memory policy / authority | Responsibility |
| --- | --- | --- |
| **Valkey-Cache** | `allkeys-lfu`, bounded memory/TTL; disposable | Exact/semantic response cache, memoization, temporary embeddings |
| **Valkey-State** | `noeviction`; durability and full-memory error handling | Revocation, quota, rate-limit, session affinity, recovery metadata |
| **PostgreSQL** | Authoritative persistent store | Config, credentials, current policy/revision, quotas, permanent analytics and manifests |
| **Garage S3** | Durable verified object storage | Recovery artifacts and cold log archives |

**ADR-017 fail-closed auth:** if Valkey-State is down, fall back to PostgreSQL
for live authorization and policy. Deny with **503 AUTH_STATE_UNAVAILABLE** only
when PostgreSQL is also unreachable/unable to verify state; invalid credentials
still get 401 regardless. Do not turn a cache outage into a blanket auth outage,
and never trust stale revocations or silently allow execution. Authoritative
quota/rate-limit enforcement must also remain atomic and conservative, not
unlimited on a cache error. Handle `noeviction` full-memory write errors as
state/recovery failures. Session-affinity loss cannot override tenant policy.

Valkey-Cache failure simply bypasses optional response caching. Dataplane
unavailability, deadline or major mismatch bypasses cache and compression for
that request, while normal provider routing continues. Go handles embedding
HTTP calls; Rust never holds response bodies or connects to Valkey. Loss of
Rust's ephemeral semantic index means misses, not lost authoritative records.

Semantic reuse is **default OFF for tool calling, agent execution, MCP tool
execution and coding assistants**. Only trusted control-plane policy may opt
in, never inference arguments or a client-supplied request-kind hint. Namespace
encodes tenant/API-key scope, literal provider and model without collisions;
include embedding-model identity when it changes. Embedding input joins texts
with LF and clips at 12,000 Unicode scalar values, not bytes. Go enforces Valkey
TTL even if Rust returns a semantic match; missing/expired bodies are MISS.

### CanonicalHash

Use the immutable full-body snapshot before sanitization, injection,
compression or translation. RFC 8785 JCS canonicalizes this envelope:

```json
{"schema":1,"namespace":"<scope>","provider":"<provider>","model":"<model>","hash_params":{},"body":{}}
```

Hash the UTF-8 canonical envelope with SHA-256. Preserve array order and exact
string values, no Unicode normalization or request-field dropping. Reject
invalid UTF-8/JSON, duplicate keys and out-of-domain numbers for cache hashing;
bypass caching without weakening normal request validation. Scope the Valkey
key by tenant and contract major. Different provider, model, namespace or
hash_params means MISS. **`stream: true` versus `stream: false` is a documented
MISS**, because the full body includes that flag; omitted versus explicitly
false also differs. This deliberately prioritizes correctness over cross-mode
cache reuse. A cache flush only touches caller response-cache/index entries,
never Valkey-State, revocations, quotas or recovery metadata.

## Complete logs, analytics and archives

Call logs use UTC monthly PostgreSQL hot partitions with `(id, created_at)`
identity. `/api/usage/call-logs/{id}` requires `createdAt` to resolve the exact
partition key; do not pretend UUID alone is the SQL primary key. Redact request
and response bodies before persistence, including API keys, Authorization,
provider tokens and credential-bearing query/header fields. Omitted bodies are
not invented empty objects. Reads apply the same redaction and tenant scoping
to PostgreSQL and Garage.

The archive worker exports old partitions to verified `.ndjson.zst` Garage
objects, records checksum/count/object identity in `archive_manifests`, then
drops hot partitions only after verification. Read cold logs via verified
manifests, not guessed object paths. A required archive outage is 503, not an
empty history. Cursor pagination must remain stable across hot and archive
sources without double-counting. Retention configuration does not delete
permanent `analytics_usage`, which survives config deletion independently.

## Native protocol and CC-compatible wire image

Inference request/response objects intentionally allow protocol extensions;
control-plane mutation schemas are closed. Validate extension types, body sizes,
URLs and numeric values at trust boundaries, rather than blindly forwarding
arbitrary headers or credentials. Preserve reasoning signatures, tool IDs,
structured content, cache_control boundaries and native stop/error semantics.

`stream=false` returns JSON; `stream=true` returns SSE. OpenAI chat uses JSON
chunks and terminal `data: [DONE]`; Anthropic uses event/type pairs through
`message_stop`; Responses uses its native event vocabulary through completed,
failed or incomplete termination. Do not replace all three with chat chunks.
After headers, protocol errors are native stream error events; never send a
second HTTP status or fabricate a successful terminator. Disconnect cancels
upstream, closes streams and releases resources. Token counts marked as
estimated use `X-Token-Count-Estimated: true` rather than claiming exactness.

Custom OpenAI-compatible nodes target `/chat/completions` or the selected
Responses archetype; Anthropic-compatible nodes target `/messages`. Node IDs
and external base URL validation are distinct from stored provider connections.
Connection API key/OAuth credentials are write-only, application-level AES-GCM
encrypted before PostgreSQL storage; encryption keys come from environment.
Never put secrets in arbitrary metadata or customHeaders. Restrict egress URLs,
DNS/IP resolution and redirects against SSRF; block private/link-local/metadata
networks unless explicitly approved for a local provider by the administrator.

**`anthropic-compatible-cc-*`** keeps its literal prefix and uses the audited
Claude Code wire-image archetype, not generic Anthropic with a renamed label:

- Base URL/path joining preserves one `/v1` and the configured Messages endpoint
  (default `/v1/messages?beta=true`), without duplication. Use the registry auth
  style: compatible CC bearer, or a builtin's explicit x-api-key override.
- Preserve approved `anthropic-version: 2023-06-01`, dynamic `anthropic-beta`,
  `anthropic-dangerous-direct-browser-access: true`, `x-app: cli`, appropriate
  `claude-cli/<version> (external, sdk-cli)` identity, and the audited
  `X-Stainless-*` fingerprint family. Actual pins come from an audited registry,
  never fabricated version strings or arbitrary client header overrides.
- `X-Claude-Code-Session-Id` matches the body session identity;
  `x-client-request-id` is per-attempt. `metadata.user_id` encodes device/account/
  session identity. Preserve required system billing/CLI identity blocks,
  top-level body/header order and CCH signing after final serialization as
  specified by the provider audit. JCS cache hashing must never replace this
  provider wire serialization.
- CC upstream streams even for downstream `stream=false`; accumulate valid SSE
  into native JSON without losing usage, tools or reasoning. Remapped tool names
  must be restored downstream. Honor cache-control TTL constraints and maximum
  four breakpoints, with golden replay before enabling production translation.

These are required parity constraints, not a claim an executor exists. Keep
provider-specific fields and credentials out of logs and topology events.

## Topology and MCP transports

Topology v1 is **SSE**, not a promised WebSocket implementation. `event` equals
`TopologyEvent.type`, `id` equals its ID, `data` is the JSON event. Send bounded
replay for `Last-Event-ID`, or `resync_required` followed by a fresh snapshot.
No cross-tenant replay. Heartbeats maintain liveness without exposing secrets.

`/api/mcp/stream` implements authenticated Streamable HTTP: POST JSON-RPC
requests/notifications, GET server events, DELETE owned sessions. Initialize
negotiates a supported protocol version, returns a server-issued
`Mcp-Session-Id`, then notifications/initialized completes the handshake. Require
the bound session and negotiated `MCP-Protocol-Version` after initialization.
Validate Origin against an explicit allowlist when present; never use permissive
CORS for bearer-authenticated management. Notifications return 202 without a
body. Request responses use JSON or SSE as negotiated. Bad protocol versions or
malformed JSON-RPC return protocol errors, not tool results.

`/api/mcp/sse` is an authenticated GET compatibility alias to the stream; it does
not advertise an uncontracted legacy `/messages` write endpoint. Clients submit
to POST `/api/mcp/stream`. Sessions and replay cursors never replace credential,
revocation or scope checks. `tools/list` and tool search expose only caller-
visible KEEP entries; unimplemented endpoints/tools must not be advertised by a
running server. `/api/mcp/status` reports visibleToolCount, not an unfiltered
cross-tenant global inventory.

## Intentionally uncontracted OmniRoute endpoints

No wildcard means an endpoint exists. The following dropped endpoint families
and features are explicitly outside this v1 contract, including nested routes
under each named prefix:

| Dropped family | Uncontracted paths / features |
| --- | --- |
| Gamification, radar | `/api/gamification/*`, `/api/radar/*` |
| Chaos, evals, playground | `/api/chaos/*`, `/api/evals/*`, `/api/playground/*` |
| Tunnels | Cloudflare/ngrok/Tailscale tunnel management endpoints and process controls |
| VNC | `/api/vncSession/*` and VNC session management |
| Web scraping / cookies / oneproxy | Scraper/cookie executors, `/api/oneproxy/*`, browser-pool APIs, Perplexity research |
| Personal integrations | `/api/notion/*`, `/api/telegram/*`, `/api/local-corpus/*` |
| Agent transports | `/a2a/*`, `/acp/*` and their management endpoints |
| i18n / docs / landing | Translation APIs, generated docs APIs, legacy docs/landing backend routes |
| TS plugins | `/api/plugins/*`, arbitrary plugin execution and installation |
| GitHub skills | `/api/github-skills/*`, collection/scanning/install APIs |

These exclusions do not remove the existing TypeScript dashboard client or the
external OpenViking service. The kept read-only agent-skills catalog and five
Obsidian MCP tools are explicit exceptions, not blanket restoration of dropped
runtime/integration families. Deferred MCP names are listed only in the MCP
README, not runtime placeholders in tools.json.
