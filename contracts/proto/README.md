# Dataplane contract v1.0

`dataplane.proto` is the Go/Rust wire source of truth. Go module path:
`zroute/gateway`; generated Go package:
`zroute/gateway/internal/dataplane/dataplanev1` (`dataplanev1`).
One `zroute.dataplane.v1.Dataplane` service, eight unary RPCs, no custom health
RPC. Serve standard `grpc.health.v1` separately. Every request must carry
`meta.request_id`, a non-empty correlation ID, never a credential.

## Ownership and transport

Go owns all Valkey I/O, cached response bodies, external embedding HTTP calls,
policy decisions and immutable request snapshots. Rust has no Redis/Valkey
client and no HTTP client: CPU compute plus an ephemeral in-memory semantic
index only. Restart/index loss means cache misses, not lost authoritative data.
Go obtains embeddings after `PrepareEmbeddingInput`, then sends vectors to Rust.

Use a Unix Domain Socket, default `$XDG_RUNTIME_DIR/zroute/dataplane.sock`;
production `/run/zroute/dataplane.sock`. Socket file mode **0600**, parent
directory **0700**, gateway and sidecar running under the same service user.
Reject a missing runtime directory rather than falling back to a shared `/tmp`
path. A systemd-owned socket must enforce the same permissions. No TCP listener.

## Versioning and negotiation

- `Handshake` returns `contract_major = 1`, `contract_minor = 0`, the actual
  dataplane build version and supported capabilities. Go handshakes on connect
  and reconnect. A major mismatch disables all dataplane use.
- Within `v1`, changes are additive only. Never renumber or reuse fields or enum
  values, change wire types/cardinality, or silently change existing semantics.
  Reserve both names and numbers for removed fields/enum values with `reserved`.
  An incompatible change requires a new package/major version.
- Unknown capabilities are ignored. Missing capabilities disable only the
  corresponding feature. `CAPABILITY_COMPRESSION` does not claim every strategy
  is implemented; unsupported strategy selection still passes through.
- Keep zero enum values unspecified. Unknown compression strategies/modes and
  presets must not silently select another engine. Go rejects an unspecified or
  unknown compression outcome and uses its original snapshot.

## Deadlines and failure behavior

Go sets a deadline on every RPC; these are maximum per-call budgets, not retry
budgets:

| RPC | Deadline |
| --- | --- |
| `Handshake` | 100ms |
| `CanonicalHash`, `CountTokens` | 50ms |
| `SemanticSearch`, `SemanticUpsert`, `SemanticInvalidate`, `PrepareEmbeddingInput` | 100ms |
| `Compress` | 250ms |

Open the Go circuit breaker after **N consecutive failures** (positive,
configurable; recommended initial N = 3). A successful call resets the failure
count. During an open circuit, skip calls; after a bounded cooldown, admit one
half-open probe and close only on success. Do not retry within the hot path.

Any RPC error, timeout, unavailable sidecar or invalid response means **no cache
and no compression for that request**. Go continues normal provider execution;
it does not turn an optional optimization failure into a gateway error. Token
count failure uses a conservative Go-side estimate or skips token-dependent
optimization. Compression failure uses the exact original bytes, never a
partially modified body. Cancellation must stop sidecar work promptly.

This fail-open rule applies only to optional dataplane optimization. API-key
status/revocation, allowed-model policy and quota enforcement remain Go-owned
security decisions and must not become fail-open.

## RPC semantics and validation

### CanonicalHash

`body` is the raw immutable JSON request snapshot before sanitization, memory/
skill injection, compression or translation. No schema-specific field dropping.
Reject invalid UTF-8/JSON, duplicate object keys and numbers outside the RFC 8785
input domain with `INVALID_ARGUMENT`; Go bypasses caching on rejection.

Hash the UTF-8 **RFC 8785 canonical JSON** encoding of this envelope:

```json
{"schema":1,"namespace":"<scope>","provider":"<provider>","model":"<model>","hash_params":{},"body":{}}
```

The placeholders denote the exact request strings, `hash_params` the complete
map, and `body` the parsed snapshot, not a quoted JSON string. Empty map is `{}`.
`hash` is lowercase hex SHA-256 of these bytes; `canonical_len` is their byte
length. Sort object/map keys via RFC 8785, preserve array order and string
contents, with no Unicode normalization. Never concatenate unframed strings.
Provider and model are always included literally, never wildcarded: different
provider/model requests must not share cache entries. Go also scopes the Valkey
key by tenant and contract major. Golden replay must cover canonicalization
before enabling production cache writes.

### PrepareEmbeddingInput

Join `texts` in order with one LF (`\n`) between elements and no trailing LF,
then take the first **12,000 Unicode scalar values**, not bytes or UTF-16 code
units. Do not trim or normalize. Set `truncated` only when the joined input
exceeds that limit. Empty input yields empty text and `false`. Go decides whether
the request is eligible before embedding; this helper grants no cache permission.

