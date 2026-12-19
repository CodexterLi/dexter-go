-- name: CreatePasskey :one
INSERT INTO passkeys (id, user_id, name, credential_id, credential, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING created_at, updated_at;

-- name: GetPasskeyByCredentialID :one
SELECT id, user_id, name, credential_id, credential, last_used_at, created_at, updated_at
FROM passkeys
WHERE credential_id = $1;

-- name: ListPasskeysByUserID :many
SELECT id, user_id, name, credential_id, credential, last_used_at, created_at, updated_at
FROM passkeys
WHERE user_id = $1
ORDER BY created_at DESC;

-- name: UpdatePasskeyUsage :execrows
UPDATE passkeys
SET credential = $1, last_used_at = $2, updated_at = $2
WHERE id = $3;

-- name: DeletePasskey :execrows
DELETE FROM passkeys
WHERE id = $1 AND user_id = $2;
