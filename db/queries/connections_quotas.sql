-- name: GetConnection :one
SELECT * FROM provider_connections WHERE id=$1;

-- name: ListConnections :many
SELECT * FROM provider_connections WHERE ($1::text='' OR id::text>$1::text) ORDER BY id LIMIT $2;

-- name: CreateConnection :one
INSERT INTO provider_connections(id,provider_id,name,auth_type,status,priority,oauth_expires_at,credentials_enc)
VALUES($1,$2,$3,$4,$5,$6,$7,$8) RETURNING *;

-- name: UpdateConnection :one
UPDATE provider_connections SET name=$2,status=$3,priority=$4,oauth_expires_at=$5,credentials_enc=$6,updated_at=clock_timestamp()
WHERE id=$1 AND updated_at=$7 RETURNING *;

-- name: DeleteConnection :execrows
DELETE FROM provider_connections WHERE id=$1;

-- name: ListQuotaWindows :many
SELECT q.*,c.provider_id FROM provider_quotas q JOIN provider_connections c ON c.id=q.connection_id
WHERE ($1::text='' OR c.provider_id=$1::text) AND ($2::text='' OR q.connection_id::text=$2::text)
ORDER BY q.connection_id,q."window";

-- name: UpsertQuotaWindow :exec
INSERT INTO provider_quotas(connection_id,"window",limit_requests,limit_tokens,used_requests,used_tokens,reset_at)
VALUES($1,$2,$3,$4,$5,$6,$7)
ON CONFLICT(connection_id,"window") DO UPDATE SET
limit_requests=COALESCE(EXCLUDED.limit_requests,provider_quotas.limit_requests),
limit_tokens=COALESCE(EXCLUDED.limit_tokens,provider_quotas.limit_tokens),
used_requests=CASE WHEN $8::boolean OR provider_quotas.reset_at<=now() THEN EXCLUDED.used_requests ELSE provider_quotas.used_requests+EXCLUDED.used_requests END,
used_tokens=CASE WHEN $9::boolean OR provider_quotas.reset_at<=now() THEN EXCLUDED.used_tokens ELSE provider_quotas.used_tokens+EXCLUDED.used_tokens END,
reset_at=CASE WHEN $8::boolean OR $9::boolean OR provider_quotas.reset_at<=now() THEN EXCLUDED.reset_at ELSE provider_quotas.reset_at END,
updated_at=now();
