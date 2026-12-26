-- name: CreateUser :one
INSERT INTO users (email, password_hash, role, daily_token_limit)
VALUES ($1, $2, $3, $4)
RETURNING id, email, role, daily_token_limit, created_at;

-- name: UpsertUser :one
INSERT INTO users (email, password_hash, role) VALUES ($1, $2, $3)
ON CONFLICT (email) DO UPDATE SET password_hash = EXCLUDED.password_hash, role = EXCLUDED.role
RETURNING id, email, role, daily_token_limit, created_at;

-- name: GetUserByEmail :one
SELECT * FROM users WHERE email = $1;

-- name: GetUserByID :one
SELECT * FROM users WHERE id = $1;

-- name: ListUsersWithUsage :many
SELECT u.id, u.email, u.role, u.daily_token_limit, u.created_at,
       COALESCE((SELECT sum(l.input_tokens + l.output_tokens) FROM llm_usage l
                 WHERE l.user_id = u.id AND l.created_at >= date_trunc('day', now())), 0)::bigint AS tokens_today
FROM users u ORDER BY u.id;

-- name: UpdateUser :one
UPDATE users SET role = COALESCE(sqlc.narg('role'), role),
       daily_token_limit = COALESCE(sqlc.narg('daily_token_limit'), daily_token_limit)
WHERE id = sqlc.arg('id')
RETURNING id, email, role, daily_token_limit, created_at;

-- name: CreateRefreshToken :exec
INSERT INTO refresh_tokens (user_id, token_hash, expires_at) VALUES ($1, $2, $3);

-- name: ConsumeRefreshToken :one
UPDATE refresh_tokens SET revoked_at = now()
WHERE token_hash = $1 AND revoked_at IS NULL AND expires_at > now()
RETURNING user_id;

-- name: GetRefreshToken :one
SELECT * FROM refresh_tokens WHERE token_hash = $1;

-- name: RevokeUserTokens :exec
UPDATE refresh_tokens SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL;

-- name: DeleteExpiredTokens :exec
DELETE FROM refresh_tokens WHERE expires_at < now() - interval '1 day';
