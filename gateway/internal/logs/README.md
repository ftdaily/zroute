# M6 integration API

This package is designed for the single-admin deployment. Register all handlers inside the existing admin authentication group; they do not authenticate on their own.

Planned stable API (implemented alongside this note):

```go
// logs
writer := logs.NewWriter(logs.PGStore{Pool: pool}, logs.Config{})
err := writer.Submit(ctx, logs.Record{
    RequestID: requestID, APIKeyID: keyID,
    ModelRequested: requested, ModelResolved: resolved,
    ProviderID: providerID, ConnectionID: connectionID, ComboID: comboID,
    StatusCode: &status, LatencyMs: &latency,
    TokensIn: &inputTokens, TokensOut: &outputTokens,
    RequestBody: originalJSON, ResponseBody: responseJSON,
    RequestHeaders: requestHeaders, ResponseHeaders: responseHeaders,
    Secrets: []string{actualProviderSecret},
    CacheStatus: "bypass", CompressionOutcome: "PASSTHROUGH_UNSUPPORTED",
})
err = writer.Close(shutdownContext) // stop acceptance, drain, return persistence failures
logs.Handler{Store: logs.PGStore{Pool: pool}}.Routes(adminRouter)
analytics.Handler{Store: analytics.PGStore{Pool: pool}}.Routes(adminRouter)
events.Handler{}.Routes(adminRouter)
```

All numeric pointers above are `*int64` (including StatusCode). Nil counts remain unmeasured/omitted in CallLog; no invented counts. Optional TTFTMs, TokensCached, CompressionBytesSaved are also `*int64`; CostMicros is `int64`. Record's ID and CreatedAt default to a generated UUID and current UTC on Submit. Bodies are `json.RawMessage`, object/null only; omitted bodies stay omitted. RequestHeaders/ResponseHeaders and Secrets are redaction inputs only and never persisted or returned. Supply known ingress and provider secrets to scrub arbitrary occurrences, not only recognizable token patterns. Submit is bounded/nonblocking (`ErrFull`), rejects after Close (`ErrClosed`), and snapshots/redacts before enqueueing. Record telemetry once per completed request, including final failure/disconnect, not per fallback attempt. PGStore writes logs and the corresponding daily analytics atomically, deduplicating by (ID, CreatedAt); records missing APIKeyID/provider/model cannot produce dimensionally valid aggregates and are log-only. No provider prices are guessed.

Sink interface: `WriteBatch(context.Context, []logs.Record) error`. Writer API: `NewWriter(Sink, Config) *Writer`, `Submit(context.Context, Record) error`, `Close(context.Context) error`. Defaults bound the queue, batch size, flush interval, write timeout and record size. A Close timeout stops waiting, not the background drain; call Close again to wait. Sink errors are returned by Close, never falsely acknowledged as persisted.

ponytail: bounded in-memory queue, no durable spool or retries; failed batches are not retried and Close returns the first sink error. Upgrade to a durable outbox when delivery across process/database outages is required. Submit success means accepted, not committed. Parent must handle ErrFull and Close errors explicitly.

Analytics exports Aggregate, PGStore.Upsert(ctx, Aggregate), and Upsert(ctx, pgx.Tx, Aggregate) for transaction composition. The logs PG sink invokes the transactional form.

Topology is a no-history stub: snapshot initially; Last-Event-ID triggers resync_required then snapshot; heartbeat until disconnect. Handler.Revalidate can recheck long-lived admin authorization on each heartbeat (error closes stream). Default snapshot has empty nodes/edges, not invented provider health. Authentication middleware must run on every reconnect.

Cold archive reads are not implemented: explicit archive reads return 503; all-source reads return 503 if dropped manifests overlap the requested range, rather than silently returning incomplete hot history. Detail uses both UUID and required createdAt.
