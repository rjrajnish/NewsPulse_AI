-- name: InsertArticle :one
INSERT INTO articles (source_id, canonical_url, title, content, content_hash, language, published_at)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT DO NOTHING
RETURNING id;

-- name: GetArticle :one
SELECT * FROM articles WHERE id = $1;

-- name: LockArticle :one
SELECT * FROM articles WHERE id = $1 FOR UPDATE;

-- name: SetArticleReady :exec
UPDATE articles SET status = 'ready', story_id = $2 WHERE id = $1;

-- name: SetArticleFailed :exec
UPDATE articles SET status = 'failed' WHERE id = $1 AND status = 'pending';

-- name: ListStuckArticles :many
SELECT id FROM articles
WHERE status = 'pending' AND created_at < now() - make_interval(secs => sqlc.arg('age_seconds')::float8)
ORDER BY created_at LIMIT sqlc.arg('max_rows');

-- name: DeleteChunks :exec
DELETE FROM chunks WHERE article_id = $1;

-- name: InsertChunks :copyfrom
INSERT INTO chunks (article_id, position, content, embedding, embedding_model) VALUES ($1, $2, $3, $4, $5);
