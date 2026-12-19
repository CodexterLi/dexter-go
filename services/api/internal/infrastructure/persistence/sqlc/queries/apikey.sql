-- name: CreateApiKey :one
INSERT INTO api_keys (id, user_id, name, key, secret_hash, is_active, expires_at, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
RETURNING created_at, updated_at;

-- name: GetApiKeyByKey :one
SELECT id, user_id, name, key, secret_hash, is_active, expires_at, last_used_at, created_at, updated_at
FROM api_keys
WHERE key = $1 AND is_active = true;

-- name: ListApiKeysByUserID :many
SELECT id, user_id, name, key, secret_hash, is_active, expires_at, last_used_at, created_at, updated_at
FROM api_keys
WHERE user_id = $1
ORDER BY created_at DESC;

-- name: UpdateApiKeyLastUsed :exec
UPDATE api_keys
SET last_used_at = $1
WHERE id = $2;

-- name: RevokeApiKey :execrows
UPDATE api_keys
SET is_active = false, updated_at = $1
WHERE id = $2 AND user_id = $3;

-- name: DeleteApiKey :execrows
DELETE FROM api_keys
WHERE id = $1 AND user_id = $2;
