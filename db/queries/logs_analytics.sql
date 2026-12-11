-- Hot logs and permanent analytics, single admin-owned deployment.
-- Redaction is performed by Go before writes and again on reads.

-- name: InsertCallLog :execrows
INSERT INTO call_logs (
    id, created_at, request_id, api_key_id, model_requested, model_resolved,
    provider_id, connection_id, combo_id, status_code, latency_ms, ttft_ms,
    tokens_in, tokens_out, tokens_cached, cache_status, compression_outcome,
    compression_bytes_saved, error_code, request_body, response_body
) VALUES (
    $1::uuid, $2, $3, $4::uuid, $5, $6, $7, $8::uuid, $9::uuid,
    $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20::jsonb, $21::jsonb
) ON CONFLICT (id, created_at) DO NOTHING;

-- name: GetCallLog :one
SELECT * FROM call_logs WHERE id = $1::uuid AND created_at = $2::timestamptz;

-- name: ListHotCallLogs :many
SELECT * FROM call_logs
WHERE ($1::timestamptz IS NULL OR created_at >= $1)
  AND ($2::timestamptz IS NULL OR created_at < $2)
  AND ($3::uuid IS NULL OR api_key_id = $3)
  AND ($4::text = '' OR request_id = $4)
  AND ($5::timestamptz IS NULL OR (created_at, id) < ($5::timestamptz, $6::uuid))
ORDER BY created_at DESC, id DESC
LIMIT $7;

-- name: RequiresColdCallLogs :one
SELECT EXISTS (
    SELECT 1 FROM archive_manifests
    WHERE status IN ('dropped', 'failed')
      AND ($1::timestamptz IS NULL OR
           ((period_month + interval '1 month') AT TIME ZONE 'UTC') > $1)
      AND ($2::timestamptz IS NULL OR
           (period_month::timestamp AT TIME ZONE 'UTC') < $2)
);

-- name: UpsertDailyUsage :exec
-- Execute in the log insertion transaction only if the insert affected one row.
INSERT INTO analytics_usage (
    day, api_key_id, provider_id, model, combo_id, requests,
    tokens_in, tokens_out, tokens_cached, cost_micros
) VALUES ($1::date, $2::uuid, $3, $4, $5, $6, $7, $8, $9, $10)
ON CONFLICT (day, api_key_id, provider_id, model, combo_id) DO UPDATE SET
    requests = analytics_usage.requests + EXCLUDED.requests,
    tokens_in = analytics_usage.tokens_in + EXCLUDED.tokens_in,
    tokens_out = analytics_usage.tokens_out + EXCLUDED.tokens_out,
    tokens_cached = analytics_usage.tokens_cached + EXCLUDED.tokens_cached,
    cost_micros = analytics_usage.cost_micros + EXCLUDED.cost_micros;

-- name: ListDailyUsage :many
SELECT * FROM analytics_usage
WHERE ($1::date IS NULL OR day >= $1::date)
  AND ($2::date IS NULL OR day < $2::date)
  AND ($3::uuid IS NULL OR api_key_id = $3::uuid)
  AND ($4::text = '' OR provider_id = $4)
  AND ($5::text = '' OR model = $5)
  AND ($6::date IS NULL OR (day, api_key_id, provider_id, model, combo_id) >
       ($6::date, $7::uuid, $8::text, $9::text, $10::text))
ORDER BY day, api_key_id, provider_id, model, combo_id
LIMIT $11;