### Semantic operations

- Namespace must be non-empty and encode tenant/API-key scope, **provider and
  model** without delimiter collisions, e.g. a canonical JSON string array.
  Include embedding-model identity when changing embedding models. Go uses the
  same namespace for its Valkey entries; no cross-provider/model search.
- `SemanticSearch` and `SemanticUpsert` require `PLAIN_CHAT` by default. Rust
  returns `FAILED_PRECONDITION` for every other kind, including `UNSPECIFIED`,
  unless trusted Go explicitly sets `allow_non_chat = true`. Go enforces the
  same gate independently; no inference-client field may directly set this flag.
  Unknown numeric request kinds are invalid, never implicitly plain chat.
- Vectors must be non-empty, finite, nonzero-norm, with a consistent dimension
  per namespace. Reject invalid dimensions/values with `INVALID_ARGUMENT`.
  Compute cosine similarity regardless of input-vector magnitude.
- Search threshold must be finite and in `[-1, 1]`; `top_k` must be positive.
  Return at most `top_k` unexpired entries scoring **>= threshold**, sorted by
  descending score, then ascending `entry_id`. No match is an empty list.
- Upsert requires a non-empty `entry_id` and positive `ttl_seconds`; replace by
  `(namespace, entry_id)` and reset expiry. Use monotonic elapsed time for TTL.
  Go must never serve an expired/missing Valkey response even if Rust matched.
- `SemanticInvalidate` removes only the exact non-empty namespace and returns
  the number of removed entries. It is administrative cleanup, not semantic
  reuse, so it deliberately has no request-kind gate. Go flushes corresponding
  Valkey entries too. If invalidation fails, Go disables semantic reuse for that
  namespace until invalidation succeeds or the sidecar index is restarted.

### CountTokens

Return one `counts` entry per text in input order; `total_tokens` is their sum.
Empty input returns empty counts and zero total. Set `estimated` if any count
uses a fallback rather than the requested model's tokenizer. An unsupported
hint must not be represented as an exact count. Reject unrepresentable uint32
counts/totals with `OUT_OF_RANGE`, never wrap or saturate silently.

### Compress

Go resolves config/header/key/combo precedence before this call. `strategy`
selects one engine; `mode` retains audited legacy policy vocabulary, not an
implicit multi-engine pipeline. Unspecified mode uses the selected strategy's
defaults; `OFF` returns unchanged bytes with `OUTCOME_SKIPPED_POLICY`.
`preset` is engine-specific (Caveman `lite/full/ultra`, RTK
`minimal/standard/aggressive`); empty selects defaults. Unknown/unimplemented
strategy, mode or preset returns original bytes with
`OUTCOME_PASSTHROUGH_UNSUPPORTED`. Explicit `PASSTHROUGH` returns original bytes
with `OUTCOME_SKIPPED_POLICY`.

`budget.max_tokens = 0` means no explicit cap. `target_ratio = 0` means no ratio
target, otherwise it must be finite and in `(0, 1]`. If both are set, use the
stricter token target. Budgets never authorize deleting protected system,
tool-call, credential, code/diff or other fidelity-critical data. If a target
cannot safely be met, skip rather than damage the request.

`OUTCOME_APPLIED` means a valid, safe transformed JSON body. Every other outcome
must return the **original bytes unchanged**, including whitespace/key order.
Internal processing errors return `OUTCOME_PASSTHROUGH_ERROR`; unsupported
engines never masquerade as success. Malformed meta/budget may return
`INVALID_ARGUMENT`, and Go still uses the original bytes. Preserve system
prompts by default, enforce fidelity/risk and inflation guards, and reject a
transformation that increases byte/token size. Diagnostic `detail` is
non-sensitive text only, never body excerpts or credentials.

Stats measure input/output bytes and tokens. Zero token stats mean not measured,
not proof of an empty request; byte stats must be exact. No savings may be
claimed from unmeasured tokens. The schema reserves the audited v1 strategies
(`lite`, `tool-schema`, `session-dedup`, `headroom`, `rtk`, `caveman`) without
claiming their implementations already exist. External-runtime engines
(`omniglyph`, LLMLingua/SLM, `lean-ctx`, LLM), CCR/ionizer and deferred engines
remain passthrough until explicitly implemented under a compatible contract.

## Descriptor check

From the ZRoute root, write generated artifacts outside the source tree:

```sh
protoc --proto_path=contracts/proto \
  --descriptor_set_out="$XDG_CACHE_HOME/zroute-dataplane.pb" dataplane.proto
```

Use an existing writable cache directory (set `XDG_CACHE_HOME` first if unset).
Generated Go/Rust bindings belong to their respective owners, not this contract
change. Descriptor compilation verifies schema syntax, not sidecar behavior.
