-- name: GetCombo :one
SELECT * FROM combos WHERE id::text=$1 OR name=$1 ORDER BY (id::text=$1) DESC LIMIT 1;

-- name: ListCombos :many
SELECT * FROM combos WHERE ($1::text='' OR id::text>$1::text) ORDER BY id LIMIT $2;

-- name: CreateCombo :one
INSERT INTO combos(id,name,steps,strategy,auto_combo,enabled) VALUES($1,$2,$3,$4,$5,$6) RETURNING *;

-- name: UpdateCombo :one
UPDATE combos SET name=$2,steps=$3,strategy=$4,auto_combo=$5,enabled=$6,updated_at=clock_timestamp()
WHERE id=$1 AND updated_at=$7 RETURNING *;

-- name: DeleteCombo :execrows
DELETE FROM combos WHERE id=$1;

-- name: ListActiveConnections :many
SELECT * FROM provider_connections WHERE status='active' AND (oauth_expires_at IS NULL OR oauth_expires_at>now())
AND ($1::text='' OR provider_id=$1::text) ORDER BY priority,id;
