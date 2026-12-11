-- name: GetAPIKeyByHash :one
SELECT * FROM api_keys WHERE key_hash = $1;

-- name: GetAPIKeyRevision :one
SELECT revision FROM api_keys WHERE id = $1;

-- name: GetAPIKey :one
SELECT * FROM api_keys WHERE id = $1;

-- name: ListAPIKeys :many
SELECT * FROM api_keys WHERE ($1::text = '' OR id::text > $1::text) ORDER BY id LIMIT $2;

-- name: CreateAPIKey :one
INSERT INTO api_keys (id, name, key_prefix, key_hash, allowed_models, expires_at)
VALUES ($1, $2, $3, $4, $5, $6) RETURNING *;

-- name: UpdateAPIKey :one
UPDATE api_keys SET name=$2, status=$3, allowed_models=$4, expires_at=$5, status_reason=$7
WHERE id=$1 AND revision=$6 RETURNING *;

-- name: DeleteAPIKey :execrows
DELETE FROM api_keys WHERE id=$1;
