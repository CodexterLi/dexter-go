-- name: CreateUser :one
INSERT INTO users (id, wallet_address, is_active, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5)
RETURNING created_at, updated_at;

-- name: GetUserByID :one
SELECT id, wallet_address, is_active, created_at, updated_at, last_login_at
FROM users
WHERE id = $1;

-- name: GetUserByWalletAddress :one
SELECT id, wallet_address, is_active, created_at, updated_at, last_login_at
FROM users
WHERE wallet_address = $1;

-- name: UpdateUserLastLogin :exec
UPDATE users
SET last_login_at = $1, updated_at = $2
WHERE id = $3;

-- name: UpdateUser :execrows
UPDATE users
SET wallet_address = $1, is_active = $2, updated_at = $3
WHERE id = $4;
