-- Monthly partition archiving and cold-read manifest queries.
-- Operates on call_logs_YYYY_MM partitions and archive_manifests.

-- name: ListCallLogsPartitions :many
SELECT c.relname AS partition_name
FROM pg_inherits i
JOIN pg_class c ON c.oid = i.inhrelid
JOIN pg_class p ON p.oid = i.inhparent
JOIN pg_namespace n ON n.oid = p.relnamespace
WHERE n.nspname = 'public'
  AND p.relname = 'call_logs'
  AND c.relname ~ '^call_logs_[0-9]{4}_[0-9]{2}$'
ORDER BY c.relname ASC;

-- name: UpsertArchiveManifest :exec
INSERT INTO archive_manifests (
    partition_name, period_month, object_key, sha256, record_count, bytes, status
) VALUES (
    $1, $2::date, $3, $4, $5, $6, $7
)
ON CONFLICT (partition_name) DO UPDATE SET
    period_month = EXCLUDED.period_month,
    object_key   = EXCLUDED.object_key,
    sha256       = EXCLUDED.sha256,
    record_count = EXCLUDED.record_count,
    bytes        = EXCLUDED.bytes,
    status       = EXCLUDED.status,
    updated_at   = now();

-- name: UpdateArchiveManifestStatus :exec
UPDATE archive_manifests
SET status = $2,
    updated_at = now()
WHERE partition_name = $1;

-- name: ListArchiveManifestsInRange :many
SELECT partition_name, period_month, object_key, sha256, record_count, bytes, status
FROM archive_manifests
WHERE status IN ('verified', 'dropped')
  AND ($1::timestamptz IS NULL OR ((period_month + interval '1 month') AT TIME ZONE 'UTC') > $1)
  AND ($2::timestamptz IS NULL OR (period_month::timestamp AT TIME ZONE 'UTC') < $2)
ORDER BY period_month DESC;
