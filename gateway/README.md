# Gateway M1-M6

Use Go 1.27 and the locked chi/pgxpool/valkey-go/grpc/protobuf stack.
OpenAI, Anthropic and registry-driven CC executors are enabled. Responses
execution, trim2, Garage archives and the full MCP server remain deferred.

Run from gateway:

```sh
CGO_ENABLED=0 GOAMD64=v2 GOOS=linux GOARCH=amd64 go build ./...
go vet ./...
go test ./...
go run ./cmd/zroute
```

Default bind is 127.0.0.1:20130. Public GET /api/health returns only status and
version, HTTP 200 even with optional services disabled. Dependency details use
structured slog, never the public body. SIGINT/SIGTERM triggers bounded shutdown.
Logs are JSON; environment and backend errors never include secret values.

Environment: ZROUTE_LISTEN_ADDR, ZROUTE_ADMIN_TOKEN, ZROUTE_ENCRYPTION_KEY
(64 hex characters for AES-256-GCM), ZROUTE_POSTGRES_DSN,
ZROUTE_VALKEY_CACHE_ADDR, ZROUTE_VALKEY_STATE_ADDR, ZROUTE_DATAPLANE_SOCKET
(absolute UDS path), ZROUTE_REGISTRY_DIR, ZROUTE_LOG_LEVEL. Missing admin token
disables management access; missing encryption key disables credential writes.
Missing PostgreSQL disables persistence, not liveness. Provider definitions load
from ZROUTE_REGISTRY_DIR, default ../contracts/registry/providers.

Apply the frozen baseline before persistence tests; migrations are not run on
startup. Queries in ../db/queries are sqlc-compatible; `sqlc compile -f sqlc.yaml`
checks them without generating bindings. PG repositories use explicit columns
and parameterized SQL; no alternate SQL dialect or ORM exists.

Unit tests need no services. Optional integration tests use only isolated local
stores, with ZROUTE_TEST_POSTGRES_DSN (baseline already applied) and
ZROUTE_TEST_VALKEY_ADDR. Never point these tests at production: they create and
delete fake API keys and connections. Without those variables integration tests
skip explicitly. No real provider keys or upstream calls are used.

The single configured administrator owns this deployment. Admin credentials
explicitly grant implemented key/provider/quota management operations only;
inference keys are never management tokens. See internal/auth/README.md for
revision-fenced invalidation and PostgreSQL fallback behavior.

Quota Observe consumes caller-supplied observed response headers or usage.
It supports x-ratelimit-* and anthropic-ratelimit-* metadata and normalized
5h/daily/weekly/monthly windows. Header snapshots replace counters; usage deltas
increment atomically in PostgreSQL. Header reset hints are validated but never
shorten the normalized persistent window or clear another counter's usage.
Missing metadata does not invent limits.
The executor calls Observe after actual response headers; no provider quota polling occurs.

Dataplane Client offers bounded unary transport calls with circuit breaking;
it is not yet a negotiated, generated v1 compute client. The dispatcher contains
no qualified engines and always preserves original bytes. Reserved strategies
must never be advertised as implemented. The configured dataplane is logged as
disabled until version/capability negotiation is implemented in the next phase.

## M4 execution, M5 combos, M6 telemetry

Native OpenAI chat and Anthropic Messages support JSON and flushed SSE; models
are filtered by active connections and key policy. Snapshot precedes compression.
System prompts, tool definitions/arguments and reasoning signatures remain intact
on native paths. Production transport requires HTTPS/443, validates resolved IPs
at dial time, rejects private/special-use addresses and refuses redirects. Tests
inject an explicit local-enabled transport. No live provider tests exist.

Combos preserve ordered provider/model steps. The resolver checks every effective
model against key policy, then tries connections in priority/ID order. Network
failure, 429 and 5xx fall back before response commitment only. Final status is
retained; frozen safe-error/redaction rules override raw credential-bearing error
forwarding. Connections honor stored base_url_override and metadata.targetFormat.
Public connection mutations remain limited to the frozen schema.

ponytail: ordered fallback is the only M5 scheduler; strategy settings are stored,
qualify weighted/automatic algorithms before activating them. Cross-format text-
only nonstream conversion is supported; protected tool/reasoning conversions and
cross-format streams are rejected before dispatch, never stripped. Native streams
preserve all events. autoRoutingStrategy metadata lives in the SQL steps array.

The executor submits one final record per request, not per retry. Logs and daily
analytics commit atomically; IDs deduplicate repeats. Unknown usage stays omitted,
never fabricated savings or prices. Bodies and known secrets are redacted before
queueing. SSE content is wrapped in a JSON object under sse for CallLog storage.
Capture is bounded independently of delivered response bytes. Queue/drain failures
are explicit slog events; see internal/logs/README.md for the delivery ceiling.

GET call logs and analytics use bounded cursors/filters. Detail requires createdAt
alongside UUID. Archive/all-source queries requiring unavailable cold objects
return 503, never incomplete successful history. No Garage archive worker exists.
Topology SSE emits snapshot, heartbeat and resync_required with honest empty
nodes/edges. Management auth runs on each reconnect; shutdown cancels streams
before draining the writer and closing PostgreSQL.

## CC wire-image executor

Route explicit cc/model or claude-code-compatible/model IDs, or a combo step
using that registry provider. A saved active connection supplies encrypted API
key/OAuth credentials and the approved base_url_override. Bare Claude model IDs
continue to prefer native Anthropic, avoiding accidental CC identity injection.

All CC pins, templates, beta/static headers, signing parameters and fingerprint
orders come from the registry identity block. Version/build overrides use the
environment variable names declared by that block. Overrides reject line breaks.
Go v1 performs no npm lookup, refresh or background update. Invalid/missing
identity disables startup rather than inventing fallback pins.

The immutable original is retained before injection. Billing/sentinel blocks are
replaced idempotently, preserving non-identity system blocks and cache controls.
Metadata device/account identity is server-derived from the selected connection;
the generated request session matches the session header. Caller fingerprint,
identity and auth headers are not forwarded. CCH uses pure-Go XXH64 and registry
seed/mask/view regexes, after final ordered serialization; only the billing
placeholder is replaced, never a matching user-message string.

CC forces upstream streaming when configured. Native downstream streams retain
SSE bytes; nonstream callers receive accumulated Messages JSON, including text,
thinking signatures, tool inputs, stop metadata and usage. Missing completion or
malformed/unsupported deltas fail with an upstream error, not fabricated success.

HTTP/1.1 CC transport preserves registry header spelling and relative order;
Host and framing headers surround the ordered identity headers. It reuses the
same SSRF-checked dialer and TLS policy, binds cancellation through body close,
and does not pool CC connections. Other archetypes retain net/http transport.
Tool names are currently preserved verbatim; no speculative legacy cloak mapping
is applied. Add a separately audited mapping only when its policy is contracted.


